## 0. Branch and upstream check

- [x] 0.1 `git fetch` upstream (`git remote add upstream https://github.com/multica-ai/multica.git` if missing) and branch `feat/cli-mcp-serve` from the commit the target deployment runs (see HANDOFF.md, "Version pin"); rebase onto `upstream/main` before opening a PR
- [x] 0.2 Search upstream issues/discussions/PRs for "MCP server" / "mcp serve"; record the result in HANDOFF.md and stop to ask the user if upstream already has or rejected this
- [x] 0.3 Keep `openspec/`, `.opencode/` (and `.claude/`) in a separate fork-only commit; they must not be part of the upstream PR

## 1. Dependency and skeleton

- [x] 1.1 Check `github.com/modelcontextprotocol/go-sdk` latest v1.x `go` directive against `server/go.mod` (`go 1.26.9`); `go get` it from `server/`, `go mod tidy`
- [x] 1.2 Add `server/cmd/multica/cmd_mcp.go`: `mcpCmd` (`mcp`, group additional) with `serve` subcommand; register it (in `main.go` next to the other `AddCommand` calls, plus `GroupID`)
- [x] 1.3 `serve` builds the client once via `newAPIClient(cmd)`, routes `slog` to stderr, creates `mcp.NewServer(&mcp.Implementation{Name: "multica", Version: version}, nil)`, runs `mcp.StdioTransport`
- [x] 1.4 Test: in-memory transport/pipes, `initialize` + `tools/list` succeed; every stdout line is JSON-RPC (stdout-purity test)

## 2. Read tools

- [x] 2.1 `issue_get` (resolveIssueRef + `/api/issues/{id}` + pinned comments; `resolve_properties` input)
- [x] 2.2 `issue_list` (filters mirroring `multica issue list` flags that make sense for agents; default limit); extract the request-building part of `runIssueList` into a helper only if needed, keeping CLI tests green
- [x] 2.3 `issue_search`
- [x] 2.4 `issue_comment_list`
- [x] 2.5 `issue_run_list`, `issue_run_messages`
- [x] 2.6 `project_list`, `agent_list`, `member_list`
- [x] 2.7 httptest-backed tests per tool asserting method, path, query, and returned structure (follow `cmd_project_list_test.go` patterns)

## 3. Write tools

- [x] 3.1 `issue_create` (title, description, project via `resolveProjectIDForNewWork`, priority, assignee via `resolveAssignee`, parent)
- [x] 3.2 `issue_update` (title, description, priority, project, dates)
- [x] 3.3 `issue_set_status`, `issue_assign`
- [x] 3.4 `issue_comment_add`
- [x] 3.5 Tests asserting request bodies match what the equivalent CLI command sends

## 4. Cross-cutting

- [x] 4.1 Annotations on every tool (`readOnlyHint`, `destructiveHint: false`, `idempotentHint` where true); test that no tool is missing annotations
- [x] 4.2 Error mapping: `HTTPError`/network/resolver errors → `isError: true` with `cli.FormatError(err, false)`; test that the server keeps serving after an error
- [x] 4.3 Cancellation: tool contexts derive from the request context; test with a blocking httptest handler
- [x] 4.4 `go vet ./cmd/multica`, `make test` (or the narrowest Go test run first: `cd server && go test ./cmd/multica -run MCP`) (2026-12-08: `make test` passed with -race on the branch head, 94 packages, environment started with `make up C=api`)

## 5. Docs and delivery

- [x] 5.1 Docs: `rg -n "multica (issue|login)" apps/docs/content/docs` to find the CLI page; add an "MCP server" section with client config examples (stdio command `multica`, args `["mcp","serve"]`), and update every locale sibling
- [x] 5.2 Manual smoke test against a real instance (see HANDOFF.md) with an MCP client: list tools, get an issue, add a comment (2026-12-08: runs locally in opencode from the fork build; tools listed, issue_list and issue_get verified against the real instance; issue_comment_add was not exercised from this session)
- [x] 5.3 Fork release (optional): tag on the fork and let `.goreleaser.yml` build binaries (done: v0.14.1-mcp.1 released by fork-cli-release.yml on qnib-intric/multica, 6 archives + checksums, darwin-arm64 binary verified)
- [ ] 5.4 Upstream PR per CONTRIBUTING.md template (Problem, Goal, Proposal, Alternatives); re-read the "Public Repository Writing" section of AGENTS.md before pushing

## 6. Streamable HTTP mode (added after the stdio implementation; see design D9)

- [x] 6.1 `--http <addr>` flag on `mcp serve`; stdio stays the default
- [x] 6.2 `mcp.NewStreamableHTTPHandler` at `/mcp`, stateless, `PropagateRequestCancellation`; `GET /healthz` unauthenticated
- [x] 6.3 Inbound bearer token from `MULTICA_MCP_HTTP_TOKEN` via `auth.RequireBearerToken` with constant-time comparison; refuse to start without it
- [x] 6.4 Graceful shutdown on SIGINT/SIGTERM; listen address logged to stderr
- [x] 6.5 Tests: 401 without/with wrong token, authorized client lists tools and calls one, `/healthz`, startup refusal without a token, shutdown on context cancel
- [x] 6.6 Docs: HTTP mode paragraph in the CLI page's MCP section (all locales), with the dedicated-account and cluster-internal recommendation
