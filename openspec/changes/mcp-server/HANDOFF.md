# Handoff: `multica mcp serve`

Context for the agent implementing this change. Read `proposal.md`, `design.md`, `specs/cli-mcp-server/spec.md`, and `tasks.md` next, then the repository's `AGENTS.md` (binding).

## Why this repo, why this shape

- This is a fork of `multica-ai/multica`. The goal is an MCP server that other people can use, ideally merged upstream so it ships in the normal `multica` CLI.
- Options that were considered and rejected:
  - **Third-party wrapper that runs the CLI as a subprocess** (e.g. a TypeScript MCP that `spawn`s `multica`): it works, but it breaks whenever the CLI's output changes, it's unpinned, and it has one maintainer.
  - **Separate Go module importing Multica packages**: impossible. The client/config code is `server/internal/cli`, and the resolvers live in `package main` (`server/cmd/multica`).
  - **The Public API (`server/pkg/publicapi/v1`)**: it currently covers only issue read/update and comments.
  - **Multica's existing MCP endpoints**: these serve Multica's own runs (task-scoped `mat_` tokens), not external clients.
- So the server goes into `server/cmd/multica` as a subcommand. See design D1.

## Version pin

- The deployment this is first built for runs upstream release **v0.14.1, commit `49e38a0be816eccb2da9fe466aeda74e791cc410`** (reported by the server's `/health`). That commit is an ancestor of this fork's `main` (73 commits behind it when this was written).
- Develop on a branch from that commit, so the first build matches the server. Rebase onto `upstream/main` before an upstream PR.
- A downstream Nix configuration will build this fork from source at a pinned commit, `buildGoModule` with `subPackages = [ "cmd/multica" ]`, and register `multica mcp serve` as a stdio MCP server. That work is tracked in a handoff in the Nix configuration repository. Nothing in this repo needs to know about it. Just keep the command non-interactive and configurable entirely through the existing flags and env vars.

## Things to know about the code

- Client construction: `newAPIClient(cmd)` in `server/cmd/multica/cmd_agent.go`. It resolves `--server-url`/`MULTICA_SERVER_URL`/config, the token (`resolveToken` in `cmd_auth.go`, from `multica login` or `MULTICA_TOKEN`), and `--workspace-id`, and it enforces the daemon task-context rules.
- HTTP: `internal/cli` `APIClient` (`GetJSON`, `PostJSON`, `PatchJSON`, …), `cli.APIContext`, `HTTPError.Kind()`, `cli.FormatError`.
- Resolvers:
  - `resolveIssueRef` (`cmd_id_resolver.go`) accepts `MUL-123` or a UUID.
  - `resolveProjectID` and `resolveProjectIDForNewWork`.
  - `resolveAssignee` and `resolveAssigneeByID` (`cmd_issue.go`).
  - `resolveAgent` (`cmd_autopilot.go`).
- Existing `run*` functions print to stdout. **Do not call them from tools.** stdout is the MCP channel (design D3/D5).
- Command registration: `rootCmd.AddCommand(...)` and the `GroupID` assignments in `server/cmd/multica/main.go`.
- Test patterns: `cmd_project_list_test.go` (httptest server, setting flags, `captureStdout`). Tests live next to the code they test.
- Config files: `~/.multica/config.json`, profiles in `~/.multica/profiles/<name>/config.json`.
- Toolchain: `server/go.mod` says `go 1.26.9`. The local machine had go 1.27.4.

## Rules that bite here (from AGENTS.md)

- This is a public repository. Commits, comments, tests and docs must contain no internal hostnames, local paths, production data, or internal motives. This handoff file follows that rule; keep it that way.
- Keep the change scoped. Don't add speculative hardening without asking the user.
- A user-visible entry point needs docs updated in the same PR, across all locale siblings.
- Use atomic conventional commits, and use the PR template (Problem, Goal, Proposal, Alternatives).
- `openspec/`, `.opencode/` and `.claude/` are for this fork only. They must not go into the upstream PR (tasks 0.3).

## License (Multica License = Apache 2.0 + Part I conditions)

- Publishing a fork's source is allowed and doesn't count as a hosted service.
- The logo/name restriction covers Multica *user interfaces* only. A CLI subcommand isn't one.
- Keep every copyright and `NOTICE` notice, and ship the full `LICENSE`. Documentation for any separately distributed build must say it's built on Multica and link to https://github.com/multica-ai/multica.
- Upstream contributions fall under the Multica License as a whole (Part I §2).

## Decisions already made with the user

- Go, built into the CLI, in this fork. It should be usable by others, and the preferred end state is an upstream merge.
- Stdio by default; Streamable HTTP via `--http` for in-cluster callers such as n8n (design D9), with a required bearer token. Use the official MCP Go SDK.
- No delete tools in v1. Every write tool must carry annotations so clients can require approval. The downstream harness will make writes ask for approval.
- Still open: whether autopilots and agent management belong in v1. Default: no, follow-up change.

## Upstream status (checked 2026-12-08)

Nothing upstream ships or rejects a built-in MCP server. Related open items, none with a maintainer response yet:

- #1351 "[Feature] MCP server for AI-native Multica orchestration from chat interfaces" (enhancement). Points at a third-party stdio wrapper around the CLI; later comments ask for a remote, OAuth-authenticated endpoint.
- #5125 "Feature proposal: official MCP server to command Multica from LLMs". Asks maintainers about shape (in-repo vs separate, auth model).
- PR #9690 "feat(mcp): remote MCP server for issue work through the CLI with personal PATs". Python, `examples/remote-mcp/`, Streamable HTTP, runs the CLI as a subprocess behind a command allowlist. Unreviewed. Its author offers to port it to a native `multica mcp serve` in Go if maintainers prefer that.

Consequence: this change is complementary (stdio, in-binary, typed tools) rather than a duplicate, but the upstream PR should reference #1351, #5125 and #9690 and explain the difference. Consider commenting on #5125 before opening the PR.

## Done means

- Every task in `tasks.md` is checked, and `cd server && go test ./cmd/multica` plus `make test` pass. Report anything that was skipped.
- A manual smoke test with a real MCP client against a real instance: initialize, `tools/list`, `issue_get`, `issue_comment_add`.
- The branch is pushed to the fork. The upstream PR is opened only after the user confirms.
