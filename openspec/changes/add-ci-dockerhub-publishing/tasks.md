## 1. CI 和容器发布

- [x] 1.1 配置仅由 PR 触发的 Go 检查和独立的 Docker Hub 发布工作流。
- [x] 1.2 实现双架构构建和最小运行镜像，限制构建上下文。
- [x] 1.3 在英文 README 中记录触发矩阵、凭据和配置挂载方式。

## 2. Validation

- [x] 2.1 运行 `actionlint`，验证 PR、手动运行、分支、删除事件和版本标签的发布策略。
- [x] 2.2 执行格式检查、`go mod verify`、`go vet ./...`、`go test -race ./...` 和 Go 构建。
- [x] 2.3 用 Buildx 构建两种架构并在本机运行镜像，验证只读配置和 `/healthz`。
- [x] 2.4 运行 `openspec validate --all --strict --no-interactive`。
