// Command ctx-slim builds compact, relevant context packages for AI-assisted
// programming. It works fully offline.
package main

import (
	"context"
	"os"
	"os/signal"

	"github.com/raul-alberto/ctx-slim/internal/cli"
	"github.com/raul-alberto/ctx-slim/internal/clipboard"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	code := cli.Run(ctx, os.Args[1:], cli.Deps{
		Clipboard: clipboard.New(),
		Stdin:     os.Stdin,
		Stdout:    os.Stdout,
		Stderr:    os.Stderr,
	})
	stop()
	os.Exit(code)
}
