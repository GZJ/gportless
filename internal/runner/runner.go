package runner

import (
	"context"
	"os"
	"time"
)

func Run(ctx context.Context, args, env []string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	cmd, e := command(args)
	if e != nil {
		return e
	}
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	cmd.Env = env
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
