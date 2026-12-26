# Spec Delta

## Purpose

让共享站点下的工具在业务授权后继续使用自己的登录表单与会话，避免服务、账号或租户之间复用凭据，并为支持代理认证的工具提供可信租户信息。

## ADDED Requirements

### Requirement: 按服务选择认证方式

网关 MUST 仅对显式选择 `passthrough` 的服务启用原生登录，要求非空的 `upstreamCookies` 名单和 `upstreamCookieKeyEnv` 指定的密钥。名单按名称精确匹配，区分大小写。

#### Scenario: 配置不安全
- **WHEN** 名单为空、含重复项、非法名称、通配符、业务 Cookie 名或 `__Host-bonda-` 保留名称，或密钥缺失、无法以 Base64 解码为 32 字节
- **THEN** 拒绝启用配置，错误信息不包含密钥值

#### Scenario: 沿用原有认证方式
- **WHEN** `auth_proxy` 配置租户头且授权端返回用户与租户，客户端伪造同名头
- **THEN** 上游只收到授权端确认的身份和租户
- **AND** `auth_proxy` 和 `gateway_only` 继续过滤浏览器 Cookie 和工具的 `Set-Cookie`

### Requirement: 原生登录仍受业务授权约束

网关 MUST 对页面、表单和后续请求逐次授权。工具只能收到允许的工具 Cookie。业务凭据、网关令牌和外部身份声明 MUST 与工具隔离。

#### Scenario: 登录表单
- **WHEN** 授权通过，浏览器从 `session.allowedOrigins` 列出的来源提交原生表单
- **THEN** 工具收到原方法、表单正文、内容类型、经校验的 `Origin` 和当前工具的有效 Cookie
- **AND** 授权端只收到业务校验所需信息，不收到表单正文及工具 Cookie

#### Scenario: 授权或来源不通过
- **WHEN** 即使持有有效工具 Cookie，业务端拒绝此次访问，或表单来源缺失、不唯一或不在允许列表
- **THEN** 不访问工具，不签发工具 Cookie，来源不合法时返回 403

### Requirement: 工具会话隔离与更新

网关 MUST 仅恢复绑定本服务、已授权用户、租户、当前业务登录和原始名称的有效 Cookie。网关 MUST 丢弃原始 `Set-Cookie`，仅为名单内的名称生成限定本主机、`Path=/`、`Secure`、`HttpOnly`、`SameSite=Lax` 或 `Strict` 的独立 Cookie。

#### Scenario: 混合凭据与跨副本访问
- **WHEN** 浏览器同时发送两个服务的同名工具 Cookie、业务凭据、未封装的同名值和无关 Cookie
- **THEN** 使用同一密钥且已验证同一登录的副本只将当前服务的有效值还原为工具原名

#### Scenario: 拒绝重放
- **WHEN** 切换用户、租户、服务、网关会话、业务 Cookie 或部署密钥，或将原值改名、篡改、重复提交
- **THEN** 网关不向工具发送该旧值或歧义值，工具可以重新要求登录

#### Scenario: 续期与退出
- **WHEN** 工具更新允许的 Cookie、发送 `Max-Age=0` 或在未指定有效 `Max-Age` 时给出过去的 `Expires`
- **THEN** 网关在相同名称和作用域下更新或删除对应项，删除时清空值
- **AND** 未列入名单的写入或删除不会影响浏览器中的任何其他 Cookie
