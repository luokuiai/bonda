# Bonda 应用集成网关设计 · V1

Bonda 让业务系统通过同源 iframe 嵌入多个 Web 应用，共用现有登录、授权接口和对外入口。业务后端可以允许用户查看报表，同时拒绝该用户打开文件应用的页面、调用接口或下载文件。

本文描述 V1 的目标行为。已交付功能、启用条件和本地运行方式见 [README](../README.md)。

## 接入成本与职责

| 参与方 | 负责的工作 |
| --- | --- |
| 业务前端 | 根据原有权限展示菜单。使用 Header Token 时先建短期会话，成功后再加载 iframe，退出或切换身份时撤销会话 |
| 业务后端 | 识别用户、租户和服务，决定是否放行。可复用符合契约的接口，否则为所有工具提供一个只读授权接口 |
| Bonda | 匹配路由、管理会话、向业务后端请求授权、清理凭据、注入可信身份、代理流量并记录访问结果 |
| 第三方工具 | 负责内部功能和数据权限。是否能免二次登录取决于工具支持的认证方式 |

接入只依赖 HTTP。每套网关独立配置授权地址、会话存储和上游服务。

## 请求与数据流

```mermaid
flowchart LR
    UI[业务管理后台] -->|会话与页面请求| B[Bonda]
    B -->|Forward Auth| A[业务后端]
    B -->|/apps/reports/| R[报表应用]
    B -->|/apps/files/| F[文件应用]
```

Go 进程内嵌 Caddy Core，复用 HTTP 代理、连接管理和流式转发。Bonda 中间件在代理前完成下列步骤。

1. 先处理保留路径 `/healthz` 和 `/_bonda/`，再依据受信任的主机名与路径段匹配配置。拒绝重复路由、歧义路径、编码分隔符和路径穿越。找不到服务返回 `404`。不接受请求指定的目标 URL。
2. 读取绑定当前服务的会话，或提取允许使用的业务 Cookie。删除客户端声称的身份和路由信息，按匹配结果生成授权请求。
3. 调用 `auth.url`。仅当业务端返回 `204` 和有效身份，且租户与会话一致时放行。每次请求都要复核，授权失败不访问上游。
4. 清除业务凭据、会话标识和外部身份头。根据上游模式注入身份或转发允许的工具会话。检查响应中的 Cookie 与跳转目标，避免把浏览器引向未保护的后端地址。
5. 记录请求 ID、服务、经验证的用户与租户、判定结果、状态码、授权耗时及总耗时。避免记录凭据、原始查询串、请求正文和 SQL。

### 入口访问审计

`audit.enabled` 默认关闭。启用后，每个进入网关处理器的请求在结束时向标准错误输出一行 JSON，包括健康检查、会话操作、路由未命中和授权失败。网关生成随机请求 ID，用它关联响应、业务授权请求和审计事件。

`decision` 记录网关判定，`status` 记录首个最终响应状态。授权及会话绑定检查通过后，判定为 `allow`，即使上游随后返回 `403` 或代理返回 `502`。未放行时，网关拒绝请求记为 `deny`，授权故障记为 `error`，正常的健康检查等无需授权的操作记为 `control`。

`duration_ms` 从进入处理器计至请求结束，`auth_ms` 累计此时已完成的授权调用耗时。审计不缓存响应正文。对于事件流和协议切换，`close_reason` 反映网关观察到的正常结束、请求取消、写入失败或异常中止，无法据此判断哪一端主动关闭了连接。

事件只记录匹配到的服务 ID 和通过校验的身份，排除路径、查询串、凭据、原始头、正文及错误文本。用户和租户标识仍属于敏感数据，部署方应限制日志访问并设置保留期限。

### Header Token 接入示例

```mermaid
sequenceDiagram
    participant UI as 管理后台
    participant B as Bonda
    participant A as 业务后端
    participant G as 报表应用
    UI->>B: POST 会话接口，携带业务 Token
    B->>A: 校验 reports 入口访问权
    A-->>B: 204 和用户标识
    B-->>UI: 204 和 HttpOnly Cookie
    UI->>B: iframe 加载页面，浏览器附带 Cookie
    B->>A: 按实际请求再次授权
    alt 身份一致且允许访问
        B->>G: 注入 X-Remote-User
        G-->>B: 页面或数据
        B-->>UI: 返回代理响应
    else 用户失效或无权限
        B-->>UI: 401 或 403
    end
```

浏览器已有业务 Cookie 时，可使用[单应用示例](../bonda.example.yaml)直接嵌入。网关逐请求检查业务凭据，不创建内存会话存储，不读取 Redis 密钥，也不连接或订阅 Redis。仍须配置 `session.allowedOrigins` 以校验写请求和 WebSocket 握手。会话和授权的完整报文见 [HTTP 通信协议](protocol.md) 与 [OpenAPI 定义](openapi.yaml)。

## 配置与路由

使用 `-config bonda.yaml` 加载配置。业务接口完整地址由部署方提供，网关不会追加版本或路径。每个路由的键就是业务授权接口收到的服务 ID。以下[双应用示例](../bonda.header.example.yaml)使用 Header 凭据。

```yaml
auth:
  url: https://auth.example.com/check
  credential: {type: header, name: X-Auth-Token}
session:
  allowedOrigins: [https://admin.example.com]
services:
  reports:
    host: admin.example.com
    path: /apps/reports/
    stripPrefix: true
    upstream: http://reports:8080
    mode: auth_proxy
    identityHeader: X-Remote-User
  files:
    host: admin.example.com
    path: /apps/files/
    upstream: http://files:8080
    mode: gateway_only
```

### 同源嵌入与共用入口

业务页面使用 `<iframe src="/apps/reports/" title="报表"></iframe>`，复用页面的协议、主机和端口。无论浏览器访问 `https://admin.example.com` 还是 `https://192.168.1.20:8443`，都无需给 Bonda 或应用另开对外域名和端口。

Compose 中的 Traefik 或 Kubernetes 的 Ingress 控制器在业务入口按路径分流。将 `/_bonda/`、`/apps/reports/` 和 `/apps/files/` 转发给 Bonda，保留原始 `Host`、`Origin` 和路径，其余路径继续由业务系统处理。`upstream` 只需网关可达，可以使用内部服务名或 IP 和端口。

无域名时，由现有 HTTPS 入口提供浏览器信任且包含该 IP 的证书。Header 会话和上游登录默认使用 `Secure` Cookie。隔离的开发网络可显式设置 `session.secure: false`，通过[局域网 HTTP 联调](protocol.md#局域网-http-联调)。该设置对所有服务生效，HTTP 流量中的凭据可能被截获。

同一主机按完整路径段选择最长前缀。`/apps/reports2/` 不匹配 `/apps/reports/`。重复路由、保留路径、无效上游地址或未知模式会阻止配置启用。

### 根路径上游与前缀剥离

`services.<id>.path` 决定浏览器访问的公开路径。布尔字段 `services.<id>.stripPrefix` 决定是否在授权后剥离路径前缀，默认值为 `false`。

示例中报表应用在内网只监听根路径。文件应用仍在同一域名下保留前缀。

| 浏览器请求 | 授权端 `X-Forwarded-Uri` | 默认上游路径 | 开启剥离后的上游路径 |
| --- | --- | --- | --- |
| `/apps/reports/` | `/apps/reports/` | `/apps/reports/` | `/` |
| `/apps/reports/assets/app.js` | `/apps/reports/assets/app.js` | `/apps/reports/assets/app.js` | `/assets/app.js` |
| `/apps/reports/api/list?page=2` | `/apps/reports/api/list` | `/apps/reports/api/list?page=2` | `/api/list?page=2` |

网关先校验原始路径、匹配服务、读取会话并完成授权。建会话时也使用外部入口路径。只有授权通过后才从代理请求中去掉一次命中的前缀，保留开头的 `/`、剩余路径的转义、原始查询串、方法和请求体。剥离结果直接交给选定的上游，不再参与路由。`path: /` 时保持原路径。

### 静态资源与 API 地址

剥离只影响网关发往上游的请求。浏览器必须能把资源和 API 请求发回正确的服务入口。

| 应用生成地址的方式 | 接入方式 |
| --- | --- |
| 应用原生支持子路径 | 将应用的基础路径设为 `/apps/reports/`，保留默认转发行为 |
| 内部只监听 `/`，能配置公开地址或使用相对链接 | 开启剥离。将公开地址设为 `/apps/reports/`，或确保相对链接在首页和深层页面都解析到该前缀下 |
| 应用能识别代理前缀头 | 开启剥离后由网关注入 `X-Forwarded-Prefix: /apps/reports`，覆盖客户端同名头。根路径和保留模式均不发送该头 |
| HTML 或 CSS 引用 `/assets/` 等站点根路径 | 设置 `rewrite: true`，为常见资源、链接、表单和接口地址补上公开前缀 |
| 脚本直接请求 `/api/` | 若该主机上只有一个服务使用此前缀，可为它配置 `rootPaths: [/api/]`，并让入口代理将 `/api/` 转发给网关 |

优先配置应用的公开基址。仅 `stripPrefix: true` 且 `path` 非 `/` 的服务可启用正文改写或添加公开别名。两项配置相互独立，默认值分别为 `rewrite: false` 和 `rootPaths: []`。

正文改写仅处理完整、未压缩的 `200` HTML 和 CSS 响应，覆盖常见地址属性、图片候选、内联样式及样式表中的 `url()` 和 `@import`。已带前缀的地址、外部地址、数据地址、纯片段和 JavaScript 保持原样。输入超过 2 MiB 或改写结果超过 4 MiB 时透传原文。缓冲会增加首字节延迟，改写样式也可能使完整性校验失败。

`rootPaths` 中的每个别名都必须是以 `/` 开头和结尾的合法非根路径。除 `/` 兜底路由外，同一主机上的别名不能与任何服务主路径或其他别名重复或相互嵌套。别名优先于兜底路由。若两个应用都需要 `/api/`，应调整应用基址或使用不同主机。网关不会根据 `Referer` 或会话猜测服务归属。

例如报表服务配置 `/api/` 别名后，网关按 `reports` 和原始外部路径 `/api/a%20b` 授权，将 `/api/a%20b?page=2` 原样转发，仍注入 `X-Forwarded-Prefix: /apps/reports`。上游返回指向同一服务别名的 `Location` 时保留别名，浏览器跟随跳转时重新授权。接入时应检查首页、深层链接刷新、动态资源、表单及接口请求的实际路径。

### 上游重定向

保留模式沿用当前策略，只放行属于当前服务的根相对 `Location`。剥离模式下，网关在向浏览器返回响应前恢复公开前缀，保留跳转状态码、查询串和片段。

| 上游 `Location` | 浏览器收到的结果 |
| --- | --- |
| `/login?next=home#form` | `/apps/reports/login?next=home#form` |
| `http://reports:8080/login` | 精确匹配配置的上游源站，返回 `/apps/reports/login` |
| `/apps/reports/login` | 已属于当前服务，保持原样，避免重复前缀 |
| `/apps/files/`、`//other.example.com/`、`https://other.example.com/` | 返回 `502`，不向浏览器发送原始 `Location` |

路径相对引用按本次上游请求路径解析。先拒绝重复的 `Location`、歧义路径、穿越、保留入口和其他服务的已配置前缀，再将安全路径映射到外部入口。映射后必须按原主机重新匹配到同一服务，包括嵌套前缀场景。无法确认时返回 `502`。网关不代替浏览器跟随跳转，浏览器的后续请求重新授权。业务授权接口自身的跳转始终视为无效响应。

## 上游接入边界

| 模式 | 会话与身份 | 适用条件 |
| --- | --- | --- |
| `auth_proxy` | Bonda 将授权端确认的用户写入 `identityHeader`，可通过 `tenantHeader` 传递经确认的租户 | 工具信任代理注入的身份，且只允许网关访问 |
| `gateway_only` | Bonda 只检查入口权限，不注入身份 | 工具可关闭登录，网络已隔离，共享身份符合业务要求 |
| `passthrough` | Bonda 逐次检查业务授权，工具用自己的登录表单和 Cookie 维护会话 | 工具支持服务端会话，可明确列出登录所需的 Cookie 名称 |

三种模式都清除客户端声明的身份、业务凭据和网关会话 Cookie。`auth_proxy` 和 `gateway_only` 不转发工具 Cookie。使用 `auth_proxy` 时，例如将 `tenantHeader` 设为 `X-Remote-Tenant`，其值来自授权响应的 `X-Bonda-Tenant`。配置 `tenantHeader` 时必须同时启用 `auth.tenantRequired`。

使用 `passthrough` 时，将工具页面的公开来源加入 `session.allowedOrigins`。网关向工具转发通过校验的表单 `Origin` 和原始请求体。每个服务用 `upstreamCookies` 精确列出允许的名称，区分大小写，禁止通配符、业务 Cookie 名和 `__Host-bonda-` 保留前缀。

例如，`wiki` 的 `sid` 在浏览器中保存为 `__Host-bonda-up.wiki.sid`。网关对值和有效期进行认证加密，绑定服务、原名、授权用户、租户及当前网关会话标识或业务 Cookie 值。切换账号、租户或登录凭据后，旧值无法用于新登录。浏览器 Cookie 仅限当前主机，使用 `Path=/`、`Secure`、`HttpOnly` 和 `SameSite=Lax`，保留上游更严格的 `Strict`。工具续期或删除时只更新对应的封装项。

顶层 `upstreamCookieKeyEnv` 指定环境变量名。各副本使用同一份经 Base64 编码的 32 字节随机密钥，轮换后需重新登录工具。内存网关会话仍需由原实例处理。退出时工具必须撤销旧会话，否则同一业务登录下已复制且未过期的值仍可重放。依赖脚本读取原始 Cookie 或用同名 Cookie 区分多条路径的工具不适用此模式。

上游应用负责数据权限和租户隔离。入口访问记录只能证明某次访问通过了网关。需要逐用户操作审计时，上游必须保留可区分的身份。

## 浏览器与网络边界

- 同源 iframe 只用于与业务页面互相信任的应用。独立子域名适合高权限工具，业务 Cookie 限制在业务主机。父页面的 `frame-src` 和子页面的 `frame-ancestors` 精确列出对应来源，检查上游的 `X-Frame-Options`。上游只允许同源且无法安全调整时，改用受保护的新窗口。
- Header 模式下，前端仅向配置好的网关会话地址发送业务凭据。跨源建会话时启用 `credentials: include`，允许列表只包含可信后台。首期以 HTTPS 同站点为前提，跨站点环境需要单独验证浏览器 Cookie 限制。
- 同源路径共享浏览器存储和脚本访问权限。网关按服务 ID 选取并校验会话，向上游转发时移除业务和网关 Cookie。不同路径无法隔离互不信任的脚本。
- 网络策略应限制上游只接受来自 Bonda 的请求。禁止暴露未鉴权的管理端口。

## 部署与故障处理

目标平台为 Linux AMD64、ARM64。对外只发布可信 HTTPS 入口，内部网络连接授权服务和各上游应用。

Header 模式默认使用进程内存保存会话，网关重启后须重新建会话。多副本可设置 `session.driver: redis`，同一集群的副本共享 Redis 地址、独立命名空间和密钥。远程连接须启用 TLS。网关以随机会话标识的 SHA-256 摘要构造存储键，使用环境变量提供的 32 字节密钥，通过 AES-256-GCM 加密并校验服务、凭据、上下文、身份和到期时间。Redis TTL 与会话有效期一致，访问不会续期。网关重启后仍可使用 Redis 中未过期的会话，每次访问仍须业务授权。轮换或撤销时，网关删除旧记录并发布旧标识的摘要。存储操作超时或密文校验失败时，依赖该操作的请求返回 `503`，不回退到内存。

## WebSocket 与 SSE 长连接

每个服务通过 `streams.webSocket` 和 `streams.sse` 分别启用双向消息和服务端事件推送，默认均关闭。网关沿用普通请求的路由、授权和凭据隔离规则。WebSocket 仅支持 HTTP/1.1 升级，握手时额外校验 `Origin`，不支持子协议协商。

内嵌 Caddy 负责双向转发和逐条推送事件。网关确认上游返回与握手匹配的 `101` 或 `text/event-stream` 事件流后，才启动周期复核并监听关联会话的撤销通知。仅在请求中声明接受事件流不会触发复核。

每次复核沿用建连时的服务、方法和外部路径，并比对用户与租户。复核不延长会话有效期。会话撤销或到期时，网关立即取消正在进行的复核并主动关闭上游连接，即使连接空闲也不必等待下一条消息。连接结束后释放定时器和会话监听。

## 首期验收

| 场景 | 通过条件 |
| --- | --- |
| 更换业务接口版本与路径 | 只修改 `auth.url`，接收端拿到原路径、静态参数和配置的方法 |
| 同一域名下仅有报表权限 | 报表页面、静态资源和 API 均可访问，文件应用的页面、接口及下载请求无法到达上游 |
| 同一主机混合两种前缀模式 | 两个服务按原始外部路径分别授权，仅已开启剥离的上游收到根路径请求。刷新深层页面、加载资源和调用 API 均留在各自入口 |
| 根路径应用跳转 | 安全跳转恢复一次前缀，保留查询串和片段，后续访问重新授权。跨服务或外部跳转返回 `502` |
| 伪造身份、服务或租户 | 网关覆盖伪造头，未授权的租户被拒绝，不把任何业务凭据发给工具 |
| 后端返回业务错误 `200`、跳转或超时 | 分别拒绝并映射为 `502`、`502`、`504`，上游请求数保持为零 |
| 退出登录或切换身份 | 旧会话无法继续访问，关联长连接关闭，浏览器不能跨服务复用 Cookie |
| 绕过网关 | 从用户网络不能直接访问上游应用 |
