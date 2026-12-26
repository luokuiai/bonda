# Bonda HTTP 协议 v1

这份协议供业务后端、前端和网关联调使用。接口定义见 [OpenAPI](openapi.yaml)。浏览器通过可信 HTTPS 入口同站访问。可直接使用[业务 Cookie](../bonda.example.yaml)，也可以使用 [Header 凭据](../bonda.header.example.yaml)建立短期会话。

## 两个调用方向

| 调用方 → 接收方 | 示例 | 用途 |
| --- | --- | --- |
| 管理前端 → Bonda | `POST /_bonda/api/v1/services/reports/session` | 使用业务 Token 建立本服务的短期会话 |
| 管理前端 → Bonda | `DELETE /_bonda/api/v1/services/reports/session` | 撤销本服务的会话 |
| Bonda → 业务后端 | `GET https://auth.example.com/check` | 询问当前用户能否访问指定服务 |

业务系统只需提供或复用一个授权接口。`v1` 描述 Bonda 协议版本。业务 URL 直接取 `auth.url` 完整值，保留其中的路径、尾部斜杠和静态查询串。网关不推断前缀、版本或后缀。OpenAPI 中的 `/check` 仅用于展示契约。浏览器不能指定授权 URL 或上游地址。

服务 ID 匹配 `[a-z0-9][a-z0-9-]{0,62}`，在整份配置中唯一。`host` 填写小写域名或 IPv4 地址，不带端口。`path` 以 `/` 开始和结束，按最长前缀路由。`/healthz`、`/_bonda` 及其子路径由网关保留。重复斜线、点段、反斜线、编码分隔符和解码后仍含 `%` 的路径返回 `400`。未知站点或路径返回 `404`。

## 共用业务系统入口

同一站点上的每个应用使用独立的服务 ID 和路径前缀。前端使用根相对路径调用会话接口和加载 iframe。业务入口为 `https://192.168.1.20:8443` 时，配置 `host: 192.168.1.20` 和 `session.allowedOrigins: ["https://192.168.1.20:8443"]`。入口负责限制监听端口，网关按主机和路径选路，校验 `Origin` 时精确匹配非默认端口。

| 浏览器路径 | 服务 ID | 网关会话 Cookie | 上游收到的路径 |
| --- | --- | --- | --- |
| `/apps/reports/api/query` | `reports` | `__Host-bonda-reports` | `/api/query` |
| `/apps/files/app.js` | `files` | `__Host-bonda-files` | `/apps/files/app.js` |

Header 模式下，浏览器可能同时携带两个服务的会话 Cookie。网关只读取匹配服务的会话，授权时使用该服务的 ID 和完整外部路径。撤销一个会话不影响另一个。共享来源的应用必须相互信任，并将静态资源、API 和跳转配置在自己的前缀下。

`stripPrefix` 默认关闭。示例中报表应用开启该选项，授权通过后仅剥离一次 `/apps/reports`，向上游注入 `X-Forwarded-Prefix: /apps/reports`。根路由和保留模式不发送此头。客户端提供的同名头始终丢弃。仅启用剥离的非根服务可独立开启 `rewrite` 或配置非空的 `rootPaths`。`rewrite` 默认关闭，开启后为 HTML 和 CSS 中可识别的根相对地址补上服务前缀，脚本内容保持原样。`rootPaths` 默认为 `[]`。配置 `rootPaths: [/api/]` 后，浏览器访问 `/api/list?page=2` 时，网关以 `reports` 和原始外部路径 `/api/list` 授权，向上游原样转发路径、转义和查询串，仍发送 `X-Forwarded-Prefix: /apps/reports`。指向同一服务别名的 `Location` 保留该别名。别名必须是以 `/` 开头和结尾的合法非根路径，与同一主机上的其他别名和服务主路径不得重复或相互嵌套，主路径 `/` 兜底路由除外。

### 局域网 HTTP 联调

业务前端运行在 `http://192.168.1.100:5173` 时，将服务的 `host` 设为 `192.168.1.100`。用前端开发服务器把 `/apps/` 和 `/_bonda/` 转发到 Bonda，保留原始 `Host`、`Origin` 和完整路径。修改现有的 `session` 配置，重启 Bonda 后重新登录。

```yaml
session:
  secure: false
  allowedOrigins: ["http://192.168.1.100:5173"]
```

`session.secure` 默认为 `true`。设为 `false` 后，网关会话和上游封装 Cookie 均省略 `Secure`，名称分别为 `bonda-<服务 ID>` 和 `bonda-up.<服务 ID>.<原名>`。`HttpOnly`、`SameSite` 和 `Origin` 校验保持不变。业务系统自行签发的 Cookie 不受影响。

HTTP 流量中的令牌和会话 Cookie 可能被截获。仅在隔离的开发网络中关闭此选项并使用测试账号。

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
- 自定义凭据、身份和上下文头使用 `X-` 开头的字母、数字和连字符。凭据也支持 `Authorization`。`X-Bonda-*` 和 `X-Forwarded-*` 保留给网关。凭据或上下文重复、以逗号合并多个值均返回 `400`。缺失凭据返回 `401`。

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
- 管理前端只在建会话成功后加载 iframe。`session.allowedOrigins` 精确匹配协议、主机和端口，无尾部斜杠。控制请求及代理的非 GET、HEAD 请求须携带允许的 Origin。仅列入可信站点，列表中的来源可以操作所有已配置服务的会话。跨源调用使用 `credentials: "include"`。`OPTIONS` 预检返回 `204` 和允许的方法及请求头，缺失或未授权的来源返回 `403`。
- 退出、切换账号或租户前，前端对每个已打开的服务执行 `DELETE`。网关撤销会话并清除 Cookie，返回 `204`，会话已过期时也如此。业务后端仍须独立作废失效凭据。已发送给工具的请求不会被撤回。内存会话在网关重启后须重新建立。使用 Redis 时，同一集群的任一副本均可读取或撤销会话，网关重启不影响 Redis 中仍有效的会话。会话存储操作失败时，`POST` 或 `DELETE` 返回 `503`，不设置或清除 Cookie。前端收到 `503` 时不得视为操作成功，撤销失败应在服务恢复后重试。
- Cookie 模式下会话接口返回 `404`，代理请求只读取配置指定的 Cookie 和上下文。网关不初始化会话存储，不依赖 Redis，仍按 `session.allowedOrigins` 校验来源。

```js
const sessionURL = "/_bonda/api/v1/services/reports/session";
const created = await fetch(sessionURL, {
  method: "POST",
  credentials: "include",
  headers: { "X-Auth-Token": token },
});
if (created.status === 204) frame.src = "/apps/reports/";
```

退出时调用 `await fetch(sessionURL, { method: "DELETE", credentials: "include" })` 并检查返回状态。

## 访问审计与请求 ID

启用 `audit.enabled` 后，Bonda 为每个请求生成独立的 `X-Request-ID`，忽略客户端提供的同名值。网关在响应中返回该 ID，调用业务授权接口时也发送相同的 ID。授权后端可用它关联日志，不应将其作为凭据或授权依据。审计默认关闭，授权接口应允许该头缺失。

联调时，用响应中的 `X-Request-ID` 查找网关标准错误中 `event` 为 `access`、`request_id` 与之相同的 JSON 行。查看 `method`、`service`、`decision`、`status`、`auth_ms` 和 `duration_ms`。未匹配服务时省略 `service`，未调用授权接口时 `auth_ms` 为零。只有通过授权及会话检查后才会记录 `user` 和可用的 `tenant`。

## 业务授权请求

每次访问受保护资源都重新校验，包括 API、资源下载和静态文件。授权方法独立于实际代理方法。按匹配的路由生成服务 ID，清除并重建相关请求头。示例中，用户正访问报表应用的查询接口。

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

`X-Forwarded-Uri` 发送外部路径的 URL 转义形式，不含查询串。服务 ID 只代表接入目标，业务后端自行映射角色和权限。未知服务和未授权租户均拒绝访问。多租户部署开启 `tenantRequired` 后，业务端必须在成功响应中同时返回 `X-Bonda-Tenant`。身份头只接受单个非空值，不能包含逗号。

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

网关拒绝授权时不转发任何业务响应体或 Set-Cookie，也不访问上游。禁止缓存授权结果。会话标识不能跨服务使用。

## 上游隔离

每次授权通过后，网关清除业务凭据、租户选择头、网关 Cookie 和客户端声明的身份。`auth_proxy` 将授权响应的 `X-Bonda-User` 写入 `identityHeader` 指定的请求头，启用 `auth.tenantRequired` 后可用 `tenantHeader` 传递 `X-Bonda-Tenant`。`gateway_only` 只检查入口权限。两者均过滤工具 Cookie。`passthrough` 保留工具原生登录，表单提交只转发经 `session.allowedOrigins` 校验的 `Origin`。网关仅按 `upstreamCookies` 名单封装和还原工具 Cookie，浏览器使用 `__Host-bonda-up.<服务 ID>.<原名>`，换服务、用户、租户或登录凭据后旧值失效。工具退出时须撤销旧会话，防止同一次业务登录内重放。禁止绕过网关直连上游，只有相互信任的应用才能共享浏览器来源。

当前版本透传 Accept、语言、压缩、内容类型、范围和条件请求头及 User-Agent。保留请求体与原始查询，业务凭据不得放入其中。工具响应删除原始 `Set-Cookie`、`Refresh` 和 `Access-Control-*`。

保留前缀时，`Location` 仅允许以 `/` 开头且仍匹配本服务的路径。开启剥离时，网关还支持路径相对引用和与配置上游同源的绝对地址，恢复公开前缀并保留状态码、查询串和片段。跨服务、保留路径、协议相对地址、重复或不安全的跳转均返回 `502`，不返回原始 `Location`。

## WebSocket 与 SSE 长连接

在 `services.<服务 ID>.streams` 下按需启用协议。两种连接都使用服务的公开路径。Header 模式下先建立该服务的网关会话，Cookie 模式下由浏览器携带业务 Cookie。每次建连和重连都须通过业务授权。

| 配置项 | 默认值 | 用途 |
| --- | --- | --- |
| `webSocket` | `false` | 允许 HTTP/1.1 WebSocket 升级 |
| `sse` | `false` | 允许上游返回 `text/event-stream` 事件流 |
| `recheck` | `60s` | 两种连接共用的授权复核周期。省略或设为零均使用默认值，负值会导致配置加载失败 |

### WebSocket 握手

使用无请求体的 HTTP/1.1 `GET`，携带 `Connection: Upgrade`、`Upgrade: websocket`、`Sec-WebSocket-Version: 13` 和有效的 `Sec-WebSocket-Key`。即使是 `GET`，也必须携带唯一且与 `session.allowedOrigins` 精确匹配的 `Origin`。网关不转发 `Sec-WebSocket-Protocol`，不支持子协议协商。浏览器调用 `new WebSocket(url)` 时请省略子协议参数。

未启用 WebSocket、请求升级到其他协议或使用 `CONNECT` 时返回 `501`。启用后，来源缺失或不可信返回 `403`，握手版本或密钥无效返回 `400`。上游 `101` 响应的升级协议和 `Sec-WebSocket-Accept` 必须匹配本次握手，否则返回 `502`。

### SSE 与断开处理

浏览器可通过 `new EventSource("/apps/reports/events")` 订阅事件。网关根据上游响应的 `Content-Type` 识别 SSE，支持 `text/event-stream; charset=utf-8`。服务未启用 SSE 时，上游返回事件流会导致网关返回 `502`。仅发送 `Accept: text/event-stream` 并收到普通响应时不会启动周期复核。

长连接建立后，网关按 `recheck` 周期调用原业务授权接口。授权被拒绝、超时、响应无效或用户、租户发生变化时，网关断开连接。网关会话被删除、替换或到期时，关联连接立即断开。此时已无法返回新的 HTTP 状态码，客户端应通过 WebSocket 的 `close` 或 EventSource 的 `error` 事件处理断开。
