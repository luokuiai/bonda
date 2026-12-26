# Tasks

## 1. 工具 Cookie 隔离

- [x] 1.1 校验工具 Cookie 名单，在授权后按服务、身份和登录封装与恢复 Cookie，处理来源、续期及删除。
- [x] 1.2 覆盖混合 Cookie、篡改、身份切换、密钥轮换、跨副本和过期场景，运行 `rtk go test ./internal/gateway -run TestUpstream`。

## 2. 网关接入与联调

- [x] 2.1 接入 `passthrough` 配置、共享密钥、授权结果与代理钩子，并支持 `auth_proxy` 可信租户头。
- [x] 2.2 更新配置示例和联调文档，检查 `docs/protocol.md` 与 `docs/openapi.yaml` 的授权及会话约定。
- [x] 2.3 验证原生登录、授权拒绝和重建会话，运行 `rtk go test ./...`。
- [x] 2.4 运行 `rtk openspec validate add-upstream-authentication --strict` 校验变更。
