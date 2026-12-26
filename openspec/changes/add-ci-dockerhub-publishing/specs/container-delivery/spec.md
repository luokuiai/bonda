## ADDED Requirements

### Requirement: Go 持续集成

系统 SHALL 在 GitHub 托管运行器上使用 `go.mod` 指定的 Go 版本检查格式、模块完整性、静态分析、竞态测试和可执行文件构建。

#### Scenario: 检查合并请求

- **WHEN** PR 目标为 `main`、`develop` 或 `hotfix-*`
- **THEN** 运行 Go 检查，后两类目标同时独立构建双架构镜像

#### Scenario: 推送或手动运行直接构建镜像

- **WHEN** 合并到 `develop`、推送到 `hotfix-*`、推送 `v*` 标签或手动触发镜像工作流
- **THEN** 直接执行镜像任务，不触发或等待 Go CI

### Requirement: 发布边界

系统 SHALL 仅在指定分支或正式标签的非删除推送时登录 Docker Hub，并发布 `linux/amd64` 和 `linux/arm64` 镜像。

#### Scenario: 发布集成镜像

- **WHEN** 推送到 `develop` 或 `hotfix-*`
- **THEN** 分别只发布 `dev` 或 `hotfix`

#### Scenario: 发布正式版本

- **WHEN** 推送正式版本标签 `v1.2.3`
- **THEN** 同一镜像发布为 `1.2.3`、`1.2` 和 `latest`

#### Scenario: 仅验证构建

- **WHEN** PR 或手动运行触发镜像构建
- **THEN** 不登录 Docker Hub，不向构建传递发布凭据，不推送镜像

#### Scenario: 不允许发布的引用

- **WHEN** 直接推送 `main`、普通功能分支、非正式版本标签或删除分支及标签
- **THEN** 不登录 Docker Hub，不发布镜像

#### Scenario: 发布凭据不可用

- **WHEN** Docker Hub 发布凭据缺失或登录被拒绝
- **THEN** 发布任务失败，不尝试匿名推送

### Requirement: 容器运行

镜像 SHALL 包含 HTTPS 所需的 CA 证书，以非特权用户运行，并排除本地配置和凭据。

#### Scenario: 运行网关

- **WHEN** 以只读方式挂载可读的有效配置并通过 `-config` 指定路径
- **THEN** 网关在容器端口 `8080` 提供服务，`GET /healthz` 返回 `204`
