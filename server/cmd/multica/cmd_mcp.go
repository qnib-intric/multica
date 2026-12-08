package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/spf13/cobra"

	"github.com/multica-ai/multica/server/internal/cli"
)

var mcpCmd = &cobra.Command{
	Use:   "mcp",
	Short: "Serve Multica to MCP clients",
}

var mcpServeCmd = &cobra.Command{
	Use:   "serve",
	Short: "Run a Model Context Protocol server over stdio",
	Long: `Run a Model Context Protocol (MCP) server that speaks JSON-RPC on stdin and stdout.

Configure it in an MCP client as a stdio server with the command "multica" and
the arguments ["mcp", "serve"]. It uses the same server URL, token, workspace,
and profile as every other multica command, and serves one workspace per
process. Logs go to stderr; stdout carries only protocol messages.`,
	Args: cobra.NoArgs,
	RunE: runMCPServe,
}

func init() {
	mcpCmd.AddCommand(mcpServeCmd)
}

func runMCPServe(cmd *cobra.Command, _ []string) error {
	client, err := newMCPClient(cmd)
	if err != nil {
		return err
	}
	ctx := cmd.Context()
	if ctx == nil {
		ctx = context.Background()
	}
	return newMCPServer(client).Run(ctx, &mcp.StdioTransport{})
}

// newMCPClient builds the one API client a server process uses, failing
// before any protocol traffic when it could not make a single call.
func newMCPClient(cmd *cobra.Command) (*cli.APIClient, error) {
	client, err := newAPIClient(cmd)
	if err != nil {
		return nil, err
	}
	if client.Token == "" {
		return nil, fmt.Errorf("not authenticated: run 'multica login' first or set MULTICA_TOKEN%s", daemonPortOnlyContextHint())
	}
	if client.WorkspaceID == "" {
		if _, err := requireWorkspaceID(cmd); err != nil {
			return nil, err
		}
	}
	return client, nil
}

func newMCPServer(client *cli.APIClient) *mcp.Server {
	server := mcp.NewServer(&mcp.Implementation{Name: "multica", Version: version}, &mcp.ServerOptions{
		// stdout is the protocol channel, so the SDK's own logging goes to stderr.
		Logger: slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelWarn})),
	})
	registerMCPIssueTools(server, client)
	registerMCPLookupTools(server, client)
	return server
}

// mcpToolFunc is a tool body: it gets a context bounded by the CLI's API
// timeout and returns a JSON object for the tool result.
type mcpToolFunc[In any] func(ctx context.Context, client *cli.APIClient, in In) (map[string]any, error)

// addMCPTool registers a tool whose failures become tool results with
// isError set and the message the CLI would print, so the client can read
// and act on them while the server keeps serving.
func addMCPTool[In any](server *mcp.Server, client *cli.APIClient, tool *mcp.Tool, fn mcpToolFunc[In]) {
	mcp.AddTool(server, tool, func(ctx context.Context, _ *mcp.CallToolRequest, in In) (*mcp.CallToolResult, any, error) {
		ctx, cancel := cli.APIContext(ctx)
		defer cancel()
		out, err := fn(ctx, client, in)
		if err != nil {
			return nil, nil, errors.New(cli.FormatError(err, false))
		}
		return nil, out, nil
	})
}

func readOnlyMCPTool(name, description string) *mcp.Tool {
	return &mcp.Tool{
		Name:        name,
		Description: description,
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true},
	}
}

// writeMCPTool describes a tool that changes data. No tool deletes anything,
// so every write is marked non-destructive.
func writeMCPTool(name, description string, idempotent bool) *mcp.Tool {
	notDestructive := false
	return &mcp.Tool{
		Name:        name,
		Description: description,
		Annotations: &mcp.ToolAnnotations{
			DestructiveHint: &notDestructive,
			IdempotentHint:  idempotent,
		},
	}
}
