// Command leetops plays LeetOps scenarios in the terminal.
package main

import (
	"context"
	"os"
	"os/signal"
	"syscall"

	"github.com/leetops/cli/internal/app"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	status := app.Run(ctx, os.Args[1:])
	stop()
	os.Exit(status)
}
