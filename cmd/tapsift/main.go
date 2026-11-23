package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/adventures92/tapsift"
	"github.com/adventures92/tapsift/internal/cli"
	"github.com/adventures92/tapsift/internal/logcat"
)

func main() {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	if err := cli.Run(ctx, os.Args[1:], os.Stdin, os.Stdout, os.Stderr, tapsift.DemoLog); err != nil {
		fmt.Fprintln(os.Stderr, "tapsift:", logcat.SafeText(err.Error()))
		os.Exit(1)
	}
}
