package main

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/modelcontextprotocol/go-sdk/auth"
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
process. Logs go to stderr; stdout carries only protocol messages.

With --http <addr>, it serves the same tools over MCP Streamable HTTP at
http://<addr>/mcp instead, for clients that cannot start a local process.
Every request must carry "Authorization: Bearer <token>" matching
MULTICA_MCP_HTTP_TOKEN, and every caller acts as the one Multica identity this
process is configured with. GET /healthz answers without authentication.`,
	Args: cobra.NoArgs,
	RunE: runMCPServe,
}

// mcpHTTPTokenEnv holds the bearer token HTTP clients must present. It is an
// environment variable rather than a flag so the secret stays out of process
// listings and shell history.
const mcpHTTPTokenEnv = "MULTICA_MCP_HTTP_TOKEN"

func init() {
	mcpServeCmd.Flags().String("http", "", "Serve MCP over Streamable HTTP on this address (e.g. :8080) instead of stdio; requires "+mcpHTTPTokenEnv)
	mcpCmd.AddCommand(mcpServeCmd)
}

func runMCPServe(cmd *cobra.Command, _ []string) error {
	httpAddr, _ := cmd.Flags().GetString("http")
	httpToken := os.Getenv(mcpHTTPTokenEnv)
	if httpAddr != "" && strings.TrimSpace(httpToken) == "" {
		return fmt.Errorf("--http requires %s: set it to the bearer token MCP clients must send", mcpHTTPTokenEnv)
	}
	client, err := newMCPClient(cmd)
	if err != nil {
		return err
	}
	ctx := cmd.Context()
	if ctx == nil {
		ctx = context.Background()
	}
	if httpAddr == "" {
		return newMCPServer(client).Run(ctx, &mcp.StdioTransport{})
	}

	ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()
	listener, err := net.Listen("tcp", httpAddr)
	if err != nil {
		return fmt.Errorf("listen on %s: %w", httpAddr, err)
	}
	slog.New(slog.NewTextHandler(os.Stderr, nil)).Info("serving MCP over Streamable HTTP", "addr", listener.Addr().String(), "path", "/mcp")
	return serveMCPHTTP(ctx, listener, newMCPHTTPHandler(newMCPServer(client), httpToken))
}

// newMCPHTTPHandler serves the MCP endpoint at /mcp behind the bearer token,
// and an unauthenticated /healthz for probes.
func newMCPHTTPHandler(server *mcp.Server, token string) http.Handler {
	mcpHandler := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server }, &mcp.StreamableHTTPOptions{
		// No tool sends server-to-client requests, so sessions carry no state
		// worth keeping, and none pile up for clients that never close them.
		Stateless:                    true,
		PropagateRequestCancellation: true,
		Logger:                       slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelWarn})),
	})
	verify := func(_ context.Context, presented string, _ *http.Request) (*auth.TokenInfo, error) {
		if subtle.ConstantTimeCompare([]byte(presented), []byte(token)) != 1 {
			return nil, auth.ErrInvalidToken
		}
		return &auth.TokenInfo{}, nil
	}
	requireToken := auth.RequireBearerToken(verify, &auth.RequireBearerTokenOptions{AllowMissingExpiration: true})

	mux := http.NewServeMux()
	mux.Handle("/mcp", requireToken(mcpHandler))
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "ok\n")
	})
	return mux
}

// serveMCPHTTP serves handler on listener until ctx is cancelled, then shuts
// down gracefully.
func serveMCPHTTP(ctx context.Context, listener net.Listener, handler http.Handler) error {
	srv := &http.Server{Handler: handler, ReadHeaderTimeout: 10 * time.Second}
	served := make(chan error, 1)
	go func() { served <- srv.Serve(listener) }()
	select {
	case err := <-served:
		return err
	case <-ctx.Done():
	}
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		return fmt.Errorf("shut down MCP HTTP server: %w", err)
	}
	return nil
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
