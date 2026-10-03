# 第二轮：旧名零残留清理

日期：2026-09-03
（第一轮改名契约已随本轮清理一并删除，本文件是唯一真源。）

## 决定的变更

用户明确要求：**`cursorhub` / `cursor-byok` 等旧项目名不得出现在任何地方，且不需要考虑
历史数据迁移与历史用户切换。**

这推翻了第一轮的核心设计。第一轮为「存量用户平滑升级」写了大量 legacy-accept /
legacy-migrate 代码，那些代码本身就是旧名的载体。本轮要把它们**整段删除**，而不是改名。

已核实的前提（所以删除是安全的）：
- 本机数据目录已经是 `~/.vibeone`（4GB 真实数据），`~/.cursorhub` 已不存在；
- GitHub 仓库 `jiji262/vibeone` 是**私有**且**零 release**，没有任何存量客户端在自动更新。

---

## 1. 必须删除的兼容机制（不是改名，是删掉）

| 位置 | 删除内容 |
|---|---|
| `internal/appdata` | 整套 legacy 数据目录迁移：`legacyRootDirs()`、`migrateLegacyAssistantHome`、`copyLegacyTree`/`copyLegacyFile`、`renameAssistantDirectoryNoReplace` 及其三个平台实现、相关测试。`EnsureAssistantHome` 只保留「建目录 + 权限加固」 |
| `internal/appdata/usage_ipc_windows.go` | `legacyUsageIPCPipePrefix` 与 `LegacyUsageIPCPipeName()`；`internal/usage/agent` 侧的旧管道回退拨号 |
| `internal/certs` | `LegacyCASubjectCommonNames`、`AllCASubjectCommonNames()` |
| `internal/cursor` | darwin/windows 的双 CN 枚举，回到单 CN 查询 |
| `internal/usage/agent` | `legacyMacLaunchAgentLabels`、`legacyWindowsTaskNames`、整个 legacy 注册清扫（含 marker 文件）、legacy leader mutex 探测、legacy producer 状态文件改名 |
| `internal/usage/otel` | `LegacyTokenHeaders`、`fanoutLegacyTokenHeaders`、`LegacyFanoutHopHeader`、`Legacy*Attribute`、`legacySourceTokenDomain`、`DeriveLegacySourceTokens`、`LegacySourceTokens` 字段与其认证分支、`LegacySourceTokensIfPresent` |
| `internal/usage/overlay` | `legacyUsageTokenHeader`、`legacyCASClaimPrefix` 与旧 claim 探测、`Options.LegacySourceTokens`/`sourceTokenVariants`、头名×token 交叉积（回到单一取值） |
| `internal/usage/realtime` / `store` / `runtime` | `legacyCaptureSchema`、`legacyFanoutSchema`、`legacyExporterSnapshotCatalogSchema`、`LegacyEvidenceMediaType`、旧 evidence magic 接受分支、旧属性名回退 |
| `internal/backend/server/config` | `legacyTierAliasPrefixes`、`legacyRelayPlaceholderKeys` 及所有调用点的旧值接受 |
| `internal/clients` | 「删除旧品牌 `[model_providers.*]` 块」的专门逻辑（如果只为旧名存在） |
| `internal/license` | `legacySealSalts` 与旧 salt 校验/重封装 |
| `internal/app` / `internal/backend` | `CURSORHUB_*` 环境变量回退读取 |
| `internal/updater` | darwin 脚本里 `CursorHub.app` → `VibeOne.app` 的改名分支 |
| `build/darwin/Taskfile.yml` | `Contents/MacOS/CursorHub` 兼容 symlink |
| `build/windows/nsis/project.nsi` | 旧安装清扫（`LEGACY_UNINST_KEY`、旧快捷方式删除、旧 INSTDIR 清理） |
| `build/linux/nfpm/nfpm.yaml` | `replaces/conflicts/provides: [CursorHub]` |
| `build/dmg-extras/提示损坏？点我.command` | `/Applications/CursorHub.app` 探测分支 |
| `internal/usage/pricing` | `LegacyCatalogAssetName`/`LegacySignatureAssetName` 及其回退、仓库段白名单里的 `cursorhub` |
| `.github/workflows/release-usage-catalog.yml` | 旧资产名双发、`secrets.CURSORHUB_*` 回退 |
| `frontend/src/state/theme.js` | `LEGACY_STORAGE_KEY = "cursorhub.theme"` 及其迁移 |

同时删掉所有**只为钉住上述兼容行为**而存在的测试。

## 2. 必须改值的持久标识符（不再保留旧值）

| 标识符 | 新值 |
|---|---|
| `internal/usage/collector/legacy` 的 `SourceID` | `vibeone-legacy`（前端 `SCAN_SOURCES` / `SOURCE_LABELS`、`internal/bridge`、`internal/usage/agent/health.go` 同步） |
| `internal/usage/pricing/trust.go` 签名 key id | `vibeone-pricing-2026-current` / `-next`（workflow 的 case 分支同步） |
| `internal/license/keys.go` `defaultAPIBase` | `https://dy.navs.dpdns.org/api/v1/vibeone` |
| `internal/license/keys.go` `defaultRenewalURL` | `https://dy.navs.dpdns.org/p/vibeone` |
| `internal/license/keys.go` `KeyPrefix` | `VBON` |

⚠️ 最后三项**依赖外部 License Hub 服务**：服务端必须先上线 `/api/v1/vibeone` 路由、
`/p/vibeone` 页面，并按 `VBON` 前缀签发激活码，否则激活功能不可用。这一条要在交付说明里点名。

## 3. 必须保留、不算旧名的东西

| 保留 | 为什么 |
|---|---|
| `proto/**`、`gen/**` 里的 `byok` / `Byok` / `byok_disabled`（Cursor 协议字段） | 这是 **Cursor 官方 protobuf 的字段名**（BYOK = bring your own key，行业通用词），是线上协议契约，改了直接协议不兼容 |
| `internal/cursor`、`cursor.sh`、`Cursor` 客户端相关命名、`go.mod` 的 `module cursor` | 指第三方产品 Cursor 本身，不是旧项目名 |
| `internal/certs` 的 `legacySharedCASHA256s` / `legacySharedCASHA1s` 十六进制指纹与强制轮换逻辑 | 这是「私钥泄露过的根证书必须被识别并轮换」的**安全机制**，与改名无关。只把注释里的旧名措辞改成中性表述（例如「上游内置的 whistle CA」「本项目早期自签的根证书」），逻辑一行不动 |

## 4. LICENSE

2026-09-03 用户决定**直接删除 `LICENSE` 文件**（我已说明 MIT 要求分发时保留版权与许可
声明，用户重申后执行）。仓库当前私有且零 release，尚未对外分发过。若日后要公开分发，
许可与署名需要由用户重新决定。代码与打包链路都不引用该文件，删除无技术影响。

## 5. 文档处理

`docs/**` 里凡提到旧项目名、上游仓库名、旧值兼容方案的段落一律改写或删除：
- `docs/superpowers/handoff/2026-08-19-upstream-sync.md`、
  `docs/superpowers/specs/2026-08-19-competitive-landscape.md`：把上游仓库名改成中性表述
  （「上游仓库」），保留安全事实（泄露指纹、轮换结论），删掉品牌名。
- `docs/superpowers/specs/2026-08-09-product-rename.md`：整篇是旧名改名调研，已无价值，**删除文件**。
- 第一轮改名契约：整篇以旧名为主题，本轮完成后**已删除**，本文件取而代之。
- 其余 plan/spec 里引用旧常量值的行：改成新值或删除该行。

## 6. 验收标准

```bash
grep -rIn --exclude-dir=node_modules --exclude-dir=.git --exclude-dir=dist \
  --exclude-dir=gen --exclude-dir=proto --exclude=2026-09-03-purge-legacy-names.md \
  -i 'cursorhub\|cursor-byok\|byok\|CRHB' .
```
输出必须为空（本文件自身是唯一允许出现这些词的地方，已在命令里排除）。`gen/` 与 `proto/` 只允许出现 Cursor 协议自带的 `byok`。
插画资源已由 `byok.png` 改名为 `own-key.png`（`frontend/src/assets/illustrations/`、
`design_handoff_vibeone_atrium/assets/`，引用点在 `Guide.vue` 与设计稿 HTML）。

```bash
go build ./... && go test ./...
GOOS=linux   go build ./internal/usage/... ./internal/cursor/ ./internal/certs/
GOOS=windows go build ./internal/cursor/ ./internal/certs/
cd frontend && npm run build && npm test
git diff --check
```
