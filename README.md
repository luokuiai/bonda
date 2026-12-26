# Bonda

Bonda is an application integration gateway for web apps. Your existing backend decides who can access each app. Bonda checks that decision on every request and proxies authorized traffic through embedded Caddy.

Apps can share a public hostname. The [example configuration](bonda.example.yaml) routes two paths on `admin.example.com` to separate internal services.

| Public path | Internal service | Access mode |
| --- | --- | --- |
| `/apps/reports/` | `http://reports:8080` | `auth_proxy` injects a verified user header |
| `/apps/files/` | `http://files:8080` | `gateway_only` checks access without injecting an identity |

## Upstream authentication

Use `auth_proxy` when an app trusts Bonda to supply the verified user in `identityHeader`. Set `tenantHeader` (for example, `X-Remote-Tenant`) to pass the tenant confirmed by the authorization backend. This requires `auth.tenantRequired: true`. Use `gateway_only` when the app only needs an access check. Both modes discard upstream cookies.

For an app with its own login form, add `wiki` under the existing `services` map and set `upstreamCookieKeyEnv` at the top level. Replace `sid` with the exact cookie names the app needs. Include the form's public origin in `session.allowedOrigins`.

```yaml
services:
  wiki:
    host: admin.example.com
    path: /apps/wiki/
    upstream: http://wiki:8080
    mode: passthrough
    upstreamCookies: [sid]
upstreamCookieKeyEnv: BONDA_UPSTREAM_COOKIE_KEY
```

Generate 32 random bytes once (for example, `openssl rand -base64 32`) and supply the same Base64 value to each replica through `BONDA_UPSTREAM_COOKIE_KEY`. Keep the key out of the YAML file. In-memory gateway sessions still require routing to the original instance.

Bonda checks access on every request. It encrypts each allowed cookie and binds it to the service, verified user, tenant, and current login. Changing the login or rotating the key requires signing in to the app again. The app must revoke its own session on logout. Apps that read login cookies from JavaScript cannot use these `HttpOnly` cookies.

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

Configure each app's public base URL so assets and API calls stay under its prefix. Bonda does not rewrite HTML or scripts and cannot infer which app owns a hardcoded `/api/` URL. Only mutually trusted apps should share a browser origin. Paths do not isolate scripts or browser storage.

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

## Documentation

- [Gateway design](docs/design.md) covers routing, sessions, and upstream authentication.
- [HTTP protocol](docs/protocol.md) describes browser requests, backend authorization, and errors.
- [OpenAPI definition](docs/openapi.yaml) specifies the gateway and backend endpoints.

Use `openspec list` to see active proposals and `openspec validate --all --strict --no-interactive` to validate the specifications.
