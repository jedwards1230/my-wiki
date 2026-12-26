# my-wiki

A single Go binary (`wiki-server`) that serves an Obsidian vault as a website, a REST API, and an MCP server for AI agents. A native Go renderer turns markdown into HTML; the same binary handles static/REST delivery and MCP. It runs as a long-lived K8s deployment or an on-demand stdio MCP server.

## Quickstart

```bash
# Docker Compose — serves the rendered vault at http://localhost:8080
WIKI_VAULT=/path/to/obsidian-vault docker compose up --build
```

```bash
# Build from source
go build -o wiki-server ./cmd/wiki-server

# HTTP server (browser + REST). Add `--mcp-port 8081` to also start MCP in-process.
WIKI_AUTH_DISABLED=true ./wiki-server serve --vault /path/to/vault --port 8080

# MCP over HTTP (streamable-http)
WIKI_AUTH_DISABLED=true ./wiki-server serve mcp http --vault /path/to/vault --port 8081

# MCP over stdio (Claude Code / .mcp.json) — no HTTP or auth
./wiki-server serve mcp stdio --vault /path/to/vault
```

`WIKI_AUTH_DISABLED=true` lets anyone who can reach the port read and change the vault, and the server listens on all interfaces. If others can reach it, drop that and set `WIKI_AUTH_ISSUER`, `WIKI_AUTH_AUDIENCE` and `WIKI_AUTH_ALLOWED_GROUPS` for OIDC (see [`envvars.go`](internal/cli/envvars.go)).

## Content paths

| Path        | Serves                                               |
| ----------- | ---------------------------------------------------- |
| `/path`     | Rendered HTML                                        |
| `/path.md`  | Plain markdown from the vault                        |
| `/raw/path` | Native source files (PDFs, images) with dir listings |
| `/api/*`    | REST API (pages, search, lint, activity, ...)        |

## CLI

One-shot vault-maintenance commands sharing the `--vault` flag:

```bash
./wiki-server lint      [all|frontmatter|tags|links|orphans|size|clippings|stub|log]
./wiki-server directory                              # list all pages with metadata
./wiki-server log       [today|YYYY-MM-DD|lint]      # view / lint the activity log
./wiki-server activity  <type> <title> [--summary X] # append a structured log entry
```

A macOS LaunchAgent for daily lint (`--instance-name` is appended to the plist label so multiple vaults coexist):

```bash
./wiki-server --vault /path/to/vault --instance-name work-wiki launchd install
./wiki-server --instance-name work-wiki launchd status
./wiki-server --instance-name work-wiki launchd uninstall
```

## Deployment

Helm chart: `oci://ghcr.io/jedwards1230/charts/my-wiki`. Images: `ghcr.io/jedwards1230/my-wiki`. Both released by `release.yml` on push to `main` (semver via `semver:patch|minor|major` PR labels; `semver:none`, or a PR touching only dev-only files, skips the release — see [CONTRIBUTING.md](CONTRIBUTING.md#releases)).

```bash
kubectl create secret generic wiki-obsidian \
  --from-literal=OBSIDIAN_EMAIL=... --from-literal=OBSIDIAN_PASSWORD=... --from-literal=OBSIDIAN_E2E_PASSWORD=...
helm install wiki oci://ghcr.io/jedwards1230/charts/my-wiki \
  --set obsidianSecretName=wiki-obsidian --set auth.disabled=true   # or auth.jwt.* for OIDC
```

The chart fails closed: it refuses to render until you pick `auth.jwt.enabled` (OIDC) or explicitly acknowledge `auth.disabled=true`. It creates no Secrets — point `obsidianSecretName` (and `webhooks.secrets.existingSecretName`) at Secrets you manage, or ship them through `extraManifests`. Ingress, storage classes, metrics and the webhook `PrometheusRule` are all off or cluster-default until set (an enabled Ingress also needs `ingress.tls.secretName`, or an explicit `ingress.tls.enabled=false`); controller-specific behavior (cert-manager, auth/allowlist middleware, dashboard discovery) goes in `ingress.annotations` / `mcp.ingress.annotations`. [`deploy/helm/my-wiki/example-values.yaml`](deploy/helm/my-wiki/example-values.yaml) exercises most options.

Key Helm values (see `deploy/helm/my-wiki/values.yaml` for the full list): `instanceName` sets `WIKI_INSTANCE_NAME` and is surfaced by the `wiki_whoami` MCP tool so agents can distinguish multiple wiki instances. `obsidianSync.standalone: true` moves obsidian-headless to a separate Deployment: the vault still needs an RWX PVC, but obsidian-headless's SQLite sync state lives under `$HOME` and SQLite's WAL shared memory can't run on NFS (and most RWX backends are NFS-based), so it also needs its own RWO volume — `obsidianSync.homePersistence`, on by default. The same applies to the in-pod sidecar whenever the shared PVC is RWX.

Because that RWO volume is mounted by the sync pod alone, wiki-server cannot read the sync state directly in standalone mode. The sync container instead mirrors its liveness onto the shared volume at `obsidianSync.heartbeat.path`, which wiki-server exports as a freshness metric — see [docs/METRICS.md](docs/METRICS.md).

Upgrading an existing RWX deployment moves `/data/home` to that new, empty volume: the first rollout re-runs `ob sync-setup` and re-syncs from scratch (cheaper than migrating a sub-megabyte state DB). The old home is left on the shared volume — delete `home/.config/obsidian-headless` there once the new pod is healthy.

## Documentation

- [docs/openapi.yaml](docs/openapi.yaml) — OpenAPI 3.1 spec for the REST API, kept in sync with the registered routes by `TestOpenAPISync` (`internal/api`); running instances also serve it at `GET /api/openapi.yaml`
- [docs/OVERVIEW.md](docs/OVERVIEW.md) — architecture and design choices
- [docs/SERVER-MODES.md](docs/SERVER-MODES.md) — per-mode feature matrix
- [docs/RENDERER.md](docs/RENDERER.md) — native renderer pipeline and assets
- [CONTRIBUTING.md](CONTRIBUTING.md) — contributor guide (prerequisites, build/test/lint, PR flow)
- `internal/cli/envvars.go` — canonical `WIKI_*` environment variable inventory
