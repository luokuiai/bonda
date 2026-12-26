# Tasks

## 1. 长连接守卫

- [x] 1.1 实现服务级配置校验、协议准入、握手头过滤、响应识别和可取消的复核守卫。
- [x] 1.2 添加守卫测试及内嵌 Caddy 的真实 WebSocket 和 SSE 测试，运行 `go test -race ./internal/gateway -run TestStream`。

## 2. 网关集成

- [x] 2.1 接入服务配置、授权回调、会话失效通知和代理传输层，运行 `go test -race ./internal/gateway`。
- [x] 2.2 同步配置示例与联调文档，核对 `docs/openapi.yaml` 的会话接口，运行 `openspec validate add-streaming-proxy --strict`。
