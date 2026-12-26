# Bonda

Embed trusted web apps in your portal using its existing login, domain or IP address, and HTTPS port.

Bonda is a Go gateway built on Caddy. It checks each request with your backend before forwarding it to a private app. The app controls access to its own data.

[Docker Compose + Traefik](docs/deployment.md#docker-compose-with-traefik) · [Kubernetes](docs/deployment.md#kubernetes) · [HTTP protocol](docs/protocol.md) · [OpenAPI](docs/openapi.yaml)

## Quickstart

This example embeds a private reporting app at `/apps/reports/`. Only share an origin with apps you trust. Paths do not isolate scripts or browser storage.

### Configure Bonda

Copy [bonda.example.yaml](bonda.example.yaml) to `bonda.yaml` and adjust the addresses and cookie name.

```yaml
auth:
  url: https://auth.example.com/check
  credential: {type: cookie, name: SESSION}
session:
  allowedOrigins: [https://admin.example.com]
services:
  reports:
    host: admin.example.com
    path: /apps/reports/
    upstream: http://reports:8080
    mode: auth_proxy
    identityHeader: X-Remote-User
```

For an IP-only portal, use `host: 192.168.1.20` and `allowedOrigins: ["https://192.168.1.20:8443"]`.

### Authorize requests

Implement `GET /check` on your backend. Bonda sends the `SESSION` cookie, `X-Bonda-Service: reports`, and the original method and path in `X-Forwarded-Method` and `X-Forwarded-Uri`.

| Backend response | Result |
| --- | --- |
| `204` with `X-Bonda-User: 10086` | Reports receives `X-Remote-User: 10086` |
| `401` | Login required |
| `403` | Access denied |

Restrict access to Reports so only Bonda can supply the identity header.

### Embed the app

[Deploy Bonda](docs/deployment.md) behind your HTTPS router. Forward `/apps/reports/` to Bonda on port `8080`, preserving the host and path. Set the app's public base URL to `https://admin.example.com/apps/reports/`. If it listens at `/` internally, add `stripPrefix: true` to the service.

Make sure the portal cookie covers the app path and the app allows framing by the portal.

```html
<iframe src="/apps/reports/" title="Reports" width="100%" height="720"></iframe>
```

Using a token instead? Start with the [header example](bonda.header.example.yaml) and [create a service session](docs/deployment.md#header-login) before loading the frame.

## Resources

[Gateway options](docs/deployment.md#gateway-options) · [Troubleshooting](docs/deployment.md#troubleshooting) · [Architecture](docs/design.md) · [Development](docs/deployment.md#local-development) · [Apache 2.0](LICENSE)

<details>
<summary>CI and Docker Hub publishing</summary>

| Event | Workflow | Published tags |
| --- | --- | --- |
| PR to `main` | Go CI | None |
| PR to `develop` or `hotfix-*` | Go CI and Docker build | None |
| Push to `develop` or `hotfix-*` | Docker build | `dev` or `hotfix`, respectively |
| Stable tag such as `v1.2.3` | Docker build | `1.2.3`, `1.2`, `latest` |
| Other `v*` tags or manual Docker runs | Docker build | None |
| Other pushes or ref deletions | None | None |

GitHub-hosted runners build `linux/amd64` and `linux/arm64`. Configure `DOCKERHUB_USERNAME` and `DOCKERHUB_TOKEN` as Actions secrets. Set `DOCKERHUB_NAMESPACE` to override the default owner of `docker.io/luokuiai/bonda`.

Mount `bonda.yaml` read-only at `/config/bonda.yaml` and pass `-config /config/bonda.yaml`. Without `-config`, only `/healthz` is available.

</details>
