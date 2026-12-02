//go:build !windows

package issue

import (
	"os/exec"
	"syscall"
)

type pluginProcessTree struct{ command *exec.Cmd }

func preparePluginProcessTree(command *exec.Cmd) (*pluginProcessTree, error) {
	command.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	return &pluginProcessTree{command}, nil
}

func (p *pluginProcessTree) attach() error { return nil }
func (p *pluginProcessTree) close()        {}
func (p *pluginProcessTree) kill()         { _ = syscall.Kill(-p.command.Process.Pid, syscall.SIGKILL) }
