# Bonda

Bonda is an application integration gateway for web apps. Your existing backend decides who can access each app. Bonda is designed to enforce that decision on every request.

Apps can share a public hostname. For example, the gateway design maps `/apps/reports/` and `/apps/files/` on `admin.example.com` to separate internal services. Each app must support its configured path prefix.

This initial Go server exposes only `GET /healthz`. Routing, authorization, and proxying are planned.

## Run locally

With Go 1.25 or later, run the following command from the repository root.

```sh
go run ./cmd/bonda
```

Check the server from another terminal.

```sh
curl -i http://127.0.0.1:8080/healthz
```

Expect `204 No Content`. The server listens on loopback by default. To use a different port, run `go run ./cmd/bonda -listen 127.0.0.1:18080`.

## Test and build

```sh
go test ./...
go build -o bin/bonda ./cmd/bonda
```

## Documentation

- [Gateway design](docs/design.md) covers routing, sessions, and upstream authentication.
- [HTTP protocol](docs/protocol.md) describes browser requests, backend authorization, and errors.
- [OpenAPI definition](docs/openapi.yaml) specifies the gateway and backend endpoints.
