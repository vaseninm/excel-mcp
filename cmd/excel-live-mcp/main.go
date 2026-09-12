// Command excel-live-mcp is the local Excel Live MCP host.
package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"

	"excel-mcp/internal/cli"
)

func main() {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	os.Exit(run(ctx, os.Args[1:], os.Stdout, os.Stderr))
}

func run(ctx context.Context, arguments []string, stdout, stderr io.Writer) int {
	if ctx == nil {
		fmt.Fprintln(stderr, "excel-live-mcp: context is required")
		return 1
	}
	return cli.Run(ctx, arguments, stdout, stderr)
}
