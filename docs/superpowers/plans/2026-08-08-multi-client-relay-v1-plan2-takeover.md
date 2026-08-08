# 多客户端接入 V1 — Plan 2/5:客户端接管引擎(快照/备份/原子写/Apply/Restore/漂移检测)+ codexauth 凭据持有者

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 新包 `internal/clients` 实现表驱动的客户端配置接管引擎:首次接管前捕获原始快照(残留态自动清洗)、每次写盘前备份、全部原子写、Codex 双文件失败回滚、非法 JSON 拒写;提供 Apply / Restore / Detect(漂移检测)/ ImportExisting(现有配置收录)四个能力;同期落地新包 `internal/codexauth` 作为本机 Codex 凭据的唯一权威持有者(只读),与接管引擎的写方/快照方在同一计划内闭环;最终以六个 `ProxyService` 方法暴露给前端、接入 StartProxy/StopProxy/ShutdownForQuit 生命周期。

**Architecture:** 引擎移植自外部配置管理工具的写盘设计(研究报告:`.superpowers/research/plan234/` 下的接管机制调研):Claude 只合并 `~/.claude/settings.json` 的 `env` 段(8 键白名单删除 + 7 键写入,其余顶层键与用户 env 变量原样保留);Codex 写 `~/.codex/auth.json` + `config.toml` 双文件(先 auth 后 config,config 失败按原始字节回滚 auth),`config.toml` 为固定字符串模板、`wire_api="responses"` 恒定。原始快照存 `~/.cursorhub/clients/original/`(manifest 按客户端幂等,`existed=false` 是有意义状态,恢复时据此删除文件),写前备份存 `~/.cursorhub/clients/backups/`(尽力而为,失败不阻塞)。写入客户端的模型名全部是稳定别名(`serverconfig.TierAlias`)+ 占位 key(`serverconfig.RelayPlaceholderKey`,兼作「被本应用接管」的识别标记)。漂移检测为逐受管字段比对,不做整文件 hash,用户自有配置变化不算漂移。服务方法落 `internal/client`,`internal/bridge/proxy.go` 一行转发。

**Tech Stack:** Go 1.25(模块名 `cursor`)、标准库(encoding/json、os、path/filepath)、既有 `cursor/internal/appdata`、`cursor/internal/logger`、`cursor/internal/backend/server/config`。**不引入 TOML 库**(生成用字符串模板,读取用逐行扫描,对齐外部配置管理工具的"保留用户手改"不变量)。无新增第三方依赖。

**Roadmap 位置:** 本计划是 V1 计划系列第 2 份(spec:`docs/superpowers/specs/2026-08-08-multi-client-relay-design.md`;Plan 1 服务端基座已合入,9 个 commit)。Plan 3(responses↔chat 转换 + Claude 三个联动开关)与 Plan 5(前端/托盘/i18n/wails bindings 生成)在本计划落地后另行编写。Plan 4 编号归本机账号渠道后端(credentialSource 全链路 + 私有端点接入),排在 Plan 3 之后、Plan 5 之前;其凭据依赖本计划交付的 `internal/codexauth`。

## Global Constraints

- **本计划不做**:responses↔chat 转换、Claude 生态三个联动开关(`ClientIntegrationsConfig` 本计划只透传不消费)、任何前端改动(含 `wails3 generate bindings`,生成物在 frontend 目录,留给 Plan 5)、托盘改动。
- 客户端 ID 固定:`serverconfig.ClientClaudeCode`("claude-code")、`serverconfig.ClientCodex`("codex")。占位 key:`serverconfig.RelayPlaceholderKey`("cursorhub-relay")。别名:`serverconfig.TierAlias(tier)`("cursorhub-" 前缀)。
- 写用户主目录文件的顺序铁律:**先快照(幂等)→ 再备份 → 原子写 → 失败回滚**;live 文件非法 JSON 时拒绝写入绝不覆盖(严格读取路径);探测/收录路径用宽松读取(任何失败降级为空值,不报错)。
- **manifest 损坏的分层降级铁律**(防止单点损坏拖垮整条链路):写路径(`CaptureOriginal`/`Restore`)保护性拒绝,且错误信息必须给出手工出路(manifest 路径 + 备份目录路径);只读探测路径(`Detect`/`ListClientStates`)降级为状态位 `SnapshotBroken`,绝不整页报错;停机路径(StopProxy/ShutdownForQuit)恢复失败一律不阻断停机流程,错误并入 lastError/finalErr。
- 所有测试必须用 `t.Setenv("HOME", t.TempDir())` 落在临时目录(仓库既有先例 `internal/appdata/migrate_test.go`),**绝不触碰真实 `~/.claude`、`~/.codex`、`~/.cursorhub`**。
- `Config.Providers` 是权威状态、`ModelAdapters` 是派生投影铁律不变;本计划不改配置 schema,只读 `Config.Clients` / `Config.RelayListenAddr`。
- 注释用简体中文(解释"为什么");错误信息中文;函数 ≤50 行;文件 ≤300 行;嵌套 ≤3;gofmt 干净(commit 前跑 `gofmt -l internal/` 确认无输出)。
- Commit 规范:`<type>(scope): <中文摘要>`,**不加** Co-Authored-By / Generated-with 尾注;身份 `jiji262 <168751+jiji262@users.noreply.github.com>`(repo-local 已配置)。
- 每个任务收尾跑 `go build ./... && go test ./...`,全绿才 commit;验证基线含 `git diff --check`。
- **(甲)Codex 接管快照 = 整份 auth.json 原样字节保留**:tokens 段(id_token/access_token/refresh_token/account_id)、last_refresh、auth_mode 一律不得裁剪;唯一允许的改动是残留清洗时剥除等于占位 key 的 `OPENAI_API_KEY`。快照与所有客户端文件写入权限 0600(`atomicWrite` 已保证)。
- **(乙)快照路径与文件名写死**:`~/.cursorhub/clients/original/codex-auth.json`;`internal/codexauth`(本计划 Task 6)是该快照的唯一权威读取方,接管引擎自身不解析 JWT、不用 token 发任何请求。
- **(丙)codexauth V1 只读不刷新**:不轮换 refresh token(会与 Codex CLI 互相踢下线)、不做『JWT 未过期即有效』的预判(实测存在未过期但服务端已作废),仅在上游返回 401 token_invalidated 时经 `MarkInvalid` 置状态并引导用户重跑 `codex login`。

---

### Task 1: internal/clients 基础设施(路径表 / 原子写 / 备份 / 宽松读取)

**Files:**
- Create: `internal/clients/paths.go`
- Create: `internal/clients/fsutil.go`
- Create: `internal/clients/liveread.go`
- Test: `internal/clients/infra_test.go`

**Interfaces:**
- Consumes: `cursor/internal/appdata.RootDir()`(paths.go:18,每次调用重新解析 HOME)、`cursor/internal/logger.Errorf`、`serverconfig.RelayPlaceholderKey / ClientClaudeCode / ClientCodex`。
- Produces(后续任务依赖的确切签名):
  - `type managedFile struct { tag string; snapshotName string; path func() (string, error) }`
  - `func clientFiles(clientID string) []managedFile`(未知客户端返回 nil)
  - `func clientDirPath(clientID string) (string, error)` / `claudeSettingsPath()` / `codexAuthPath()` / `codexConfigPath() (string, error)`
  - `func originalDirPath() string` / `backupsDirPath() string` / `manifestPath() string`
  - `func atomicWrite(path string, data []byte) error`(rename 是最后一步,之前任何失败不触碰目标文件)
  - `func backupFile(path string, tag string)`(尽力而为,失败仅日志)
  - `func encodeJSONFile(value any) ([]byte, error)`(2 空格缩进、不转义 HTML、末尾换行、map 键自动字母序)
  - `var claudeManagedEnvKeys []string`(8 键白名单)
  - `func readJSONObjectLoose(path string) map[string]any` / `claudeLiveEnvLoose()` / `codexLiveAuthLoose() map[string]any`
  - `func liveIsManaged(clientID string) bool` / `func isLocalhost(rawURL string) bool`

- [ ] **Step 1: 写失败测试**

`internal/clients/infra_test.go`:

```go
package clients

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	serverconfig "cursor/internal/backend/server/config"
)

// setTempHome 把 HOME 指向临时目录,保证测试绝不触碰真实 ~/.claude、~/.cursorhub。
func setTempHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	return home
}

// writeFileT 建目录并写文件的测试辅助。
func writeFileT(t *testing.T, path string, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("建目录失败: %v", err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("写文件失败: %v", err)
	}
}

func TestPathsFollowHome(t *testing.T) {
	home := setTempHome(t)
	path, err := claudeSettingsPath()
	if err != nil {
		t.Fatalf("claudeSettingsPath: %v", err)
	}
	if path != filepath.Join(home, ".claude", "settings.json") {
		t.Fatalf("claude 路径 = %q", path)
	}
	authPath, err := codexAuthPath()
	if err != nil || authPath != filepath.Join(home, ".codex", "auth.json") {
		t.Fatalf("codex auth 路径 = %q err=%v", authPath, err)
	}
	wantPrefix := filepath.Join(home, ".cursorhub", "clients")
	if !strings.HasPrefix(originalDirPath(), wantPrefix) || !strings.HasPrefix(backupsDirPath(), wantPrefix) {
		t.Fatalf("快照/备份目录未落在 %s: %q %q", wantPrefix, originalDirPath(), backupsDirPath())
	}
	if len(clientFiles(serverconfig.ClientCodex)) != 2 || len(clientFiles(serverconfig.ClientClaudeCode)) != 1 {
		t.Fatal("clientFiles 表内容不对")
	}
	if clientFiles("grok") != nil {
		t.Fatal("未知客户端应返回 nil")
	}
}

func TestAtomicWriteDoesNotTouchTargetOnFailure(t *testing.T) {
	home := setTempHome(t)
	// 目标是目录时 rename 必然失败,借此验证失败语义与临时文件清理。
	target := filepath.Join(home, "dir-target")
	if err := os.MkdirAll(target, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := atomicWrite(target, []byte("x")); err == nil {
		t.Fatal("对目录写入应失败")
	}
	entries, _ := os.ReadDir(home)
	for _, entry := range entries {
		if strings.Contains(entry.Name(), ".tmp.") {
			t.Fatalf("残留临时文件 %s", entry.Name())
		}
	}
}

func TestBackupFileBestEffort(t *testing.T) {
	home := setTempHome(t)
	source := filepath.Join(home, ".claude", "settings.json")
	writeFileT(t, source, `{"a":1}`)
	backupFile(source, "claude-settings")
	entries, err := os.ReadDir(backupsDirPath())
	if err != nil || len(entries) != 1 {
		t.Fatalf("应产生 1 份备份: err=%v n=%d", err, len(entries))
	}
	name := entries[0].Name()
	if !strings.HasPrefix(name, "claude-settings-") || !strings.HasSuffix(name, ".bak") {
		t.Fatalf("备份名不合规: %q", name)
	}
	// 源文件不存在时不产生备份、不 panic
	backupFile(filepath.Join(home, "nope.json"), "claude-settings")
	entries, _ = os.ReadDir(backupsDirPath())
	if len(entries) != 1 {
		t.Fatal("不存在的源不应产生备份")
	}
}

func TestLiveIsManaged(t *testing.T) {
	setTempHome(t)
	if liveIsManaged(serverconfig.ClientClaudeCode) {
		t.Fatal("无文件不应判定为接管")
	}
	path, _ := claudeSettingsPath()
	writeFileT(t, path, `{"env":{"ANTHROPIC_AUTH_TOKEN":"cursorhub-relay"}}`)
	if !liveIsManaged(serverconfig.ClientClaudeCode) {
		t.Fatal("占位 key 应判定为接管")
	}
	writeFileT(t, path, `not json`)
	if liveIsManaged(serverconfig.ClientClaudeCode) {
		t.Fatal("非法 JSON 宽松读取应返回未接管")
	}
	authPath, _ := codexAuthPath()
	writeFileT(t, authPath, `{"OPENAI_API_KEY":"cursorhub-relay"}`)
	if !liveIsManaged(serverconfig.ClientCodex) {
		t.Fatal("codex 占位 key 应判定为接管")
	}
	if !isLocalhost("HTTP://127.0.0.1:18081/claude") || !isLocalhost("http://[::1]:9/x") || isLocalhost("https://relay.example") {
		t.Fatal("isLocalhost 判定不对")
	}
}
```

- [ ] **Step 2: 跑测试确认失败**

Run: `go test ./internal/clients/ -v`
Expected: 编译失败(包不存在 / `claudeSettingsPath` 未定义)。

- [ ] **Step 3: 实现 paths.go**

```go
// Package clients 实现 CLI 客户端(Claude Code / Codex)配置文件的接管引擎:
// 原始快照、写前备份、原子写、失败回滚、漂移检测。写盘设计移植自外部配置管理工具,
// 核心不变量是「最小侵入、绝不吞掉用户手改的内容」。
package clients

import (
	"fmt"
	"os"
	"path/filepath"

	"cursor/internal/appdata"
	serverconfig "cursor/internal/backend/server/config"
)

// homeDir 每次调用都重新解析,保证测试用 t.Setenv("HOME", ...) 能生效。
func homeDir() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("获取用户主目录失败: %w", err)
	}
	return home, nil
}

func claudeDirPath() (string, error) {
	home, err := homeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".claude"), nil
}

func claudeSettingsPath() (string, error) {
	dir, err := claudeDirPath()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "settings.json"), nil
}

func codexDirPath() (string, error) {
	home, err := homeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".codex"), nil
}

func codexAuthPath() (string, error) {
	dir, err := codexDirPath()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "auth.json"), nil
}

func codexConfigPath() (string, error) {
	dir, err := codexDirPath()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "config.toml"), nil
}

func clientDirPath(clientID string) (string, error) {
	switch clientID {
	case serverconfig.ClientClaudeCode:
		return claudeDirPath()
	case serverconfig.ClientCodex:
		return codexDirPath()
	default:
		return "", fmt.Errorf("未知客户端 %s", clientID)
	}
}

// originalDirPath / backupsDirPath 挂在应用数据目录下,跟随 appdata 目录迁移。
func originalDirPath() string {
	return filepath.Join(appdata.RootDir(), "clients", "original")
}

func backupsDirPath() string {
	return filepath.Join(appdata.RootDir(), "clients", "backups")
}

func manifestPath() string {
	return filepath.Join(originalDirPath(), "manifest.json")
}

// managedFile 描述一个被接管的客户端配置文件。
type managedFile struct {
	// tag 是备份文件名前缀;snapshotName 是原始快照文件名。
	tag          string
	snapshotName string
	path         func() (string, error)
}

// clientFiles 是接管引擎的表驱动核心:每客户端一组受管文件,顺序即写入/恢复顺序。
func clientFiles(clientID string) []managedFile {
	switch clientID {
	case serverconfig.ClientClaudeCode:
		return []managedFile{
			{tag: "claude-settings", snapshotName: "claude-settings.json", path: claudeSettingsPath},
		}
	case serverconfig.ClientCodex:
		return []managedFile{
			{tag: "codex-auth", snapshotName: "codex-auth.json", path: codexAuthPath},
			{tag: "codex-config", snapshotName: "codex-config.toml", path: codexConfigPath},
		}
	default:
		return nil
	}
}
```

- [ ] **Step 4: 实现 fsutil.go**

```go
package clients

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"cursor/internal/logger"
)

// atomicWrite 同目录临时文件 + rename 原子替换。失败语义:rename 是最后一步,
// 之前任何环节失败都不会触碰目标文件——双文件回滚逻辑依赖这一保证。
// Go 的 os.Rename 在 Windows 上自带 replace-existing 语义,无需先删目标。
func atomicWrite(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("创建目录 %s 失败: %w", dir, err)
	}
	tmp := filepath.Join(dir, fmt.Sprintf("%s.tmp.%d", filepath.Base(path), time.Now().UnixNano()))
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return fmt.Errorf("写入临时文件失败: %w", err)
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("原子替换 %s 失败: %w", path, err)
	}
	return nil
}

// backupFile 写盘前把现有文件拷进备份目录。尽力而为:备份失败只记日志,
// 绝不阻塞主写入流程(少一份历史记录不影响正确性)。
func backupFile(path string, tag string) {
	data, err := os.ReadFile(path)
	if err != nil {
		return // 文件不存在(首次写入)或读不了,都无备份可做
	}
	dir := backupsDirPath()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		logger.Errorf("创建备份目录失败 dir=%s err=%v", dir, err)
		return
	}
	dest := filepath.Join(dir, fmt.Sprintf("%s-%d.bak", tag, time.Now().UnixNano()))
	if err := os.WriteFile(dest, data, 0o600); err != nil {
		logger.Errorf("备份 %s 失败 err=%v", path, err)
	}
}

// encodeJSONFile 统一 JSON 落盘编码:两空格缩进、不转义 HTML(base_url 常含 &)、
// 末尾换行。map 键由标准库自动按字母序输出,同样内容永远产出字节一致的文件。
func encodeJSONFile(value any) ([]byte, error) {
	var buffer bytes.Buffer
	encoder := json.NewEncoder(&buffer)
	encoder.SetEscapeHTML(false)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(value); err != nil {
		return nil, fmt.Errorf("序列化 JSON 失败: %w", err)
	}
	return buffer.Bytes(), nil
}
```

- [ ] **Step 5: 实现 liveread.go**

```go
package clients

import (
	"bytes"
	"encoding/json"
	"os"
	"strings"

	serverconfig "cursor/internal/backend/server/config"
)

// claudeManagedEnvKeys 是接管期间由本应用拥有的 env 键白名单(对齐外部配置管理工具的 8 键清单)。
// 清洗/漂移判断只针对这 8 个键——白名单删除而非白名单保留,
// 用户自己的 env 变量(如 API_TIMEOUT_MS)一律原样保留。
var claudeManagedEnvKeys = []string{
	"ANTHROPIC_BASE_URL",
	"ANTHROPIC_AUTH_TOKEN",
	"ANTHROPIC_API_KEY",
	"ANTHROPIC_MODEL",
	"ANTHROPIC_DEFAULT_HAIKU_MODEL",
	"ANTHROPIC_DEFAULT_SONNET_MODEL",
	"ANTHROPIC_DEFAULT_OPUS_MODEL",
	"ANTHROPIC_DEFAULT_FABLE_MODEL",
}

// readJSONObjectLoose 尽力读取 JSON 对象:任何失败都返回空 map。
// 只用于探测/收录类只读路径;写盘路径必须用严格版本(解析失败即中止)。
func readJSONObjectLoose(path string) map[string]any {
	data, err := os.ReadFile(path)
	if err != nil || len(bytes.TrimSpace(data)) == 0 {
		return map[string]any{}
	}
	var value any
	if err := json.Unmarshal(data, &value); err != nil {
		return map[string]any{}
	}
	object, ok := value.(map[string]any)
	if !ok {
		return map[string]any{}
	}
	return object
}

func claudeLiveEnvLoose() map[string]any {
	path, err := claudeSettingsPath()
	if err != nil {
		return map[string]any{}
	}
	env, _ := readJSONObjectLoose(path)["env"].(map[string]any)
	if env == nil {
		return map[string]any{}
	}
	return env
}

func codexLiveAuthLoose() map[string]any {
	path, err := codexAuthPath()
	if err != nil {
		return map[string]any{}
	}
	return readJSONObjectLoose(path)
}

// liveIsManaged 判断客户端 live 配置当前是否由本应用接管:占位 key 命中即算。
// 占位 key 是刻意设计的可靠标记——真实密钥永不落进客户端文件。
func liveIsManaged(clientID string) bool {
	switch clientID {
	case serverconfig.ClientClaudeCode:
		env := claudeLiveEnvLoose()
		token, _ := env["ANTHROPIC_AUTH_TOKEN"].(string)
		apiKey, _ := env["ANTHROPIC_API_KEY"].(string)
		return token == serverconfig.RelayPlaceholderKey || apiKey == serverconfig.RelayPlaceholderKey
	case serverconfig.ClientCodex:
		key, _ := codexLiveAuthLoose()["OPENAI_API_KEY"].(string)
		return key == serverconfig.RelayPlaceholderKey
	default:
		return false
	}
}

// isLocalhost 宽松子串匹配回环地址(对齐外部配置管理工具的判定):
// 刻意宽松以命中各种写法,误伤"域名恰含这些子串"的概率可接受。
func isLocalhost(rawURL string) bool {
	lowered := strings.ToLower(strings.TrimSpace(rawURL))
	return strings.Contains(lowered, "127.0.0.1") ||
		strings.Contains(lowered, "localhost") ||
		strings.Contains(lowered, "[::1]")
}
```

- [ ] **Step 6: 跑测试确认通过**

Run: `go test ./internal/clients/ -v`
Expected: 4 个测试 PASS。

- [ ] **Step 7: 全量验证 + Commit**

```bash
go build ./... && go test ./... && gofmt -l internal/clients/
git add internal/clients/
git commit -m "feat(clients): 客户端接管基础设施(路径表/原子写/备份)"
```

---

### Task 2: 原始快照引擎(幂等捕获 / 残留清洗 / 恢复与回滚)

**Files:**
- Create: `internal/clients/snapshot.go`
- Test: `internal/clients/snapshot_test.go`

**Interfaces:**
- Consumes: Task 1 全部(`clientFiles`、`atomicWrite`、`backupFile`、`encodeJSONFile`、`liveIsManaged`、`claudeManagedEnvKeys`、路径函数)。
- Produces(Task 4/6/7/8 依赖):
  - `func CaptureOriginal(clientID string) error`(幂等,同客户端只捕获一次永不覆盖)
  - `func SnapshotInfo(clientID string) (captured bool, capturedAtMillis int64, err error)`
  - `func Restore(clientID string) error`(恢复前无条件备份当前 live;codex config 恢复失败回滚 auth)
  - `func rollbackFile(path string, previous []byte, existed bool)`(Task 4 的 applyCodex 复用)
  - 内部 manifest 形态:`{"version":1,"clients":{"claude-code":{"capturedAt":<毫秒>,"files":{"claude-settings.json":{"existed":true}}}}}`
  - **manifest 损坏的失效模式(有意设计,非疏漏)**:`loadManifest` 对损坏 JSON 报错以保护原始快照(自动重建 manifest 可能把 `existed=false` 语义丢掉,导致 Restore 误删/漏删文件),因此 `CaptureOriginal`/`SnapshotInfo`/`Restore` 均失败。用户出路必须写进错误信息:manifest 路径(`~/.cursorhub/clients/original/manifest.json`)+ 备份目录路径(`~/.cursorhub/clients/backups/`),提示「从备份目录手工取回配置文件,删除损坏的 manifest.json 后可重新接管」。只读探测路径不受此拖累——`Detect` 把 SnapshotInfo 报错降级为 `State.SnapshotBroken` 状态位(Task 5);停机路径恢复失败降级不阻断(Task 8)。

- [ ] **Step 1: 写失败测试**

`internal/clients/snapshot_test.go`:

```go
package clients

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	serverconfig "cursor/internal/backend/server/config"
)

func TestCaptureOriginalIsIdempotent(t *testing.T) {
	setTempHome(t)
	path, _ := claudeSettingsPath()
	writeFileT(t, path, `{"env":{"FOO":"bar"},"statusLine":{"type":"command"}}`)
	if err := CaptureOriginal(serverconfig.ClientClaudeCode); err != nil {
		t.Fatalf("capture: %v", err)
	}
	snapshot := filepath.Join(originalDirPath(), "claude-settings.json")
	first, err := os.ReadFile(snapshot)
	if err != nil {
		t.Fatalf("快照未落盘: %v", err)
	}
	// 快照必须逐字节等于原文件(非残留态不做任何重序列化)
	if string(first) != `{"env":{"FOO":"bar"},"statusLine":{"type":"command"}}` {
		t.Fatalf("快照不是逐字节拷贝: %q", first)
	}
	// 改 live 后重复捕获,快照必须保持首次内容
	writeFileT(t, path, `{"env":{"FOO":"changed"}}`)
	if err := CaptureOriginal(serverconfig.ClientClaudeCode); err != nil {
		t.Fatalf("recapture: %v", err)
	}
	second, _ := os.ReadFile(snapshot)
	if string(first) != string(second) {
		t.Fatal("快照被重复捕获覆盖")
	}
}

func TestCaptureRecordsMissingFiles(t *testing.T) {
	setTempHome(t)
	// codex 两个文件都不存在:existed=false 也是有效捕获状态
	if err := CaptureOriginal(serverconfig.ClientCodex); err != nil {
		t.Fatalf("capture: %v", err)
	}
	captured, capturedAt, err := SnapshotInfo(serverconfig.ClientCodex)
	if err != nil || !captured || capturedAt <= 0 {
		t.Fatalf("SnapshotInfo = %v %d %v", captured, capturedAt, err)
	}
	if _, err := os.Stat(filepath.Join(originalDirPath(), "codex-auth.json")); !os.IsNotExist(err) {
		t.Fatal("不存在的文件不应产生快照文件")
	}
	if captured, _, _ := SnapshotInfo(serverconfig.ClientClaudeCode); captured {
		t.Fatal("未捕获的客户端不应报已捕获")
	}
}

func TestCaptureSanitizesResidue(t *testing.T) {
	setTempHome(t)
	// 崩溃残留场景:live 里躺着本应用的占位配置,不能把它存成恢复基线
	claudePath, _ := claudeSettingsPath()
	writeFileT(t, claudePath, `{"env":{"ANTHROPIC_AUTH_TOKEN":"cursorhub-relay","ANTHROPIC_BASE_URL":"http://127.0.0.1:18081/claude","API_TIMEOUT_MS":"600000"},"hooks":{}}`)
	if err := CaptureOriginal(serverconfig.ClientClaudeCode); err != nil {
		t.Fatalf("capture: %v", err)
	}
	data, _ := os.ReadFile(filepath.Join(originalDirPath(), "claude-settings.json"))
	text := string(data)
	if strings.Contains(text, "cursorhub-relay") || strings.Contains(text, "127.0.0.1") {
		t.Fatalf("残留未清洗: %s", text)
	}
	if !strings.Contains(text, "API_TIMEOUT_MS") || !strings.Contains(text, "hooks") {
		t.Fatalf("用户自有配置被误删: %s", text)
	}

	authPath, _ := codexAuthPath()
	configPath, _ := codexConfigPath()
	writeFileT(t, authPath, `{"OPENAI_API_KEY":"cursorhub-relay","tokens":{"id_token":"x"}}`)
	writeFileT(t, configPath, "model_provider = \"custom\"\nbase_url = \"http://127.0.0.1:18081/codex/v1\"\n")
	if err := CaptureOriginal(serverconfig.ClientCodex); err != nil {
		t.Fatalf("capture codex: %v", err)
	}
	authSnap, _ := os.ReadFile(filepath.Join(originalDirPath(), "codex-auth.json"))
	if strings.Contains(string(authSnap), "cursorhub-relay") {
		t.Fatal("codex auth 占位 key 未清洗")
	}
	if !strings.Contains(string(authSnap), "id_token") {
		t.Fatal("OAuth 登录材料不应被清掉")
	}
	configSnap, _ := os.ReadFile(filepath.Join(originalDirPath(), "codex-config.toml"))
	if len(configSnap) != 0 {
		t.Fatalf("残留 config 快照应为空(官方默认),得到 %q", configSnap)
	}
}

func TestRestoreRoundTrip(t *testing.T) {
	setTempHome(t)
	path, _ := claudeSettingsPath()
	original := `{"env":{"FOO":"bar"}}`
	writeFileT(t, path, original)
	if err := CaptureOriginal(serverconfig.ClientClaudeCode); err != nil {
		t.Fatalf("capture: %v", err)
	}
	writeFileT(t, path, `{"env":{"ANTHROPIC_AUTH_TOKEN":"cursorhub-relay"}}`)
	if err := Restore(serverconfig.ClientClaudeCode); err != nil {
		t.Fatalf("restore: %v", err)
	}
	data, _ := os.ReadFile(path)
	if string(data) != original {
		t.Fatalf("恢复内容不一致: %q", data)
	}
	// 恢复是高危整份替换,恢复前必须无条件备份当前 live
	entries, err := os.ReadDir(backupsDirPath())
	if err != nil || len(entries) == 0 {
		t.Fatal("恢复前未备份当前 live")
	}
}

func TestRestoreDeletesFilesThatDidNotExist(t *testing.T) {
	setTempHome(t)
	if err := CaptureOriginal(serverconfig.ClientCodex); err != nil {
		t.Fatalf("capture: %v", err)
	}
	authPath, _ := codexAuthPath()
	configPath, _ := codexConfigPath()
	writeFileT(t, authPath, `{"OPENAI_API_KEY":"cursorhub-relay"}`)
	writeFileT(t, configPath, "model_provider = \"custom\"\n")
	if err := Restore(serverconfig.ClientCodex); err != nil {
		t.Fatalf("restore: %v", err)
	}
	if _, err := os.Stat(authPath); !os.IsNotExist(err) {
		t.Fatal("捕获时不存在的 auth.json 应被删除")
	}
	if _, err := os.Stat(configPath); !os.IsNotExist(err) {
		t.Fatal("捕获时不存在的 config.toml 应被删除")
	}
}

func TestRestoreCodexRollsBackAuthOnConfigFailure(t *testing.T) {
	setTempHome(t)
	authPath, _ := codexAuthPath()
	configPath, _ := codexConfigPath()
	writeFileT(t, authPath, `{"OPENAI_API_KEY":"real-key"}`)
	writeFileT(t, configPath, "wire_api = \"chat\"\n")
	if err := CaptureOriginal(serverconfig.ClientCodex); err != nil {
		t.Fatalf("capture: %v", err)
	}
	// 模拟接管后的 live,再让 config 恢复必然失败(目标是目录)
	writeFileT(t, authPath, `{"OPENAI_API_KEY":"cursorhub-relay"}`)
	if err := os.Remove(configPath); err != nil {
		t.Fatalf("remove: %v", err)
	}
	if err := os.MkdirAll(configPath, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := Restore(serverconfig.ClientCodex); err == nil {
		t.Fatal("config 恢复失败应报错")
	}
	// 回滚基准是「本次 Restore 调用开始时」的字节,不是原始快照
	data, _ := os.ReadFile(authPath)
	if string(data) != `{"OPENAI_API_KEY":"cursorhub-relay"}` {
		t.Fatalf("auth 应回滚到恢复前字节: %q", data)
	}
}

func TestRestoreWithoutSnapshotFails(t *testing.T) {
	setTempHome(t)
	if err := Restore(serverconfig.ClientClaudeCode); err == nil {
		t.Fatal("无快照应报错")
	}
}

func TestManifestCorruptFailureModes(t *testing.T) {
	setTempHome(t)
	writeFileT(t, manifestPath(), `{corrupt`)
	// 写路径保护性拒绝:损坏时既不捕获也不恢复,防止覆盖/误删
	if err := CaptureOriginal(serverconfig.ClientClaudeCode); err == nil {
		t.Fatal("manifest 损坏时 CaptureOriginal 应拒绝")
	}
	err := Restore(serverconfig.ClientClaudeCode)
	if err == nil {
		t.Fatal("manifest 损坏时 Restore 应拒绝")
	}
	// 错误信息必须给出用户出路:manifest 路径 + 备份目录路径
	if !strings.Contains(err.Error(), manifestPath()) || !strings.Contains(err.Error(), backupsDirPath()) {
		t.Fatalf("错误信息未给出手工出路: %v", err)
	}
}
```

- [ ] **Step 2: 跑测试确认失败**

Run: `go test ./internal/clients/ -run 'TestCapture|TestRestore' -v`
Expected: 编译失败(`CaptureOriginal` 未定义)。

- [ ] **Step 3: 实现 snapshot.go**

```go
package clients

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	serverconfig "cursor/internal/backend/server/config"
)

// manifestFileState 记录捕获时某文件是否存在。existed=false 是有意义的状态:
// 恢复时据此删除目标文件(恢复成「不存在」),而不是跳过不处理。
type manifestFileState struct {
	Existed bool `json:"existed"`
}

type manifestClientState struct {
	// CapturedAt 是捕获时刻的毫秒时间戳。
	CapturedAt int64                        `json:"capturedAt"`
	Files      map[string]manifestFileState `json:"files"`
}

type snapshotManifest struct {
	Version int                            `json:"version"`
	Clients map[string]manifestClientState `json:"clients"`
}

func loadManifest() (snapshotManifest, error) {
	manifest := snapshotManifest{Version: 1, Clients: map[string]manifestClientState{}}
	data, err := os.ReadFile(manifestPath())
	if errors.Is(err, os.ErrNotExist) {
		return manifest, nil
	}
	if err != nil {
		return snapshotManifest{}, fmt.Errorf("读取快照清单失败: %w", err)
	}
	if err := json.Unmarshal(data, &manifest); err != nil {
		// 保护性拒绝:自动重建会丢掉 existed=false 语义,导致恢复时误删/漏删。
		// 错误信息必须给出手工出路,这是用户唯一的自救路径。
		return snapshotManifest{}, fmt.Errorf(
			"快照清单 %s 已损坏,拒绝继续以防覆盖原始快照;请从备份目录 %s 手工取回配置,删除损坏的清单后重新接管: %w",
			manifestPath(), backupsDirPath(), err)
	}
	if manifest.Clients == nil {
		manifest.Clients = map[string]manifestClientState{}
	}
	return manifest, nil
}

func saveManifest(manifest snapshotManifest) error {
	encoded, err := encodeJSONFile(manifest)
	if err != nil {
		return err
	}
	return atomicWrite(manifestPath(), encoded)
}

// CaptureOriginal 捕获客户端原始快照。幂等:manifest 里已有该客户端条目就直接返回,
// 永不覆盖——快照就是「用户原始状态」的定义。若 live 当前是本应用占位残留
// (崩溃遗留),先清洗再入快照,避免把 localhost 占位配置存成恢复基线
// (对齐外部配置管理工具启动顺序陷阱的解法)。
func CaptureOriginal(clientID string) error {
	files := clientFiles(clientID)
	if files == nil {
		return fmt.Errorf("未知客户端 %s", clientID)
	}
	manifest, err := loadManifest()
	if err != nil {
		return err
	}
	if _, exists := manifest.Clients[clientID]; exists {
		return nil
	}
	residue := liveIsManaged(clientID)
	entry := manifestClientState{CapturedAt: time.Now().UnixMilli(), Files: map[string]manifestFileState{}}
	for _, file := range files {
		path, pathErr := file.path()
		if pathErr != nil {
			return pathErr
		}
		existed, captureErr := captureFile(file, path, residue)
		if captureErr != nil {
			return captureErr
		}
		entry.Files[file.snapshotName] = manifestFileState{Existed: existed}
	}
	manifest.Clients[clientID] = entry
	return saveManifest(manifest)
}

// captureFile 原样字节拷贝进快照目录(不经任何解析/重序列化);残留态下先清洗。
// Codex auth 快照必须整份保留(Global Constraints 甲):tokens/last_refresh/auth_mode
// 等字段一律不裁剪,internal/codexauth 依赖它们作为凭据来源。
func captureFile(file managedFile, path string, residue bool) (bool, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("读取 %s 失败: %w", path, err)
	}
	if residue {
		data = sanitizeResidueSnapshot(file.snapshotName, data)
	}
	if err := atomicWrite(filepath.Join(originalDirPath(), file.snapshotName), data); err != nil {
		return false, err
	}
	return true, nil
}

// sanitizeResidueSnapshot 把占位残留清洗成可用的恢复基线:
// Claude 剥掉 8 个受管 env 键(其余原样保留);Codex auth 剥掉占位 key
// (OAuth 材料保留);Codex config 整体清空——空 config 即 Codex 官方默认,
// 对齐外部配置管理工具「官方默认基线」的语义。
func sanitizeResidueSnapshot(snapshotName string, data []byte) []byte {
	switch snapshotName {
	case "claude-settings.json":
		return sanitizeCapturedClaude(data)
	case "codex-auth.json":
		return sanitizeCapturedCodexAuth(data)
	case "codex-config.toml":
		return []byte{}
	default:
		return data
	}
}

func sanitizeCapturedClaude(data []byte) []byte {
	var value any
	if err := json.Unmarshal(data, &value); err != nil {
		return data
	}
	object, ok := value.(map[string]any)
	if !ok {
		return data
	}
	if env, ok := object["env"].(map[string]any); ok {
		for _, key := range claudeManagedEnvKeys {
			delete(env, key)
		}
		object["env"] = env
	}
	encoded, err := encodeJSONFile(object)
	if err != nil {
		return data
	}
	return encoded
}

// sanitizeCapturedCodexAuth 只剥除等于占位 key 的 OPENAI_API_KEY。
// 铁律(Global Constraints 甲/乙):除剥除占位 key 外不得触碰任何字段——
// tokens/last_refresh/auth_mode 必须原样保留;该快照文件的唯一权威读取方是
// internal/codexauth,本引擎不解析 JWT、不用 token 发请求。
func sanitizeCapturedCodexAuth(data []byte) []byte {
	var value any
	if err := json.Unmarshal(data, &value); err != nil {
		return data
	}
	object, ok := value.(map[string]any)
	if !ok {
		return data
	}
	if key, _ := object["OPENAI_API_KEY"].(string); key == serverconfig.RelayPlaceholderKey {
		delete(object, "OPENAI_API_KEY")
	}
	encoded, err := encodeJSONFile(object)
	if err != nil {
		return data
	}
	return encoded
}

// SnapshotInfo 返回客户端快照是否已捕获及捕获时间(毫秒)。
func SnapshotInfo(clientID string) (bool, int64, error) {
	manifest, err := loadManifest()
	if err != nil {
		return false, 0, err
	}
	entry, exists := manifest.Clients[clientID]
	if !exists {
		return false, 0, nil
	}
	return true, entry.CapturedAt, nil
}

// Restore 把客户端恢复到原始快照。恢复是高危整份替换,
// 写前无条件备份当前 live(不受任何开关控制,对齐外部配置管理工具的恢复前备份语义)。
func Restore(clientID string) error {
	files := clientFiles(clientID)
	if files == nil {
		return fmt.Errorf("未知客户端 %s", clientID)
	}
	manifest, err := loadManifest()
	if err != nil {
		return err
	}
	entry, exists := manifest.Clients[clientID]
	if !exists {
		return fmt.Errorf("客户端 %s 尚未保存原始快照", clientID)
	}
	for _, file := range files {
		if path, pathErr := file.path(); pathErr == nil {
			backupFile(path, file.tag)
		}
	}
	if clientID == serverconfig.ClientCodex {
		return restoreCodex(files, entry)
	}
	return restoreFile(files[0], entry)
}

func restoreFile(file managedFile, entry manifestClientState) error {
	path, err := file.path()
	if err != nil {
		return err
	}
	state := entry.Files[file.snapshotName]
	if !state.Existed {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("删除 %s 失败: %w", path, err)
		}
		return nil
	}
	data, err := os.ReadFile(filepath.Join(originalDirPath(), file.snapshotName))
	if err != nil {
		return fmt.Errorf("读取快照 %s 失败: %w", file.snapshotName, err)
	}
	return atomicWrite(path, data)
}

// restoreCodex 先 auth 后 config;config 失败时把 auth 回滚到「本次调用开始时」
// 的字节(不是原始快照)——保证两个文件要么都变、要么都不变。
func restoreCodex(files []managedFile, entry manifestClientState) error {
	authPath, err := files[0].path()
	if err != nil {
		return err
	}
	oldAuth, readErr := os.ReadFile(authPath)
	authExisted := readErr == nil
	if err := restoreFile(files[0], entry); err != nil {
		return err
	}
	if err := restoreFile(files[1], entry); err != nil {
		rollbackFile(authPath, oldAuth, authExisted)
		return fmt.Errorf("恢复 config.toml 失败,auth.json 已回滚: %w", err)
	}
	return nil
}

// rollbackFile 把文件回滚到给定原始字节(不经 JSON 重序列化,逐字节精确);
// 原来不存在则删除刚写的新文件。
func rollbackFile(path string, previous []byte, existed bool) {
	if existed {
		_ = atomicWrite(path, previous)
		return
	}
	_ = os.Remove(path)
}
```

- [ ] **Step 4: 跑测试确认通过**

Run: `go test ./internal/clients/ -v`
Expected: Task 1 + Task 2 全部 PASS(共 12 个测试)。

- [ ] **Step 5: 全量验证 + Commit**

```bash
go build ./... && go test ./... && gofmt -l internal/clients/
git add internal/clients/snapshot.go internal/clients/snapshot_test.go
git commit -m "feat(clients): 原始快照捕获与恢复引擎"
```

---

### Task 3: Claude Code 写盘(settings.json 只合并 env 段)

**Files:**
- Create: `internal/clients/claude.go`
- Test: `internal/clients/claude_test.go`

**Interfaces:**
- Consumes: Task 1 的 `claudeSettingsPath`、`backupFile`、`atomicWrite`、`encodeJSONFile`、`claudeManagedEnvKeys`;`serverconfig.TierAlias/DefaultTier/RelayPlaceholderKey`(Plan 1 已交付,`internal/backend/server/config/clients_resolve.go`)。
- Produces(Task 4/5 依赖):
  - `func readClaudeSettings() (map[string]any, error)`(严格:非法 JSON / 顶层非对象报错中止;不存在/空文件返回空 map)
  - `func claudeEnvForRelay(relayBaseURL string) map[string]string`(7 键:BASE_URL 指向 `<relay>/claude`、AUTH_TOKEN=占位 key、MODEL+四档别名)
  - `func applyClaude(relayBaseURL string) error`

- [ ] **Step 1: 写失败测试**

`internal/clients/claude_test.go`:

```go
package clients

import (
	"os"
	"testing"
)

func TestApplyClaudeMergesEnvAndPreservesOtherKeys(t *testing.T) {
	setTempHome(t)
	path, _ := claudeSettingsPath()
	writeFileT(t, path, `{"env":{"API_TIMEOUT_MS":"600000","ANTHROPIC_BASE_URL":"https://old.example"},"statusLine":{"type":"command"},"hooks":{"PostToolUse":[]}}`)
	if err := applyClaude("http://127.0.0.1:18081"); err != nil {
		t.Fatalf("apply: %v", err)
	}
	settings := readJSONObjectLoose(path)
	env, _ := settings["env"].(map[string]any)
	expect := map[string]string{
		"ANTHROPIC_BASE_URL":             "http://127.0.0.1:18081/claude",
		"ANTHROPIC_AUTH_TOKEN":           "cursorhub-relay",
		"ANTHROPIC_MODEL":                "cursorhub-sonnet",
		"ANTHROPIC_DEFAULT_HAIKU_MODEL":  "cursorhub-haiku",
		"ANTHROPIC_DEFAULT_SONNET_MODEL": "cursorhub-sonnet",
		"ANTHROPIC_DEFAULT_OPUS_MODEL":   "cursorhub-opus",
		"ANTHROPIC_DEFAULT_FABLE_MODEL":  "cursorhub-fable",
		"API_TIMEOUT_MS":                 "600000", // 用户自己的 env 变量必须保留
	}
	for key, want := range expect {
		if got, _ := env[key].(string); got != want {
			t.Fatalf("env[%s] = %q, want %q", key, got, want)
		}
	}
	if _, has := settings["statusLine"]; !has {
		t.Fatal("statusLine 顶层键被吞掉")
	}
	if _, has := settings["hooks"]; !has {
		t.Fatal("hooks 顶层键被吞掉")
	}
	// 写盘前应产生备份
	entries, err := os.ReadDir(backupsDirPath())
	if err != nil || len(entries) != 1 {
		t.Fatalf("应有 1 份写前备份: err=%v n=%d", err, len(entries))
	}
}

func TestApplyClaudeRejectsInvalidJSON(t *testing.T) {
	setTempHome(t)
	path, _ := claudeSettingsPath()
	writeFileT(t, path, `{invalid`)
	if err := applyClaude("http://127.0.0.1:18081"); err == nil {
		t.Fatal("非法 JSON 应中止写入")
	}
	data, _ := os.ReadFile(path)
	if string(data) != `{invalid` {
		t.Fatalf("中止时不得改动磁盘文件: %q", data)
	}
	// 顶层非对象同样中止
	writeFileT(t, path, `[1,2,3]`)
	if err := applyClaude("http://127.0.0.1:18081"); err == nil {
		t.Fatal("顶层非对象应中止写入")
	}
}

func TestApplyClaudeCreatesFileWhenMissing(t *testing.T) {
	setTempHome(t)
	if err := applyClaude("http://127.0.0.1:18081/"); err != nil {
		t.Fatalf("apply: %v", err)
	}
	path, _ := claudeSettingsPath()
	env, _ := readJSONObjectLoose(path)["env"].(map[string]any)
	if got, _ := env["ANTHROPIC_AUTH_TOKEN"].(string); got != "cursorhub-relay" {
		t.Fatalf("占位 key 未写入: %q", got)
	}
	// relayBaseURL 尾斜杠应被归一,不产生 //claude
	if got, _ := env["ANTHROPIC_BASE_URL"].(string); got != "http://127.0.0.1:18081/claude" {
		t.Fatalf("BASE_URL = %q", got)
	}
	// 首次写入(文件原不存在)不产生备份
	if entries, err := os.ReadDir(backupsDirPath()); err == nil && len(entries) != 0 {
		t.Fatal("首次写入不应产生备份")
	}
}
```

- [ ] **Step 2: 跑测试确认失败**

Run: `go test ./internal/clients/ -run TestApplyClaude -v`
Expected: 编译失败(`applyClaude` 未定义)。

- [ ] **Step 3: 实现 claude.go**

```go
package clients

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"

	serverconfig "cursor/internal/backend/server/config"
)

// readClaudeSettings 严格读取 settings.json:非法 JSON / 顶层非对象一律报错中止,
// 绝不覆盖用户手写的内容(可能是手误,也可能是别的工具写到一半的半截文件);
// 文件不存在或为空视为首次写入(空对象)。
func readClaudeSettings() (map[string]any, error) {
	path, err := claudeSettingsPath()
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return map[string]any{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("读取 %s 失败: %w", path, err)
	}
	if len(bytes.TrimSpace(data)) == 0 {
		return map[string]any{}, nil
	}
	var value any
	if err := json.Unmarshal(data, &value); err != nil {
		return nil, fmt.Errorf("%s 不是合法 JSON,已中止写入以防丢失你的其它配置", path)
	}
	object, ok := value.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("%s 顶层不是 JSON 对象,已中止写入以防覆盖", path)
	}
	return object, nil
}

// claudeEnvForRelay 生成接管期间由本应用拥有的 7 个 env 键值:
// 稳定别名 + 占位 key。切 Provider 只动 config.yaml 里的映射,客户端文件零改动,
// 这是免重启热切换的关键(spec §4.1)。
func claudeEnvForRelay(relayBaseURL string) map[string]string {
	return map[string]string{
		"ANTHROPIC_BASE_URL":             strings.TrimRight(relayBaseURL, "/") + "/claude",
		"ANTHROPIC_AUTH_TOKEN":           serverconfig.RelayPlaceholderKey,
		"ANTHROPIC_MODEL":                serverconfig.TierAlias(serverconfig.DefaultTier(serverconfig.ClientClaudeCode)),
		"ANTHROPIC_DEFAULT_HAIKU_MODEL":  serverconfig.TierAlias("haiku"),
		"ANTHROPIC_DEFAULT_SONNET_MODEL": serverconfig.TierAlias("sonnet"),
		"ANTHROPIC_DEFAULT_OPUS_MODEL":   serverconfig.TierAlias("opus"),
		"ANTHROPIC_DEFAULT_FABLE_MODEL":  serverconfig.TierAlias("fable"),
	}
}

// applyClaude 只合并 env 段:先删 8 个受管键(含 ANTHROPIC_API_KEY,防止旧 key
// 与占位 token 打架)再写入本应用的 7 个键;用户自己的 env 变量与
// 其余顶层键(hooks/statusLine/permissions 等)原样保留。
func applyClaude(relayBaseURL string) error {
	settings, err := readClaudeSettings()
	if err != nil {
		return err
	}
	path, err := claudeSettingsPath()
	if err != nil {
		return err
	}
	backupFile(path, "claude-settings")
	env := map[string]any{}
	if existing, ok := settings["env"].(map[string]any); ok {
		for key, value := range existing {
			env[key] = value
		}
	}
	for _, key := range claudeManagedEnvKeys {
		delete(env, key)
	}
	for key, value := range claudeEnvForRelay(relayBaseURL) {
		env[key] = value
	}
	settings["env"] = env
	encoded, err := encodeJSONFile(settings)
	if err != nil {
		return err
	}
	return atomicWrite(path, encoded)
}
```

- [ ] **Step 4: 跑测试确认通过**

Run: `go test ./internal/clients/ -v`
Expected: 全部 PASS。

- [ ] **Step 5: 全量验证 + Commit**

```bash
go build ./... && go test ./... && gofmt -l internal/clients/
git add internal/clients/claude.go internal/clients/claude_test.go
git commit -m "feat(clients): Claude Code settings.json env 段接管写盘"
```

---

### Task 4: Codex 双文件写盘 + Apply 统一入口

**Files:**
- Create: `internal/clients/codex.go`
- Create: `internal/clients/apply.go`
- Test: `internal/clients/codex_test.go`

**Interfaces:**
- Consumes: Task 1 的 `codexAuthPath/codexConfigPath/backupFile/atomicWrite/encodeJSONFile`;Task 2 的 `CaptureOriginal/rollbackFile`;Task 3 的 `applyClaude`;`serverconfig.ClientBindingConfig`(Plan 1,types.go:107)。
- Produces(Task 5/7/8 依赖):
  - `func tomlString(value string) string`(JSON 转义生成 TOML 基本字符串)
  - `func codexReasoningEffort(value string) string`(空→high;max→xhigh;其余透传——配置层允许 max,Codex CLI 只认 minimal/low/medium/high/xhigh)
  - `func codexConfigForRelay(relayBaseURL string, reasoningEffort string) string`(固定模板,`wire_api="responses"`)
  - `func applyCodex(binding serverconfig.ClientBindingConfig, relayBaseURL string) error`(先 auth 后 config,config 失败回滚 auth)
  - `func Apply(clientID string, binding serverconfig.ClientBindingConfig, relayBaseURL string) error`(**引擎公开入口**:快照→备份→原子写→失败回滚)

- [ ] **Step 1: 写失败测试**

`internal/clients/codex_test.go`:

```go
package clients

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	serverconfig "cursor/internal/backend/server/config"
)

func TestCodexConfigTemplate(t *testing.T) {
	got := codexConfigForRelay("http://127.0.0.1:18081", "max")
	want := "model_provider = \"custom\"\n" +
		"model = \"cursorhub-main\"\n" +
		"model_reasoning_effort = \"xhigh\"\n" +
		"disable_response_storage = true\n\n" +
		"[model_providers.custom]\n" +
		"name = \"CursorHub\"\n" +
		"base_url = \"http://127.0.0.1:18081/codex/v1\"\n" +
		"wire_api = \"responses\"\n" +
		"requires_openai_auth = false\n"
	if got != want {
		t.Fatalf("模板不一致:\n---got---\n%s\n---want---\n%s", got, want)
	}
	if !strings.Contains(codexConfigForRelay("http://x", ""), `model_reasoning_effort = "high"`) {
		t.Fatal("空 reasoningEffort 应回退 high")
	}
}

func TestApplyCodexWritesBothFiles(t *testing.T) {
	setTempHome(t)
	binding := serverconfig.ClientBindingConfig{Enabled: true, ReasoningEffort: "high"}
	if err := applyCodex(binding, "http://127.0.0.1:18081"); err != nil {
		t.Fatalf("apply: %v", err)
	}
	authPath, _ := codexAuthPath()
	auth := readJSONObjectLoose(authPath)
	if got, _ := auth["OPENAI_API_KEY"].(string); got != "cursorhub-relay" {
		t.Fatalf("auth 占位 key = %q", got)
	}
	configPath, _ := codexConfigPath()
	data, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatalf("config 未写入: %v", err)
	}
	if !strings.Contains(string(data), `wire_api = "responses"`) ||
		!strings.Contains(string(data), `base_url = "http://127.0.0.1:18081/codex/v1"`) {
		t.Fatalf("config 内容不对:\n%s", data)
	}
}

func TestApplyCodexRollsBackAuthOnConfigFailure(t *testing.T) {
	setTempHome(t)
	authPath, _ := codexAuthPath()
	configPath, _ := codexConfigPath()
	writeFileT(t, authPath, `{"OPENAI_API_KEY":"real"}`)
	// config 目标做成目录,写入必然失败
	if err := os.MkdirAll(configPath, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := applyCodex(serverconfig.ClientBindingConfig{}, "http://127.0.0.1:18081"); err == nil {
		t.Fatal("config 写入失败应报错")
	}
	data, _ := os.ReadFile(authPath)
	if string(data) != `{"OPENAI_API_KEY":"real"}` {
		t.Fatalf("auth 未按原始字节回滚: %q", data)
	}
}

func TestApplyFullRoundTrip(t *testing.T) {
	setTempHome(t)
	claudePath, _ := claudeSettingsPath()
	originalClaude := `{"env":{"FOO":"bar"}}`
	writeFileT(t, claudePath, originalClaude)
	binding := serverconfig.ClientBindingConfig{Enabled: true}
	if err := Apply(serverconfig.ClientClaudeCode, binding, "http://127.0.0.1:18081"); err != nil {
		t.Fatalf("apply: %v", err)
	}
	// 幂等:重复 Apply 不报错,快照保持首次捕获内容
	if err := Apply(serverconfig.ClientClaudeCode, binding, "http://127.0.0.1:18081"); err != nil {
		t.Fatalf("re-apply: %v", err)
	}
	snap, _ := os.ReadFile(filepath.Join(originalDirPath(), "claude-settings.json"))
	if string(snap) != originalClaude {
		t.Fatalf("快照被 re-apply 覆盖: %q", snap)
	}
	if err := Restore(serverconfig.ClientClaudeCode); err != nil {
		t.Fatalf("restore: %v", err)
	}
	data, _ := os.ReadFile(claudePath)
	if string(data) != originalClaude {
		t.Fatalf("恢复不一致: %q", data)
	}
	if err := Apply("grok", binding, "http://x"); err == nil {
		t.Fatal("未知客户端应报错")
	}
	if err := Apply(serverconfig.ClientCodex, binding, " "); err == nil {
		t.Fatal("空中继地址应报错")
	}
}
```

- [ ] **Step 2: 跑测试确认失败**

Run: `go test ./internal/clients/ -run 'TestCodex|TestApplyCodex|TestApplyFull' -v`
Expected: 编译失败(`codexConfigForRelay` 未定义)。

- [ ] **Step 3: 实现 codex.go**

```go
package clients

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"

	serverconfig "cursor/internal/backend/server/config"
)

// tomlString 用 JSON 字符串转义生成 TOML 基本字符串。JSON 与 TOML 的双引号
// 转义规则兼容,且 json.Marshal 不转义非 ASCII,与其参考实现(外部配置管理工具
// 前端模板)的 JSON.stringify 行为一致。
func tomlString(value string) string {
	encoded, err := json.Marshal(value)
	if err != nil {
		return `""`
	}
	return string(encoded)
}

// codexReasoningEffort 把配置层取值映射为 Codex CLI 认可的档位:
// 配置层允许 max(CursorHub 自有语义),Codex CLI 只认 minimal/low/medium/high/xhigh,
// 写错会让客户端启动报错,所以在落盘边界收敛。
func codexReasoningEffort(value string) string {
	trimmed := strings.ToLower(strings.TrimSpace(value))
	switch trimmed {
	case "":
		return "high"
	case "max":
		return "xhigh"
	default:
		return trimmed
	}
}

// codexConfigForRelay 生成整份 config.toml。字段顺序与空行布局照抄外部配置
// 管理工具的模板;wire_api 固定 responses,
// 形态差异由 relay 转换(Plan 3),客户端侧永不改写,免重启热切换。
func codexConfigForRelay(relayBaseURL string, reasoningEffort string) string {
	var builder strings.Builder
	builder.WriteString("model_provider = \"custom\"\n")
	builder.WriteString("model = " + tomlString(serverconfig.TierAlias(serverconfig.DefaultTier(serverconfig.ClientCodex))) + "\n")
	builder.WriteString("model_reasoning_effort = " + tomlString(codexReasoningEffort(reasoningEffort)) + "\n")
	builder.WriteString("disable_response_storage = true\n\n")
	builder.WriteString("[model_providers.custom]\n")
	builder.WriteString("name = \"CursorHub\"\n")
	builder.WriteString("base_url = " + tomlString(strings.TrimRight(relayBaseURL, "/")+"/codex/v1") + "\n")
	builder.WriteString("wire_api = \"responses\"\n")
	builder.WriteString("requires_openai_auth = false\n")
	return builder.String()
}

// applyCodex 双文件写:先 auth 后 config,config 失败把 auth 回滚到写入前的
// 原始字节。auth 写失败不需要回滚——atomicWrite 失败时目标文件未被触碰。
func applyCodex(binding serverconfig.ClientBindingConfig, relayBaseURL string) error {
	authPath, err := codexAuthPath()
	if err != nil {
		return err
	}
	configPath, err := codexConfigPath()
	if err != nil {
		return err
	}
	backupFile(authPath, "codex-auth")
	backupFile(configPath, "codex-config")
	oldAuth, readErr := os.ReadFile(authPath)
	authExisted := readErr == nil
	authBody, err := encodeJSONFile(map[string]string{"OPENAI_API_KEY": serverconfig.RelayPlaceholderKey})
	if err != nil {
		return err
	}
	if err := atomicWrite(authPath, authBody); err != nil {
		return err
	}
	configBody := []byte(codexConfigForRelay(relayBaseURL, binding.ReasoningEffort))
	if err := atomicWrite(configPath, configBody); err != nil {
		rollbackFile(authPath, oldAuth, authExisted)
		return fmt.Errorf("写入 config.toml 失败,auth.json 已回滚: %w", err)
	}
	return nil
}
```

- [ ] **Step 4: 实现 apply.go**

```go
package clients

import (
	"fmt"
	"strings"

	serverconfig "cursor/internal/backend/server/config"
)

// Apply 对指定客户端执行接管写盘,顺序固定:
// 先快照(幂等,残留态自动清洗)→ 写前备份 → 原子写 → 失败回滚。
// 重复调用安全:内容不变时只是原样重写,兼作崩溃残留自愈(spec §4.5-1)。
func Apply(clientID string, binding serverconfig.ClientBindingConfig, relayBaseURL string) error {
	if clientFiles(clientID) == nil {
		return fmt.Errorf("未知客户端 %s", clientID)
	}
	if strings.TrimSpace(relayBaseURL) == "" {
		return fmt.Errorf("中继地址为空,无法接管客户端")
	}
	if err := CaptureOriginal(clientID); err != nil {
		return fmt.Errorf("捕获 %s 原始快照失败: %w", clientID, err)
	}
	if clientID == serverconfig.ClientClaudeCode {
		return applyClaude(relayBaseURL)
	}
	return applyCodex(binding, relayBaseURL)
}
```

- [ ] **Step 5: 跑测试确认通过**

Run: `go test ./internal/clients/ -v`
Expected: 全部 PASS。

- [ ] **Step 6: 全量验证 + Commit**

```bash
go build ./... && go test ./... && gofmt -l internal/clients/
git add internal/clients/codex.go internal/clients/apply.go internal/clients/codex_test.go
git commit -m "feat(clients): Codex 双文件接管写盘与 Apply 入口"
```

---

### Task 5: 探测(Detect / 漂移)与现有配置收录(ImportExisting)

**Files:**
- Create: `internal/clients/detect.go`
- Create: `internal/clients/import.go`
- Test: `internal/clients/detect_test.go`

**Interfaces:**
- Consumes: Task 1-4 的 `clientDirPath/liveIsManaged/claudeLiveEnvLoose/codexLiveAuthLoose/isLocalhost/claudeEnvForRelay/codexReasoningEffort/SnapshotInfo/Apply`。
- Produces(Task 7 与 Plan 5 前端依赖的确切类型):
  - `type State struct { ClientID string; Installed bool; Managed bool; Drift bool; SnapshotCaptured bool; SnapshotCapturedAt int64; SnapshotBroken bool; CodexLoginMaterial bool }`(JSON tag:clientId/installed/managed/drift/snapshotCaptured/snapshotCapturedAt/snapshotBroken/codexLoginMaterial)
  - `func Detect(clientID string, binding serverconfig.ClientBindingConfig, relayBaseURL string) (State, error)`(只读;文件损坏降级为状态位——含 manifest 损坏:SnapshotInfo 报错时置 `SnapshotBroken=true` 而非整体报错,保证 ListClientStates 列表页在 manifest 损坏时仍可用,前端据此提示手工恢复路径)
  - `func scanTOMLString(configText string, key string) string`(逐行扫描,防 model/model_provider 前缀误匹配)
  - `func codexHasLoginMaterial(auth map[string]any) bool`
  - `type ProviderDraft struct { ClientID string; Found bool; ProviderType string; BaseURL string; APIKey string }`(JSON tag:clientId/found/providerType/baseURL/apiKey)
  - `func ImportExisting(clientID string) (ProviderDraft, error)`(只读,不写)

- [ ] **Step 1: 写失败测试**

`internal/clients/detect_test.go`:

```go
package clients

import (
	"os"
	"testing"

	serverconfig "cursor/internal/backend/server/config"
)

func TestDetectManagedAndDrift(t *testing.T) {
	setTempHome(t)
	binding := serverconfig.ClientBindingConfig{Enabled: true}
	base := "http://127.0.0.1:18081"
	// 未安装、未接管:启用绑定但没写盘 → 漂移(接管异常)
	state, err := Detect(serverconfig.ClientClaudeCode, binding, base)
	if err != nil {
		t.Fatalf("detect: %v", err)
	}
	if state.Installed || state.Managed || !state.Drift {
		t.Fatalf("初始状态不对: %+v", state)
	}
	// 正常接管后:installed/managed/snapshot 全真,无漂移
	if err := Apply(serverconfig.ClientClaudeCode, binding, base); err != nil {
		t.Fatalf("apply: %v", err)
	}
	state, _ = Detect(serverconfig.ClientClaudeCode, binding, base)
	if !state.Installed || !state.Managed || state.Drift || !state.SnapshotCaptured || state.SnapshotCapturedAt <= 0 {
		t.Fatalf("接管后状态不对: %+v", state)
	}
	// 外部工具改掉 base_url → 漂移
	path, _ := claudeSettingsPath()
	settings := readJSONObjectLoose(path)
	env, _ := settings["env"].(map[string]any)
	env["ANTHROPIC_BASE_URL"] = "https://external-tool.example"
	encoded, _ := encodeJSONFile(settings)
	if err := os.WriteFile(path, encoded, 0o600); err != nil {
		t.Fatalf("模拟外部改动失败: %v", err)
	}
	state, _ = Detect(serverconfig.ClientClaudeCode, binding, base)
	if !state.Drift {
		t.Fatal("外部改动应判定漂移")
	}
	// 未启用绑定不判漂移
	state, _ = Detect(serverconfig.ClientClaudeCode, serverconfig.ClientBindingConfig{}, base)
	if state.Drift {
		t.Fatal("未启用不判漂移")
	}
	// 未知客户端报错
	if _, err := Detect("grok", binding, base); err == nil {
		t.Fatal("未知客户端应报错")
	}
}

func TestDetectCodexDriftOnReasoningEffortChange(t *testing.T) {
	setTempHome(t)
	base := "http://127.0.0.1:18081"
	binding := serverconfig.ClientBindingConfig{Enabled: true, ReasoningEffort: "high"}
	if err := Apply(serverconfig.ClientCodex, binding, base); err != nil {
		t.Fatalf("apply: %v", err)
	}
	state, _ := Detect(serverconfig.ClientCodex, binding, base)
	if state.Drift {
		t.Fatalf("刚接管不应漂移: %+v", state)
	}
	// 配置里改了 effort 但尚未重新 apply → 漂移(提示用户重新应用)
	binding.ReasoningEffort = "xhigh"
	state, _ = Detect(serverconfig.ClientCodex, binding, base)
	if !state.Drift {
		t.Fatal("effort 变更未重新 apply 应判定漂移")
	}
}

func TestDetectCodexLoginMaterial(t *testing.T) {
	setTempHome(t)
	authPath, _ := codexAuthPath()
	writeFileT(t, authPath, `{"OPENAI_API_KEY":"sk-relay","tokens":{"id_token":"x"}}`)
	state, err := Detect(serverconfig.ClientCodex, serverconfig.ClientBindingConfig{}, "http://127.0.0.1:18081")
	if err != nil || !state.CodexLoginMaterial {
		t.Fatalf("OAuth tokens 应判定为登录材料: %+v err=%v", state, err)
	}
	writeFileT(t, authPath, `{"OPENAI_API_KEY":"sk-only","auth_mode":"apikey"}`)
	state, _ = Detect(serverconfig.ClientCodex, serverconfig.ClientBindingConfig{}, "http://127.0.0.1:18081")
	if state.CodexLoginMaterial {
		t.Fatal("纯 API key 不算登录材料")
	}
	writeFileT(t, authPath, `{"auth_mode":"chatgpt"}`)
	state, _ = Detect(serverconfig.ClientCodex, serverconfig.ClientBindingConfig{}, "http://127.0.0.1:18081")
	if !state.CodexLoginMaterial {
		t.Fatal("具名 auth_mode 应判定为登录材料")
	}
}

func TestDetectDegradesOnCorruptManifest(t *testing.T) {
	setTempHome(t)
	writeFileT(t, manifestPath(), `{corrupt`)
	state, err := Detect(serverconfig.ClientClaudeCode, serverconfig.ClientBindingConfig{}, "http://127.0.0.1:18081")
	if err != nil {
		t.Fatalf("manifest 损坏时 Detect 应降级为状态位而非报错: %v", err)
	}
	if !state.SnapshotBroken || state.SnapshotCaptured {
		t.Fatalf("损坏应体现为 SnapshotBroken: %+v", state)
	}
	// 对照:manifest 完好时 SnapshotBroken 恒为 false
	if err := os.Remove(manifestPath()); err != nil {
		t.Fatalf("remove: %v", err)
	}
	state, _ = Detect(serverconfig.ClientClaudeCode, serverconfig.ClientBindingConfig{}, "http://127.0.0.1:18081")
	if state.SnapshotBroken {
		t.Fatalf("无 manifest 不算损坏: %+v", state)
	}
}

func TestScanTOMLStringAvoidsPrefixCollision(t *testing.T) {
	text := "model_provider = \"custom\"\nmodel = \"cursorhub-main\"\n"
	if got := scanTOMLString(text, "model"); got != "cursorhub-main" {
		t.Fatalf("model = %q", got)
	}
	if got := scanTOMLString(text, "model_provider"); got != "custom" {
		t.Fatalf("model_provider = %q", got)
	}
	if got := scanTOMLString(text, "missing"); got != "" {
		t.Fatalf("缺失键应返回空: %q", got)
	}
}

func TestImportExisting(t *testing.T) {
	setTempHome(t)
	draft, err := ImportExisting(serverconfig.ClientClaudeCode)
	if err != nil || draft.Found {
		t.Fatalf("无文件不应命中: %+v err=%v", draft, err)
	}
	path, _ := claudeSettingsPath()
	writeFileT(t, path, `{"env":{"ANTHROPIC_BASE_URL":"https://relay.example","ANTHROPIC_AUTH_TOKEN":"sk-real"}}`)
	draft, _ = ImportExisting(serverconfig.ClientClaudeCode)
	if !draft.Found || draft.BaseURL != "https://relay.example" || draft.APIKey != "sk-real" || draft.ProviderType != "anthropic" {
		t.Fatalf("claude 收录不对: %+v", draft)
	}
	// 本应用残留(localhost + 占位 key)不算第三方配置
	writeFileT(t, path, `{"env":{"ANTHROPIC_BASE_URL":"http://127.0.0.1:18081/claude","ANTHROPIC_AUTH_TOKEN":"cursorhub-relay"}}`)
	draft, _ = ImportExisting(serverconfig.ClientClaudeCode)
	if draft.Found {
		t.Fatal("localhost 残留不应收录")
	}
	authPath, _ := codexAuthPath()
	configPath, _ := codexConfigPath()
	writeFileT(t, authPath, `{"OPENAI_API_KEY":"sk-openai"}`)
	writeFileT(t, configPath, "[model_providers.custom]\nbase_url = \"https://api.example/v1\"\n")
	draft, _ = ImportExisting(serverconfig.ClientCodex)
	if !draft.Found || draft.BaseURL != "https://api.example/v1" || draft.APIKey != "sk-openai" || draft.ProviderType != "openai" {
		t.Fatalf("codex 收录不对: %+v", draft)
	}
	if _, err := ImportExisting("grok"); err == nil {
		t.Fatal("未知客户端应报错")
	}
}
```

- [ ] **Step 2: 跑测试确认失败**

Run: `go test ./internal/clients/ -run 'TestDetect|TestScanTOML|TestImport' -v`
Expected: 编译失败(`Detect` 未定义)。

- [ ] **Step 3: 实现 detect.go**

```go
package clients

import (
	"encoding/json"
	"os"
	"strings"

	serverconfig "cursor/internal/backend/server/config"
)

// State 是单个客户端的接管状态探测结果(只读,供前端列表页/详情页)。
type State struct {
	ClientID string `json:"clientId"`
	// Installed 表示本机检测到客户端配置目录(~/.claude / ~/.codex)。
	Installed bool `json:"installed"`
	// Managed 表示 live 配置当前由本应用接管(占位 key 命中)。
	Managed bool `json:"managed"`
	// Drift 表示接管已启用但 live 与期望不一致(外部改动/残留损坏/配置变更未重放)。
	Drift bool `json:"drift"`
	// SnapshotCaptured / SnapshotCapturedAt 描述原始快照状态(毫秒时间戳)。
	SnapshotCaptured   bool  `json:"snapshotCaptured"`
	SnapshotCapturedAt int64 `json:"snapshotCapturedAt"`
	// SnapshotBroken 表示快照清单读取失败(损坏)。此时 Restore 会保护性拒绝,
	// 前端据此提示用户从备份目录手工恢复(错误信息里带确切路径)。
	SnapshotBroken bool `json:"snapshotBroken"`
	// CodexLoginMaterial 仅 codex:auth.json 含 OAuth 登录材料,
	// 前端据此在接管前提示「登录态将被快照保存,停用接管时找回」(spec §2)。
	CodexLoginMaterial bool `json:"codexLoginMaterial"`
}

// Detect 探测客户端安装/接管/漂移状态。全程只读,任何文件损坏都降级为状态位
// (探测路径的容错策略与写盘路径的「解析失败即中止」相反,刻意分开)。
func Detect(clientID string, binding serverconfig.ClientBindingConfig, relayBaseURL string) (State, error) {
	dir, err := clientDirPath(clientID)
	if err != nil {
		return State{}, err
	}
	state := State{ClientID: clientID}
	if info, statErr := os.Stat(dir); statErr == nil && info.IsDir() {
		state.Installed = true
	}
	state.Managed = liveIsManaged(clientID)
	captured, capturedAt, snapErr := SnapshotInfo(clientID)
	if snapErr != nil {
		// manifest 损坏/读失败降级为状态位:探测是只读路径,整页可用性优先。
		// 保护性拒绝只留给写路径(CaptureOriginal/Restore)。
		state.SnapshotBroken = true
	}
	state.SnapshotCaptured = captured
	state.SnapshotCapturedAt = capturedAt
	if clientID == serverconfig.ClientCodex {
		state.CodexLoginMaterial = codexHasLoginMaterial(codexLiveAuthLoose())
	}
	if binding.Enabled {
		state.Drift = !liveMatchesExpected(clientID, binding, relayBaseURL)
	}
	return state, nil
}

// liveMatchesExpected 逐受管字段比对 live 与「按当前绑定应写入的值」。
// 刻意不做整文件 hash:用户自有配置(hooks、MCP server 等)的变化不算漂移。
func liveMatchesExpected(clientID string, binding serverconfig.ClientBindingConfig, relayBaseURL string) bool {
	if clientID == serverconfig.ClientClaudeCode {
		env := claudeLiveEnvLoose()
		for key, want := range claudeEnvForRelay(relayBaseURL) {
			if got, _ := env[key].(string); got != want {
				return false
			}
		}
		return true
	}
	return codexLiveMatches(binding, relayBaseURL)
}

func codexLiveMatches(binding serverconfig.ClientBindingConfig, relayBaseURL string) bool {
	if key, _ := codexLiveAuthLoose()["OPENAI_API_KEY"].(string); key != serverconfig.RelayPlaceholderKey {
		return false
	}
	configPath, err := codexConfigPath()
	if err != nil {
		return false
	}
	data, err := os.ReadFile(configPath)
	if err != nil {
		return false
	}
	text := string(data)
	expectedBase := strings.TrimRight(relayBaseURL, "/") + "/codex/v1"
	return scanTOMLString(text, "base_url") == expectedBase &&
		scanTOMLString(text, "wire_api") == "responses" &&
		scanTOMLString(text, "model") == serverconfig.TierAlias(serverconfig.DefaultTier(serverconfig.ClientCodex)) &&
		scanTOMLString(text, "model_reasoning_effort") == codexReasoningEffort(binding.ReasoningEffort)
}

// scanTOMLString 逐行扫描 TOML 字符串赋值。不引入 TOML 解析器,对齐外部配置
// 管理工具的文本扫描手法——本应用生成的 config.toml 模板固定,不含多行字符串等边界结构。
func scanTOMLString(configText string, key string) string {
	for _, line := range strings.Split(configText, "\n") {
		trimmed := strings.TrimSpace(line)
		rest, ok := strings.CutPrefix(trimmed, key)
		if !ok {
			continue
		}
		// 前缀之后必须是空白或等号,防止 key=model 误匹配 model_provider
		if rest == "" || (rest[0] != ' ' && rest[0] != '\t' && rest[0] != '=') {
			continue
		}
		rest = strings.TrimSpace(rest)
		rest, ok = strings.CutPrefix(rest, "=")
		if !ok {
			continue
		}
		rest = strings.TrimSpace(rest)
		var value string
		if err := json.Unmarshal([]byte(rest), &value); err == nil {
			return value
		}
		return strings.Trim(rest, `"`)
	}
	return ""
}

// codexHasLoginMaterial 判定 auth 对象是否含真实 OAuth 登录材料
// (对齐外部配置管理工具的三类条件)。OPENAI_API_KEY 不参与判定——
// 中转 key 也写在这个字段,看它会把「只配了中转」误判成「已登录」。
func codexHasLoginMaterial(auth map[string]any) bool {
	if tokens, ok := auth["tokens"].(map[string]any); ok && len(tokens) > 0 {
		return true
	}
	for _, key := range []string{"access_token", "refresh_token", "id_token"} {
		if value, _ := auth[key].(string); strings.TrimSpace(value) != "" {
			return true
		}
	}
	mode, _ := auth["auth_mode"].(string)
	mode = strings.ToLower(strings.TrimSpace(mode))
	return mode != "" && mode != "apikey" && mode != "api_key"
}
```

- [ ] **Step 4: 实现 import.go**

```go
package clients

import (
	"fmt"
	"os"
	"strings"

	serverconfig "cursor/internal/backend/server/config"
)

// ProviderDraft 是从客户端 live 配置读出的第三方渠道草稿,
// 供前端「收录现有配置」预填(spec §3.3 首次接管向导第 1 步)。全程只读。
type ProviderDraft struct {
	ClientID     string `json:"clientId"`
	Found        bool   `json:"found"`
	ProviderType string `json:"providerType"`
	BaseURL      string `json:"baseURL"`
	APIKey       string `json:"apiKey"`
}

// ImportExisting 读取 live 配置里的第三方 BaseURL/Key。
// 本应用自己的占位残留(localhost 地址/占位 key)不算第三方配置,返回 Found=false。
func ImportExisting(clientID string) (ProviderDraft, error) {
	providerType := serverconfig.ClientProviderType(clientID)
	if providerType == "" {
		return ProviderDraft{}, fmt.Errorf("未知客户端 %s", clientID)
	}
	draft := ProviderDraft{ClientID: clientID, ProviderType: providerType}
	baseURL, apiKey := liveThirdPartyTarget(clientID)
	if baseURL == "" || apiKey == "" || isLocalhost(baseURL) || apiKey == serverconfig.RelayPlaceholderKey {
		return draft, nil
	}
	draft.Found = true
	draft.BaseURL = baseURL
	draft.APIKey = apiKey
	return draft, nil
}

func liveThirdPartyTarget(clientID string) (string, string) {
	if clientID == serverconfig.ClientClaudeCode {
		env := claudeLiveEnvLoose()
		baseURL, _ := env["ANTHROPIC_BASE_URL"].(string)
		apiKey, _ := env["ANTHROPIC_AUTH_TOKEN"].(string)
		if strings.TrimSpace(apiKey) == "" {
			apiKey, _ = env["ANTHROPIC_API_KEY"].(string)
		}
		return strings.TrimSpace(baseURL), strings.TrimSpace(apiKey)
	}
	configPath, err := codexConfigPath()
	if err != nil {
		return "", ""
	}
	data, err := os.ReadFile(configPath)
	if err != nil {
		return "", ""
	}
	baseURL := scanTOMLString(string(data), "base_url")
	apiKey, _ := codexLiveAuthLoose()["OPENAI_API_KEY"].(string)
	return strings.TrimSpace(baseURL), strings.TrimSpace(apiKey)
}
```

- [ ] **Step 5: 跑测试确认通过**

Run: `go test ./internal/clients/ -v`
Expected: 全部 PASS。

- [ ] **Step 6: 全量验证 + Commit**

```bash
go build ./... && go test ./... && gofmt -l internal/clients/
git add internal/clients/detect.go internal/clients/import.go internal/clients/detect_test.go
git commit -m "feat(clients): 客户端探测/漂移检测与现有配置收录"
```

---

### Task 6: internal/codexauth 凭据只读持有者

**Files:**
- Create: `internal/codexauth/codexauth.go`
- Test: `internal/codexauth/codexauth_test.go`

**Interfaces:**
- Consumes: `serverconfig.RelayPlaceholderKey`(types.go:30)、`cursor/internal/appdata.RootDir()`(paths.go:18,每次调用重新解析 HOME);标准库 encoding/json、encoding/base64、os、path/filepath、strings、sync、time。**不 import `internal/clients`**(避免依赖环;写方与读方只通过写死的快照路径约定耦合,路径与 `internal/clients/paths.go` 的 `originalDirPath()` 保持一致)。
- Produces(唯一正确服务契约第 1 节;Plan 4 私有端点鉴权与 Task 7 `GetLocalAccountStatus` 消费):
  - 状态常量 `StatusNotLoggedIn`("not-logged-in")/ `StatusOK`("ok")/ `StatusExpired`("expired")/ `StatusInvalidated`("invalidated")
  - `type AccountState struct { Status string; PlanType string; AccountID string; ExpiresAtUnix int64; Source string }`(JSON tag:status/planType/accountId/expiresAtUnix/source;**不含任何 token 原文**,可安全过桥到前端)
  - `func Load() AccountState` / `func Token() string` / `func Status() AccountState` / `func MarkInvalid()`(包级四函数,内部 defaultManager 单例 + sync.RWMutex)
  - **契约实现注记**:Go 不允许包级类型与函数同名(契约里 `type Status string` 与 `func Status() AccountState` 冲突),故状态常量落地为无类型字符串常量、`AccountState.Status` 为 `string`;四个包级函数签名、常量名与 JSON 形态与契约逐字一致,消费方无感知。

- [ ] **Step 1: 写失败测试**

`internal/codexauth/codexauth_test.go`:

```go
package codexauth

import (
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// setTempHome 把 HOME 指向临时目录,绝不触碰真实 ~/.codex、~/.cursorhub。
func setTempHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	return home
}

// fakeJWT 用 base64 手工拼伪 JWT(header.payload.signature),payload 为给定 claims。
func fakeJWT(t *testing.T, claims map[string]any) string {
	t.Helper()
	payload, err := json.Marshal(claims)
	if err != nil {
		t.Fatalf("marshal claims: %v", err)
	}
	encode := base64.RawURLEncoding.EncodeToString
	return encode([]byte(`{"alg":"RS256"}`)) + "." + encode(payload) + ".sig"
}

// writeAuthT 建目录并写 auth.json 形态文件。
func writeAuthT(t *testing.T, path string, value map[string]any) {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatalf("marshal auth: %v", err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}
}

func testLivePath(home string) string {
	return filepath.Join(home, ".codex", "auth.json")
}

func testSnapshotPath(home string) string {
	return filepath.Join(home, ".cursorhub", "clients", "original", "codex-auth.json")
}

func TestLoadNotLoggedInWhenNoFiles(t *testing.T) {
	setTempHome(t)
	state := Load()
	if state.Status != StatusNotLoggedIn || state.Source != "" {
		t.Fatalf("无文件应为 not-logged-in: %+v", state)
	}
	if Token() != "" {
		t.Fatal("无凭据 Token 应为空")
	}
}

func TestLoadLiveTokens(t *testing.T) {
	home := setTempHome(t)
	exp := time.Now().Add(time.Hour).Unix()
	token := fakeJWT(t, map[string]any{"exp": exp, "chatgpt_plan_type": "pro"})
	writeAuthT(t, testLivePath(home), map[string]any{
		"OPENAI_API_KEY": "sk-real",
		"tokens":         map[string]any{"access_token": token, "account_id": "acc-1"},
	})
	state := Load()
	if state.Status != StatusOK || state.PlanType != "pro" || state.AccountID != "acc-1" ||
		state.ExpiresAtUnix != exp || state.Source != "live" {
		t.Fatalf("live 状态不对: %+v", state)
	}
	if Token() != token {
		t.Fatal("Token 应返回 access_token")
	}
}

func TestLoadNestedPlanTypeClaim(t *testing.T) {
	home := setTempHome(t)
	token := fakeJWT(t, map[string]any{
		"exp":                         time.Now().Add(time.Hour).Unix(),
		"https://api.openai.com/auth": map[string]any{"chatgpt_plan_type": "plus"},
	})
	writeAuthT(t, testLivePath(home), map[string]any{"tokens": map[string]any{"access_token": token}})
	if state := Load(); state.PlanType != "plus" {
		t.Fatalf("嵌套 planType 未取到: %+v", state)
	}
}

func TestLoadExpired(t *testing.T) {
	home := setTempHome(t)
	token := fakeJWT(t, map[string]any{"exp": time.Now().Add(-time.Hour).Unix()})
	writeAuthT(t, testLivePath(home), map[string]any{"tokens": map[string]any{"access_token": token}})
	if state := Load(); state.Status != StatusExpired {
		t.Fatalf("过期 JWT 应为 expired: %+v", state)
	}
}

func TestLoadFallsBackToSnapshotWhenLivePlaceholder(t *testing.T) {
	home := setTempHome(t)
	// live 是接管占位(无 tokens 段),真实凭据被接管引擎整份保留在快照里
	writeAuthT(t, testLivePath(home), map[string]any{"OPENAI_API_KEY": "cursorhub-relay"})
	token := fakeJWT(t, map[string]any{"exp": time.Now().Add(time.Hour).Unix(), "chatgpt_plan_type": "pro"})
	writeAuthT(t, testSnapshotPath(home), map[string]any{
		"tokens": map[string]any{"access_token": token, "account_id": "acc-2"},
	})
	state := Load()
	if state.Status != StatusOK || state.Source != "snapshot" || state.AccountID != "acc-2" {
		t.Fatalf("应回退接管快照: %+v", state)
	}
	if Token() != token {
		t.Fatalf("Token 永不返回占位 key: %q", Token())
	}
}

func TestMarkInvalidAndRecovery(t *testing.T) {
	home := setTempHome(t)
	first := fakeJWT(t, map[string]any{"exp": time.Now().Add(time.Hour).Unix(), "jti": "a"})
	writeAuthT(t, testLivePath(home), map[string]any{"tokens": map[string]any{"access_token": first}})
	if state := Load(); state.Status != StatusOK {
		t.Fatalf("前置失败: %+v", state)
	}
	MarkInvalid()
	if state := Status(); state.Status != StatusInvalidated {
		t.Fatalf("MarkInvalid 后应为 invalidated: %+v", state)
	}
	// token 未变时重新 Load 仍是 invalidated:服务端作废与 JWT exp 无关(约束丙)
	if state := Load(); state.Status != StatusInvalidated {
		t.Fatalf("同 token 重新 Load 应保持 invalidated: %+v", state)
	}
	// 用户重跑 codex login 换了新 token → 状态机自动回正常
	second := fakeJWT(t, map[string]any{"exp": time.Now().Add(time.Hour).Unix(), "jti": "b"})
	writeAuthT(t, testLivePath(home), map[string]any{"tokens": map[string]any{"access_token": second}})
	if state := Load(); state.Status != StatusOK {
		t.Fatalf("换新 token 应回 ok: %+v", state)
	}
}
```

- [ ] **Step 2: 跑测试确认失败**

Run: `go test ./internal/codexauth/ -v`
Expected: 编译失败(包不存在 / `Load` 未定义)。

- [ ] **Step 3: 实现 codexauth.go**

```go
// Package codexauth 是本机 Codex 账号凭据的唯一权威持有者(只读)。
// 读取顺序:live ~/.codex/auth.json(未被接管时)→ 接管快照
// ~/.cursorhub/clients/original/codex-auth.json(接管后 live 只剩占位 key,
// 真实 OAuth 材料被接管引擎整份保留在快照里,见 Global Constraints 甲/乙)。
// 本包是该快照的唯一权威读取方;接管引擎(internal/clients)只写不读、
// 不解析 JWT、不用 token 发任何请求。
// V1 只读不刷新(Global Constraints 丙):不轮换 refresh token(会与 Codex CLI
// 互相踢下线)、不做「JWT 未过期即有效」的预判(实测存在未过期但服务端已作废),
// 仅在上游 401 token_invalidated 时经 MarkInvalid 置位。
package codexauth

import (
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"cursor/internal/appdata"
	serverconfig "cursor/internal/backend/server/config"
)

// 本机 Codex 账号状态机取值。用无类型字符串常量而非具名类型:
// Go 不允许包级类型与函数同名(会与下方 func Status 冲突),JSON 形态不受影响。
const (
	StatusNotLoggedIn = "not-logged-in" // 本机无 OAuth 登录材料
	StatusOK          = "ok"            // 有材料且 JWT 未过期(不保证服务端未作废,见约束丙)
	StatusExpired     = "expired"       // access_token 的 JWT exp 已过
	StatusInvalidated = "invalidated"   // 收到 401 token_invalidated 后置位
)

// AccountState 不含任何 token 原文,可安全经 bridge 过桥到前端。
type AccountState struct {
	Status        string `json:"status"`
	PlanType      string `json:"planType"`      // JWT claim chatgpt_plan_type;解析失败为空
	AccountID     string `json:"accountId"`     // tokens.account_id
	ExpiresAtUnix int64  `json:"expiresAtUnix"` // access_token 的 JWT exp(Unix 秒);0 = 未知
	Source        string `json:"source"`        // "live" | "snapshot" | ""
}

// manager 是包级单例:缓存最近一次 Load 的凭据与状态。
type manager struct {
	mu          sync.RWMutex
	loaded      bool
	token       string
	state       AccountState
	invalidated string // MarkInvalid 记住的被作废 token,Load 读到不同值时自动清除
}

var defaultManager manager

// livePath / snapshotPath 每次调用重新解析 HOME(appdata.RootDir 同样如此),
// 保证测试可用 t.Setenv("HOME") 重定向。快照路径写死,与 internal/clients/paths.go
// 的 originalDirPath 保持一致但不 import 该包,避免依赖环。
func livePath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".codex", "auth.json"), nil
}

func snapshotPath() string {
	return filepath.Join(appdata.RootDir(), "clients", "original", "codex-auth.json")
}

// Load 重新读盘并刷新缓存。只读不刷新;任何失败降级 not-logged-in,绝不报错中断。
func Load() AccountState {
	defaultManager.mu.Lock()
	defer defaultManager.mu.Unlock()
	return defaultManager.loadLocked()
}

func (m *manager) loadLocked() AccountState {
	token, accountID, source := readCredentials()
	m.loaded = true
	m.token = token
	if token != "" && m.invalidated != "" && token != m.invalidated {
		m.invalidated = "" // 用户重跑 codex login 换了新 token,自动回到正常状态机
	}
	m.state = buildState(token, accountID, source, m.invalidated)
	return m.state
}

// readCredentials 决定凭据来源:live 的 OPENAI_API_KEY 非占位 key 且含 tokens 段
// → 用 live;否则读接管快照(本包是该快照的唯一权威读取方)。
func readCredentials() (token string, accountID string, source string) {
	if path, err := livePath(); err == nil {
		if liveToken, liveAccount, ok := credentialsFrom(path); ok {
			return liveToken, liveAccount, "live"
		}
	}
	if snapToken, snapAccount, ok := credentialsFrom(snapshotPath()); ok {
		return snapToken, snapAccount, "snapshot"
	}
	return "", "", ""
}

// credentialsFrom 宽松读取一份 auth.json:占位 key 或 tokens 段缺失都视为无凭据。
func credentialsFrom(path string) (string, string, bool) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", "", false
	}
	var value map[string]any
	if json.Unmarshal(data, &value) != nil {
		return "", "", false
	}
	if key, _ := value["OPENAI_API_KEY"].(string); key == serverconfig.RelayPlaceholderKey {
		return "", "", false
	}
	tokens, ok := value["tokens"].(map[string]any)
	if !ok {
		return "", "", false
	}
	accessToken, _ := tokens["access_token"].(string)
	if strings.TrimSpace(accessToken) == "" {
		return "", "", false
	}
	accountID, _ := tokens["account_id"].(string)
	return accessToken, accountID, true
}

// buildState 由凭据推导状态机:无材料→not-logged-in;被作废且 token 未变→invalidated;
// exp 已过→expired;其余→ok。invalidated 优先于 expired:服务端作废与 exp 无关。
func buildState(token, accountID, source, invalidated string) AccountState {
	if token == "" {
		return AccountState{Status: StatusNotLoggedIn}
	}
	exp, planType := parseJWTClaims(token)
	state := AccountState{
		Status:        StatusOK,
		PlanType:      planType,
		AccountID:     accountID,
		ExpiresAtUnix: exp,
		Source:        source,
	}
	if invalidated != "" && token == invalidated {
		state.Status = StatusInvalidated
		return state
	}
	if exp > 0 && exp < time.Now().Unix() {
		state.Status = StatusExpired
	}
	return state
}

// parseJWTClaims 解码 JWT 第二段(base64.RawURLEncoding,不做签名校验,只读元数据):
// exp 与 chatgpt_plan_type(顶层缺失时取嵌套 "https://api.openai.com/auth" 下同名键)。
func parseJWTClaims(token string) (exp int64, planType string) {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return 0, ""
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return 0, ""
	}
	var claims map[string]any
	if json.Unmarshal(payload, &claims) != nil {
		return 0, ""
	}
	if value, ok := claims["exp"].(float64); ok {
		exp = int64(value)
	}
	planType, _ = claims["chatgpt_plan_type"].(string)
	if planType == "" {
		if nested, ok := claims["https://api.openai.com/auth"].(map[string]any); ok {
			planType, _ = nested["chatgpt_plan_type"].(string)
		}
	}
	return exp, planType
}

// Token 返回缓存的 access_token;无凭据返回 ""(永不返回占位 key——
// 占位 key 在 credentialsFrom 就被拒之门外)。从未 Load 过时内部先 Load 一次。
func Token() string {
	defaultManager.mu.Lock()
	defer defaultManager.mu.Unlock()
	if !defaultManager.loaded {
		defaultManager.loadLocked()
	}
	return defaultManager.token
}

// Status 返回缓存状态(不读盘);从未 Load 过时内部先 Load 一次。
func Status() AccountState {
	defaultManager.mu.Lock()
	defer defaultManager.mu.Unlock()
	if !defaultManager.loaded {
		defaultManager.loadLocked()
	}
	return defaultManager.state
}

// MarkInvalid 收到上游 401 token_invalidated 时调用:记住被作废的 token 值,
// 后续 Load 读到不同 token(用户重跑 codex login)时自动回到正常状态机。
func MarkInvalid() {
	defaultManager.mu.Lock()
	defer defaultManager.mu.Unlock()
	if defaultManager.token == "" {
		return
	}
	defaultManager.invalidated = defaultManager.token
	defaultManager.state.Status = StatusInvalidated
}
```

- [ ] **Step 4: 跑测试确认通过**

Run: `go test ./internal/codexauth/ -v`
Expected: 6 个测试 PASS。

- [ ] **Step 5: 全量验证 + Commit**

```bash
go build ./... && go test ./... && gofmt -l internal/codexauth/
git add internal/codexauth/
git commit -m "feat(codexauth): 本机 Codex 凭据只读持有者"
```

---

### Task 7: ProxyService 服务方法 + bridge 转发

**Files:**
- Create: `internal/client/clients.go`
- Create: `internal/client/local_account.go`
- Modify: `internal/bridge/proxy.go`(顶部 DTO 别名区追加 3 个别名;文件末尾追加 6 个转发方法)
- Test: `internal/client/local_account_test.go`(`detectLocalClaudeAccount` 是纯函数可单测);其余为纯装配(`ProxyService` 构造依赖 Wails 运行时),验证靠 `go build` + 引擎层已有测试

**Interfaces:**
- Consumes: Task 4/5 的 `clients.Apply/Restore/Detect/ImportExisting/SnapshotInfo/State/ProviderDraft`;Task 6 的 `codexauth.Load/AccountState`;既有 `s.relayHost`(service.go:44)、`relay.Host.BaseURL/IsRunning`(relay/host.go:70/78)、`s.LoadUserConfig/SaveUserConfig`(config.go:16/35)。
- Produces(Plan 5 前端与 Task 8 依赖的确切签名):
  - `type ClientTakeoverState = clients.State` / `type ClientProviderDraft = clients.ProviderDraft`(client 包)
  - `type LocalCodexAccountState = codexauth.AccountState` / `type LocalClaudeAccountInfo struct { Detected bool; OrganizationType string }`(JSON tag:detected/organizationType)/ `type LocalAccountStatus struct { Codex LocalCodexAccountState; Claude LocalClaudeAccountInfo }`(JSON tag:codex/claude)
  - `func (s *ProxyService) ListClientStates() ([]ClientTakeoverState, error)`
  - `func (s *ProxyService) ApplyClientTakeover(clientID string) (ClientTakeoverState, error)`
  - `func (s *ProxyService) RestoreClientTakeover(clientID string) (ClientTakeoverState, error)`(先关持久化开关再写 live)
  - `func (s *ProxyService) DetectClientDrift(clientID string) (ClientTakeoverState, error)`
  - `func (s *ProxyService) ImportClientProviderDraft(clientID string) (ClientProviderDraft, error)`
  - `func (s *ProxyService) GetLocalAccountStatus() LocalAccountStatus`(每次调用重新探测,无 error 返回值,失败降级零值)
  - Task 8 消费:`func (s *ProxyService) applyEnabledClients(cfg serverconfig.Config) error` / `restoreCapturedClients(cfg serverconfig.Config) error` / `relayClientBaseURL() string`
  - bridge 侧同名 6 方法 + `ClientTakeoverState`/`ClientProviderDraft`/`LocalAccountStatus` 别名
  - 【裁定】不存在 `RepairClientTakeover`:「检测并修复」是组合语义,由前端用 DetectClientDrift + ApplyClientTakeover / RestoreClientTakeover 组合实现(Plan 5)

- [ ] **Step 1: 实现 internal/client/clients.go**

```go
package client

import (
	"errors"
	"fmt"
	"strings"

	serverconfig "cursor/internal/backend/server/config"
	clientsengine "cursor/internal/clients"
)

// ClientTakeoverState / ClientProviderDraft 是暴露给前端的接管状态与收录草稿 DTO。
type ClientTakeoverState = clientsengine.State

// ClientProviderDraft 是「收录现有配置」的只读草稿。
type ClientProviderDraft = clientsengine.ProviderDraft

// managedClientIDs 是接管体系支持的客户端固定清单。
func managedClientIDs() []string {
	return []string{serverconfig.ClientClaudeCode, serverconfig.ClientCodex}
}

// relayClientBaseURL 返回客户端配置里应写入的中继根地址:
// relay 运行中取实际监听地址(端口 0 时才与配置不同),否则回退配置值,
// 保证未启动服务时探测/预览也能算出期望值。
func (s *ProxyService) relayClientBaseURL() string {
	if s != nil && s.relayHost != nil && s.relayHost.IsRunning() {
		return s.relayHost.BaseURL()
	}
	cfg, err := s.LoadUserConfig()
	if err != nil || strings.TrimSpace(cfg.RelayListenAddr) == "" {
		return "http://" + serverconfig.DefaultRelayListenAddr
	}
	return "http://" + cfg.RelayListenAddr
}

// ListClientStates 返回全部受管客户端的探测状态(「客户端接入」列表页数据源)。
// manifest 损坏不会让本方法整体失败:Detect 把它降级为 State.SnapshotBroken,
// 列表页保持可用,由前端在该客户端卡片上提示手工恢复。
func (s *ProxyService) ListClientStates() ([]ClientTakeoverState, error) {
	cfg, err := s.LoadUserConfig()
	if err != nil {
		return nil, err
	}
	base := s.relayClientBaseURL()
	states := make([]ClientTakeoverState, 0, 2)
	for _, clientID := range managedClientIDs() {
		state, detectErr := clientsengine.Detect(clientID, cfg.Clients[clientID], base)
		if detectErr != nil {
			return nil, detectErr
		}
		states = append(states, state)
	}
	return states, nil
}

// ApplyClientTakeover 对单个客户端执行接管写盘。要求绑定已启用:
// 开关状态是权威配置,先 SaveUserConfig 再调本方法,写盘失败开关仍为开、
// 状态以 Drift 呈现,用户可重试或停用。
func (s *ProxyService) ApplyClientTakeover(clientID string) (ClientTakeoverState, error) {
	cfg, err := s.LoadUserConfig()
	if err != nil {
		return ClientTakeoverState{}, err
	}
	binding, ok := cfg.Clients[clientID]
	if !ok || !binding.Enabled {
		return ClientTakeoverState{}, fmt.Errorf("客户端 %s 未启用接管,请先保存启用状态", clientID)
	}
	base := s.relayClientBaseURL()
	if err := clientsengine.Apply(clientID, binding, base); err != nil {
		return ClientTakeoverState{}, err
	}
	return clientsengine.Detect(clientID, binding, base)
}

// RestoreClientTakeover 恢复原始快照并停用绑定。顺序刻意为
// 「先关持久化开关,再写 live」:若中途崩溃,下次启动的幂等重放不会把
// 已恢复的配置又接管回去(对齐外部配置管理工具的恢复顺序)。
func (s *ProxyService) RestoreClientTakeover(clientID string) (ClientTakeoverState, error) {
	cfg, err := s.LoadUserConfig()
	if err != nil {
		return ClientTakeoverState{}, err
	}
	binding, ok := cfg.Clients[clientID]
	if ok && binding.Enabled {
		binding.Enabled = false
		cfg.Clients[clientID] = binding
		if err := s.SaveUserConfig(cfg); err != nil {
			return ClientTakeoverState{}, err
		}
	}
	if err := clientsengine.Restore(clientID); err != nil {
		return ClientTakeoverState{}, err
	}
	return clientsengine.Detect(clientID, binding, s.relayClientBaseURL())
}

// DetectClientDrift 重新探测单个客户端状态(「检测并修复」入口的检测半边;
// 修复半边即 ApplyClientTakeover 重放或 RestoreClientTakeover 恢复)。
func (s *ProxyService) DetectClientDrift(clientID string) (ClientTakeoverState, error) {
	cfg, err := s.LoadUserConfig()
	if err != nil {
		return ClientTakeoverState{}, err
	}
	return clientsengine.Detect(clientID, cfg.Clients[clientID], s.relayClientBaseURL())
}

// ImportClientProviderDraft 读取客户端 live 配置里的第三方渠道供收录(只读不写)。
func (s *ProxyService) ImportClientProviderDraft(clientID string) (ClientProviderDraft, error) {
	return clientsengine.ImportExisting(clientID)
}

// applyEnabledClients 对所有启用绑定的客户端重新 apply。
// 幂等,兼作崩溃残留自愈(spec §4.5-1);单客户端失败不阻断其余客户端。
func (s *ProxyService) applyEnabledClients(cfg serverconfig.Config) error {
	var finalErr error
	base := s.relayClientBaseURL()
	for _, clientID := range managedClientIDs() {
		binding, ok := cfg.Clients[clientID]
		if !ok || !binding.Enabled {
			continue
		}
		if err := clientsengine.Apply(clientID, binding, base); err != nil {
			finalErr = errors.Join(finalErr, fmt.Errorf("接管 %s 失败: %w", clientID, err))
		}
	}
	return finalErr
}

// restoreCapturedClients 恢复所有「已启用且已捕获快照」的客户端。
// 从未接管过(无快照)的跳过;不翻动 Enabled 开关——停止服务只是临时恢复,
// 下次启动仍按开关重新接管,「停用接管」语义由 RestoreClientTakeover 承担。
func (s *ProxyService) restoreCapturedClients(cfg serverconfig.Config) error {
	var finalErr error
	for _, clientID := range managedClientIDs() {
		binding, ok := cfg.Clients[clientID]
		if !ok || !binding.Enabled {
			continue
		}
		captured, _, err := clientsengine.SnapshotInfo(clientID)
		if err != nil {
			finalErr = errors.Join(finalErr, err)
			continue
		}
		if !captured {
			continue
		}
		if err := clientsengine.Restore(clientID); err != nil {
			finalErr = errors.Join(finalErr, fmt.Errorf("恢复 %s 失败: %w", clientID, err))
		}
	}
	return finalErr
}
```

- [ ] **Step 2: 实现 internal/client/local_account.go(本机账号状态查询)**

先写失败测试 `internal/client/local_account_test.go`:

```go
package client

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDetectLocalClaudeAccount(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	// 无文件 → 未检测到
	if info := detectLocalClaudeAccount(); info.Detected {
		t.Fatalf("无文件不应检测到: %+v", info)
	}
	path := filepath.Join(home, ".claude.json")
	// 非法 JSON → 降级未检测到,绝不报错
	if err := os.WriteFile(path, []byte(`{broken`), 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}
	if info := detectLocalClaudeAccount(); info.Detected {
		t.Fatal("非法 JSON 应降级未检测到")
	}
	// 含 oauthAccount → 检测到,带 organizationType 元数据
	body := `{"oauthAccount":{"organizationType":"claude_pro","emailAddress":"x@example.com"}}`
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}
	info := detectLocalClaudeAccount()
	if !info.Detected || info.OrganizationType != "claude_pro" {
		t.Fatalf("应检测到 claude_pro: %+v", info)
	}
	// oauthAccount 缺 organizationType → Detected=true 但类型为空
	if err := os.WriteFile(path, []byte(`{"oauthAccount":{}}`), 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}
	info = detectLocalClaudeAccount()
	if !info.Detected || info.OrganizationType != "" {
		t.Fatalf("缺 organizationType 应为空: %+v", info)
	}
}
```

再实现 `internal/client/local_account.go`:

```go
package client

import (
	"encoding/json"
	"os"
	"path/filepath"

	"cursor/internal/codexauth"
)

// LocalCodexAccountState 复用 codexauth 的状态 DTO(不含任何 token 原文)。
type LocalCodexAccountState = codexauth.AccountState

// LocalClaudeAccountInfo 是 Claude 本机登录的只读元数据(纯元数据,永不含令牌;
// 读 ~/.claude.json 的 oauthAccount)。Claude 订阅令牌不可复用(条款禁止 + 服务端
// 拒绝),本应用对 Claude 侧只做识别与引导,绝不尝试解密 Keychain 或复用订阅令牌。
type LocalClaudeAccountInfo struct {
	Detected         bool   `json:"detected"`         // ~/.claude.json 存在且含 oauthAccount 对象
	OrganizationType string `json:"organizationType"` // oauthAccount.organizationType(如 claude_pro / claude_max);缺失为空
}

// LocalAccountStatus 是「模型接入」页本机账号卡片的数据源。
type LocalAccountStatus struct {
	Codex  LocalCodexAccountState `json:"codex"`
	Claude LocalClaudeAccountInfo `json:"claude"`
}

// GetLocalAccountStatus 每次调用重新探测本机账号:Codex 半边 = codexauth.Load()
// (重新读盘),Claude 半边 = ~/.claude.json 宽松读取。无 error 返回值,
// 任何失败降级零值——探测失败不该打断前端页面。
func (s *ProxyService) GetLocalAccountStatus() LocalAccountStatus {
	return LocalAccountStatus{
		Codex:  codexauth.Load(),
		Claude: detectLocalClaudeAccount(),
	}
}

// detectLocalClaudeAccount 宽松读取 ~/.claude.json 顶层 oauthAccount 对象的
// organizationType 元数据。任何失败降级 Detected=false;绝不读 Keychain、绝不含令牌。
func detectLocalClaudeAccount() LocalClaudeAccountInfo {
	home, err := os.UserHomeDir()
	if err != nil {
		return LocalClaudeAccountInfo{}
	}
	data, err := os.ReadFile(filepath.Join(home, ".claude.json"))
	if err != nil {
		return LocalClaudeAccountInfo{}
	}
	var root map[string]any
	if json.Unmarshal(data, &root) != nil {
		return LocalClaudeAccountInfo{}
	}
	account, ok := root["oauthAccount"].(map[string]any)
	if !ok {
		return LocalClaudeAccountInfo{}
	}
	organizationType, _ := account["organizationType"].(string)
	return LocalClaudeAccountInfo{Detected: true, OrganizationType: organizationType}
}
```

Run: `go test ./internal/client/ -run TestDetectLocalClaudeAccount -v`
Expected: PASS。

- [ ] **Step 3: bridge/proxy.go 加 DTO 别名与转发**

顶部 DTO 别名区(`LicenseActivateResult` 别名之后)追加:

```go
// ClientTakeoverState 是客户端接管状态 DTO。
type ClientTakeoverState = client.ClientTakeoverState

// ClientProviderDraft 是客户端现有配置收录草稿 DTO。
type ClientProviderDraft = client.ClientProviderDraft

// LocalAccountStatus 是本机 Codex/Claude 账号状态 DTO(不含任何令牌原文)。
type LocalAccountStatus = client.LocalAccountStatus
```

文件末尾追加:

```go
// ListClientStates 返回全部受管客户端的接管状态。
func (s *ProxyService) ListClientStates() ([]ClientTakeoverState, error) {
	return s.core.ListClientStates()
}

// ApplyClientTakeover 对指定客户端执行接管写盘。
func (s *ProxyService) ApplyClientTakeover(clientID string) (ClientTakeoverState, error) {
	return s.core.ApplyClientTakeover(clientID)
}

// RestoreClientTakeover 恢复原始配置并停用接管。
func (s *ProxyService) RestoreClientTakeover(clientID string) (ClientTakeoverState, error) {
	return s.core.RestoreClientTakeover(clientID)
}

// DetectClientDrift 重新探测指定客户端的接管/漂移状态。
func (s *ProxyService) DetectClientDrift(clientID string) (ClientTakeoverState, error) {
	return s.core.DetectClientDrift(clientID)
}

// ImportClientProviderDraft 读取客户端现有第三方配置草稿(只读)。
func (s *ProxyService) ImportClientProviderDraft(clientID string) (ClientProviderDraft, error) {
	return s.core.ImportClientProviderDraft(clientID)
}

// GetLocalAccountStatus 探测本机 Codex/Claude 账号状态(只读元数据,不含令牌)。
func (s *ProxyService) GetLocalAccountStatus() LocalAccountStatus {
	return s.core.GetLocalAccountStatus()
}
```

注意:`wails3 generate bindings` **本计划不跑**(生成物落在 frontend 目录,属 Plan 5 范围;研究报告 r6 第 (a) 节已给出确切命令,Plan 5 首个任务执行)。

- [ ] **Step 4: 编译与既有测试**

Run: `go build ./... && go test ./...`
Expected: 全绿。

- [ ] **Step 5: Commit**

```bash
gofmt -l internal/client/ internal/bridge/
git add internal/client/clients.go internal/client/local_account.go internal/client/local_account_test.go internal/bridge/proxy.go
git commit -m "feat(client): 客户端接管与本机账号服务方法及桥接"
```

---

### Task 8: 生命周期接线(StartProxy 重放 / StopProxy·Shutdown 恢复)+ 全量验证

**Files:**
- Modify: `internal/client/lifecycle.go`(三处插入,语义锚点见下;当前行号:StartProxy 收尾 136-137、StopProxy relay 停止块 166-171、ShutdownForQuit relay 停止块 298-302)
- Test: 无新增单测(装配层;引擎行为已被 internal/clients 测试钉死),验证靠 build + 全量测试 + 证据收集

**Interfaces:**
- Consumes: Task 7 的 `applyEnabledClients/restoreCapturedClients`;既有 `fail(step, err)` 闭包、`s.setLastError/emitState`、`logger`。
- Produces: 无新导出;行为契约——StartProxy 成功后所有 enabled 客户端已被接管(失败降级为 lastError,不拉垮服务);StopProxy/ShutdownForQuit 在停 relay **之前**尝试恢复(客户端最后的在途请求不打到已关闭端口),且**恢复失败一律不阻断停机**:StopProxy 与 ShutdownForQuit 同用降级语义(错误并入 lastError,继续停 relay/清 Cursor 设置/停 backend),绝不因 manifest 损坏等恢复故障把服务卡在「MITM 已停、relay 未停」的半停机死局。

- [ ] **Step 1: StartProxy 接管重放**

`internal/client/lifecycle.go` StartProxy 中,把 ApplyCursorSettings 成功后的收尾两行:

```go
	s.setLastError(nil)
	s.emitState()
	state := s.GetState()
```

改为:

```go
	// 服务链路全部就绪后再接管 CLI 客户端:幂等重放,兼作崩溃残留自愈(spec §4.5-1)。
	// 单个客户端文件损坏不拉垮整个服务启动(Cursor 主链路无辜),只降级为 lastError。
	if takeoverErr := s.applyEnabledClients(cfg); takeoverErr != nil {
		logger.Errorf("apply client takeover failed err=%v", takeoverErr)
		s.setLastError(fmt.Errorf("服务已启动,但客户端接管未完全生效: %w", takeoverErr))
	} else {
		s.setLastError(nil)
	}
	s.emitState()
	state := s.GetState()
```

(`cfg` 即 StartProxy 开头 `s.LoadUserConfig()` 的返回值,同一次调用内无需重载。)

- [ ] **Step 2: StopProxy 先恢复再停 relay(降级语义,绝不 fail-fast)**

两处小改。第一处:在 StopProxy 的 relay 停止块(锚点:`if s.relayHost != nil && s.relayHost.IsRunning() {` + `logger.Infof("stopping relay ...`)**之前**插入:

```go
	// 先把被接管客户端恢复原始快照,再停 relay:恢复期间 relay 仍在,
	// 客户端最后的在途请求不至于打到已关闭端口。不翻 Enabled 开关,
	// 下次启动按开关重新接管(「停用接管」走 RestoreClientTakeover)。
	// 恢复失败(含 manifest 损坏)刻意不走 fail():与 ShutdownForQuit 相同的
	// 降级语义——继续停机流程,错误收进 restoreErr 最后落 lastError。
	// 否则会卡死在「MITM 已停、relay 未停、Cursor 设置未清」的半停机状态,
	// 且 manifest 损坏时重试永远失败,用户连停止服务都做不到。
	var restoreErr error
	if cfgForRestore, cfgErr := s.LoadUserConfig(); cfgErr != nil {
		restoreErr = fmt.Errorf("读取配置失败,跳过客户端恢复: %w", cfgErr)
	} else if err := s.restoreCapturedClients(cfgForRestore); err != nil {
		restoreErr = err
	}
	if restoreErr != nil {
		logger.Errorf("restore clients on stop failed err=%v", restoreErr)
	}
```

第二处:把 StopProxy 收尾的:

```go
	s.setLastError(nil)
	s.emitState()
	state := s.GetState()
```

改为:

```go
	if restoreErr != nil {
		restoreErr = fmt.Errorf("服务已停止,但客户端配置恢复失败: %w", restoreErr)
		s.setLastError(restoreErr)
	} else {
		s.setLastError(nil)
	}
	s.emitState()
	state := s.GetState()
```

并把该函数最后的 `return state, nil` 改为 `return state, restoreErr`(停机各步全部完成后才返回;恢复失败时 error 非 nil 供前端提示,但所有停止动作已执行完毕,不存在中途 abort)。manifest 损坏场景下用户的出路:错误信息(来自 Task 2 的 `loadManifest`)已包含 manifest 路径与备份目录路径,配合 Detect 的 `SnapshotBroken` 状态位,前端可引导手工恢复;服务本身照常停止。

- [ ] **Step 3: ShutdownForQuit 尽力恢复**

在 ShutdownForQuit 的 relay 停止块(锚点:`if s.relayHost != nil {` + `if err := s.relayHost.Stop(ctx); err != nil && !errors.Is(err, context.Canceled) {`)**之前**插入:

```go
	// 退出前尽力恢复被接管客户端;失败并入 finalErr,不阻断退出流程。
	if cfg, err := s.LoadUserConfig(); err == nil {
		if err := s.restoreCapturedClients(cfg); err != nil {
			finalErr = errors.Join(finalErr, err)
		}
	}
```

- [ ] **Step 4: 编译与全量测试**

Run: `go build ./... && go test ./...`
Expected: 全绿(引擎层 20+ 测试 + 既有全部测试无回归)。

- [ ] **Step 5: 验证基线 + 证据收集**

```bash
go build ./... && go test ./... && git diff --check && gofmt -l internal/
go test ./internal/clients/ -v 2>&1 | tail -40
```

把第二条命令的输出(全部 PASS 列表)贴进任务完成报告,作为「快照/备份/原子写/回滚/漂移」行为的证据。**不做真实 `~/.claude`/`~/.codex` 的手动 smoke**——真机文件属高敏感,留待 Plan 5 前端向导联调时在使用者知情下验证;引擎行为已被临时 HOME 测试全覆盖。

- [ ] **Step 6: Commit**

```bash
git add internal/client/lifecycle.go
git commit -m "feat(client): 接管引擎接入服务生命周期"
```

---

## Self-Review 记录

- **Spec 覆盖**:本计划覆盖 spec §4.2(Client takeover 行:快照/备份/原子写/env 合并/双文件回滚/非法 JSON 拒写)、§4.1(客户端侧落盘的确切 env 键与 config.toml 模板)、§4.5-1/2(启动重放自愈、停止/退出恢复)、§4.5-3 的引擎半边(检测 + 恢复原语;「检测并修复」按钮 UI 在 Plan 5)、§2 官方账号语义(Restore=恢复快照;Codex OAuth 材料检测供前端提示)、§3.2 空态检测与 §3.3 收录现有配置的数据面(Detect.Installed / ImportExisting)。§4.3(responses↔chat)→ Plan 3;§3 全部 UI / 托盘 / i18n / bindings 生成 → Plan 5;本机账号渠道后端(credentialSource 全链路 + 私有端点)→ Plan 4(其凭据经本计划的 codexauth 提供)。
- **与 spec 的一处偏差(有意)**:spec §4.2 写备份目录为 `~/.cursorhub/backups/`,本计划按任务书采用 `~/.cursorhub/clients/backups/`(与 `clients/original/` 同级,客户端接管的产物集中一个子树,便于将来整体清理),Plan 5 文案展示路径时以本计划为准。
- **残留清洗(启动顺序陷阱)**:外部配置管理工具的解法是"先用内存里的真实 provider 覆写 live 再捕获",CursorHub 中继模式下客户端侧没有"真实 provider 配置"可覆写,故改为捕获时清洗(Claude 剥 8 受管键、Codex auth 剥占位 key 保 OAuth、config 清空为官方默认),同样保证快照永不含 localhost 占位;`CaptureOriginal` 幂等锚定在 manifest 条目存在性上,一旦捕获永不回退。
- **manifest 损坏失效模式(批评修订)**:分层降级设计——写路径(`CaptureOriginal`/`Restore`)保护性拒绝且错误信息带手工出路(manifest 路径 + 备份目录);只读路径(`Detect`/`ListClientStates`)降级为 `State.SnapshotBroken` 状态位,列表页不整体失败;停机路径 StopProxy 与 ShutdownForQuit 同用降级语义(恢复失败不阻断停机,错误落 lastError),消除「MITM 已停、relay 未停」半停机死局。刻意不做 manifest 自动重建:重建会丢 `existed=false` 语义导致 Restore 误删/漏删,损坏时的正确出路是备份目录手工恢复(每次写盘前的备份仍在)。StartProxy 侧 `applyEnabledClients` 因 `CaptureOriginal` 拒绝而失败时,既有降级(lastError)已覆盖,服务不受拖累。
- **占位符扫描**:全文无 TBD/TODO/"类似 Task N";Task 7 的"bindings 不跑"是明确的范围决定并给出 Plan 5 落点,非占位。
- **类型一致性**:`clients.State`/`ProviderDraft` 在 Task 5 定义、Task 7 以类型别名透传到 client/bridge 两层(与既有 `ProxyState`/`LicenseStatus` 别名链模式一致);`codexauth.AccountState` 在 Task 6 定义、Task 7 以 `LocalCodexAccountState` 别名透传;`rollbackFile` 在 Task 2 定义、Task 4 复用;`codexReasoningEffort`/`claudeEnvForRelay` 在写盘(Task 3/4)与漂移比对(Task 5)两侧共用同一函数,保证"期望值"永远等于"写入值"。
- **codexauth 所有权闭环(本次合并的核心决策)**:`~/.codex/auth.json` 的写方(接管引擎,占位 key + 整份快照)与读方(codexauth,凭据持有)在本计划同期落地,「谁拥有该文件」从第一天起只有一个答案,不依赖跨计划口头约定;快照整份保留(约束甲)+ 路径写死且唯一权威读取方(约束乙)+ 只读不刷新(约束丙)三条硬约束钉死。codexauth 不 import internal/clients(无依赖环),双方只通过写死的快照路径耦合。
- **依赖无环**:Task 1→2→3→4→5→6→7→8 严格单向(Task 6 codexauth 只依赖 appdata/serverconfig,与 Task 1-5 的 internal/clients 互不 import);每任务收尾可编译、测试通过。internal/clients 只依赖 appdata/logger/serverconfig,不依赖 internal/client(反向单依赖)。
- **函数/文件规模**:所有函数 ≤50 行(最长 `CaptureOriginal`/`applyCodex` 约 35 行);最大文件 snapshot.go 约 250 行(含注释),≤300。
