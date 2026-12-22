package main

import (
	"context"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	zmcp "github.com/mindfiredigital/zygote/mcp"
	mcpsdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/spf13/cobra"
)

type mcpOptions struct {
	root string
}

func runMCP(ctx context.Context, app *cliApp, opts mcpOptions) int {
	ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := zmcp.Serve(ctx, &mcpsdk.StdioTransport{}, zmcp.Options{Root: opts.root, Logger: slog.Default(), Version: version}); err != nil {
		app.errorf("MCP server error: %v\n", err)
		return 3
	}
	return 0
}

func newMCPCmd(app *cliApp) *cobra.Command {
	var opts mcpOptions
	cmd := &cobra.Command{
		Use:   "mcp",
		Short: "Serve the agent-facing zygote tools over MCP on stdio",
		RunE: func(cmd *cobra.Command, _ []string) error {
			return exitCodeErr(runMCP(cmd.Context(), app, opts))
		},
	}
	cmd.Flags().StringVar(&opts.root, "root", ".", "Directory that all tool paths must stay inside")
	return cmd
}
