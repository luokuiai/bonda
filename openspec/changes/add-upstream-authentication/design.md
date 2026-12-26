# Design

## Context

网关按站点和路径选择服务，业务授权后重新构造上游请求头，并在代理响应阶段过滤 Cookie。业务登录由 Header 模式下的网关会话或 Cookie 模式下的业务凭据标识。

## Goals / Non-Goals

支持共享主机下独立的表单登录、续期和退出，保持现有授权、来源、路径与跳转检查。不代填密码，不代理任意 Cookie，不提供同源脚本隔离或跨副本网关会话存储。

## Decisions

- `auth_proxy` 只从授权结果取用户与可选租户。`passthrough` 保留表单正文，只在非 GET、HEAD 请求上转发已通过 `session.allowedOrigins` 校验的单个来源。
- 服务配置 `upstreamCookies`。顶层 `upstreamCookieKeyEnv` 指向存放 Base64 编码的 32 字节随机密钥的环境变量。副本使用相同密钥，密钥与凭据不写日志。
- 用 HMAC-SHA256 从部署密钥和服务、授权用户、授权租户、当前网关会话标识或业务 Cookie 值派生密钥。请求上下文只保存封装所需的加密器、前缀和名单。使用标准库 AES-GCM 随机 nonce 加密工具值与到期时间，认证完整浏览器名称，结果采用无填充 Base64URL 编码。
- 浏览器名称为 `__Host-bonda-up.<服务 ID>.<原名>`。服务 ID 不含点，与网关会话及其他服务互不冲突。仅接受唯一且认证通过的值。原始 `Domain`、`Path` 和未知属性不下发。重建为主机专属、根路径、`Secure`、`HttpOnly`，默认 `SameSite=Lax`，保留 `Strict`。
- `Max-Age` 优先于 `Expires`，未指定期限时保留会话 Cookie 语义。删除仅对同一封装名写入空值及过期属性。所有模式均删除上游原始 `Set-Cookie`。

## Risks / Trade-offs

- 共享密钥允许同一登录跨副本验证。内存网关会话仍需路由至持有会话的实例。轮换密钥或登录标识后需要重新登录工具。
- 无状态封装不能撤销同一次业务登录内已复制且尚未过期的旧值。工具需在退出或续期时作废旧凭据，业务端需在重新登录时更新业务 Cookie。
- 每个工具名称只支持一个值。依赖同名多路径 Cookie、脚本读取原始 Cookie 或超大 Cookie 的工具不适合此模式。同源应用必须相互信任。
