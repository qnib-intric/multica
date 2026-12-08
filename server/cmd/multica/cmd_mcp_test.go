package main

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/spf13/cobra"

	"github.com/multica-ai/multica/server/internal/cli"
)

const (
	mcpTestIssueID   = "11111111-1111-4111-8111-111111111111"
	mcpTestAgentID   = "22222222-2222-4222-8222-222222222222"
	mcpTestMemberID  = "33333333-3333-4333-8333-333333333333"
	mcpTestProjectID = "44444444-4444-4444-8444-444444444444"
	mcpTestRunID     = "55555555-5555-4555-8555-555555555555"
)

type mcpRecordedRequest struct {
	Method string
	Path   string
	Query  url.Values
	Body   map[string]any
}

// mcpFakeAPI is a minimal App API for the paths the MCP tools and the
// equivalent CLI commands call. It records every request.
type mcpFakeAPI struct {
	t   *testing.T
	srv *httptest.Server

	mu       sync.Mutex
	requests []mcpRecordedRequest
}

func newMCPFakeAPI(t *testing.T) *mcpFakeAPI {
	t.Helper()
	api := &mcpFakeAPI{t: t}
	api.srv = httptest.NewServer(http.HandlerFunc(api.serve))
	t.Cleanup(api.srv.Close)
	return api
}

func (a *mcpFakeAPI) client() *cli.APIClient {
	return cli.NewAPIClient(a.srv.URL, "ws-1", "test-token")
}

func (a *mcpFakeAPI) reset() {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.requests = nil
}

func (a *mcpFakeAPI) recorded() []mcpRecordedRequest {
	a.mu.Lock()
	defer a.mu.Unlock()
	return slices.Clone(a.requests)
}

// lastWrite returns the last non-GET request.
func (a *mcpFakeAPI) lastWrite() mcpRecordedRequest {
	a.t.Helper()
	reqs := a.recorded()
	for i := len(reqs) - 1; i >= 0; i-- {
		if reqs[i].Method != http.MethodGet {
			return reqs[i]
		}
	}
	a.t.Fatalf("no write request recorded; got %+v", reqs)
	return mcpRecordedRequest{}
}

func mcpTestIssue() map[string]any {
	return map[string]any{"id": mcpTestIssueID, "identifier": "MUL-1", "title": "First", "status": "todo"}
}

func (a *mcpFakeAPI) serve(w http.ResponseWriter, r *http.Request) {
	var body map[string]any
	if r.Body != nil {
		_ = json.NewDecoder(r.Body).Decode(&body)
	}
	a.mu.Lock()
	a.requests = append(a.requests, mcpRecordedRequest{Method: r.Method, Path: r.URL.Path, Query: r.URL.Query(), Body: body})
	a.mu.Unlock()

	issuePath := "/api/issues/" + mcpTestIssueID
	write := func(v any) { _ = json.NewEncoder(w).Encode(v) }
	switch {
	case r.Method == http.MethodGet && (r.URL.Path == "/api/issues/MUL-1" || r.URL.Path == issuePath):
		write(mcpTestIssue())
	case r.Method == http.MethodGet && r.URL.Path == "/api/issues/MUL-404":
		w.WriteHeader(http.StatusNotFound)
		write(map[string]any{"error": "issue not found"})
	case r.Method == http.MethodGet && r.URL.Path == "/api/issues":
		write(map[string]any{"issues": []any{mcpTestIssue()}, "total": 7})
	case r.Method == http.MethodGet && r.URL.Path == "/api/issues/search":
		write(map[string]any{"issues": []any{mcpTestIssue()}, "total": 1})
	case r.Method == http.MethodGet && r.URL.Path == issuePath+"/comments":
		write([]any{map[string]any{"id": "c-1", "content": "hello"}})
	case r.Method == http.MethodPost && r.URL.Path == issuePath+"/comments":
		write(map[string]any{"id": "c-2", "content": body["content"]})
	case r.Method == http.MethodGet && r.URL.Path == issuePath+"/task-runs":
		if r.URL.Query().Get("active") == "true" {
			w.Header().Set(headerActiveRunsTruncated, "true")
		}
		write([]any{map[string]any{"id": mcpTestRunID, "status": "running"}})
	case r.Method == http.MethodGet && r.URL.Path == "/api/tasks/"+mcpTestRunID+"/messages":
		write([]any{map[string]any{"seq": 1, "type": "text", "content": "working"}})
	case r.Method == http.MethodGet && r.URL.Path == "/api/workspaces/ws-1/members":
		write([]any{map[string]any{"user_id": mcpTestMemberID, "name": "Ada", "email": "ada@example.com"}})
	case r.Method == http.MethodGet && r.URL.Path == "/api/agents":
		write([]any{map[string]any{"id": mcpTestAgentID, "name": "Builder"}})
	case r.Method == http.MethodGet && r.URL.Path == "/api/squads":
		write([]any{})
	case r.Method == http.MethodGet && r.URL.Path == "/api/projects":
		write(map[string]any{"projects": []any{map[string]any{"id": mcpTestProjectID, "title": "Core"}}, "total": 1, "has_more": false})
	case r.Method == http.MethodPost && r.URL.Path == "/api/issues":
		issue := mcpTestIssue()
		for k, v := range body {
			issue[k] = v
		}
		write(issue)
	case r.Method == http.MethodPut && r.URL.Path == issuePath:
		issue := mcpTestIssue()
		for k, v := range body {
			issue[k] = v
		}
		write(issue)
	default:
		a.t.Errorf("unexpected request: %s %s", r.Method, r.URL.String())
		http.NotFound(w, r)
	}
}

func newMCPTestSession(t *testing.T, client *cli.APIClient) *mcp.ClientSession {
	t.Helper()
	ctx := context.Background()
	serverTransport, clientTransport := mcp.NewInMemoryTransports()
	ss, err := newMCPServer(client).Connect(ctx, serverTransport, nil)
	if err != nil {
		t.Fatalf("server connect: %v", err)
	}
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "0"}, nil).Connect(ctx, clientTransport, nil)
	if err != nil {
		t.Fatalf("client connect: %v", err)
	}
	t.Cleanup(func() {
		_ = cs.Close()
		_ = ss.Wait()
	})
	return cs
}

// callMCPTool calls a tool and decodes its JSON text content.
func callMCPTool(t *testing.T, cs *mcp.ClientSession, name string, args map[string]any) (map[string]any, *mcp.CallToolResult) {
	t.Helper()
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("%s: protocol error: %v", name, err)
	}
	if res.IsError {
		return nil, res
	}
	var out map[string]any
	if err := json.Unmarshal([]byte(mcpResultText(t, res)), &out); err != nil {
		t.Fatalf("%s: result is not a JSON object: %v", name, err)
	}
	return out, res
}

func mcpResultText(t *testing.T, res *mcp.CallToolResult) string {
	t.Helper()
	if len(res.Content) != 1 {
		t.Fatalf("want one content block, got %d", len(res.Content))
	}
	text, ok := res.Content[0].(*mcp.TextContent)
	if !ok {
		t.Fatalf("content is %T, want text", res.Content[0])
	}
	return text.Text
}

func TestMCPServerAdvertisesToolsWithAnnotations(t *testing.T) {
	api := newMCPFakeAPI(t)
	cs := newMCPTestSession(t, api.client())

	info := cs.InitializeResult().ServerInfo
	if info.Name != "multica" || info.Version != version {
		t.Fatalf("server info = %s %s, want multica %s", info.Name, info.Version, version)
	}

	list, err := cs.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	readOnly := []string{"issue_get", "issue_list", "issue_search", "issue_comment_list", "issue_run_list", "issue_run_messages", "project_list", "agent_list", "member_list"}
	writes := map[string]bool{ // name -> idempotent
		"issue_create": false, "issue_update": false, "issue_set_status": true, "issue_assign": true, "issue_comment_add": false,
	}
	var got []string
	for _, tool := range list.Tools {
		got = append(got, tool.Name)
		a := tool.Annotations
		if a == nil {
			t.Errorf("%s has no annotations", tool.Name)
			continue
		}
		if slices.Contains(readOnly, tool.Name) {
			if !a.ReadOnlyHint {
				t.Errorf("%s: readOnlyHint = false, want true", tool.Name)
			}
			continue
		}
		idempotent, ok := writes[tool.Name]
		if !ok {
			t.Errorf("unexpected tool %s", tool.Name)
			continue
		}
		if a.ReadOnlyHint {
			t.Errorf("%s: readOnlyHint = true on a write tool", tool.Name)
		}
		if a.DestructiveHint == nil || *a.DestructiveHint {
			t.Errorf("%s: destructiveHint must be set to false", tool.Name)
		}
		if a.IdempotentHint != idempotent {
			t.Errorf("%s: idempotentHint = %v, want %v", tool.Name, a.IdempotentHint, idempotent)
		}
	}
	if len(got) != len(readOnly)+len(writes) {
		t.Errorf("tools = %v, want %d tools", got, len(readOnly)+len(writes))
	}
}

func TestMCPReadToolsSendExpectedRequests(t *testing.T) {
	cases := []struct {
		tool      string
		args      map[string]any
		wantPath  string
		wantQuery map[string]string
		wantKey   string
	}{
		{"issue_get", map[string]any{"issue": "MUL-1"}, "/api/issues/" + mcpTestIssueID, nil, "identifier"},
		{"issue_list", map[string]any{"status": "todo", "priority": "high", "assignee": "Builder", "project": mcpTestProjectID},
			"/api/issues", map[string]string{"workspace_id": "ws-1", "status": "todo", "priority": "high", "assignee_id": mcpTestAgentID, "project_id": mcpTestProjectID, "limit": "50"}, "has_more"},
		{"issue_search", map[string]any{"query": "login bug", "include_closed": true},
			"/api/issues/search", map[string]string{"q": "login bug", "limit": "20", "include_closed": "true"}, "issues"},
		{"issue_comment_list", map[string]any{"issue": "MUL-1", "recent": 3},
			"/api/issues/" + mcpTestIssueID + "/comments", map[string]string{"recent": "3", "fold": "true"}, "comments"},
		{"issue_run_list", map[string]any{"issue": "MUL-1", "active": true},
			"/api/issues/" + mcpTestIssueID + "/task-runs", map[string]string{"active": "true"}, "runs"},
		{"issue_run_messages", map[string]any{"run": mcpTestRunID, "since": 4},
			"/api/tasks/" + mcpTestRunID + "/messages", map[string]string{"since": "4"}, "messages"},
		{"project_list", map[string]any{"search": "core"},
			"/api/projects", map[string]string{"workspace_id": "ws-1", "q": "core", "limit": "50"}, "projects"},
		{"agent_list", map[string]any{}, "/api/agents", map[string]string{"workspace_id": "ws-1"}, "agents"},
		{"member_list", map[string]any{}, "/api/workspaces/ws-1/members", nil, "members"},
	}
	for _, tc := range cases {
		t.Run(tc.tool, func(t *testing.T) {
			api := newMCPFakeAPI(t)
			cs := newMCPTestSession(t, api.client())
			out, res := callMCPTool(t, cs, tc.tool, tc.args)
			if res.IsError {
				t.Fatalf("tool error: %s", mcpResultText(t, res))
			}
			if _, ok := out[tc.wantKey]; !ok {
				t.Errorf("result has no %q: %v", tc.wantKey, out)
			}
			reqs := api.recorded()
			last := reqs[len(reqs)-1]
			if last.Method != http.MethodGet || last.Path != tc.wantPath {
				t.Fatalf("last request = %s %s, want GET %s", last.Method, last.Path, tc.wantPath)
			}
			for key, want := range tc.wantQuery {
				if got := last.Query.Get(key); got != want {
					t.Errorf("query %s = %q, want %q", key, got, want)
				}
			}
		})
	}
}

func TestMCPIssueListReportsPagination(t *testing.T) {
	api := newMCPFakeAPI(t)
	cs := newMCPTestSession(t, api.client())
	out, _ := callMCPTool(t, cs, "issue_list", map[string]any{"limit": 1})
	if out["total"] != float64(7) || out["limit"] != float64(1) || out["offset"] != float64(0) || out["has_more"] != true {
		t.Fatalf("pagination = total %v limit %v offset %v has_more %v", out["total"], out["limit"], out["offset"], out["has_more"])
	}
}

func TestMCPIssueRunListReportsTruncation(t *testing.T) {
	api := newMCPFakeAPI(t)
	cs := newMCPTestSession(t, api.client())
	out, _ := callMCPTool(t, cs, "issue_run_list", map[string]any{"issue": "MUL-1", "active": true})
	if out["truncated"] != true {
		t.Fatalf("truncated = %v, want true", out["truncated"])
	}
}

// Each write tool must send the same request as its CLI command.
func TestMCPWriteToolsSendTheCLIRequest(t *testing.T) {
	cases := []struct {
		name  string
		cli   func(t *testing.T) error
		tool  string
		args  map[string]any
		wants map[string]any
	}{
		{
			name: "create",
			cli: func(t *testing.T) error {
				cmd := newIssueCreateTestCmd()
				for k, v := range map[string]string{"title": "New", "description": "Body", "priority": "high", "assignee": "Builder", "project": mcpTestProjectID, "parent": "MUL-1"} {
					_ = cmd.Flags().Set(k, v)
				}
				return runIssueCreate(cmd, nil)
			},
			tool: "issue_create",
			args: map[string]any{"title": "New", "description": "Body", "priority": "high", "assignee": "Builder", "project": mcpTestProjectID, "parent": "MUL-1"},
			wants: map[string]any{
				"assignee_type": "agent", "assignee_id": mcpTestAgentID, "project_id": mcpTestProjectID, "parent_issue_id": mcpTestIssueID,
			},
		},
		{
			name: "update",
			cli: func(t *testing.T) error {
				cmd := newIssueUpdateTestCmd()
				for k, v := range map[string]string{"title": "Renamed", "priority": "low", "project": "", "due-date": "2026-12-31"} {
					_ = cmd.Flags().Set(k, v)
				}
				return runIssueUpdate(cmd, []string{"MUL-1"})
			},
			tool:  "issue_update",
			args:  map[string]any{"issue": "MUL-1", "title": "Renamed", "priority": "low", "project": "", "due_date": "2026-12-31"},
			wants: map[string]any{"project_id": nil},
		},
		{
			name: "set status",
			cli: func(t *testing.T) error {
				return runIssueStatus(newIssueStatusTestCmd(), []string{"MUL-1", "done"})
			},
			tool:  "issue_set_status",
			args:  map[string]any{"issue": "MUL-1", "status": "done"},
			wants: map[string]any{"status": "done"},
		},
		{
			name: "assign",
			cli: func(t *testing.T) error {
				cmd := newIssueAssignTestCmd()
				_ = cmd.Flags().Set("to", "ada@example.com")
				return runIssueAssign(cmd, []string{"MUL-1"})
			},
			tool:  "issue_assign",
			args:  map[string]any{"issue": "MUL-1", "assignee": "ada@example.com"},
			wants: map[string]any{"assignee_type": "member", "assignee_id": mcpTestMemberID},
		},
		{
			name: "unassign",
			cli: func(t *testing.T) error {
				cmd := newIssueAssignTestCmd()
				_ = cmd.Flags().Set("unassign", "true")
				return runIssueAssign(cmd, []string{"MUL-1"})
			},
			tool:  "issue_assign",
			args:  map[string]any{"issue": "MUL-1", "unassign": true},
			wants: map[string]any{"assignee_type": nil, "assignee_id": nil},
		},
		{
			name: "comment",
			cli: func(t *testing.T) error {
				cmd := newIssueCommentAddTestCmd()
				_ = cmd.Flags().Set("content", "Looks good")
				_ = cmd.Flags().Set("parent", "c-1")
				return runIssueCommentAdd(cmd, []string{"MUL-1"})
			},
			tool:  "issue_comment_add",
			args:  map[string]any{"issue": "MUL-1", "content": "Looks good", "parent_id": "c-1"},
			wants: map[string]any{"content": "Looks good", "parent_id": "c-1"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Chdir(t.TempDir())
			api := newMCPFakeAPI(t)
			setCLITestServerEnv(t, api.srv.URL)

			stderr := captureStderr(t)
			_, err := captureStdout(t, func() error { return tc.cli(t) })
			stderr.restore()
			if err != nil {
				t.Fatalf("CLI: %v", err)
			}
			cliReq := api.lastWrite()

			api.reset()
			cs := newMCPTestSession(t, api.client())
			if _, res := callMCPTool(t, cs, tc.tool, tc.args); res.IsError {
				t.Fatalf("tool error: %s", mcpResultText(t, res))
			}
			toolReq := api.lastWrite()

			if toolReq.Method != cliReq.Method || toolReq.Path != cliReq.Path {
				t.Fatalf("tool sent %s %s, CLI sent %s %s", toolReq.Method, toolReq.Path, cliReq.Method, cliReq.Path)
			}
			if !reflect.DeepEqual(toolReq.Body, cliReq.Body) {
				t.Fatalf("tool body = %v\nCLI body  = %v", toolReq.Body, cliReq.Body)
			}
			for key, want := range tc.wants {
				if got, ok := toolReq.Body[key]; !ok || got != want {
					t.Errorf("body %s = %v, want %v", key, got, want)
				}
			}
		})
	}
}

func TestMCPToolErrorsAreResultsAndTheServerKeepsServing(t *testing.T) {
	t.Setenv("LC_ALL", "en_US.UTF-8")
	api := newMCPFakeAPI(t)
	cs := newMCPTestSession(t, api.client())

	_, res := callMCPTool(t, cs, "issue_get", map[string]any{"issue": "MUL-404"})
	if !res.IsError {
		t.Fatal("unknown issue should be a tool error")
	}
	if got := mcpResultText(t, res); !strings.Contains(got, "not found") {
		t.Errorf("error text = %q, want the CLI's not-found message", got)
	}

	_, res = callMCPTool(t, cs, "issue_assign", map[string]any{"issue": "MUL-1"})
	if !res.IsError || !strings.Contains(mcpResultText(t, res), "exactly one of assignee or unassign") {
		t.Errorf("validation failure should be a tool error with its message")
	}

	if out, res := callMCPTool(t, cs, "issue_get", map[string]any{"issue": "MUL-1"}); res.IsError || out["identifier"] != "MUL-1" {
		t.Fatalf("server stopped serving after a tool error: %v", out)
	}
}

func TestMCPToolReportsAnUnreachableServer(t *testing.T) {
	t.Setenv("LC_ALL", "en_US.UTF-8")
	srv := httptest.NewServer(http.NotFoundHandler())
	unreachable := srv.URL
	srv.Close()

	cs := newMCPTestSession(t, cli.NewAPIClient(unreachable, "ws-1", "test-token"))
	_, res := callMCPTool(t, cs, "agent_list", nil)
	if !res.IsError {
		t.Fatal("unreachable server should be a tool error")
	}
	if got := mcpResultText(t, res); !strings.Contains(got, "Multica server") {
		t.Errorf("error text = %q, want the CLI's network message", got)
	}
}

func TestMCPCancelledCallAbortsTheHTTPRequest(t *testing.T) {
	started := make(chan struct{})
	aborted := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(started)
		select {
		case <-r.Context().Done():
			close(aborted)
		case <-time.After(10 * time.Second):
		}
	}))
	t.Cleanup(srv.Close)

	cs := newMCPTestSession(t, cli.NewAPIClient(srv.URL, "ws-1", "test-token"))
	ctx, cancel := context.WithCancel(context.Background())
	callDone := make(chan error, 1)
	go func() {
		_, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "agent_list"})
		callDone <- err
	}()
	<-started
	cancel()

	select {
	case <-aborted:
	case <-time.After(5 * time.Second):
		t.Fatal("cancelling the call did not abort the HTTP request")
	}
	if err := <-callDone; err == nil {
		t.Fatal("a cancelled call should not return a result")
	}
}

// The serve command, run end to end over stdio, writes only JSON-RPC to
// stdout, including around a failing tool call, and exits cleanly when stdin
// closes.
func TestMCPServeStdoutCarriesOnlyProtocolMessages(t *testing.T) {
	api := newMCPFakeAPI(t)
	setCLITestServerEnv(t, api.srv.URL)

	stdinR, stdinW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	stdoutR, stdoutW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	origIn, origOut := os.Stdin, os.Stdout
	os.Stdin, os.Stdout = stdinR, stdoutW
	t.Cleanup(func() { os.Stdin, os.Stdout = origIn, origOut })

	serveDone := make(chan error, 1)
	go func() { serveDone <- runMCPServe(&cobra.Command{Use: "serve"}, nil) }()

	lines := make(chan string)
	go func() {
		scanner := bufio.NewScanner(stdoutR)
		scanner.Buffer(make([]byte, 1<<20), 1<<20)
		for scanner.Scan() {
			lines <- scanner.Text()
		}
		close(lines)
	}()
	var stdout []string
	request := func(msg string) {
		t.Helper()
		if _, err := io.WriteString(stdinW, msg+"\n"); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(msg, `"id"`) {
			return
		}
		select {
		case line := <-lines:
			stdout = append(stdout, line)
		case <-time.After(5 * time.Second):
			t.Fatalf("no response to %s", msg)
		}
	}
	request(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"test","version":"0"}}}`)
	request(`{"jsonrpc":"2.0","method":"notifications/initialized"}`)
	request(`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`)
	request(`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"issue_get","arguments":{"issue":"MUL-404"}}}`)
	request(`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"issue_get","arguments":{"issue":"MUL-1"}}}`)

	_ = stdinW.Close()
	select {
	case err := <-serveDone:
		if err != nil {
			t.Fatalf("serve returned %v after stdin closed", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("serve did not exit after stdin closed")
	}
	_ = stdoutW.Close()
	for line := range lines {
		stdout = append(stdout, line)
	}

	if len(stdout) != 4 {
		t.Fatalf("want 4 responses on stdout, got %d: %q", len(stdout), stdout)
	}
	for _, line := range stdout {
		var msg struct {
			JSONRPC string          `json:"jsonrpc"`
			ID      json.RawMessage `json:"id"`
		}
		if err := json.Unmarshal([]byte(line), &msg); err != nil || msg.JSONRPC != "2.0" || len(msg.ID) == 0 {
			t.Errorf("stdout line is not a JSON-RPC response: %q", line)
		}
	}
	if !strings.Contains(stdout[2], `"isError":true`) {
		t.Errorf("unknown issue should come back as a tool error: %s", stdout[2])
	}
}

func TestMCPServeFailsBeforeServingWithoutAToken(t *testing.T) {
	api := newMCPFakeAPI(t)
	setCLITestServerEnv(t, api.srv.URL)
	t.Setenv("MULTICA_TOKEN", "")

	out, err := captureStdout(t, func() error { return runMCPServe(&cobra.Command{Use: "serve"}, nil) })
	if err == nil || !strings.Contains(err.Error(), "multica login") {
		t.Fatalf("err = %v, want the login guidance", err)
	}
	if out != "" {
		t.Errorf("stdout = %q, want nothing", out)
	}
	if reqs := api.recorded(); len(reqs) != 0 {
		t.Errorf("no request should be sent, got %+v", reqs)
	}
}

const mcpTestHTTPToken = "test-http-token"

type bearerRoundTripper struct{ token string }

func (b bearerRoundTripper) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+b.token)
	return http.DefaultTransport.RoundTrip(r)
}

func newMCPHTTPTestServer(t *testing.T, api *mcpFakeAPI) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(newMCPHTTPHandler(newMCPServer(api.client()), mcpTestHTTPToken))
	t.Cleanup(srv.Close)
	return srv
}

func TestMCPHTTPRejectsRequestsWithoutTheBearerToken(t *testing.T) {
	api := newMCPFakeAPI(t)
	srv := newMCPHTTPTestServer(t, api)
	initialize := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"test","version":"0"}}}`
	for name, header := range map[string]string{"missing": "", "wrong": "Bearer not-the-token"} {
		t.Run(name, func(t *testing.T) {
			req, _ := http.NewRequest(http.MethodPost, srv.URL+"/mcp", strings.NewReader(initialize))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Accept", "application/json, text/event-stream")
			if header != "" {
				req.Header.Set("Authorization", header)
			}
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			resp.Body.Close()
			if resp.StatusCode != http.StatusUnauthorized {
				t.Fatalf("status = %d, want 401", resp.StatusCode)
			}
		})
	}
	if reqs := api.recorded(); len(reqs) != 0 {
		t.Errorf("an unauthorized request reached the Multica API: %+v", reqs)
	}
}

func TestMCPHTTPServesToolsToAnAuthorizedClient(t *testing.T) {
	t.Setenv("LC_ALL", "en_US.UTF-8")
	api := newMCPFakeAPI(t)
	srv := newMCPHTTPTestServer(t, api)

	transport := &mcp.StreamableClientTransport{
		Endpoint:   srv.URL + "/mcp",
		HTTPClient: &http.Client{Transport: bearerRoundTripper{mcpTestHTTPToken}},
	}
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "0"}, nil).Connect(context.Background(), transport, nil)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(func() { _ = cs.Close() })

	list, err := cs.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(list.Tools) != 14 {
		t.Errorf("tools = %d, want the 14 stdio tools", len(list.Tools))
	}
	if _, res := callMCPTool(t, cs, "issue_get", map[string]any{"issue": "MUL-404"}); !res.IsError {
		t.Error("unknown issue should be a tool error over HTTP too")
	}
	out, res := callMCPTool(t, cs, "issue_get", map[string]any{"issue": "MUL-1"})
	if res.IsError || out["identifier"] != "MUL-1" {
		t.Fatalf("issue_get over HTTP = %v", out)
	}
}

func TestMCPHTTPHealthzNeedsNoTokenAndNoAPICall(t *testing.T) {
	api := newMCPFakeAPI(t)
	srv := newMCPHTTPTestServer(t, api)
	resp, err := http.Get(srv.URL + "/healthz")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}
	if reqs := api.recorded(); len(reqs) != 0 {
		t.Errorf("/healthz called the Multica API: %+v", reqs)
	}
}

func TestMCPServeHTTPRefusesToStartWithoutAToken(t *testing.T) {
	api := newMCPFakeAPI(t)
	setCLITestServerEnv(t, api.srv.URL)
	t.Setenv(mcpHTTPTokenEnv, "")
	cmd := &cobra.Command{Use: "serve"}
	cmd.Flags().String("http", "", "")
	_ = cmd.Flags().Set("http", "127.0.0.1:0")

	err := runMCPServe(cmd, nil)
	if err == nil || !strings.Contains(err.Error(), mcpHTTPTokenEnv) {
		t.Fatalf("err = %v, want it to name %s", err, mcpHTTPTokenEnv)
	}
	if reqs := api.recorded(); len(reqs) != 0 {
		t.Errorf("no request should be sent, got %+v", reqs)
	}
}

func TestServeMCPHTTPShutsDownWhenTheContextEnds(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- serveMCPHTTP(ctx, listener, http.NotFoundHandler()) }()
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("serveMCPHTTP = %v, want nil after shutdown", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("server did not shut down")
	}
}
