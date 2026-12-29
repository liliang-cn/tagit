package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/liliang-cn/tagit/internal/api"
	"github.com/liliang-cn/tagit/internal/mcpserver"
)

// mcpOptions configures `tagit mcp`.
type mcpOptions struct {
	workingDir string
	readOnly   bool
	withMemory bool
	httpAddr   string
	httpToken  string
}

func parseMCPOptions(args []string, cwd string) (mcpOptions, error) {
	opts := mcpOptions{workingDir: cwd, withMemory: true}
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--cwd":
			i++
			if i >= len(args) {
				return mcpOptions{}, fmt.Errorf("--cwd requires a value")
			}
			opts.workingDir = args[i]
		case "--read-only":
			opts.readOnly = true
		case "--no-memory":
			opts.withMemory = false
		case "--http":
			i++
			if i >= len(args) {
				return mcpOptions{}, fmt.Errorf("--http requires an address, e.g. --http :43821")
			}
			opts.httpAddr = args[i]
		case "--token":
			i++
			if i >= len(args) {
				return mcpOptions{}, fmt.Errorf("--token requires a value")
			}
			opts.httpToken = args[i]
		default:
			return mcpOptions{}, fmt.Errorf("unknown flag %q for tagit mcp", args[i])
		}
	}
	if opts.httpToken == "" {
		opts.httpToken = strings.TrimSpace(os.Getenv("TAGIT_MCP_TOKEN"))
	}
	if opts.httpToken != "" && opts.httpAddr == "" {
		return mcpOptions{}, fmt.Errorf("--token is only meaningful with --http")
	}
	if !filepath.IsAbs(opts.workingDir) {
		opts.workingDir = filepath.Join(cwd, opts.workingDir)
	}
	opts.workingDir = filepath.Clean(opts.workingDir)
	return opts, nil
}

// runMCP serves TagIt over the Model Context Protocol on stdio or streamable HTTP.
// Everything goes through the tagitd HTTP API (including memory), so tagitd stays
// the single owner of SQLite and CortexDB state.
func runMCP(ctx context.Context, args []string) error {
	cwd, err := os.Getwd()
	if err != nil {
		return fmt.Errorf("get working directory: %w", err)
	}
	opts, err := parseMCPOptions(args, cwd)
	if err != nil {
		return err
	}

	client := api.NewClient(opts.workingDir)
	waitWindow := 3 * time.Second
	if opts.httpAddr != "" {
		waitWindow = 20 * time.Second
	}
	if err := client.WaitUntilAvailable(ctx, waitWindow); err != nil {
		return fmt.Errorf("tagitd is not running; start it with \"tagit start\" before serving MCP")
	}

	serverOpts := mcpserver.Options{
		Daemon:            client,
		ReadOnly:          opts.readOnly,
		DefaultWorkingDir: opts.workingDir,
	}
	if opts.withMemory {
		serverOpts.Memory = api.NewMemoryClient(client)
	}

	server := mcpserver.NewServer(serverOpts)
	if opts.httpAddr != "" {
		return mcpserver.ServeStreamableHTTP(ctx, server, mcpserver.HTTPOptions{
			Addr:  opts.httpAddr,
			Token: opts.httpToken,
			Announce: func(addr string) {
				fmt.Fprintf(os.Stderr, "[mcp] streamable HTTP on http://%s%s (bearer token required)\n",
					addr, mcpserver.DefaultHTTPPath)
			},
		})
	}
	return server.Run(ctx, &mcp.StdioTransport{})
}
