//go:build !windows

package issue

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestPluginLeaderCrashStopsDescendants(t *testing.T) {
	if _, err := exec.LookPath("sleep"); err != nil {
		t.Skip("sleep command is not installed")
	}
	host := NewPluginHost(NewRegistry(), t.TempDir())
	defer host.Close()
	info, err := host.Register(context.Background(), pluginTestManifest(t, "orphan"), true)
	if err != nil {
		t.Fatal(err)
	}
	provider, _ := host.registry.Get(info.ID)
	pidPath := filepath.Join(t.TempDir(), "child.pid")
	if _, err := provider.ValidateConnection(context.Background(), Connection{Config: map[string]any{"pid_path": pidPath}}); err == nil {
		t.Fatal("crashed provider request succeeded")
	}
	raw, err := os.ReadFile(pidPath)
	if err != nil {
		t.Fatal(err)
	}
	pid, err := strconv.Atoi(string(raw))
	if err != nil {
		t.Fatal(err)
	}
	defer syscall.Kill(pid, syscall.SIGKILL)
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if err := syscall.Kill(pid, 0); err == syscall.ESRCH {
			return
		}
		// A terminated orphan may briefly remain a zombie until the host reaps it.
		status, _ := exec.Command("ps", "-o", "stat=", "-p", strconv.Itoa(pid)).Output()
		if strings.TrimSpace(string(status)) == "" || strings.HasPrefix(strings.TrimSpace(string(status)), "Z") {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("crashed provider left an active descendant")
}
