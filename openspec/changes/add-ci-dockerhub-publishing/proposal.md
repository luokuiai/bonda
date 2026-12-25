# Proposal

## Why

合并前需要验证网关代码和容器构建。合并后需要区分开发、热修复和正式版本，避免测试构建覆盖 Docker Hub 上的发布标签。

## What Changes

- 在 GitHub 托管的 Linux 运行器上执行 Go 检查，并在发布前重新检查触发推送的提交。
- 构建 Linux AMD64 和 ARM64 镜像。仅允许指定分支和正式版本标签推送到 Docker Hub。
- 在英文 README 中说明触发条件、凭据和运行时配置。

## Capabilities

### New Capabilities

- `container-delivery` 定义 CI、镜像构建、发布条件和凭据边界。

### Modified Capabilities

无。

## Impact

涉及 GitHub Actions、Docker 构建文件和 README。仓库维护者配置 Docker Hub 凭据。不更改网关协议、路由或部署环境。
