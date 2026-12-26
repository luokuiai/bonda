## 1. 审计实现

- [x] 1.1 实现按请求生成 ID、授权计时、判定、身份过滤和单行 JSON 输出，保留响应控制器、流刷新和协议切换语义。
- [x] 1.2 在配置和现有处理器中接入开关、服务匹配、会话控制、授权请求头与最终放行判定，检查同名自定义头冲突。

## 2. 验证与联调

- [x] 2.1 添加脱敏、放行、拒绝、失败、状态码和流式响应测试，执行 `go test -race ./internal/gateway -run Audit` 和 `openspec validate add-access-audit --strict --no-interactive`。
- [x] 2.2 核对 `docs/protocol.md`、`docs/openapi.yaml` 和示例配置，联调响应与授权请求 ID，执行 `go test -race ./...`。
