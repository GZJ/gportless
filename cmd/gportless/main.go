package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"syscall"

	"github.com/GZJ/gportless/internal/cli"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if e := cli.Run(ctx, os.Args[1:]); e != nil {
		if errors.Is(e, context.Canceled) {
			return
		}
		fmt.Fprintln(os.Stderr, e)
		var exit *exec.ExitError
		if errors.As(e, &exit) && exit.ExitCode() > 0 {
			os.Exit(exit.ExitCode())
		}
		os.Exit(1)
	}
}
