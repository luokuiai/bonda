# Spec Delta

## Purpose

为不同业务系统提供统一的只读 HTTP 授权契约，使业务方能够独立决定用户、租户和服务权限，并保证任何不确定的授权结果都不会放行。

## ADDED Requirements

### Requirement: 逐请求授权

网关 MUST 在建会话和每次代理前向完整 `auth.url` 发送无正文 GET 或 POST，携带唯一凭据、允许的上下文、`X-Bonda-Service`、`X-Bonda-Action: access`、`X-Forwarded-Method` 和不含查询的 `X-Forwarded-Uri`。禁止缓存、跟随跳转和复制任意客户端头。

#### Scenario: 配置使用带静态查询的 POST
- **WHEN** 浏览器请求带查询的下载接口两次
- **THEN** 授权端收到两次 POST，仅含配置中的静态查询，实际下载方法和路径由网关填写

#### Scenario: 上游使用根路径
- **WHEN** 服务 `reports` 的公开入口为 `/apps/reports/` 且启用 `stripPrefix`，前端建会话后访问 `/apps/reports/api/list?page=2`
- **THEN** 两次授权的 `X-Bonda-Service` 均为 `reports`，`X-Forwarded-Uri` 分别为 `/apps/reports/` 和 `/apps/reports/api/list`
- **AND** 授权端拒绝第二次请求时，上游没有收到 `/api/list` 请求

### Requirement: 仅有效身份放行

业务端 MUST 返回 204 和唯一有效的 `X-Bonda-User`。启用租户校验时还 MUST 返回唯一有效的 `X-Bonda-Tenant`。所有失败均禁止访问工具或透传授权响应正文和 Cookie。

#### Scenario: 权限撤销
- **WHEN** 业务端返回 401 或 403
- **THEN** 返回同一状态并使相应会话失效

#### Scenario: 无效响应
- **WHEN** 业务端返回 200、跳转、缺失或重复的必要身份头
- **THEN** 网关返回 502

#### Scenario: 业务端故障
- **WHEN** 业务端不可达、返回 5xx 或等待超时
- **THEN** 不可达和 5xx 映射为 503，超时映射为 504
