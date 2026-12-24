# 参与 VibeOne

感谢你参与改进 VibeOne。提交前请确认你有权分享代码、图片、示例和数据，并保留原始许可与署名。项目自有代码采用 [MIT](LICENSE)。第三方资源请同时注明来源和适用许可。

## 开发与验证

环境与首次构建见[开发说明](README.md#开发)。使用 Node.js 24、Yarn 1.22.22 和锁文件安装依赖。CI 使用的完整工具版本见[构建环境](.github/actions/setup-desktop/action.yml)。Python 脚本只使用标准库，建议 Python 3.11 或更新版本。

```bash
task common:build:frontend
go mod tidy -diff
go build ./...
go test ./...
GOOS=linux go build ./internal/usage/... ./internal/cursor/ ./internal/certs/
GOOS=windows go build ./internal/cursor/ ./internal/certs/
(cd frontend && npm run build && npm test)
(cd cursor-tab-server && go test ./...)
python3 scripts/third-party-licenses.py
git diff --check
git archive HEAD | python3 scripts/check-source.py
```

最后一条只检查已提交的源码归档。CI 和桌面打包会先解包同一份提交的源码归档，再从空目录构建。准备发布时请检查待发布提交本身。不要将本地开发目录或旧仓库的提交历史直接作为发布材料。

- 修改共享逻辑时请添加能复现问题的测试。使用合成数据与临时目录。测试不得读写个人应用配置、注册后台服务或更改真实证书信任。
- 维护渠道配置时，以 Providers 为写入来源，同步检查前端和 Go 的派生模型。请保持应用更新由用户触发。
- 修改界面文案后同步英语、日语、俄语，再构建前端生成中文与词条目录。涉及网络请求、配置写入和清理时，同步修改指南及中英文说明。
- 构建只使用 `proto/agent_v1.proto` 和 `proto/aiserver_v1.proto`。修改后用 `task common:generate:proto` 更新 `gen/`，保留兼容字段。勿提交第三方安装文件、扩展快照、抓包、个人日志或真实凭据。
- 依赖变动时核对运行库、图标、字体与数据许可，更新[第三方声明](THIRD_PARTY_NOTICES.md)及许可汇编。构建工具与应用依赖分开维护。
- PR 请简述使用场景、改变的行为和验证结果。界面截图使用示例数据。涉及安全或隐私时请先查看[安全反馈](SECURITY.md)。

## 维护者发布步骤

1. 同步 `build/config.yml`、平台版本资源和 `release-notes.md`，确认 CI 在目标提交上通过。更新清单固定使用 `jiji262/vibeone`。分叉发行前请检查更新地址和价格表信任设置。
2. 在受保护的 `main` 上确认提交和已有的 `vX.Y.Z` 标签指向同一提交。建议给 `application-release` 环境设置审批人。手动运行 **Create VibeOne release draft**。工作流不会创建标签，也不会自动发布或替换同名发布。
3. 需要本地复核时，在 macOS 运行 `task release:prepare:desktop`，在 Linux x64 运行 `task release:prepare:linux`。把四份归档放进同一 `bin/release/X.Y.Z/`，在项目根目录运行 `task release:bundle` 生成并核对 `update.json` 和 `SHA256SUMS`。这些本地任务不会上传附件。
4. 检查草稿中的版本、说明、四份归档、清单、校验值和升级路径，完成目标平台实机验证后再由维护者决定发布。精选用量价格表使用[单独的签名流程](docs/release/usage-price-catalog.md)，不向常规构建提供签名密钥。
