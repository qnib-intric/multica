## Context

The `multica` CLI (`server/cmd/multica`, `package main`, cobra) already contains everything an MCP server needs:

- `newAPIClient(cmd)` (`cmd_agent.go`) builds a `*cli.APIClient` from the persistent flags / env / config (`resolveServerURL`, `resolveWorkspaceID`, `resolveToken` in `cmd_auth.go`), including the daemon task-context rules (`mat_` tokens, `MULTICA_AGENT_ID`, `MULTICA_TASK_ID`).
- `internal/cli` provides the HTTP client (`GetJSON`, `PostJSON`, `PatchJSON`, `PutJSON`, `DeleteJSON*`), `APIContext` timeouts, typed `HTTPError` with `Kind()`, and config loading (`~/.multica/config.json`, profiles under `~/.multica/profiles/<name>/`).
- Resolvers in `cmd_id_resolver.go` and `cmd_issue.go`: `resolveIssueRef` (accepts `MUL-123` or UUID), `resolveProjectID`, `resolveProjectIDForNewWork`, `resolveAssignee`, `resolveAssigneeByID`, `resolveAgent` (`cmd_autopilot.go`).
- Command implementations `runIssueList`, `runIssueSearch`, `runIssueGet`, `runIssueCreate`, `runIssueUpdate`, `runIssueAssign`, `runIssueStatus`, `runIssueCommentList`, `runIssueCommentAdd`, `runIssueRuns`, `runIssueRunMessages`, `runProjectList`, `runAgentList` — but these print to `os.Stdout` (table or JSON).

Constraints:

- `internal/cli` is only importable from inside `github.com/multica-ai/multica/server`, and the helpers above live in `package main`. The server therefore has to live in `server/cmd/multica` itself.
- In stdio MCP, **stdout is the protocol channel**. Any stray write (a table, an update notice, a log line) corrupts the session.
- `AGENTS.md` rules apply: scoped changes, reuse patterns, tests beside code, English comments only for non-obvious rationale, docs updated with user-visible entry points, public-repository writing rules.

## Goals / Non-Goals

**Goals:**

- `multica mcp serve` speaks MCP over stdio with the official Go SDK.
- Zero new configuration for a user who has run `multica login`; same flags/env as every other command.
- A small, useful first tool set (issues, comments, runs, lookups) with correct safety annotations.
- Structured JSON results; errors returned as MCP tool errors with the server's message, not as crashes.
- Tests that run without a real server (httptest), consistent with existing `cmd/multica` tests.

**Non-Goals:**

- SSE transport, OAuth, per-caller identity over HTTP, or hosting the MCP endpoint in the Go backend. The HTTP mode (D9) is for one trusted caller (e.g. an n8n instance in the same cluster) acting as one Multica identity.
- Autopilots, agents CRUD, squads, skills, runtimes, workspace admin, deletes. (Candidates for a follow-up change once the core lands.)
- MCP resources/prompts/sampling. Tools only.
- Changing any existing command's output or flags.

## Related servers

Checked 2026-12-08: a separate remote MCP server for Multica already exists outside this repository. It doesn't replace `multica mcp serve`:

- **Scope:** it serves one feature-request intake flow. The workspace, project and triage agent are fixed in its config. It has six tools: a usage guide, create ticket, get ticket, list my tickets, find similar, and add comment. There's no general issue, project, agent or member access.
- **Transport and auth:** it runs over streamable HTTP. Each caller signs in with an OAuth access token from an external identity provider, and access is limited by allowlists of emails, organisations and optionally client IDs. Calls to Multica use one shared service token, and tickets are tied to the caller by verified email.
- **Consequence:** an MCP client can use it only if it completes that provider's OAuth flow and the caller is on its allowlists. Even then, the client gets only the intake tools. For general agent work in the user's own workspace with their own Multica login, this change (stdio, in the CLI binary, the CLI's own credentials, the D6 tool set) remains the right fit. The two can run side by side. Nothing here depends on the other server or needs to match it.

## Decisions

### D1: Subcommand of the existing CLI, not a separate binary
`multica mcp serve` lives in `server/cmd/multica`. Reuses `package main` helpers and `internal/cli` directly, ships through the existing goreleaser build, and stays version-locked with the CLI.
*Alternatives:* a separate `cmd/multica-mcp` main (cannot call `package main` helpers; would duplicate resolvers), an external module (cannot import `internal/`), wrapping the CLI as a subprocess (fragile output parsing; this is what third-party wrappers do today).

### D2: Official MCP Go SDK
Use `github.com/modelcontextprotocol/go-sdk` (latest v1.x at time of writing: v1.9.1) with `mcp.NewServer`, typed tool handlers (input/output structs → JSON schema), and `mcp.StdioTransport`. Verify its `go` directive is compatible with `server/go.mod` (`go 1.26.9`) before adding.
*Alternative:* hand-rolled JSON-RPC (as `pkg/remotemcp` does for its client side). Rejected: protocol-version negotiation, schema generation, and cancellation are already solved in the SDK; the server side has more surface than the remote client.

### D3: Tools call the API through extracted fetch helpers, never through `run*`
`run*` functions print to stdout and read cobra flags; calling them would break D5. For each tool, call `client.*JSON` plus the existing resolvers directly. Where a `run*` function contains non-trivial request-building logic (filters, pagination, property resolution), extract that part into a helper that both `run*` and the tool call (`fetchIssueList(ctx, client, opts) (map[string]any, error)` style), keeping the CLI's behaviour and tests unchanged. Only extract what a tool actually needs.

### D4: One client per server process
`mcp serve` builds the `*cli.APIClient` once at startup via `newAPIClient(cmd)` (so `--server-url`, `--workspace-id`, `--profile`, env, and task-context rules all apply), fails fast with a clear stderr message if unauthenticated or no server URL, and passes the client to tool handlers. Each tool call uses `cli.APIContext(ctx)` derived from the MCP request context so client cancellation propagates.

### D5: Stdout purity
Only the SDK transport writes to stdout. The command sets up `slog` to stderr, does not call `cli.PrintTable`/`fmt.Print*` anywhere on the serve path, and is excluded from any update/version notice that writes to stdout. A test runs the serve path end-to-end over in-memory pipes and asserts that every stdout line is valid JSON-RPC.

### D6: Tool naming, schemas, annotations
Snake_case, noun-first, no `multica_` prefix (harnesses prefix with the configured server name): `issue_list`, `issue_search`, `issue_get`, `issue_create`, `issue_update`, `issue_set_status`, `issue_assign`, `issue_comment_list`, `issue_comment_add`, `issue_run_list`, `issue_run_messages`, `project_list`, `agent_list`, `member_list`.
Read tools: `readOnlyHint: true`. Writes: `readOnlyHint: false`, `destructiveHint: false` (none delete), `idempotentHint` true only for `issue_set_status`/`issue_assign`. Issue references accept `MUL-123` or UUID; assignees accept the same names/IDs the CLI accepts (`resolveAssignee`).

### D7: Results and errors
Return the API's JSON object (as structured content plus a JSON text block for clients that ignore structured content). Pagination fields from the API (`total`, `next_cursor`, `limit`, `offset`) are passed through, with a server-side default limit (e.g. 50) to keep responses small. API/HTTP errors become tool results with `isError: true` and `cli.FormatError(err, false)` text; only protocol-level failures return JSON-RPC errors.

### D8: Workspace scope
One workspace per server process, taken from the normal resolution. No per-call workspace override in v1 (avoids cross-workspace surprises; users can run two configured servers).

### D9: Streamable HTTP mode for in-cluster callers
Added after the stdio implementation: n8n's MCP Client Tool node speaks only Streamable HTTP (and deprecated SSE), so it cannot launch a stdio server.

- `multica mcp serve --http <addr>` serves the same `*mcp.Server` (same tools, same single API client, same workspace) with the SDK's `mcp.NewStreamableHTTPHandler` at `/mcp`. Without `--http`, behaviour is unchanged (stdio).
- **Inbound auth:** a shared bearer token from `MULTICA_MCP_HTTP_TOKEN` is required; `serve --http` refuses to start without it. Checked with the SDK's `auth.RequireBearerToken` and a constant-time comparison. An env var, not a flag, so the secret stays out of process listings and shell history (a Kubernetes Secret maps to it directly).
- **Outbound identity:** unchanged resolution (`MULTICA_SERVER_URL`, `MULTICA_TOKEN`, `MULTICA_WORKSPACE_ID`). Every caller that holds the inbound token acts as that one Multica identity, so the intended deployment uses a dedicated member's PAT and keeps the endpoint cluster-internal.
- **Stateless sessions** (`StreamableHTTPOptions.Stateless`): no tool needs server-to-client requests, so no per-session state accumulates and any replica can answer. `PropagateRequestCancellation` ties tool contexts to the HTTP request where the protocol version allows it.
- `GET /healthz` returns 200 without auth and without calling Multica, for liveness/readiness probes.
- SIGINT/SIGTERM shut the HTTP server down gracefully. Logs (one line with the listen address, plus SDK warnings) go to stderr.

*Alternatives:* a stdio-to-HTTP proxy (`supergateway`, `mcp-proxy`) in the container: no code change, but one more component and weaker auth handling. OAuth / per-caller identity: needed for clients outside a trust boundary, out of scope here.

## Risks / Trade-offs

- [App API is unversioned and moves fast] → Tools live in the same repo and release as the API, and tests pin request shapes; drift shows up in CI, not at users.
- [Extracting helpers from `cmd_issue.go` touches a large, busy file] → Extract minimally; keep CLI tests green; prefer calling existing resolvers over refactoring `run*`.
- [Stray stdout write breaks clients silently] → D5 test; review that no code on the serve path prints.
- [Write tools invoked without human review] → Annotations allow harnesses to require approval; docs show how. No delete tools in v1.
- [New dependency in `go.mod`] → Official SDK, single module; justified in PR description.
- [Daemon task context] → `newAPIClient` already enforces `mat_` tokens inside daemon-managed runs; no special-casing.
- [HTTP endpoint holds one Multica credential for every caller] → inbound bearer token required; docs recommend a dedicated member's PAT and a cluster-internal endpoint restricted to the caller (NetworkPolicy), not a tailnet or public exposure.
- [HTTP mode widens upstream overlap with PR #9690] → keep it a small flag on the same command; mention the difference (typed tools in the binary vs a CLI-subprocess wrapper) in the PR.

## Migration Plan

Additive. Ship in a normal CLI release. Rollback = release without the command; no persisted state.

## Open Questions

- Q1 (resolved): `multica issue get` at the pinned version fetches only `/api/issues/{id}`, with no pinned comments. `issue_get` matches it: the issue object, plus `resolve_properties: bool`. Comments come from `issue_comment_list`.
- Q2: Upstream appetite: open a GitHub discussion/issue before the PR (see HANDOFF.md). The tool set may need trimming or renaming to match maintainers' preferences.
- Q3 (resolved): an "MCP server" subsection on the existing CLI page (`cli*.mdx`, all seven locales) under "Driving Multica from another coding agent", plus rows in the command overview and reference tables.

## Implementation notes

- Projects resolve by UUID or unique ID prefix (`resolveProjectID`), not by title; the tool schemas say so.
- Array responses (agents, members, comments, runs, messages) are wrapped in an object (`{"agents": [...]}`) so structured content is always an object for clients that predate array structured content.
- `issue_list` reuses `issueListPageInfo`, extracted from `runIssueList`, for `has_more`.
- `issue_run_list` returns `truncated` from the `X-Active-Runs-Truncated` header, which the CLI prints to stderr.
- Write tools skip the CLI's local-path link guard: it only applies inside daemon-managed agent runs.
