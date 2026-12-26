# Tasks

## 1. 响应改写

- [x] 1.1 实现地址判断、HTML 分词、图片候选与内联及独立 CSS 改写，运行 `rtk go test ./internal/gateway -run TestRewriteContent` 验证前缀、查询串、片段、外部地址、数据地址和脚本保护。
- [x] 1.2 实现有界响应处理和元数据更新，运行 `rtk go test ./internal/gateway -run TestRewriteResponse` 验证跳过条件、读错、超限回放、长度和缓存校验字段。

## 2. 代理接入与文档

- [x] 2.1 接入 `rewrite` 配置校验和代理调用，运行 `rtk go test ./internal/gateway` 覆盖默认关闭、非法配置、上游 `identity` 请求和不同服务的独立行为。
- [x] 2.2 验证改写后资源和接口请求的授权、拒绝和凭据隔离，运行 `rtk go test ./internal/gateway` 确认未配置的根路径不会按来源页面转发。
- [x] 2.3 更新接入说明及 `docs/design.md`、`docs/protocol.md`，对照 `docs/openapi.yaml` 核对授权路径、配置示例、改写范围及回退步骤。

## 3. 真实应用验收

- [x] 3.1 在子路径验证真实应用的首页、深层刷新、资源、导航、表单和接口。记录浏览器请求及授权结果，若需显式接口映射则验证路径冲突和越权访问。
- [x] 3.2 运行 `rtk go test ./...` 和 `rtk openspec validate add-web-app-compatibility --strict`，确认整体回归和变更校验通过。

验收使用 `tests/datasette.mjs`、Datasette 0.65.7 和 Chromium。独立配置通过首页导航、深层刷新、静态资源、筛选表单和 JSON 请求检查。集成配置额外验证加密登录 Cookie、退出表单、授权请求 ID 和凭据失效后的 401。
