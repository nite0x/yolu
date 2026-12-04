package acp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	maxFrameBytes       = 64 << 20
	maxEventQueue       = 65536
	stdioExitGrace      = time.Second
	stdioTerminateGrace = 500 * time.Millisecond
	stdioDrainGrace     = 100 * time.Millisecond
)

type Client interface {
	Call(ctx context.Context, method string, params any, result any) error
	Notify(method string, params any) error
	Reply(id json.RawMessage, result any) error
	ReplyError(id json.RawMessage, code int, message string) error
	Events() <-chan Message
	Close()
}

type rpcResponse struct {
	Result json.RawMessage
	Err    error
}

type stdioClient struct {
	cmd        *exec.Cmd
	in         io.WriteCloser
	out        io.ReadCloser
	stderr     io.ReadCloser
	tree       *processTree
	shutdown   chan struct{}
	done       chan struct{}
	waitDone   chan struct{}
	readDone   chan struct{}
	stderrDone chan struct{}
	cancel     context.CancelFunc
	ctx        context.Context
	mu         sync.Mutex
	writeGate  chan struct{}
	seq        int
	pending    map[string]chan rpcResponse

	eventMu     sync.Mutex
	eventQueue  []Message
	eventWake   chan struct{}
	eventClosed bool
	events      chan Message
	once        sync.Once
	stderrTail  bytes.Buffer
	terminalErr error
}

func StartStdio(parent context.Context, cmd *exec.Cmd) (Client, error) {
	if err := parent.Err(); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(parent)
	// Own cancellation here: CommandContext's default Kill only stops the
	// leader and races the EOF grace period. Own the output pipes as well, so
	// Wait neither truncates stdout nor hangs on a descendant holding stderr.
	cmd.Cancel = nil
	cmd.WaitDelay = 0
	tree, err := prepareProcessTree(cmd)
	if err != nil {
		cancel()
		return nil, err
	}
	started := false
	defer func() {
		if !started {
			tree.close()
		}
	}()
	in, err := cmd.StdinPipe()
	if err != nil {
		cancel()
		return nil, err
	}
	out, outWriter, err := os.Pipe()
	if err != nil {
		_ = in.Close()
		cancel()
		return nil, err
	}
	if cmd.Stdout != nil {
		in.Close()
		out.Close()
		outWriter.Close()
		cancel()
		return nil, errors.New("ACP stdout is already configured")
	}
	stderr, stderrWriter, err := os.Pipe()
	if err != nil {
		in.Close()
		out.Close()
		outWriter.Close()
		cancel()
		return nil, err
	}
	c := &stdioClient{
		cmd:        cmd,
		in:         in,
		out:        out,
		stderr:     stderr,
		tree:       tree,
		shutdown:   make(chan struct{}),
		done:       make(chan struct{}),
		waitDone:   make(chan struct{}),
		readDone:   make(chan struct{}),
		stderrDone: make(chan struct{}),
		cancel:     cancel,
		ctx:        ctx,
		pending:    map[string]chan rpcResponse{},
		writeGate:  make(chan struct{}, 1),
		eventWake:  make(chan struct{}, 1),
		events:     make(chan Message, 256),
	}
	stderrTarget := cmd.Stderr
	if stderrTarget == nil {
		stderrTarget = &cappedBuffer{buf: &c.stderrTail, mu: &c.mu, limit: 8192}
	}
	cmd.Stdout, cmd.Stderr = outWriter, stderrWriter
	err = cmd.Start()
	outWriter.Close()
	stderrWriter.Close()
	if err == nil {
		err = tree.attach()
		if err != nil {
			tree.kill()
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		}
	}
	if err != nil {
		_ = in.Close()
		_ = out.Close()
		_ = stderr.Close()
		cancel()
		return nil, err
	}
	started = true
	go func() {
		defer close(c.stderrDone)
		_, _ = io.Copy(stderrTarget, stderr)
	}()
	go func() {
		_ = cmd.Wait()
		close(c.waitDone)
	}()
	go c.pumpEvents()
	go c.readLoop(out)
	go c.manageProcess()
	return c, nil
}

func Initialize(ctx context.Context, c Client, info ClientInfo) (InitializeResult, error) {
	var result InitializeResult
	params := map[string]any{
		"protocolVersion":    ProtocolVersion,
		"clientCapabilities": map[string]any{},
		"clientInfo":         info,
	}
	if err := c.Call(ctx, "initialize", params, &result); err != nil {
		return result, err
	}
	return result, nil
}

func (c *stdioClient) Events() <-chan Message { return c.events }

func (c *stdioClient) Alive() bool { return c.ctx.Err() == nil }

func ClientAlive(c Client) bool {
	if c == nil {
		return false
	}
	if checker, ok := c.(interface{ Alive() bool }); ok {
		return checker.Alive()
	}
	return true
}

func (c *stdioClient) Close() {
	c.requestClose()
	<-c.done
}

func (c *stdioClient) requestClose() {
	c.once.Do(func() { close(c.shutdown) })
}

func (c *stdioClient) manageProcess() {
	defer close(c.done)
	defer c.tree.close()
	select {
	case <-c.shutdown:
	case <-c.ctx.Done():
	case <-c.waitDone:
		// A final response can still be buffered after the process exits.
		// Give the reader a bounded chance to deliver it before disconnecting.
		waitStdioDrain(c.readDone)
	}
	c.cancel()
	_ = c.in.Close() // EOF lets the agent shut down its own MCP clients first.
	grace := time.NewTimer(stdioExitGrace)
	select {
	case <-c.waitDone:
	case <-grace.C:
	}
	grace.Stop()
	// The leader can already be gone while its MCP children retain our pipes.
	// The OS ownership boundary survives that exit; do not walk by parent PID.
	c.tree.terminate()
	deadline := time.Now().Add(stdioTerminateGrace)
	for c.tree.running() && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	c.tree.kill()
	_ = c.cmd.Process.Kill()
	<-c.waitDone
	waitStdioDrain(c.readDone)
	waitStdioDrain(c.stderrDone)
	// Detached/shared daemons may legitimately retain a pipe. They do not own
	// this connection's lifetime, and must not hold Close or readers forever.
	_ = c.out.Close()
	_ = c.stderr.Close()
	<-c.readDone
	<-c.stderrDone
}

func waitStdioDrain(done <-chan struct{}) {
	timer := time.NewTimer(stdioDrainGrace)
	defer timer.Stop()
	select {
	case <-done:
	case <-timer.C:
	}
}

func (c *stdioClient) write(payload any) error {
	return c.writeContext(c.ctx, payload)
}

func (c *stdioClient) writeContext(ctx context.Context, payload any) error {
	raw, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	select {
	case c.writeGate <- struct{}{}:
	case <-ctx.Done():
		return ctx.Err()
	case <-c.ctx.Done():
		return c.closedError()
	}
	defer func() { <-c.writeGate }()
	if err := ctx.Err(); err != nil {
		return err
	}
	if c.ctx.Err() != nil {
		return c.closedError()
	}
	// Only the active writer installs a cancellation callback. Closing a partial
	// frame invalidates this transport, and releases a full pipe without creating
	// a goroutine for each queued caller. Waiting writers remain cancellable.
	stop := context.AfterFunc(ctx, func() {
		c.cancel()
		c.requestClose()
		_ = c.in.Close()
	})
	defer stop()
	_, err = c.in.Write(append(raw, '\n'))
	if err != nil {
		c.cancel()
		c.requestClose()
		if ctx.Err() != nil {
			return ctx.Err()
		}
	}
	// A peer may close stdout after consuming this frame, canceling the
	// transport before Write returns. Preserve a completed write's success.
	return err
}

func (c *stdioClient) Notify(method string, params any) error {
	msg := map[string]any{"jsonrpc": "2.0", "method": method}
	if params != nil {
		msg["params"] = params
	}
	return c.write(msg)
}

func (c *stdioClient) Reply(id json.RawMessage, result any) error {
	return c.write(map[string]any{"jsonrpc": "2.0", "id": id, "result": result})
}

func (c *stdioClient) ReplyError(id json.RawMessage, code int, message string) error {
	return c.write(map[string]any{"jsonrpc": "2.0", "id": id, "error": map[string]any{"code": code, "message": message}})
}

type requestWrittenKey struct{}

// WithRequestWritten observes a successfully written RPC frame before its reply.
func WithRequestWritten(ctx context.Context, fn func()) context.Context {
	return context.WithValue(ctx, requestWrittenKey{}, fn)
}

func RequestWritten(ctx context.Context) {
	if fn, ok := ctx.Value(requestWrittenKey{}).(func()); ok {
		fn()
	}
}

func (c *stdioClient) Call(ctx context.Context, method string, params any, result any) error {
	c.mu.Lock()
	c.seq++
	id := c.seq
	key := strconv.Itoa(id)
	ch := make(chan rpcResponse, 1)
	c.pending[key] = ch
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		delete(c.pending, key)
		c.mu.Unlock()
	}()
	req := map[string]any{"jsonrpc": "2.0", "id": id, "method": method}
	if params != nil {
		req["params"] = params
	}
	if err := c.writeContext(ctx, req); err != nil {
		return err
	}
	RequestWritten(ctx)
	response := func(resp rpcResponse) error {
		if resp.Err != nil {
			return resp.Err
		}
		if result == nil || len(resp.Result) == 0 || string(resp.Result) == "null" {
			return nil
		}
		return json.Unmarshal(resp.Result, result)
	}
	select {
	case resp := <-ch:
		return response(resp)
	case <-ctx.Done():
		return ctx.Err()
	case <-c.ctx.Done():
		select {
		case resp := <-ch:
			return response(resp)
		default:
		}
		return c.closedError()
	}
}

func (c *stdioClient) closedError() error {
	c.mu.Lock()
	detail := strings.TrimSpace(c.stderrTail.String())
	terminalErr := c.terminalErr
	c.mu.Unlock()
	if terminalErr != nil {
		return terminalErr
	}
	if detail != "" {
		lines := strings.Split(detail, "\n")
		last := strings.TrimSpace(lines[len(lines)-1])
		if last != "" {
			return fmt.Errorf("ACP 连接已断开：%s", last)
		}
	}
	return errors.New("ACP 连接已断开")
}

func (c *stdioClient) enqueueEvent(msg Message) {
	c.eventMu.Lock()
	overflow := !c.eventClosed && len(c.eventQueue) >= maxEventQueue
	if overflow {
		c.eventClosed = true
	} else if !c.eventClosed {
		c.eventQueue = append(c.eventQueue, msg)
	}
	c.eventMu.Unlock()
	if overflow {
		// Notifications and required requests share an ordered stream. Disconnect
		// explicitly rather than silently removing a permission request or an update.
		c.mu.Lock()
		c.terminalErr = errors.New("ACP event queue overflow: connection closed")
		c.mu.Unlock()
		c.cancel()
		c.requestClose()
	}
	select {
	case c.eventWake <- struct{}{}:
	default:
	}
}

func (c *stdioClient) closeEvents() {
	c.eventMu.Lock()
	c.eventClosed = true
	c.eventMu.Unlock()
	select {
	case c.eventWake <- struct{}{}:
	default:
	}
}

func (c *stdioClient) pumpEvents() {
	defer close(c.events)
	for {
		c.eventMu.Lock()
		if len(c.eventQueue) == 0 {
			done := c.eventClosed
			c.eventMu.Unlock()
			if done {
				return
			}
			<-c.eventWake
			continue
		}
		batch := c.eventQueue
		c.eventQueue = nil
		c.eventMu.Unlock()
		for _, msg := range batch {
			select {
			case c.events <- msg:
			case <-c.ctx.Done():
				return
			}
		}
	}
}

func (c *stdioClient) readLoop(out io.Reader) {
	defer close(c.readDone)
	defer c.closeEvents()
	defer c.failPending()
	defer c.requestClose()
	reader := bufio.NewReaderSize(out, 64*1024)
	for {
		raw, err := readJSONLine(reader, maxFrameBytes)
		if err != nil {
			if errors.Is(err, errFrameTooLarge) {
				continue
			}
			return
		}
		raw = bytes.TrimSpace(raw)
		if len(raw) == 0 || raw[0] != '{' {
			continue
		}
		var frame struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
			Params json.RawMessage `json:"params"`
			Result json.RawMessage `json:"result"`
			Error  *RPCError       `json:"error"`
		}
		if err := json.Unmarshal(raw, &frame); err != nil {
			continue
		}
		if frame.Method != "" {
			c.enqueueEvent(Message{ID: frame.ID, Method: frame.Method, Params: frame.Params})
			continue
		}
		if len(frame.ID) == 0 {
			continue
		}
		key := idKey(frame.ID)
		c.mu.Lock()
		waiter := c.pending[key]
		c.mu.Unlock()
		if waiter == nil {
			continue
		}
		resp := rpcResponse{Result: frame.Result}
		if frame.Error != nil {
			resp.Err = frame.Error
		}
		select {
		case waiter <- resp:
		default:
		}
	}
}

func (c *stdioClient) failPending() {
	err := c.closedError()
	c.mu.Lock()
	defer c.mu.Unlock()
	for k, ch := range c.pending {
		select {
		case ch <- rpcResponse{Err: err}:
		default:
		}
		delete(c.pending, k)
	}
}

func idKey(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	return strings.TrimSpace(string(raw))
}

var errFrameTooLarge = errors.New("ACP frame exceeds limit")

func readJSONLine(reader *bufio.Reader, limit int) ([]byte, error) {
	var line []byte
	oversized := false
	for {
		part, err := reader.ReadSlice('\n')
		if len(line)+len(part) > limit {
			oversized = true
		}
		if !oversized {
			line = append(line, part...)
		}
		if errors.Is(err, bufio.ErrBufferFull) {
			continue
		}
		if oversized {
			return nil, errFrameTooLarge
		}
		if errors.Is(err, io.EOF) && len(line) > 0 {
			return line, nil
		}
		return line, err
	}
}

type cappedBuffer struct {
	buf   *bytes.Buffer
	mu    *sync.Mutex
	limit int
}

func (b *cappedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.buf.Len()+len(p) > b.limit {
		excess := b.buf.Len() + len(p) - b.limit
		if excess >= b.buf.Len() {
			b.buf.Reset()
		} else {
			b.buf.Next(excess)
		}
		if len(p) > b.limit {
			p = p[len(p)-b.limit:]
		}
	}
	_, _ = b.buf.Write(p)
	return len(p), nil
}
