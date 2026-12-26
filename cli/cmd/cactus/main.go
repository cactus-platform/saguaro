// Command cactus deploys projects to Cactus and watches them run.
package main

import (
	"context"
	"os"
	"os/signal"

	"github.com/cactus-platform/saguaro/cli/internal/command"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	context.AfterFunc(ctx, stop) // a second Ctrl-C ends the program at once
	os.Exit(command.New().Run(ctx, os.Args[1:]))
}
