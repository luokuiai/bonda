# Tasks

## 1. 会话存储与控制

- [x] 1.1 引入 Go Redis 客户端，校验参数、环境密钥和 TLS，实现有超时的认证加密存储、固定 TTL、轮换和撤销发布订阅。
- [x] 1.2 保持内存接口兼容，接入流注册、过期、回调清理及控制接口的轮换和 503 处理。
- [x] 1.3 执行 `BONDA_TEST_REDIS_ADDR=127.0.0.1:6379 go test -race ./internal/gateway`，用隔离的 Redis 验证多实例、篡改、失败和流关闭。

## 2. 网关接入与联调

- [x] 2.1 接入配置和网关生命周期，在授权路径检查存储错误、会话标识和身份。
- [x] 2.2 更新配置示例、部署文档，核对 `docs/protocol.md` 和 `docs/openapi.yaml` 中的控制接口及故障响应。
- [x] 2.3 执行 `go test ./...` 和双网关 HTTP 联调，覆盖跨实例访问、授权失败、会话轮换、撤销与存储中断，执行 `openspec validate add-distributed-sessions --strict`。
- [x] 2.4 分离业务 Cookie 和 Header 配置示例，验证 Cookie 模式跳过内存和 Redis 存储，Header 模式仍拒绝缺失的 Redis 配置。使用独立 Redis 7.4 运行全量竞态测试，并通过 Chromium 同源嵌入测试。

## 3. 流代理集成（单独联调）

本次 Redis 变更验证会话层的撤销通知和关闭回调。另在本地组合两个变更，使用双网关和 Redis 7.4 验证 SSE 在跨实例撤销、业务拒绝和未发布通知的会话删除后断开。到期关闭另由会话与长连接测试覆盖。
