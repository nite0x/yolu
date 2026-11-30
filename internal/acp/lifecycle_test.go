package acp

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"sync"
	"syscall"
	"testing"
	"time"
)

// The fake agent owns an MCP child and grandchild, all using real OS processes
// and inherited output handles. No installed CLI, account or model is used.
func TestACPShutdownHelperProcess(t *testing.T) {
	if os.Getenv("ACP_SHUTDOWN_HELPER") != "1" {
		return
	}
	role, mode, dir := os.Getenv("ACP_SHUTDOWN_ROLE"), os.Getenv("ACP_SHUTDOWN_MODE"), os.Getenv("ACP_SHUTDOWN_DIR")
	if mode != "graceful" {
		signal.Ignore(os.Interrupt, syscall.SIGTERM)
	}
	if mode == "term-exit" {
		terminated := make(chan os.Signal, 1)
		signal.Notify(terminated, syscall.SIGTERM)
		go func() {
			<-terminated
			_ = os.WriteFile(filepath.Join(dir, role+".term"), []byte("yes"), 0600)
			os.Exit(0)
		}()
	}
	var child *exec.Cmd
	var childInput io.WriteCloser
	next := map[string]string{"agent": "mcp", "mcp": "grandchild"}[role]
	if next != "" {
		child = shutdownHelperCommand(context.Background(), dir, mode, next)
		// Ordinary descendants inherit the private process group/job and pipes.
		if mode != "stdout-eof" {
			child.Stdout = os.Stdout
		}
		child.Stderr = os.Stderr
		var err error
		childInput, err = child.StdinPipe()
		if err != nil {
			os.Exit(2)
		}
		if err = child.Start(); err != nil {
			os.Exit(3)
		}
		if !waitShutdownFile(filepath.Join(dir, next+".pid"), 5*time.Second) {
			os.Exit(4)
		}
	}
	// Publish readiness atomically: an observer must not read a just-created,
	// still-empty PID file while this process is writing its contents.
	pidFile := filepath.Join(dir, role+".pid")
	if err := os.WriteFile(pidFile+".tmp", []byte(strconv.Itoa(os.Getpid())), 0600); err != nil {
		os.Exit(5)
	}
	if err := os.Rename(pidFile+".tmp", pidFile); err != nil {
		os.Exit(5)
	}
	scan := bufio.NewScanner(os.Stdin)
	for scan.Scan() {
		if role != "agent" {
			continue
		}
		var req struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
		}
		if json.Unmarshal(scan.Bytes(), &req) != nil {
			continue
		}
		switch req.Method {
		case "exit":
			_ = os.WriteFile(filepath.Join(dir, "agent.exited"), []byte("yes"), 0600)
			os.Exit(0) // Intentionally leave both descendants and their output open.
		case "reply-exit":
			_ = json.NewEncoder(os.Stdout).Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": map[string]any{"final": true}})
			os.Exit(0)
		case "block-input":
			_ = json.NewEncoder(os.Stdout).Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": map[string]any{}})
			for {
				time.Sleep(time.Hour)
			}
		case "close-output":
			os.Stdout.Close()
		default:
			_ = json.NewEncoder(os.Stdout).Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": map[string]any{}})
		}
	}
	_ = os.WriteFile(filepath.Join(dir, role+".eof"), []byte("yes"), 0600)
	if mode == "graceful" {
		if child != nil {
			_ = childInput.Close()
			_ = child.Wait()
		}
		os.Exit(0)
	}
	if mode == "leader-exit" && role == "agent" {
		os.Exit(0)
	}
	for {
		time.Sleep(time.Hour)
	} // Ignore EOF and TERM; forceful fallback must work.
}

func shutdownHelperCommand(ctx context.Context, dir, mode, role string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestACPShutdownHelperProcess$")
	// Replace, rather than duplicate, helper variables inherited by descendants.
	values := map[string]string{"ACP_SHUTDOWN_HELPER": "1", "ACP_SHUTDOWN_DIR": dir, "ACP_SHUTDOWN_MODE": mode, "ACP_SHUTDOWN_ROLE": role}
	env := []string{}
	for _, pair := range os.Environ() {
		key := pair
		for i, c := range pair {
			if c == '=' {
				key = pair[:i]
				break
			}
		}
		if _, ok := values[key]; !ok {
			env = append(env, pair)
		}
	}
	for key, value := range values {
		env = append(env, key+"="+value)
	}
	cmd.Env = env
	return cmd
}

func waitShutdownFile(path string, timeout time.Duration) bool {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(path); err == nil {
			return true
		}
		time.Sleep(10 * time.Millisecond)
	}
	return false
}

type shutdownFixture struct {
	client Client
	dir    string
	pids   []int
}

func startShutdownFixture(t *testing.T, ctx context.Context, mode string) shutdownFixture {
	t.Helper()
	dir := t.TempDir()
	cmd := shutdownHelperCommand(ctx, dir, mode, "agent")
	c, err := StartStdio(ctx, cmd)
	if err != nil {
		t.Fatal(err)
	}
	f := shutdownFixture{client: c, dir: dir, pids: []int{cmd.Process.Pid}}
	t.Cleanup(func() {
		// Also clean up a broken implementation, so regression failures never leave
		// the intentionally stubborn test MCPs behind (including overlay runs).
		for _, role := range []string{"grandchild", "mcp", "agent"} {
			raw, _ := os.ReadFile(filepath.Join(dir, role+".pid"))
			if pid, _ := strconv.Atoi(string(raw)); pid > 1 {
				p, _ := os.FindProcess(pid)
				if p != nil {
					_ = p.Kill()
					_ = p.Release()
				}
			}
		}
		_ = cmd.Process.Kill()
		closeShutdownClient(t, c)
	})
	for _, role := range []string{"grandchild", "mcp", "agent"} {
		path := filepath.Join(dir, role+".pid")
		if !waitShutdownFile(path, 5*time.Second) {
			t.Fatalf("%s did not start", role)
		}
		raw, _ := os.ReadFile(path)
		pid, err := strconv.Atoi(string(raw))
		if err != nil {
			t.Fatal(err)
		}
		if role != "agent" {
			f.pids = append(f.pids, pid)
		}
	}
	callCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	if err := c.Call(callCtx, "ping", nil, nil); err != nil {
		t.Fatal(err)
	}
	return f
}

func closeShutdownClient(t *testing.T, c Client) {
	t.Helper()
	done := make(chan struct{})
	go func() { c.Close(); close(done) }()
	select {
	case <-done:
	case <-time.After(4 * time.Second):
		t.Fatal("ACP Close blocked beyond shutdown deadline")
	}
}

func assertShutdownProcessesGone(t *testing.T, f shutdownFixture) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		running := []int{}
		for _, pid := range f.pids {
			if shutdownProcessRunning(pid) {
				running = append(running, pid)
			}
		}
		if len(running) == 0 {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	for _, pid := range f.pids {
		if shutdownProcessRunning(pid) {
			t.Errorf("ACP process %d survived shutdown", pid)
		}
	}
}

func TestStdioShutdownGracefulEOF(t *testing.T) {
	for _, trigger := range []string{"close", "context"} {
		t.Run(trigger, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			f := startShutdownFixture(t, ctx, "graceful")
			if trigger == "context" {
				cancel()
			}
			closeShutdownClient(t, f.client)
			for _, role := range []string{"agent", "mcp", "grandchild"} {
				if !waitShutdownFile(filepath.Join(f.dir, role+".eof"), time.Second) {
					t.Errorf("%s was killed before graceful EOF cleanup", role)
				}
			}
			assertShutdownProcessesGone(t, f)
		})
	}
}

func TestStdioShutdownReapsDescendants(t *testing.T) {
	for _, scenario := range []string{"stubborn", "leader-exit", "unexpected-exit", "stdout-eof", "context"} {
		t.Run(scenario, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			mode := "stubborn"
			if scenario == "leader-exit" || scenario == "stdout-eof" {
				mode = scenario
			}
			f := startShutdownFixture(t, ctx, mode)
			switch scenario {
			case "unexpected-exit":
				if err := f.client.Notify("exit", nil); err != nil {
					t.Fatal(err)
				}
				if !waitShutdownFile(filepath.Join(f.dir, "agent.exited"), time.Second) {
					t.Fatal("agent did not exit")
				}
				assertShutdownProcessesGone(t, f) // Cleanup must run without an explicit Close.
			case "stdout-eof":
				if err := f.client.Notify("close-output", nil); err != nil {
					t.Fatal(err)
				}
				assertShutdownProcessesGone(t, f) // EOF also initiates automatic cleanup.
			case "context":
				cancel()
				assertShutdownProcessesGone(t, f)
			}
			closeShutdownClient(t, f.client)
			assertShutdownProcessesGone(t, f)
		})
	}
}

func TestStdioShutdownConcurrentCloseAndSessionIsolation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	first := startShutdownFixture(t, ctx, "stubborn")
	second := startShutdownFixture(t, ctx, "graceful")
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() { defer wg.Done(); first.client.Close() }()
	}
	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(4 * time.Second):
		t.Fatal("concurrent Close blocked")
	}
	assertShutdownProcessesGone(t, first)
	callCtx, end := context.WithTimeout(ctx, time.Second)
	defer end()
	if err := second.client.Call(callCtx, "ping", nil, nil); err != nil {
		t.Fatalf("closing one session affected another: %v", err)
	}
	closeShutdownClient(t, second.client)
	assertShutdownProcessesGone(t, second)
}

func TestStdioShutdownStartFailureAndAlreadyCanceled(t *testing.T) {
	if c, err := StartStdio(context.Background(), exec.Command(filepath.Join(t.TempDir(), "missing-agent"))); err == nil || c != nil {
		t.Fatalf("unexpected startup result: %v, %v", c, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	cmd := shutdownHelperCommand(context.Background(), t.TempDir(), "stubborn", "agent")
	if c, err := StartStdio(ctx, cmd); err != context.Canceled || c != nil || cmd.Process != nil {
		t.Fatalf("canceled startup launched a process: %v, %v", c, err)
	}
}

func TestStdioShutdownUnblocksPendingWrites(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	f := startShutdownFixture(t, ctx, "stubborn")
	if err := f.client.Call(ctx, "block-input", nil, nil); err != nil {
		t.Fatal(err)
	}
	result := make(chan error, 1)
	go func() {
		result <- f.client.Call(ctx, "large-request", map[string]any{"data": string(make([]byte, 1<<20))}, nil)
	}()
	// A second RPC cannot complete: the peer has acknowledged that it stopped
	// reading stdin. Closing the pipe must release either a blocked or late write.
	closeShutdownClient(t, f.client)
	select {
	case err := <-result:
		if err == nil {
			t.Fatal("pending write unexpectedly succeeded")
		}
	case <-time.After(time.Second):
		t.Fatal("pending write leaked after Close")
	}
	assertShutdownProcessesGone(t, f)
}

func TestStdioShutdownDeliversFinalResponse(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	f := startShutdownFixture(t, ctx, "stubborn")
	var response struct {
		Final bool `json:"final"`
	}
	if err := f.client.Call(ctx, "reply-exit", nil, &response); err != nil || !response.Final {
		t.Fatalf("final response lost during process exit: %+v, %v", response, err)
	}
	closeShutdownClient(t, f.client)
	assertShutdownProcessesGone(t, f)
}

func TestStdioCallDeadlineUnblocksFullInput(t *testing.T) {
	f := startShutdownFixture(t, context.Background(), "stubborn")
	if err := f.client.Call(t.Context(), "block-input", nil, nil); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	result := make(chan error, 1)
	go func() {
		result <- f.client.Call(ctx, "large-request", map[string]any{"data": string(make([]byte, 1<<20))}, nil)
	}()
	select {
	case err := <-result:
		if err != context.DeadlineExceeded {
			t.Fatalf("deadline error: %v", err)
		}
	case <-time.After(time.Second):
		closeShutdownClient(t, f.client)
		<-result
		t.Fatal("request deadline did not unblock a full stdin pipe")
	}
	closeShutdownClient(t, f.client)
	client := f.client.(*stdioClient)
	client.mu.Lock()
	pending := len(client.pending)
	client.mu.Unlock()
	if pending != 0 {
		t.Fatalf("leaked %d pending calls", pending)
	}
	assertShutdownProcessesGone(t, f)
}

func TestWaitingWriterCancellationPreservesActiveWrite(t *testing.T) {
	f := startShutdownFixture(t, context.Background(), "stubborn")
	if err := f.client.Call(t.Context(), "block-input", nil, nil); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	first := make(chan error, 1)
	go func() {
		first <- f.client.Call(ctx, "large-request", map[string]any{"data": string(make([]byte, 1<<20))}, nil)
	}()
	client := f.client.(*stdioClient)
	deadline := time.Now().Add(time.Second)
	for len(client.writeGate) == 0 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if len(client.writeGate) == 0 {
		t.Fatal("first writer did not acquire transport")
	}
	waiting, end := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer end()
	if err := f.client.Call(waiting, "waiting", nil, nil); err != context.DeadlineExceeded {
		t.Fatalf("waiting writer: %v", err)
	}
	if client.ctx.Err() != nil {
		t.Fatal("canceling a queued writer disconnected the active writer")
	}
	cancel()
	select {
	case err := <-first:
		if err != context.Canceled {
			t.Fatalf("active writer: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("active write leaked after cancellation")
	}
	closeShutdownClient(t, f.client)
	assertShutdownProcessesGone(t, f)
}
