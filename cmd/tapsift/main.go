package main

import (
	"context"
	"fmt"
	"os"

	"github.com/adventures92/tapsift"
	"github.com/adventures92/tapsift/internal/cli"
	"github.com/adventures92/tapsift/internal/logcat"
)

func main() {
	if err := cli.Run(context.Background(), os.Args[1:], os.Stdin, os.Stdout, os.Stderr, tapsift.DemoLog); err != nil {
		fmt.Fprintln(os.Stderr, "tapsift:", logcat.SafeText(err.Error()))
		os.Exit(1)
	}
}
