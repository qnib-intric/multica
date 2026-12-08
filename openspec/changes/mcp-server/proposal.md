## Why

MCP-capable agent harnesses (Claude Code, OpenCode, Cursor, Claude Desktop, ...) can only reach Multica today by shelling out to the `multica` CLI, which forces the agent to learn the CLI's flags and parse table/JSON output, and gives the harness no per-tool permission hook (a read and a delete are both "run a shell command"). Multica's own MCP surfaces point the other way (`/api/apps/mcp` serves task-scoped tokens to Multica's own runs; `multica agent mcp` configures servers *for* Multica agents). A built-in stdio MCP server in the CLI closes that gap with no new credential, no new deployment, and no drift between client and API, because it ships in the same binary as the CLI and reuses its client, config, and resolvers.

## What Changes

- New subcommand `multica mcp serve`: a Model Context Protocol server over stdio (JSON-RPC on stdin/stdout), built into the existing `multica` binary.
- `multica mcp serve --http <addr>`: the same server over MCP Streamable HTTP at `/mcp`, for callers that cannot launch a local process (e.g. n8n in the same cluster). Requires a bearer token from `MULTICA_MCP_HTTP_TOKEN`; `/healthz` for probes.
- Authentication and target selection reuse the CLI's existing resolution (`--server-url`/`MULTICA_SERVER_URL`/config, token from `multica login`/`MULTICA_TOKEN`, `--workspace-id`/`MULTICA_WORKSPACE_ID`/config, `--profile`). No new credential type.
- A first tool set covering issues and comments (list, search, get, create, update, set status, assign, comment list/add), issue runs (list, messages), and lookups needed to use them (projects, agents, workspace members).
- Every tool carries MCP annotations (`readOnlyHint`, `destructiveHint`, `idempotentHint`) so harnesses can gate writes.
- Responses are structured JSON from the API (no table rendering), with human-readable identifiers (`MUL-123`) accepted wherever the CLI accepts them.
- New Go dependency: the official MCP Go SDK (`github.com/modelcontextprotocol/go-sdk`).
- Docs: a CLI docs page section describing `multica mcp serve` and example client configuration.

No breaking changes. Existing commands, flags, and output are unchanged.

## Capabilities

### New Capabilities

- `cli-mcp-server`: The `multica mcp serve` command: transport, authentication/target resolution, tool catalogue and their contracts, safety annotations, error mapping, and the stdout-purity guarantee.

### Modified Capabilities

(none — `openspec/specs/` is empty in this repository)

## Impact

- Code: new files under `server/cmd/multica/` (`cmd_mcp.go`, `mcp_tools_*.go`, tests); one line in `server/cmd/multica/main.go` to register the command (or registration from `init()` in `cmd_mcp.go`). Possibly small extractions in `cmd_issue.go` where a `run*` function mixes fetching and printing and the MCP tool needs only the fetch.
- Dependencies: `server/go.mod` / `server/go.sum` gain the MCP Go SDK.
- Release: no change to `.goreleaser.yml`; the command ships in the existing `multica` binary.
- Docs: `apps/docs/content/docs/` CLI page(s) and their locale siblings (see AGENTS.md "Change and Delivery Rules").
- Server/API: none. The tools call existing App API endpoints exactly as the CLI does.
