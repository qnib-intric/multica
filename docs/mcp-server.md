# Running `multica mcp serve`

`multica mcp serve` is a [Model Context Protocol](https://modelcontextprotocol.io)
server built into the `multica` CLI. It gives MCP clients typed tools for
issues, comments, agent runs, projects, agents and members in one Multica
workspace. This page covers the two ways to run it:

- **[Locally over stdio](#local-stdio)**: an MCP client on your machine starts
  the binary and talks to it on stdin/stdout. It acts as you.
- **[As a container over HTTP](#container-streamable-http)**: a long-running service that
  clients reach over Streamable HTTP, for clients that cannot start a local
  process (for example n8n's MCP Client Tool node). It acts as one configured
  Multica member.

The user-facing reference, with the tool list, is the "MCP server" section of
the [CLI docs](../apps/docs/content/docs/cli.mdx).

## Tools

| Kind | Tools |
| --- | --- |
| Read-only | `issue_list`, `issue_search`, `issue_get`, `issue_comment_list`, `issue_run_list`, `issue_run_messages`, `project_list`, `agent_list`, `member_list` |
| Write (non-destructive) | `issue_create`, `issue_update`, `issue_set_status`, `issue_assign`, `issue_comment_add` |

No tool deletes data. Every tool carries MCP annotations (`readOnlyHint`,
`destructiveHint: false`, `idempotentHint` for `issue_set_status` and
`issue_assign`), so a client can require approval for writes only. Assigning
an issue to an agent, directly or through `issue_create`, starts an agent run,
as it does in the app.

## Configuration

The server resolves its target exactly like every other `multica` command:

| Setting | Flag | Environment variable | Config file |
| --- | --- | --- | --- |
| Server URL | `--server-url` | `MULTICA_SERVER_URL` | `server_url` |
| Token | — | `MULTICA_TOKEN` | `token` (written by `multica login`) |
| Workspace | `--workspace-id` | `MULTICA_WORKSPACE_ID` | `workspace_id` |
| Profile | `--profile` | — | `~/.multica/profiles/<name>/config.json` |

Precedence is flag, then environment, then config file. One process serves one
workspace; run one server per workspace to reach several. Without a token or a
workspace, the command exits non-zero before serving and says what is missing.

## Local (stdio)

### 1. Install a CLI that has the command

`multica mcp serve` ships in CLI builds that include it. This fork publishes
them as GitHub releases tagged `vX.Y.Z-mcp.N`
(`multica-cli-<version>-<os>-<arch>.tar.gz`, `.zip` on Windows, plus
`checksums.txt`), built by `.github/workflows/fork-cli-release.yml` with
`.goreleaser.fork.yml`. Or build it from a checkout:

```sh
cd server
go build -o ~/bin/multica ./cmd/multica    # or anywhere on PATH
multica mcp serve --help
```

Do not run `multica update` on such a build, and start a daemon from it with
`--no-auto-update`: both fetch upstream releases, which replace the binary
with one that has no `mcp serve`.

### 2. Sign in

```sh
multica login                      # Multica Cloud
# or, for a self-hosted instance:
multica setup self-host --server-url https://api.example.com --app-url https://app.example.com
```

This stores the server URL, a token and your default workspace in
`~/.multica/config.json`. The MCP server reads that file, so nothing secret
goes into the MCP client's configuration. Use `--profile <name>` on both
`login` and `mcp serve` to keep a separate configuration, for example per
instance.

### 3. Register it in the MCP client

Most clients take the same stdio definition:

```json
{
  "mcpServers": {
    "multica": {
      "command": "multica",
      "args": ["mcp", "serve"]
    }
  }
}
```

- **Claude Code:** `claude mcp add multica -- multica mcp serve`
- **OpenCode** (`opencode.json`):

  ```json
  {
    "mcp": {
      "multica": {
        "type": "local",
        "command": ["multica", "mcp", "serve"],
        "enabled": true
      }
    }
  }
  ```

  Tool names are prefixed with the server key (`multica_issue_create`, ...),
  so a `permission` entry such as `"multica_issue_create": "ask"` makes a write
  ask first.
- **Cursor, Claude Desktop:** add the JSON above to the client's MCP
  configuration file.

To pin a workspace or profile, append the flags to the arguments, e.g.
`["mcp", "serve", "--profile", "staging"]` or
`["mcp", "serve", "--workspace-id", "<uuid>"]`.

### Notes

- stdout carries only JSON-RPC; logs go to stderr. Do not wrap the command in
  a script that prints to stdout.
- The process exits when the client closes stdin.
- Inside a daemon-managed agent run, the CLI's task-context rules apply (only
  the task's `mat_` token is used), the same as for other commands.

## Container (Streamable HTTP)

With `--http <addr>`, the same server listens for MCP over Streamable HTTP at
`/mcp`:

- Every request to `/mcp` must carry `Authorization: Bearer <token>` matching
  `MULTICA_MCP_HTTP_TOKEN`. The command refuses to start without it.
- `GET /healthz` answers `200 ok` without a token and without calling Multica,
  for liveness and readiness probes.
- Sessions are stateless, so replicas need no shared state or sticky routing.
- SIGTERM and SIGINT shut it down gracefully (exit 0).

### Two secrets, two hops

| Hop | Secret | Purpose |
| --- | --- | --- |
| MCP client → server | `MULTICA_MCP_HTTP_TOKEN` | Decides who may call the endpoint. A random value you generate; Multica never sees it. |
| Server → Multica API | `MULTICA_TOKEN` | The Multica identity every tool call runs as. |

Every caller that holds the bearer token acts as the member whose token is in
`MULTICA_TOKEN`. Use a personal access token of a **dedicated member** (for
example an "n8n" member) rather than a person's own, so its changes are
attributed to it and it can be revoked on its own, and give that member only
the workspace access it needs. Keep the two values different: the bearer
token lives in the client, the Multica token does not have to.

Generate a bearer token with, for example, `openssl rand -hex 32`.

### Build an image

The repository's `Dockerfile` (the backend image) already builds the CLI to
`/app/multica`, so it can run the MCP server by overriding the entrypoint:

```sh
docker build -t multica-mcp \
  --build-arg VERSION=<version> --build-arg COMMIT=$(git rev-parse --short HEAD) .
```

The image is about 200 MB because it also carries the API server and its
tools. If that matters, a minimal image needs only the CLI:

```dockerfile
FROM golang:1.27.4-alpine AS builder
WORKDIR /src
COPY server/go.mod server/go.sum ./server/
RUN cd server && go mod download
COPY server/ ./server/
ARG VERSION=dev
ARG COMMIT=unknown
RUN cd server && CGO_ENABLED=0 go build \
    -ldflags "-s -w -X main.version=${VERSION} -X main.commit=${COMMIT}" \
    -o /out/multica ./cmd/multica

FROM alpine:3.21
RUN apk add --no-cache ca-certificates && adduser -D -u 10001 multica
COPY --from=builder /out/multica /usr/local/bin/multica
COPY LICENSE NOTICE /usr/share/doc/multica/
USER multica
EXPOSE 8080
ENTRYPOINT ["multica", "mcp", "serve", "--http", ":8080"]
```

### Run it with Docker

```sh
docker run -d --name multica-mcp -p 8080:8080 \
  -e MULTICA_SERVER_URL=https://api.example.com \
  -e MULTICA_WORKSPACE_ID=<workspace-uuid> \
  -e MULTICA_TOKEN=<dedicated member PAT> \
  -e MULTICA_MCP_HTTP_TOKEN=<random bearer token> \
  --entrypoint ./multica \
  multica-mcp mcp serve --http :8080
```

(With the minimal image, drop `--entrypoint ./multica` and the trailing
arguments.) Prefer `--env-file` over `-e` for the two tokens so they stay out
of shell history.

Check it:

```sh
curl -s http://localhost:8080/healthz          # ok
curl -s -o /dev/null -w '%{http_code}\n' -X POST http://localhost:8080/mcp   # 401
```

### Run it on Kubernetes

A cluster-internal Service, reachable only by the client that needs it:

```yaml
apiVersion: v1
kind: Secret
metadata:
  name: multica-mcp
stringData:
  MULTICA_TOKEN: "<dedicated member PAT>"
  MULTICA_MCP_HTTP_TOKEN: "<random bearer token>"
---
apiVersion: apps/v1
kind: Deployment
metadata:
  name: multica-mcp
spec:
  replicas: 1
  selector:
    matchLabels: { app: multica-mcp }
  template:
    metadata:
      labels: { app: multica-mcp }
    spec:
      containers:
        - name: multica-mcp
          image: <registry>/multica-mcp:<tag>
          command: ["./multica"]                  # omit with the minimal image
          args: ["mcp", "serve", "--http", ":8080"]
          ports:
            - { name: http, containerPort: 8080 }
          env:
            - { name: MULTICA_SERVER_URL, value: "https://api.example.com" }
            - { name: MULTICA_WORKSPACE_ID, value: "<workspace-uuid>" }
          envFrom:
            - secretRef: { name: multica-mcp }
          readinessProbe:
            httpGet: { path: /healthz, port: http }
          livenessProbe:
            httpGet: { path: /healthz, port: http }
          resources:
            requests: { cpu: 10m, memory: 32Mi }
            limits: { memory: 128Mi }
---
apiVersion: v1
kind: Service
metadata:
  name: multica-mcp
spec:
  selector: { app: multica-mcp }
  ports:
    - { name: http, port: 8080, targetPort: http }
---
# Only the client's pods may connect. Adjust the selector to your client.
apiVersion: networking.k8s.io/v1
kind: NetworkPolicy
metadata:
  name: multica-mcp
spec:
  podSelector:
    matchLabels: { app: multica-mcp }
  policyTypes: [Ingress]
  ingress:
    - from:
        - podSelector:
            matchLabels: { app: n8n }
      ports:
        - { port: 8080 }
```

If the Multica API runs in the same cluster, point `MULTICA_SERVER_URL` at its
internal Service address instead of the public URL.

Clients in the cluster then use
`http://multica-mcp.<namespace>.svc.cluster.local:8080/mcp`.

### Connect n8n

In an AI Agent workflow, add an **MCP Client Tool** node:

- **Endpoint:** `http://multica-mcp.<namespace>.svc.cluster.local:8080/mcp`
- **Server Transport:** HTTP Streamable
- **Authentication:** Bearer Auth, with a credential holding the value of
  `MULTICA_MCP_HTTP_TOKEN`
- **Tools to Include:** all, or select the read-only ones if the workflow
  should not write.

### Exposure

The bearer token is the only gate on the endpoint, and every caller acts as
the same member. Keep the endpoint as close to its client as possible:

- Prefer a cluster-internal Service plus a NetworkPolicy over any external
  exposure.
- If it must be reachable from outside, put it behind TLS (an ingress or a
  private network such as a VPN or tailnet) and restrict who can reach it.
  Never expose it over plain HTTP on a public network.
- For several people with their own identities, run the stdio server on each
  person's machine instead; HTTP mode has no per-caller identity.

Rotate either token independently: change `MULTICA_MCP_HTTP_TOKEN` in the
Secret and in the client's credential, or replace the member's PAT in
`MULTICA_TOKEN`, then restart the pod.
