# Spec Delta

## Purpose

让只识别站点根路径的应用能在网关的公开子路径下加载页面与资源，并通过显式声明的公开别名访问接口。每次访问均执行已有的授权和凭据隔离策略。

## ADDED Requirements

### Requirement: 按服务显式开启

网关 MUST 将布尔配置 `rewrite` 默认为 `false`，仅允许在 `stripPrefix: true` 且公开路径非 `/` 的服务上启用。

#### Scenario: 默认透传
- **WHEN** 服务仅启用 `stripPrefix` 且页面包含 `/assets/app.js`
- **THEN** 响应正文仍引用 `/assets/app.js`

#### Scenario: 无可恢复的前缀
- **WHEN** 在根路由或未剥离前缀的服务上开启 `rewrite`
- **THEN** 配置校验失败

### Requirement: 恢复页面和样式中的公开路径

开启改写后，网关 MUST 为 HTML 中常用资源、链接、表单和接口地址以及内联和独立 CSS 的根相对引用补一次公开前缀，保留查询串与片段。网关 MUST 保留外部地址、协议相对地址、数据地址、相对地址、纯片段和脚本内容。

#### Scenario: 页面访问与提交
- **WHEN** `/apps/reports/` 的页面引用 `/app.js`、`/view?id=2#top` 并提交到 `/api/save`
- **THEN** 浏览器分别访问 `/apps/reports/app.js`、`/apps/reports/view?id=2#top` 和 `/apps/reports/api/save`

#### Scenario: 混合引用
- **WHEN** 图片候选列表同时包含数据地址与 `/large.png 2x`，样式包含 `url(/font.woff2)` 和 `url(#icon)`
- **THEN** 仅 `/large.png` 和 `/font.woff2` 增加前缀，候选描述符和数据地址保持原意

#### Scenario: 重复改写与脚本
- **WHEN** 页面包含已带前缀的链接、`//cdn.example/img` 和脚本中的 `fetch('/api')`
- **THEN** 这些引用均保持原样

### Requirement: 有界处理完整响应

开启改写后，网关 MUST 请求 `identity` 编码，仅对完整的 `200` HTML 和 CSS 正文尝试有界改写。网关 MUST 保留其他媒体类型、压缩响应、范围响应、下载和超限正文，避免截断或部分改写。改写成功后 MUST 提供准确长度、移除失效校验信息并禁止缓存。

#### Scenario: 正文发生变化
- **WHEN** 样式表中的地址增加前缀
- **THEN** `Content-Length` 等于新正文字节数，响应无原始 `ETag`、`Last-Modified` 或摘要，并带有 `Cache-Control: no-store`

#### Scenario: 无法安全转换
- **WHEN** 上游仍返回 gzip、返回部分内容或正文超过缓冲上限
- **THEN** 网关保留原始正文和对应的编码及长度语义

### Requirement: 声明无冲突的公开别名

网关 MUST 将 `rootPaths` 默认为 `[]`，仅允许 `stripPrefix: true` 且主路径非 `/` 的服务配置非空列表，无需启用 `rewrite`。每个别名 MUST 是以 `/` 开头和结尾的合法非根路径，排除保留入口和歧义路径。同一主机上的别名不得与其他别名或任何服务主路径重复或相互嵌套，主路径 `/` 兜底路由除外。

#### Scenario: 别名优先于兜底路由
- **WHEN** 同一主机有 `/` 兜底路由，报表服务启用剥离并配置 `rootPaths: [/api/]`，未开启 `rewrite`
- **THEN** `/api/list` 匹配报表服务，`/api-v2/list` 在没有其他匹配时走兜底路由

#### Scenario: 非法配置
- **WHEN** 根服务或未剥离前缀的服务声明别名，或别名为 `/`、`/api`、`/_bonda/` 或 `/api/../`
- **THEN** 配置校验失败

#### Scenario: 同一主机的路径冲突
- **WHEN** 已声明 `/api/` 别名，又声明相同别名、`/api/v2/` 别名或 `/api/v2/` 服务主路径
- **THEN** 配置校验失败，无论声明顺序如何

### Requirement: 保留别名路径和服务身份

命中别名时，网关 MUST 使用所属服务的会话和原始外部路径授权。授权通过后 MUST 原样转发路径、转义和查询串，仍以服务主路径生成 `X-Forwarded-Prefix`。安全的 `Location` 若指向同一服务的别名，网关 MUST 保留别名路径、查询串和片段。

#### Scenario: 别名访问与凭据隔离
- **WHEN** `/apps/reports/` 的服务 `reports` 声明 `/api/` 别名，携带多个服务会话的浏览器请求 `/api/a%20b?page=2`
- **THEN** 网关使用报表会话，以 `reports` 和 `/api/a%20b` 授权。通过后向上游发送 `/api/a%20b?page=2` 和 `X-Forwarded-Prefix: /apps/reports`，不转发会话或业务凭据

#### Scenario: 别名访问被拒绝
- **WHEN** 业务后端拒绝已匹配别名的请求，且主机配置了 `/` 兜底路由
- **THEN** 网关拒绝请求，别名所属服务和兜底服务的上游均收不到请求

#### Scenario: 跳转到同一服务的别名
- **WHEN** 报表服务声明 `/api/` 别名，上游返回 `Location: /api/status?id=1#result`
- **THEN** 浏览器收到 `/api/status?id=1#result`，跟随跳转时网关按 `/api/status` 重新授权

### Requirement: 后续请求独立授权

网关 MUST 依据浏览器实际请求的公开路径匹配服务并重新授权，禁止依靠来源页面推断归属，禁止把网关会话或业务凭据转发给应用。

#### Scenario: 授权通过与凭据隔离
- **WHEN** 携带多个服务会话的浏览器访问改写后的 `/apps/reports/api/list` 且业务授权通过
- **THEN** 网关以报表服务和完整公开路径授权，仅将 `/api/list` 发往该上游，不传递会话或业务凭据

#### Scenario: 授权失败
- **WHEN** 首页授权成功但后续资源请求被业务后端拒绝
- **THEN** 网关拒绝该请求，资源上游收不到请求

#### Scenario: 未映射的接口
- **WHEN** 脚本访问没有匹配路由的 `/api/list` 并带有已授权页面的 `Referer`
- **THEN** 网关返回 `404`，不自动选择该页面所属服务
