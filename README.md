# Bonda

Bonda is an application integration gateway for web apps. Your existing backend decides who can access each app. Bonda checks that decision on every request and proxies authorized traffic through embedded Caddy.

Apps can share a public hostname. The [example configuration](bonda.example.yaml) routes two paths on `admin.example.com` to separate internal services.

| Public path | Internal service | Access mode |
| --- | --- | --- |
| `/apps/reports/` | `http://reports:8080` | `auth_proxy` injects a verified user header |
| `/apps/files/` | `http://files:8080` | `gateway_only` checks access without injecting an identity |

## Run locally

With Go 1.26 or later, run the following command from the repository root to start the health endpoint only.

```sh
go run ./cmd/bonda
```

Check the server from another terminal.

```sh
curl -i http://127.0.0.1:8080/healthz
```

Expect `204 No Content`. This checks only that the process can respond. The server listens on loopback by default. To use a different port, run `go run ./cmd/bonda -listen 127.0.0.1:18080`.

## Configure the gateway

Copy `bonda.example.yaml` to `bonda.yaml`. Set the authorization URL, allowed origins, public host, path prefixes, and upstream addresses for your deployment. Invalid configuration stops startup.

```sh
go run ./cmd/bonda -config bonda.yaml
```

Forward `/_bonda/` and the configured app paths through a trusted HTTPS ingress. Preserve the original `Host`, `Origin`, and path. Restrict upstream access to Bonda.

Bonda preserves each prefix by default. Set `stripPrefix: true` for an app that listens at `/`. In the example, the backend authorizes `/apps/reports/api/list`, then Bonda sends `/api/list` and `X-Forwarded-Prefix: /apps/reports` to the reports app. Safe upstream redirects are mapped back under `/apps/reports/`. The files app keeps its full path.

Configure each app's public base URL when possible. For a non-root service with `stripPrefix: true`, you can enable either or both compatibility options. Set `rewrite: true` to prefix root-relative assets, links, forms and API references in HTML and CSS. Bonda skips compressed, partial and oversized responses (2 MiB input, 4 MiB output) and leaves JavaScript unchanged. If scripts call `/api/` directly, set `rootPaths: [/api/]` on the service that owns it and forward `/api/` through your ingress. Each alias must start and end with `/` and cannot overlap another alias or app path on the same host, except the `/` catchall. Bonda authorizes the original public path and forwards the alias path and query unchanged. Only mutually trusted apps should share a browser origin. Paths do not isolate scripts or browser storage.

Bonda can check an existing business cookie directly. For header-based credentials, create a short-lived gateway session first. Sessions use process memory by default.

## Run with Docker

Prepare `bonda.yaml` as described above. Make it readable by the container user (UID 65532). Use upstream addresses reachable from the container.

```sh
docker build -t bonda:local .
docker run --rm -p 127.0.0.1:8080:8080 \
  --mount type=bind,src="$PWD/bonda.yaml",dst=/bonda.yaml,readonly \
  bonda:local -config /bonda.yaml
```

To use a published image, replace `bonda:local` in `docker run` with a published tag such as `docker.io/luokuiai/bonda:dev`. Without `-config`, the container serves only `/healthz`.

Embedded Caddy stores runtime data in `/data`. For a read-only root filesystem, add `--read-only --tmpfs /data:uid=65532,gid=65532,mode=0700` to `docker run`.

## CI and Docker Hub

Go CI runs only on pull requests. It checks formatting, verifies Go modules, runs `go vet` and race-enabled tests, and builds Bonda. The Docker workflow independently builds `linux/amd64` and `linux/arm64` images. Both workflows use GitHub-hosted Ubuntu runners.

| Event | Workflows | Docker Hub tags published |
| --- | --- | --- |
| PR targeting `main` | CI | None |
| PR targeting `develop` or `hotfix-*` | CI and Docker in parallel | None |
| Push to `develop` | Docker | `dev` |
| Push to `hotfix-*` | Docker | `hotfix` |
| Push a stable tag such as `v1.2.3` | Docker | `1.2.3`, `1.2`, `latest` |
| Other `v*` tags, including prereleases | Docker | None |
| Manual Docker workflow run | Docker | None |
| Push to `main`, feature or release branches, other tags, or ref deletions | None | None |

The default repository is `docker.io/luokuiai/bonda`. Set the Actions variable `DOCKERHUB_NAMESPACE` to override the GitHub owner as the Docker Hub namespace. Configure the Actions secrets `DOCKERHUB_USERNAME` and `DOCKERHUB_TOKEN` with an account and access token that can push to that repository.

Restrict who can push to release branches and create `v*` tags. Each stable tag updates `latest`, including patches to older release lines. All hotfix branches share `hotfix`. Pin a digest for reproducible deployments.

## Test and build

```sh
go test ./...
go vet ./...
go build -o bin/bonda ./cmd/bonda
```

Run `go test -v ./internal/gateway` to exercise a real Caddy listener with local test servers for authorization and upstream apps.

For a browser smoke test, build `bin/bonda` and run `node tests/datasette.mjs` from the repository root. The test uses a temporary SQLite database, a local authorization server and Chromium. It checks navigation under `/apps/data/`, assets, deep reloads, a form, the JSON API and denial after logout. Use Node.js 24 or later with `playwright-core` (tested with 1.66.1), set `CHROMIUM` to your Chromium executable and put Datasette 0.65.7 on `PATH`. With upstream login and audit support also installed, add `--integrated` to check native login, logout and request IDs.

## Documentation

- [Gateway design](docs/design.md) covers routing, sessions, and upstream authentication.
- [HTTP protocol](docs/protocol.md) describes browser requests, backend authorization, and errors.
- [OpenAPI definition](docs/openapi.yaml) specifies the gateway and backend endpoints.

Use `openspec list` to see active proposals and `openspec validate --all --strict --no-interactive` to validate the specifications.
