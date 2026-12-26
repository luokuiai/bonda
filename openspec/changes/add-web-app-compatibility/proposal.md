# Proposal

## Why

部分应用只在根路径提供服务。即使 `stripPrefix` 已让首页可访问，页面中的 `/assets/`、`/api/` 和表单地址仍会让浏览器离开当前服务，导致资源加载或提交失败。

## What Changes

- 为非根路径且启用 `stripPrefix` 的服务提供默认关闭的 `rewrite` 开关。
- 在有界的 HTML 和 CSS 响应中为可识别的根相对地址补上公开前缀，保留查询串、片段和已带前缀的地址。
- 为启用前缀剥离的非根服务增加独立配置 `rootPaths`，默认值为 `[]`。例如 `rootPaths: [/api/]` 让脚本直接请求的 `/api/` 成为该服务的公开别名。
- 拒绝同一主机上相互重叠的别名，以及与非根服务主路径重叠的别名。每次请求按原始外部路径授权，保持凭据隔离，保留别名请求的路径和同一服务的别名跳转。
- 用真实应用核对资源、导航、表单和接口访问，说明适用条件及限制。

## Capabilities

### New Capabilities

- `web-app-compatibility`：子路径应用的响应地址改写、公开别名路由与访问边界。

### Modified Capabilities

无。

## Impact

涉及 `internal/gateway` 的服务配置、路由匹配、代理传输、响应处理和测试，以及接入文档。复用已有的 `golang.org/x/net/html`。业务授权协议和会话接口保持不变。启用别名时，入口代理和业务授权规则需覆盖新增的公开路径。
