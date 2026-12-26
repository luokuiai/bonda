## Why

同一站点下的多个工具可能使用相同的登录 Cookie。统一删除 Cookie 会中断工具的原生登录，直接转发则可能将业务凭据或其他用户的工具会话交给错误的服务。支持代理身份的工具还需要可信的租户标识。

## What Changes

- 允许服务显式启用 `passthrough`，列出 `upstreamCookies`，通过顶层 `upstreamCookieKeyEnv` 指定各副本共享的密钥来源。
- 每次访问仍先由业务端授权。网关按服务、用户、租户和当前登录隔离工具 Cookie，支持表单登录、续期和退出。
- `auth_proxy` 可选注入经授权的租户头。原有模式继续禁止工具写入浏览器 Cookie。

## Capabilities

### New Capabilities

- `upstream-authentication`：定义上游身份传递、原生登录、来源校验及工具会话的隔离边界。

### Modified Capabilities

无。

## Impact

涉及网关配置、授权结果传递、代理请求与响应、测试和联调文档。沿用现有会话接口和 Go 标准库。部署方管理共享密钥，工具负责校验和撤销自己的登录。
