## ADDED Requirements

### Requirement: Serve MCP over stdio
The CLI SHALL provide a `multica mcp serve` command that runs a Model Context Protocol server using JSON-RPC over stdin/stdout until stdin closes or the process is signalled.

#### Scenario: Client initializes and lists tools
- **WHEN** an MCP client starts `multica mcp serve`, sends `initialize`, then `tools/list`
- **THEN** the server responds to `initialize` with its name `multica` and the CLI version, and `tools/list` returns the tool catalogue defined in this spec

#### Scenario: Clean shutdown
- **WHEN** the client closes stdin
- **THEN** the process exits with status 0 without writing to stdout

### Requirement: Stdout carries only protocol messages
While serving, the command SHALL write nothing to stdout except MCP JSON-RPC messages. Logs, warnings, and diagnostics SHALL go to stderr.

#### Scenario: Tool call output
- **WHEN** any tool is called, successfully or with an error
- **THEN** every line written to stdout parses as a JSON-RPC message

### Requirement: Reuse CLI authentication and target resolution
The server SHALL resolve server URL, token, workspace, and profile exactly as other `multica` commands do (persistent flags, `MULTICA_*` environment variables, config from `multica login`), and SHALL NOT introduce a new credential.

#### Scenario: Logged-in user
- **WHEN** the user has run `multica login` and starts `multica mcp serve` with no flags
- **THEN** tool calls are made against the configured server and workspace as that user

#### Scenario: Missing configuration
- **WHEN** no server URL or no token can be resolved
- **THEN** the command exits non-zero before serving and prints the same guidance as other commands to stderr

#### Scenario: Profile selection
- **WHEN** the server is started with `--profile <name>`
- **THEN** it uses that profile's configuration

### Requirement: Read tools
The server SHALL expose read-only tools `issue_list`, `issue_search`, `issue_get`, `issue_comment_list`, `issue_run_list`, `issue_run_messages`, `project_list`, `agent_list`, and `member_list`, each annotated `readOnlyHint: true`, returning the API's JSON response for the current workspace.

#### Scenario: Get issue by identifier
- **WHEN** `issue_get` is called with `issue: "MUL-123"`
- **THEN** the server resolves the identifier as `multica issue get` does and returns the issue object

#### Scenario: List with filters and default limit
- **WHEN** `issue_list` is called with filters (status, assignee, project) and no limit
- **THEN** the request carries those filters and a default limit, and the result includes the API's pagination fields

### Requirement: Write tools
The server SHALL expose `issue_create`, `issue_update`, `issue_set_status`, `issue_assign`, and `issue_comment_add`, each annotated `readOnlyHint: false` and `destructiveHint: false`. It SHALL NOT expose any tool that deletes data.

#### Scenario: Create issue
- **WHEN** `issue_create` is called with a title and optional description, project, priority, and assignee
- **THEN** the issue is created with the same request the CLI would send and the created issue (including its identifier) is returned

#### Scenario: Assign to an agent by name
- **WHEN** `issue_assign` is called with an agent name the CLI's assignee resolution accepts
- **THEN** the issue's assignee is set to that agent with the correct `assignee_type`

#### Scenario: Comment
- **WHEN** `issue_comment_add` is called with an issue reference and Markdown text
- **THEN** the comment is added and its ID is returned

### Requirement: Errors are tool results
API, validation, and resolution failures SHALL be returned as tool results with `isError: true` and a human-readable message; only protocol-level failures SHALL be returned as JSON-RPC errors. The server SHALL keep serving after a tool error.

#### Scenario: Unknown issue
- **WHEN** `issue_get` is called with an identifier that does not exist
- **THEN** the result has `isError: true` with the resolver's message, and a subsequent call succeeds normally

#### Scenario: Server unreachable
- **WHEN** the Multica server cannot be reached during a tool call
- **THEN** the result has `isError: true` with the CLI's network error message

### Requirement: Cancellation
Tool calls SHALL use a context derived from the MCP request so that client cancellation aborts the in-flight HTTP request.

#### Scenario: Client cancels a slow call
- **WHEN** the client sends a cancellation for an in-flight tool call
- **THEN** the HTTP request is cancelled and no result is sent for that call

### Requirement: Streamable HTTP mode
With `--http <addr>`, the command SHALL serve the same tools over MCP Streamable HTTP at `/mcp` on that address instead of stdio, with stateless sessions, using the same API client, workspace, and error mapping as stdio mode.

#### Scenario: Client calls a tool over HTTP
- **WHEN** an MCP client connects to `http://<addr>/mcp` with the configured bearer token and calls `tools/list` and then `issue_get`
- **THEN** it receives the same tool catalogue and results as a stdio client

#### Scenario: Health probe
- **WHEN** a client sends `GET /healthz` without credentials
- **THEN** the server answers 200 without calling the Multica API

#### Scenario: Graceful shutdown
- **WHEN** the process receives SIGINT or SIGTERM
- **THEN** the HTTP server stops accepting requests and the command exits with status 0

### Requirement: HTTP mode requires a bearer token
In HTTP mode, every request to `/mcp` SHALL carry `Authorization: Bearer <token>` matching `MULTICA_MCP_HTTP_TOKEN`. The command SHALL refuse to start HTTP mode when `MULTICA_MCP_HTTP_TOKEN` is empty.

#### Scenario: Missing or wrong token
- **WHEN** a request to `/mcp` has no bearer token or a different one
- **THEN** the server answers 401 and calls no tool

#### Scenario: No token configured
- **WHEN** `multica mcp serve --http :8080` starts with `MULTICA_MCP_HTTP_TOKEN` unset
- **THEN** it exits non-zero before listening, with a message naming the variable
