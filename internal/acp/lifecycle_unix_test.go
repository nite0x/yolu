//go:build !windows

package acp

import (
	"context"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestStdioShutdownAllowsTERMHandlerCleanup(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	f := startShutdownFixture(t, ctx, "term-exit")
	closeShutdownClient(t, f.client)
	for _, role := range []string{"agent", "mcp", "grandchild"} {
		if !waitShutdownFile(filepath.Join(f.dir, role+".term"), time.Second) {
			t.Errorf("%s was killed before its TERM cleanup handler ran", role)
		}
	}
	assertShutdownProcessesGone(t, f)
}

func shutdownProcessRunning(pid int) bool {
	if syscall.Kill(pid, 0) == syscall.ESRCH {
		return false
	}
	// Linux CI may use an init that defers reaping orphaned grandchildren. A
	// zombie cannot retain descriptors or consume CPU and is already terminated.
	raw, err := exec.Command("ps", "-o", "stat=", "-p", strconv.Itoa(pid)).Output()
	if err != nil {
		return false
	}
	state := strings.TrimSpace(string(raw))
	return state != "" && !strings.HasPrefix(state, "Z")
}
