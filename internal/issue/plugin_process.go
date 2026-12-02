package issue

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"
	"unicode"
)

const pluginMessageLimit = 4 << 20
const pluginLogLimit = 16 << 10
const pluginRequestTimeout = 15 * time.Second

type pluginRPCError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type pluginRPCResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      uint64          `json:"id"`
	Result  json.RawMessage `json:"result"`
	Error   *pluginRPCError `json:"error"`
	Method  string          `json:"method"`
}

type pluginRPCResult struct {
	response pluginRPCResponse
	err      error
}

// Each provider owns a serial JSON-RPC channel. Cancellation closes that
// channel and its process tree so a late response cannot satisfy a later call.
type pluginProcess struct {
	command  *exec.Cmd
	tree     *pluginProcessTree
	stdin    io.WriteCloser
	stdout   io.ReadCloser
	results  chan pluginRPCResult
	done     chan struct{}
	readDone chan struct{}
	closed   chan struct{}
	once     sync.Once
	nextID   uint64
	logMu    sync.Mutex
	logs     []byte
	secrets  []string
}

func startPluginProcess(entry PluginEntrypoint, directory string) (*pluginProcess, error) {
	command := exec.Command(entry.Command, entry.Args...)
	command.Dir = directory
	command.WaitDelay = time.Second
	tree, err := preparePluginProcessTree(command)
	if err != nil {
		return nil, err
	}
	stdin, err := command.StdinPipe()
	if err != nil {
		tree.close()
		return nil, err
	}
	stdout, stdoutWriter, err := os.Pipe()
	if err != nil {
		tree.close()
		stdin.Close()
		return nil, err
	}
	// Own both ends explicitly: exec.Cmd.Wait must never close unread stdout
	// while the protocol reader is draining a final response.
	command.Stdout = stdoutWriter
	p := &pluginProcess{command: command, tree: tree, stdin: stdin, stdout: stdout, results: make(chan pluginRPCResult, 1), done: make(chan struct{}), readDone: make(chan struct{}), closed: make(chan struct{})}
	command.Stderr = pluginLogWriter{p}
	if err := command.Start(); err != nil {
		tree.close()
		stdin.Close()
		stdout.Close()
		stdoutWriter.Close()
		return nil, fmt.Errorf("start provider process: %w", err)
	}
	_ = stdoutWriter.Close()
	if err := tree.attach(); err != nil {
		tree.kill()
		_ = command.Wait()
		tree.close()
		stdin.Close()
		stdout.Close()
		return nil, fmt.Errorf("attach provider process: %w", err)
	}
	go p.read(stdout)
	go func() {
		_ = command.Wait()
		// A crashed leader may leave descendants holding inherited descriptors.
		// Keep process-tree ownership until those descendants are terminated.
		tree.kill()
		close(p.done)
	}()
	return p, nil
}

func (p *pluginProcess) read(reader io.Reader) {
	defer close(p.readDone)
	scanner := bufio.NewScanner(reader)
	scanner.Buffer(make([]byte, 4096), pluginMessageLimit)
	for scanner.Scan() {
		line := scanner.Bytes()
		var response pluginRPCResponse
		if len(bytes.TrimSpace(line)) == 0 || json.Unmarshal(line, &response) != nil || response.JSONRPC != "2.0" || (response.ID == 0 && response.Method == "") {
			p.publish(pluginRPCResult{err: fmt.Errorf("invalid provider JSON-RPC message")})
			return
		}
		if response.Method != "" {
			if response.ID != 0 {
				p.publish(pluginRPCResult{err: fmt.Errorf("provider-initiated requests are unsupported")})
				return
			}
			continue // Notifications never become authority or application events.
		}
		if (response.Error == nil) == (len(response.Result) == 0) {
			p.publish(pluginRPCResult{err: fmt.Errorf("provider response requires exactly one result or error")})
			return
		}
		if !p.publish(pluginRPCResult{response: response}) {
			return
		}
	}
	if scanner.Err() != nil {
		p.publish(pluginRPCResult{err: fmt.Errorf("provider stream failed or message exceeded 4 MiB")})
	}
}

func (p *pluginProcess) publish(result pluginRPCResult) bool {
	select {
	case p.results <- result:
		return true
	case <-p.closed:
		return false
	}
}

func (p *pluginProcess) call(ctx context.Context, method string, params, output any) error {
	ctx, cancel := context.WithTimeout(ctx, pluginRequestTimeout)
	defer cancel()
	if err := ctx.Err(); err != nil {
		return err
	}
	p.nextID++
	id := p.nextID
	request, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": params})
	if err != nil || len(request) >= pluginMessageLimit {
		return fmt.Errorf("provider request exceeds the protocol limit or is invalid")
	}
	// A plugin that stops reading must not block cancellation on a full pipe.
	written := make(chan error, 1)
	go func() { _, err := p.stdin.Write(append(request, '\n')); written <- err }()
	select {
	case err = <-written:
		if err != nil {
			p.close()
			return fmt.Errorf("provider input closed")
		}
	case <-ctx.Done():
		p.close()
		return ctx.Err()
	case <-p.done:
		// A one-shot process may exit immediately after responding. Its owned
		// stdout pipe still contains the final response for the reader to drain.
	}
	for {
		select {
		case result := <-p.results:
			return p.consumeResponse(result, id, output)
		case <-ctx.Done():
			p.close()
			return ctx.Err()
		case <-p.readDone:
			// A buffered result wins over EOF even when both are ready together.
			select {
			case result := <-p.results:
				return p.consumeResponse(result, id, output)
			default:
			}
			p.close()
			return fmt.Errorf("provider stream closed before responding")
		}
	}
}

func (p *pluginProcess) consumeResponse(result pluginRPCResult, id uint64, output any) error {
	if result.err != nil {
		p.close()
		return result.err
	}
	response := result.response
	if response.ID != id {
		p.close()
		return fmt.Errorf("provider response identifier mismatch")
	}
	if response.Error != nil {
		return fmt.Errorf("provider RPC %d: %s", response.Error.Code, p.redact(response.Error.Message))
	}
	if err := json.Unmarshal(response.Result, output); err != nil {
		return fmt.Errorf("invalid provider response payload")
	}
	return nil
}

func (p *pluginProcess) close() {
	p.once.Do(func() {
		close(p.closed)
		_ = p.stdin.Close()
		_ = p.stdout.Close()
		timer := time.NewTimer(150 * time.Millisecond)
		defer timer.Stop()
		select {
		case <-p.done:
		case <-timer.C:
		}
		p.tree.kill()
		select {
		case <-p.done:
		case <-time.After(time.Second):
		}
		p.tree.close()
	})
}

func (p *pluginProcess) rememberSecret(secret string) {
	if secret == "" {
		return
	}
	p.logMu.Lock()
	defer p.logMu.Unlock()
	for _, existing := range p.secrets {
		if existing == secret {
			return
		}
	}
	p.secrets = append(p.secrets, secret)
	p.logs = []byte(strings.ReplaceAll(string(p.logs), secret, "[redacted]"))
}

func (p *pluginProcess) redact(value string) string {
	p.logMu.Lock()
	defer p.logMu.Unlock()
	for _, secret := range p.secrets {
		value = strings.ReplaceAll(value, secret, "[redacted]")
	}
	if len(value) > 2000 {
		value = value[:2000]
	}
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) && r != '\n' && r != '\t' {
			return -1
		}
		return r
	}, value)
}

type pluginLogWriter struct{ process *pluginProcess }

func (writer pluginLogWriter) Write(value []byte) (int, error) {
	p := writer.process
	p.logMu.Lock()
	defer p.logMu.Unlock()
	// Keep logs only in memory. The API exposes no raw stderr, since arbitrary
	// executable output can contain secrets that the host did not supply.
	p.logs = append(p.logs, value...)
	for _, secret := range p.secrets {
		p.logs = []byte(strings.ReplaceAll(string(p.logs), secret, "[redacted]"))
	}
	if len(p.logs) > pluginLogLimit {
		p.logs = append([]byte(nil), p.logs[len(p.logs)-pluginLogLimit:]...)
	}
	return len(value), nil
}
