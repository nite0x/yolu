//go:build !windows

package acp

import (
	"os/exec"
	"syscall"
)

// All session-owned descendants inherit a private process group. Unlike a
// parent-PID walk, the group still identifies children after the leader exits.
// A deliberately detached daemon starts a new session and remains independent.
type processTree struct{ cmd *exec.Cmd }

func prepareProcessTree(cmd *exec.Cmd) (*processTree, error) {
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	if !cmd.SysProcAttr.Setsid {
		cmd.SysProcAttr.Setpgid = true
		cmd.SysProcAttr.Pgid = 0
	}
	return &processTree{cmd: cmd}, nil
}

func (p *processTree) attach() error { return nil }
func (p *processTree) close()        {}
func (p *processTree) terminate()    { _ = syscall.Kill(-p.cmd.Process.Pid, syscall.SIGTERM) }
func (p *processTree) kill()         { _ = syscall.Kill(-p.cmd.Process.Pid, syscall.SIGKILL) }
func (p *processTree) running() bool {
	err := syscall.Kill(-p.cmd.Process.Pid, 0)
	return err == nil || err == syscall.EPERM
}
