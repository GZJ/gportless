//go:build !windows

package runner

import (
	"os/exec"
	"sync"
	"syscall"
)

func prepare(c *exec.Cmd) { c.SysProcAttr = &syscall.SysProcAttr{Setpgid: true} }
func own(c *exec.Cmd) (func(), error) {
	return sync.OnceFunc(func() { syscall.Kill(-c.Process.Pid, syscall.SIGKILL) }), nil
}

func interrupt(c *exec.Cmd) { syscall.Kill(-c.Process.Pid, syscall.SIGTERM) }
func Detach(c *exec.Cmd)    { c.SysProcAttr = &syscall.SysProcAttr{Setsid: true} }

func command(args []string) (*exec.Cmd, error) { return exec.Command(args[0], args[1:]...), nil }
