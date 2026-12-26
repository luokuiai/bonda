# Spec Delta

## Purpose

把公网请求限定在部署方允许的站点、路径和工具之间，让工具只收到授权后的业务请求，并使未配置、错误配置和拒绝访问的结果可验证。

## ADDED Requirements

### Requirement: 固定站点和安全路径

网关 MUST 按配置的主机和完整路径段选择最长前缀。无配置时仅提供健康检查。未知字段、重复路由、保留前缀、无效地址和未支持模式 MUST 阻止配置启用。

#### Scenario: 子路径与保留入口
- **WHEN** 站点同时配置 `/` 和 `/apps/reports/`
- **THEN** 后者接收该前缀的请求，`/apps/reports2/` 落到根服务，`GET /healthz` 返回 204，未知 `/_bonda/` 路径返回 404

#### Scenario: 多个应用只有一个对外域名
- **WHEN** `admin.example.com` 下的 `/apps/reports/` 和 `/apps/files/` 分别指向两个内网地址，均未配置 `stripPrefix`，浏览器同时发送两份服务会话
- **THEN** 网关按路径选择服务和对应凭据，授权端与上游收到保留前缀的页面、资源及 API 路径，跨服务跳转返回 502
- **AND** 撤销报表会话后，报表请求返回 401，文件应用仍能通过自己的会话访问

#### Scenario: 无域名时共用业务系统的 IPv4 地址和端口
- **WHEN** 业务入口为 `https://192.168.1.20:8443`，仅允许此来源，服务 `reports` 的 `host` 为 `192.168.1.20`，入口将 `/_bonda/` 和 `/apps/reports/` 原样转发给网关
- **THEN** 授权通过后，业务页面能建立服务会话并用 `<iframe src="/apps/reports/"></iframe>` 嵌入应用，沿用业务页面的协议、IPv4 地址和端口
- **AND** 来自 `https://192.168.1.20:9443` 的建会话请求返回 403

#### Scenario: 无法安全解析的路径
- **WHEN** 访问包含连续斜线、点段、反斜线或编码分隔符的路径
- **THEN** 返回 400，不重定向，不访问授权端或工具

#### Scenario: 未知站点
- **WHEN** 请求的主机未配置，即使客户端指定转发主机
- **THEN** 返回 404，不调用任何后端

### Requirement: 按服务剥离上游路径前缀

网关 MUST 支持每个服务独立配置布尔值 `stripPrefix`，缺省为 `false`。网关 MUST 在授权成功后才转换上游请求路径，保留方法、原始查询串、剩余路径的转义和请求体。不得因路径转换改变服务、会话或授权结果。

#### Scenario: 同一站点混合两种路径模式
- **WHEN** `/apps/reports/` 开启剥离，`/apps/files/` 保留前缀，客户端同时提交伪造的 `X-Forwarded-Prefix`
- **THEN** 报表入口、`/apps/reports/assets/app.js` 和 `/apps/reports/api/list?page=2` 分别转发为 `/`、`/assets/app.js` 和 `/api/list?page=2`，仅携带网关生成的 `X-Forwarded-Prefix: /apps/reports`
- **AND** 文件服务收到完整的 `/apps/files/assets/app.js`，不携带该头

#### Scenario: 前缀只移除一次
- **WHEN** 开启剥离的 `/apps/reports/` 收到 `/apps/reports/apps/reports/a%20b?tag=x&tag=y`
- **THEN** 选定的上游收到 `/apps/reports/a%20b?tag=x&tag=y`，不会触发第二次路由

#### Scenario: 缺少服务前缀的资源请求
- **WHEN** 站点只有两个子路径服务，浏览器直接请求 `/assets/app.js` 或 `/api/list`，并带有报表页面的 `Referer` 和有效会话
- **THEN** 返回 `404`，不根据来源或会话猜测服务，也不访问任何上游

### Requirement: 剥离模式下的跳转

启用 `stripPrefix` 时，网关 MUST 将安全的上游 `Location` 映射为本服务的公开根相对路径，保留原始状态码、查询串和片段。禁止泄露内网地址或自动跟随跳转。目标校验失败 MUST 返回 `502` 并移除 `Location`。

#### Scenario: 恢复公开路径且不重复添加前缀
- **WHEN** 公开入口为 `/apps/reports/`，配置的上游为 `http://reports:8080`，上游返回 `302` 和 `/login?next=home#form`、`http://reports:8080/login?next=home#form` 或 `/apps/reports/login?next=home#form` 中的一种
- **THEN** 浏览器均收到 `302` 和 `/apps/reports/login?next=home#form`，后续访问重新授权

#### Scenario: 深层页面返回路径相对跳转
- **WHEN** 访问 `/apps/reports/views/list`，上游在 `/views/list` 返回 `307` 和 `Location: detail?id=2`
- **THEN** 网关返回 `307` 和 `/apps/reports/views/detail?id=2`

#### Scenario: 拒绝越界跳转
- **WHEN** 上游返回其他源站、协议相对地址、重复的 `Location`、路径穿越、保留入口或其他服务的公开路径，或映射后命中另一条更长的服务前缀
- **THEN** 网关返回 `502` 且不携带 `Location`

### Requirement: 上游隔离

网关 MUST 只向选定工具发送允许的头、原始方法、按服务配置映射的路径、原始查询和请求体。代理写操作 MUST 校验来源。普通 HTTP 范围内禁止协议升级、事件流、工具设置 Cookie 和指向其他站点的跳转。

#### Scenario: 可信身份
- **WHEN** 业务端放行用户 A，浏览器声明用户 B 并携带多种凭据
- **THEN** `auth_proxy` 只注入 A，`gateway_only` 不注入身份，两者都不泄露业务凭据、上下文或浏览器 Cookie

#### Scenario: 工具尝试跳转或覆盖会话
- **WHEN** 工具返回 Set-Cookie 或跳转到未经允许的内部地址
- **THEN** 清除 Set-Cookie，拒绝不安全跳转并返回 502
