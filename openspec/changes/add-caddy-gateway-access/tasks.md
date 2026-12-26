# Tasks

## 1. 网关运行与通信
- [x] 1.1 接入 Caddy HTTP 和反向代理，校验 YAML、保留路径及站点路由，限制上游响应。
- [x] 1.2 实现业务授权、Header 会话与业务 Cookie 模式，处理跨源、撤销、超时和错误映射。

## 2. 联调与验证
- [x] 2.1 更新示例、README、HTTP 协议和 OpenAPI，说明支持范围并检查引用。
- [x] 2.2 使用模拟后端和真实网关入口验证成功与失败路径，执行 `go test ./...`、`go vet ./...`、`go build ./cmd/bonda` 和 OpenSpec 严格校验。
- [x] 2.3 用示例配置验证同一域名下两个内网应用的路径、授权、跳转和独立撤销。
- [x] 2.4 说明如何复用业务 IPv4 和端口，用 `node tests/shared-origin.mjs` 验证同源建会话、iframe 嵌入、应用 API 和错误端口来源被拒。

## 3. 根路径上游兼容
- [x] 3.1 实现服务级 `stripPrefix`，默认关闭。覆盖配置校验、根路由、单次剥离、转义和查询串保留、前缀头防伪及授权拒绝。
- [x] 3.2 实现剥离模式的 `Location` 映射。验证相对跳转、同源上游绝对地址、已带前缀、嵌套路由、保留路径、跨服务和恶意跳转。
- [x] 3.3 以同域两应用混合模式验证页面、静态资源、API、跳转与会话隔离。用浏览器验证深层链接刷新和动态加载，记录硬编码根地址的兼容性限制。
- [x] 3.4 实现后同步英文 README、示例配置、设计和协议，核对 OpenAPI 外部路径示例。执行 `go test -race ./...`、`go vet ./...` 和 `openspec validate add-caddy-gateway-access --strict --no-interactive`。
