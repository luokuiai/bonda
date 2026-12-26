# Proposal

## Why

管理后台已具备用户和权限体系，但 iframe 无法逐请求附加业务 Token。直接开放工具地址会让页面、下载和 API 脱离后台的权限控制。需要一个能让前端、业务后端和工具独立联调的受控 HTTP 入口。

## What Changes

- 保留无需配置的健康检查。加载配置时在进程内使用 Caddy Core，按站点和路径段选择固定服务。
- 多个服务复用业务系统的协议、主机（域名或 IPv4）和端口，按路径分流。各服务可通过 `stripPrefix` 选择保留或剥离路径前缀，让仅在根路径接收请求的上游能够使用公共子路径。授权仍使用外部路径，网关负责安全映射上游跳转。应用负责生成落在公开前缀内的资源和 API 地址。
- 为使用 Header 的后台提供短期会话接口，支持使用已有业务 Cookie 直接鉴权。每次访问都回调业务方指定的完整授权地址。
- 首批覆盖单副本内存会话、普通 HTTP 请求、`auth_proxy` 和 `gateway_only`。拒绝未支持的模式或升级请求，明确授权异常的状态码和凭据边界。
- 提供可运行的配置、OpenAPI 和模拟前后端的集成测试。Redis、独立工具登录、WebSocket 和 SSE 周期复核、真实工具部署留给后续变更。

## Capabilities

### New Capabilities

- `gateway-routing` 按站点和路径识别服务，按服务转换上游路径，控制上游可见的身份、Cookie 和跳转。
- `service-session` 管理指定服务的短期浏览器会话、来源校验和撤销。
- `business-authorization` 规定业务授权接口的请求、响应及失败处理。

### Modified Capabilities

无。项目首次建立 OpenSpec 规格。

## Impact

影响 `cmd/bonda`、网关内部包、Go 模块、配置示例和 `docs/`。Caddy v2.11.9 要求 Go 1.26，构建环境需从 Go 1.25 升级。现有业务系统只需提供只读授权接口。部署方负责 HTTPS 入口和上游网络隔离。授权服务不可用时，所有依赖它的请求都会被拒绝。
