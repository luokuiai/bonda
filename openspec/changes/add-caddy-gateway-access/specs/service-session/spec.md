# Spec Delta

## Purpose

管理后台用已有业务凭据为单个工具建立短期访问会话。浏览器可通过 iframe 发起授权请求，退出登录和切换身份后旧会话失去效力。

## ADDED Requirements

### Requirement: 受信任来源建会话

Header 模式 MUST 在 `/_bonda/api/v1/services/{service}/session` 提供 POST、DELETE 和 OPTIONS。仅允许明确列出的 Origin 使用凭据。控制响应 MUST 禁止缓存。

#### Scenario: 正常建会话
- **WHEN** 可信前端提交唯一凭据且对入口 GET 的授权成功
- **THEN** 返回 204，通过 `__Host-bonda-{service}` 签发短期不透明标识，设置 Secure、HttpOnly、Path=/、SameSite=Lax，旧标识立即失效

#### Scenario: 来源或服务错误
- **WHEN** 控制请求的服务与当前主机不符，或已知服务缺少可信来源
- **THEN** 分别返回 404 或 403，不签发会话

### Requirement: 绑定与销毁

会话 MUST 绑定站点、服务、用户和租户。凭据和上下文保留在服务端，到期或撤销后清理。Cookie 模式 MUST 只使用指定的业务 Cookie，禁用控制接口。

#### Scenario: 更换身份
- **WHEN** 复核返回的用户或租户与会话不一致
- **THEN** 返回 403 并销毁会话，再次使用同一标识返回 401

#### Scenario: 撤销或到期
- **WHEN** 前端重复发送 DELETE
- **THEN** 每次均返回 204 并清除 Cookie。已撤销、跨服务复用或过期标识均不能访问工具
