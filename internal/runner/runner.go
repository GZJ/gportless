package runner

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"time"
)

func Run(ctx context.Context, args, env []string, dir string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	// The CLI alone owns the write end. Even an uncatchable termination
	// closes it, leaving the supervisor alive to reap the application.
	reader, owner, err := ownerPipe()
	if err != nil {
		return err
	}
	defer reader.Close()
	defer owner.Close()
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	cmd := exec.Command(exe, "_supervise")
	fd, err := inheritOwnerPipe(cmd, reader)
	if err != nil {
		return err
	}
	cmd.Args = append(cmd.Args, strconv.FormatUint(uint64(fd), 10))
	cmd.Args = append(cmd.Args, args...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	cmd.Env = env
	cmd.Dir = dir
	if err := cmd.Start(); err != nil {
		return err
	}
	stop := context.AfterFunc(ctx, func() { owner.Close() })
	defer stop()
	return cmd.Wait()
}

// Supervise runs in a separate process which owns only this application's tree.
func Supervise(ctx context.Context, args []string) error {
	if len(args) < 2 {
		return fmt.Errorf("missing supervisor pipe or application")
	}
	fd, err := strconv.ParseUint(args[0], 10, strconv.IntSize)
	if err != nil {
		return err
	}
	pipe := os.NewFile(uintptr(fd), "owner")
	if pipe == nil {
		return fmt.Errorf("invalid supervisor pipe")
	}
	closeOnExec(pipe.Fd())
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	go func() {
		var b [1]byte
		pipe.Read(b[:])
		pipe.Close()
		cancel()
	}()
	cmd, e := command(args[1:])
	if e != nil {
		return e
	}
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	prepare(cmd)
	if e := cmd.Start(); e != nil {
		return e
	}
	cleanup, e := own(cmd)
	if e != nil {
		cmd.Process.Kill()
		cmd.Wait()
		return e
	}
	defer cleanup()
	wait := make(chan error, 1)
	go func() { wait <- cmd.Wait() }()
	select {
	case e := <-wait:
		return e
	case <-ctx.Done():
		interrupt(cmd)
		select {
		case e := <-wait:
			return e
		case <-time.After(3 * time.Second):
			cleanup()
			return <-wait
		}
	}
}
