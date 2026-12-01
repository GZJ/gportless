//go:build !windows

package runner

import (
	"os"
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

func inheritOwnerPipe(c *exec.Cmd, reader *os.File) (uintptr, error) {
	c.ExtraFiles = []*os.File{reader}
	c.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	return 3, nil
}

func ownerPipe() (*os.File, *os.File, error) { return os.Pipe() }
func closeOnExec(fd uintptr)                 { syscall.CloseOnExec(int(fd)) }
