# Deploy Bonda

[Quickstart](../README.md) · [Docker Compose](#docker-compose-with-traefik) · [Kubernetes](#kubernetes) · [Troubleshooting](#troubleshooting)

Copy the [cookie example](../bonda.example.yaml) or [header example](../bonda.header.example.yaml) to `bonda.yaml`. Replace the public host, allowed origin, credential name, authorization URL, and upstream addresses. Configure your HTTPS router to preserve `Host`, `Origin`, and the full path.

Both examples reserve `/apps/` for embedded apps. If the portal already uses that prefix, route only the configured app paths. For cookie login, omit the `/_bonda/` route and [load the iframe directly](../README.md#embed-the-app).

## Header login

An iframe cannot attach a custom authorization header. Start with an empty `<iframe id="reports" title="Reports"></iframe>` and call `openReports(token)` with the current portal token. Keep tokens out of URLs.

```js
const sessionURL = '/_bonda/api/v1/services/reports/session'
const frame = document.getElementById('reports')

async function openReports(token) {
  const response = await fetch(sessionURL, {
    method: 'POST',
    headers: { 'X-Auth-Token': token }
  })
  if (response.status !== 204) throw new Error(`Reports access failed (${response.status})`)
  frame.src = '/apps/reports/'
}

async function closeReports() {
  frame.removeAttribute('src')
  const response = await fetch(sessionURL, { method: 'DELETE' })
  if (response.status !== 204) throw new Error(`Session revocation failed (${response.status})`)
}
```

Call `closeReports()` at logout or before switching accounts. Revoke the portal credential in your backend as well. The session URL uses the service ID, while the iframe uses the configured `path`.

## Verification

1. Open the portal as an authorized user. Check that the frame, assets, and API requests use the portal's origin. Refresh a nested page.
2. Confirm that your backend receives `X-Bonda-Service: reports` and Reports receives the verified `X-Remote-User` without the portal credential.
3. Request `/apps/reports/` in a signed-out browser. Expect `401`. Deny access to a signed-in user and confirm the gateway returns `403` without contacting Reports.

To embed another app, add a service ID and a unique path under `services`, grant access in your backend, and restart Bonda. The same `/apps/` router rule covers every app that keeps its requests under that prefix.

## Container settings

The examples use the `dev` image built from `develop`. Pin a tested image digest for production. The container listens on port `8080` and runs as UID `65532`, which needs read access to `bonda.yaml`. **Without `-config`, Bonda serves only `/healthz`.**

## Docker Compose with Traefik

Save `compose.yaml` next to `bonda.yaml`. This example assumes an existing Traefik Docker provider, a `websecure` HTTPS entry point, and two external Docker networks. Replace `traefik` and `business` with the actual networks used by your router and private services.

```yaml
services:
  bonda:
    image: docker.io/luokuiai/bonda:dev
    restart: unless-stopped
    command: ["-config", "/config/bonda.yaml"]
    volumes:
      - ./bonda.yaml:/config/bonda.yaml:ro
    networks: [traefik, business]
    labels:
      traefik.enable: "true"
      traefik.docker.network: traefik
      traefik.http.routers.bonda.entrypoints: websecure
      traefik.http.routers.bonda.tls: "true"
      traefik.http.routers.bonda.rule: >-
        Host(`admin.example.com`) &&
        (PathPrefix(`/apps/`) || PathPrefix(`/_bonda/`))
      traefik.http.routers.bonda.priority: "100"
      traefik.http.services.bonda.loadbalancer.server.port: "8080"
networks:
  traefik:
    external: true
  business:
    external: true
```

For an IP-only portal, replace `admin.example.com` in the rule with the public IPv4 address. Give this router higher priority than the portal's catch-all route. Use the existing TLS configuration and leave the prefix intact. No host port mapping is needed.

```sh
docker compose config --quiet
docker compose up -d bonda
docker compose logs bonda
```

After editing the mounted configuration, run `docker compose up -d --force-recreate bonda`.

## Kubernetes

Save the following as `bonda-k8s.yaml`. Use the same namespace as the portal Ingress. The example assumes a namespace named `business` and an upstream Service named `reports` on port `8080`.

```yaml
apiVersion: apps/v1
kind: Deployment
metadata:
  name: bonda
spec:
  replicas: 1
  selector:
    matchLabels: {app: bonda}
  template:
    metadata:
      labels: {app: bonda}
    spec:
      containers:
        - name: bonda
          image: docker.io/luokuiai/bonda:dev
          imagePullPolicy: Always
          args: ["-config", "/config/bonda.yaml"]
          ports:
            - {name: http, containerPort: 8080}
          readinessProbe:
            httpGet: {path: /healthz, port: http}
          volumeMounts:
            - {name: config, mountPath: /config, readOnly: true}
      volumes:
        - name: config
          configMap: {name: bonda-config}
---
apiVersion: v1
kind: Service
metadata:
  name: bonda
spec:
  type: ClusterIP
  selector: {app: bonda}
  ports:
    - {name: http, port: 8080, targetPort: http}
```

```sh
kubectl -n business create configmap bonda-config --from-file=bonda.yaml \
  --dry-run=client -o yaml | kubectl -n business apply -f -
kubectl -n business apply -f bonda-k8s.yaml
kubectl -n business rollout status deployment/bonda
```

Append these entries to `spec.rules[].http.paths` in the portal's existing Ingress. For an IP-only site, use the existing hostless rule. Keep the portal's TLS settings and ensure no rewrite strips the app prefix.

```yaml
- path: /apps
  pathType: Prefix
  backend:
    service: {name: bonda, port: {number: 8080}}
- path: /_bonda
  pathType: Prefix
  backend:
    service: {name: bonda, port: {number: 8080}}
```

Apply the updated Ingress through your usual deployment process. After changing `bonda.yaml`, repeat the ConfigMap command and run `kubectl -n business rollout restart deployment/bonda`.

## Local development

With Go 1.26 or later, run `go run ./cmd/bonda -config bonda.yaml`. Bonda listens on `127.0.0.1:8080` by default. Override the address with `-listen`.

To build a local image, use addresses reachable from the container.

```sh
docker build -t bonda:local .
docker run --rm -p 127.0.0.1:8080:8080 \
  --mount type=bind,src="$PWD/bonda.yaml",dst=/bonda.yaml,readonly \
  bonda:local -config /bonda.yaml
```

Run `curl -i http://127.0.0.1:8080/healthz` from another terminal. A `204` confirms that the process responds. Test a protected app path separately to verify routing and authorization.

Embedded Caddy stores runtime data in `/data`. For a read-only root filesystem, add `--read-only --tmpfs /data:uid=65532,gid=65532,mode=0700` to `docker run`.

## Troubleshooting

| Symptom | What to check |
| --- | --- |
| `401` on the iframe | Check the portal cookie's name and path, or confirm the session `POST` returned `204` and the browser stored the `Secure` cookie. |
| `403` on writes or WebSocket upgrades | Compare the browser's `Origin` with `session.allowedOrigins`, including the port. Check the backend decision for that service. |
| `404` on the session endpoint | Check the service ID and public host. Cookie mode disables this endpoint. |
| `502` after authorization | The backend must return `204` with `X-Bonda-User`. A `200` JSON response or a login redirect fails the check. Also check upstream connectivity and redirects. |
| Page loads without styles or data | Inspect asset and API paths. Check the app's public base URL and whether the gateway should strip the prefix. |
| Page works in a tab but the frame is blocked | Check the portal's CSP `frame-src` and the app's `frame-ancestors` and `X-Frame-Options` headers. |

## Gateway options

### Upstream authentication

Choose a mode for each app independently of the portal's credential type.

| Mode | When to use it |
| --- | --- |
| `auth_proxy` | The app trusts a verified user header such as `X-Remote-User`. |
| `gateway_only` | The app only needs an access check at the gateway. |
| `passthrough` | The app requires its own login and server-side session cookies. |

`auth_proxy` and `gateway_only` discard upstream cookies. In `auth_proxy`, set `auth.tenantRequired: true` and configure `tenantHeader` on the service to forward a tenant verified by the backend. The app must enforce its own data access rules.

<details>
<summary>Configure an app with its own login</summary>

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

</details>

### Path handling

The backend always authorizes the public path. For a request to `/apps/reports/api/list`, choose the setting that matches the upstream app.

| Service setting | Path received by Reports | Forwarded prefix |
| --- | --- | --- |
| `stripPrefix: false` (default) | `/apps/reports/api/list` | None |
| `stripPrefix: true` | `/api/list` | `X-Forwarded-Prefix: /apps/reports` |

With prefix stripping enabled, Bonda maps safe redirects back under the public path. If the app cannot generate prefixed URLs, two additional options are available for non-root services.

- `rewrite: true` prefixes root-relative URLs in HTML and CSS. Bonda leaves JavaScript unchanged and skips compressed, partial, or oversized content (2 MiB input, 4 MiB output).
- `rootPaths: [/reports-api/]` routes an additional path to this service unchanged. Forward that path through your router too. Reserve each alias for one app and avoid paths used by the portal. Aliases must start and end with `/` and cannot overlap other paths except the `/` catch-all.

### Shared sessions

Header sessions use process memory by default and expire after 30 minutes. To share them across instances, merge the following settings into `session` and keep `allowedOrigins`. Cookie authentication still checks `allowedOrigins` but skips Redis setup entirely.

```yaml
session:
  allowedOrigins: [https://admin.example.com]
  driver: redis
  redis:
    addr: redis.example.com:6379
    namespace: admin-prod
    keyEnv: BONDA_SESSION_KEY
    username: bonda
    passwordEnv: BONDA_REDIS_AUTH
    tls: true
```

Use a unique namespace per cluster. Give every replica the same Redis endpoint, namespace, and encryption key. Generate the key once with `openssl rand -base64 32` and supply it through `BONDA_SESSION_KEY`. Use a separate secret in `BONDA_REDIS_AUTH` for Redis authentication. TLS is required outside loopback. Sessions survive gateway restarts until they expire or are revoked. Requests that depend on an unavailable store return `503`.

### WebSocket and server-sent events

Both protocols are disabled by default. Add the following block to the service that needs them.

```yaml
streams:
  webSocket: true
  sse: true
  recheck: 60s
```

WebSocket requires an HTTP/1.1 upgrade and an `Origin` listed in `session.allowedOrigins`. Bonda does not negotiate WebSocket subprotocols. For SSE, the upstream must return `Content-Type: text/event-stream`.

Bonda checks access when a stream opens and every 60 seconds by default. A failed check, identity change, session revocation, replacement, or expiry closes the stream.

### Access auditing

Access auditing is off by default. Set `audit.enabled` to `true` to write one JSON event to stderr when each gateway request ends. Match the response’s `X-Request-ID` to the authorization request header and the event’s `request_id`. Events include the gateway decision, HTTP status, timing, and any matched service and verified identity. They exclude paths, query strings, credentials, raw headers, and bodies.

## Integration tests

```sh
go test ./...
go vet ./...
go build -o bin/bonda ./cmd/bonda
```

Run `go test -v ./internal/gateway` to exercise a real Caddy listener with local test servers. For shared session tests, start an isolated Redis server and run `BONDA_TEST_REDIS_ADDR=127.0.0.1:6379 go test -race ./...`. The tests skip Redis connections when the variable is unset.

### Browser tests

Build `bin/bonda` first. Use Node.js 24 or later with `playwright-core` and set `CHROMIUM` to the browser executable. Run the commands from the repository root.

| Command | Additional dependency | Coverage |
| --- | --- | --- |
| `node tests/shared-origin.mjs` | OpenSSL | Session creation, iframe and API requests on one IPv4 address and port, rejection of an unlisted origin |
| `node tests/datasette.mjs` | Datasette 0.65.7 on `PATH` | Subpath navigation, assets, deep refresh, forms, JSON API, and denial after logout |
| `node tests/datasette.mjs --integrated` | Datasette 0.65.7 on `PATH` | Native login, logout, and audit request IDs |

The shared-origin test uses a temporary HTTPS listener on loopback and accepts its self-signed certificate in the test browser context.

Use `openspec list` to see active proposals and `openspec validate --all --strict --no-interactive` to validate the specifications.
