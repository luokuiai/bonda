# Bonda HTTP 协议 v1

这份设计供业务后端、前端和网关联调使用。当前代码仅提供健康检查。接口示例见 [OpenAPI](openapi.yaml)。

## 两个调用方向

| 调用方 → 接收方 | 示例 | 用途 |
| --- | --- | --- |
| 管理前端 → Bonda | `POST /_bonda/api/v1/services/reports/session` | 使用业务 Token 建立本服务的短期会话 |
| 管理前端 → Bonda | `DELETE /_bonda/api/v1/services/reports/session` | 撤销本服务的会话 |
| Bonda → 业务后端 | `GET https://auth.example.com/check` | 询问当前用户能否访问指定服务 |

业务系统只需提供或复用一个授权接口。`v1` 描述 Bonda 协议版本。业务 URL 直接取 `auth.url` 完整值，保留其中的路径、尾部斜杠和静态查询串。网关不推断前缀、版本或后缀。OpenAPI 中的 `/check` 仅用于展示契约。浏览器不能指定授权 URL 或上游地址。

## 共用一个对外域名

同一站点上的每个应用使用独立的服务 ID 和路径前缀。`host` 指浏览器访问的主机，网关通过内网地址联系上游。应用无需各自注册域名。

| 浏览器路径 | 服务 ID | 网关会话 Cookie | 上游收到的路径 |
| --- | --- | --- | --- |
| `/apps/reports/api/query` | `reports` | `__Host-bonda-reports` | `/apps/reports/api/query` |
| `/apps/files/app.js` | `files` | `__Host-bonda-files` | `/apps/files/app.js` |

浏览器可能同时携带两个 Cookie。网关只读取匹配服务的会话，授权时使用该服务的 ID 和完整外部路径。撤销一个会话不影响另一个。共享来源的应用必须相互信任，并将静态资源、API 和跳转配置在自己的前缀下。

## 接入配置示例

```yaml
auth:
  url: https://auth.example.com/check
  method: GET
  timeout: 3s
  credential:
    type: header
    name: X-Auth-Token
  contextHeaders: []
  tenantRequired: false
```

另一个应用可以独立选择版本、路径、方法和租户上下文。以下路径为假设示例。

```yaml
auth:
  url: https://backend.example.com/api/admin/v3/permissions/evaluate
  method: POST
  timeout: 3s
  credential:
    type: header
    name: Authorization
  contextHeaders: [X-Acting-Tenant-Id]
  tenantRequired: true
```

- `url` 必填，由部署方提供。只接受绝对 HTTP(S) URL，拒绝内嵌用户信息和片段。生产使用 TLS 校验服务端身份，授权端仅向受信任网关开放。查询串不得包含凭据。
- `method` 默认 `GET`，也支持无请求体的 `POST`。两者均无副作用。授权请求不会携带原始请求体、查询参数或任意浏览器请求头。
- `credential` 每次仅选一种凭据。Header 模式原样保留凭据值，包括可能存在的 `Bearer ` 前缀。Cookie 模式使用 `type: cookie` 和业务 Cookie 名，直接校验可用的业务 Cookie，无须建立额外会话。
- `contextHeaders` 只允许显式列出的业务上下文。拒绝重复值、保留头、身份头、路由头和凭据名称冲突。租户选择是待验证的请求参数，只有业务后端能确认用户与租户的关系。

## 建立与撤销会话

Header 模式下，前端通过 HTTPS 向网关发送凭据和必要上下文。网关按当前站点与已配置的服务 ID 查找路由。未知服务返回 `404`，不接受自定义目标。建会话时用目标入口的 `GET` 和入口路径执行一次下述授权。只有成功时才签发新的随机会话标识，替换并撤销本服务的旧会话。

```http
POST /_bonda/api/v1/services/reports/session HTTP/1.1
Host: admin.example.com
Origin: https://admin.example.com
X-Auth-Token: <business-token>
```

```http
HTTP/1.1 204 No Content
Cache-Control: no-store
Set-Cookie: __Host-bonda-reports=<opaque-id>; Path=/; Secure; HttpOnly; SameSite=Lax; Max-Age=1800
```

- 示例有效期为 30 分钟。服务端保存短期业务凭据和上下文，绑定站点、服务、用户及租户。只将不透明标识交给浏览器，凭据不得进入 URL、日志或上游。控制接口和代理响应都禁止第三方覆盖会话 Cookie。
- 管理前端只在建会话成功后加载 iframe。控制接口验证精确的可信 Origin，跨源请求仅向配置的管理前端开放凭据及必要请求头。示例面向 HTTPS 同站部署。代理的写请求和 WebSocket 握手另行检查来源。
- 退出、切换账号或租户前，前端对每个已打开的服务执行 `DELETE`。网关吊销会话、关闭关联长连接并清除 Cookie。会话已过期时同样返回 `204`。业务后端仍须独立作废失效凭据。

## 业务授权请求

每次访问受保护资源都重新校验，包括 API、资源下载、静态文件和长连接握手。授权方法独立于实际代理方法。按匹配的路由生成服务 ID，清除并重建相关请求头。示例中，用户正访问报表应用的查询接口。

```http
GET /check HTTP/1.1
Host: auth.example.com
X-Auth-Token: <business-token>
X-Bonda-Service: reports
X-Bonda-Action: access
X-Forwarded-Method: POST
X-Forwarded-Uri: /apps/reports/api/query
Cache-Control: no-store
```

`X-Forwarded-Uri` 取与路由判定一致的外部路径，不含查询串。服务 ID 只代表接入目标，业务后端自行映射角色和权限。未知服务和未授权租户均拒绝访问。

```http
HTTP/1.1 204 No Content
X-Bonda-User: 10086
Cache-Control: no-store
```

| 业务响应 | 网关处理 |
| --- | --- |
| `204`，身份有效 | 成功建会话或继续代理。身份必须是唯一、非空、稳定的用户标识。启用租户校验时，还必须返回唯一有效的 `X-Bonda-Tenant` |
| `401` | 返回 `401`，撤销失效会话，前端重新确认登录状态 |
| `403` | 返回 `403`，拒绝该服务访问，关闭本服务关联会话 |
| 用户或租户与已绑定值不符 | 撤销会话，返回 `403`，要求重新建立会话 |
| `200`、重定向、身份缺失或其他无效响应 | 返回 `502`，不跟随重定向，不解析业务 JSON |
| 授权服务不可用或返回 `5xx` | 返回 `503`，超时返回 `504` |

网关拒绝请求时不转发任何业务响应体或 Set-Cookie，也不访问上游。禁止缓存授权结果。长连接按配置周期重新校验，失败或会话过期时断开。会话标识不能跨服务使用。

## 上游隔离

只将路由允许的头转发给上游。清除业务凭据、租户选择头、网关 Cookie 和外部注入的身份头。示例中，报表应用通过 `X-Remote-User` 接收经验证的用户标识，文件应用只检查入口权限。禁止直接访问受保护的上游。
