# Cursor CA 证书模块 Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 把 Cursor 的 CA 证书从「启动服务时静默安装」改成「用户在说明后主动点击才安装」，并在 Cursor 页给出可见的证书状态与移除入口。

**Architecture:** 把 `ApplyCursorSettings` 拆成三段职责（持久信任 / legacy 清理 / 会话态），启动只走会话态且以信任状态为门禁；新增按 CN 枚举信任库的跨平台原语来判定信任与孤儿；前端新增一张全宽证书卡。

**Tech Stack:** Go 1.26 + Wails v3 + Vue 3 + Tailwind；macOS 用 `security`，Windows 用 `certutil`（提权经 PowerShell）。

设计依据：[docs/superpowers/specs/2026-08-20-cursor-ca-module-design.md](../specs/2026-08-20-cursor-ca-module-design.md)

## Global Constraints

- **CA 主题常量**：`CursorHub Local Relay CA`（`internal/certs/local_ca.go:129` 现有字面量，Task 2 提成常量后全项目共用这一个来源）
- **指纹格式**：SHA-256 用于展示与 `certs` 内部比对（大写、无分隔符、over `cert.Raw`）；SHA-1 用于系统命令（`security` / `certutil` 只认它）。两者不可混用
- **`internal/cursor/settings.go:54` 的 `sha256.Sum256(certPEM)` 哈希的是 PEM 文本**，与 `cert.Raw` 的哈希数值不同，禁止拿来当证书指纹
- **禁止**在 `GetState` / `emitState` 路径里做证书探测（那是 10 秒心跳，`MainLayout.vue:22`）
- **禁止**把证书操作放进 `lifecycleMu`（`ShutdownForQuit` 是裸锁无超时且被 Wails 同步调用，会挂死退出）
- **禁止**手改 `frontend/src/i18n/generated/catalog.json` 与 `zh-CN.json`
- **禁止**在模板 `<p>` 里插 `<span>` / `{{ }}` 切句子（i18n 静态扫描会拆碎翻译单元）
- **禁止**写 `rounded-[Npx]` 这类任意值；`rounded-*` 在本项目编译成 0，照抄既有写法
- 每个 Task 结束时 `gofmt -l ./internal/` 必须为空
- **跨编译只验 `./internal/cursor/`（必要时加 `./internal/certs/`）**，不要跑 `./internal/...`：
  `internal/client` 以上会拉进 wails v3，其 linux 分支需 cgo，从 macOS 跨编译必然失败；
  另有既有缺陷 `internal/usage/agent/installer_other.go` 在 linux 下也编译不过。两者都与本次改动无关

---

### Task 1: internal/cursor 的命令注入 seam

这是**硬前置**。不加 seam，后续任何测试都会在开发机上真的执行 `security add-trusted-cert` 并弹出管理员授权框，卡住 `go test ./...`。`t.Setenv("HOME", t.TempDir())` 只能让「查不到」，不能让「不写」。

**Files:**
- Create: `internal/cursor/command.go`
- Create: `internal/cursor/command_test.go`
- Modify: `internal/cursor/darwin_cert.go`（3 处 `exec.Command` → `runCommand`）
- Modify: `internal/cursor/windows_cert.go`（2 处 `exec.Command` → `runCommand`）

**Interfaces:**
- Produces: `type commandRunner func(ctx context.Context, name string, args ...string) ([]byte, error)`；包级 `var runCommand commandRunner`；测试辅助 `func swapCommandRunner(t *testing.T, fake commandRunner)`

- [ ] **Step 1: 写失败测试**

创建 `internal/cursor/command_test.go`：

```go
package cursor

import (
	"context"
	"errors"
	"testing"
)

// 用 sentinel 错误做身份标记：子测试里必须命中 fake，子测试结束后必须恢复成
// 那个不会返回 sentinel 的真实实现。只断言 runCommand != nil 是空转
// （它从来不会是 nil），必须断言行为本身。
func TestSwapCommandRunnerIsScopedToSubtest(t *testing.T) {
	sentinel := errors.New("sentinel")

	t.Run("inner", func(t *testing.T) {
		swapCommandRunner(t, func(context.Context, string, ...string) ([]byte, error) {
			return nil, sentinel
		})
		if _, err := runCommand(context.Background(), "x"); !errors.Is(err, sentinel) {
			t.Fatalf("子测试内应命中 fake，实际 %v", err)
		}
	})

	// 子测试结束后 t.Cleanup 已执行。真实实现执行一个不存在的命令会失败，
	// 但绝不会返回 sentinel —— 以此证明 fake 已被摘掉。
	_, err := runCommand(context.Background(), "cursorhub-no-such-binary-xyz")
	if errors.Is(err, sentinel) {
		t.Fatal("子测试结束后 runCommand 仍是 fake —— t.Cleanup 未生效")
	}
}

func TestSwapCommandRunnerFakeSeesArgs(t *testing.T) {
	var gotName string
	var gotArgs []string
	swapCommandRunner(t, func(_ context.Context, name string, args ...string) ([]byte, error) {
		gotName, gotArgs = name, args
		return []byte("fake"), nil
	})
	out, err := runCommand(context.Background(), "security", "find-certificate", "-a")
	if err != nil || string(out) != "fake" {
		t.Fatalf("fake runner not in effect: out=%q err=%v", out, err)
	}
	if gotName != "security" || len(gotArgs) != 2 || gotArgs[0] != "find-certificate" {
		t.Fatalf("fake 收到的参数不对: name=%q args=%v", gotName, gotArgs)
	}
}
```

- [ ] **Step 2: 运行测试确认失败**

Run: `go test ./internal/cursor/ -run TestSwapCommandRunner -v`
Expected: FAIL，`undefined: runCommand` 与 `undefined: swapCommandRunner`

- [ ] **Step 3: 实现 seam**

创建 `internal/cursor/command.go`（**只放生产代码**，不 import `testing`）：

```go
package cursor

import (
	"context"
	"os/exec"
)

// commandRunner 是 internal/cursor 调用外部系统命令的唯一出口。
//
// 存在的理由是可测性：security / certutil 这类命令会真的改动开发机的钥匙串
// 并弹出授权框。把 HOME 指向临时目录只能让「查不到」，不能让「不写」——
// 没有这层 seam，第一个给证书路径写测试的人会让 go test ./... 卡在授权框上。
type commandRunner func(ctx context.Context, name string, args ...string) ([]byte, error)

var runCommand commandRunner = defaultRunCommand

func defaultRunCommand(ctx context.Context, name string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	applyHideWindow(cmd)
	return cmd.CombinedOutput()
}
```

测试辅助放 `internal/cursor/command_test.go`（与上面的失败测试同文件）。
它带 `*testing.T` 参数，只被 `_test.go` 调用；放进生产文件会把 `testing` 包
链进应用二进制并在全局 flag 集里注册测试参数：

```go
// swapCommandRunner 在测试期间替换命令执行器，并在测试结束时自动恢复。
func swapCommandRunner(t *testing.T, fake commandRunner) {
	t.Helper()
	original := runCommand
	runCommand = fake
	t.Cleanup(func() { runCommand = original })
}
```

创建 `internal/cursor/command_hidewindow_windows.go`：

```go
//go:build windows

package cursor

import "os/exec"

func applyHideWindow(cmd *exec.Cmd) {
	cmd.SysProcAttr = hideWindow()
}
```

创建 `internal/cursor/command_hidewindow_other.go`：

```go
//go:build !windows

package cursor

import "os/exec"

func applyHideWindow(*exec.Cmd) {}
```

- [ ] **Step 4: 把 darwin 的 3 处 exec.Command 改走 seam**

`internal/cursor/darwin_cert.go`：删掉 import 里的 `"os/exec"`，加入 `"context"`。三处替换：

第 55 行：
```go
	out, err := runCommand(context.Background(), darwinSecurityExe, "find-certificate", "-a", "-Z", darwinLoginKeychainName)
```

第 78-84 行：
```go
		out, err := runCommand(
			context.Background(),
			darwinSecurityExe,
			"delete-certificate",
			"-Z", fingerprint,
			"-t",
			darwinLoginKeychainName,
		)
```

第 107-115 行：
```go
	out, err := runCommand(
		context.Background(),
		darwinSecurityExe,
		"add-trusted-cert",
		"-d",
		"-r", "trustRoot",
		"-p", "ssl",
		"-k", darwinLoginKeychainName,
		certPath,
	)
```

- [ ] **Step 5: 把 windows 的 exec.Command 改走 seam**

`internal/cursor/windows_cert.go`：`isCACertThumbprintInstalled` 里的
```go
	cmd := exec.Command(windowsCertutilExe, "-verifystore", windowsRootStoreName, thumbprint)
	cmd.SysProcAttr = hideWindow()
	output, err := cmd.CombinedOutput()
```
改成
```go
	output, err := runCommand(context.Background(), windowsCertutilExe, "-verifystore", windowsRootStoreName, thumbprint)
```

`runElevatedCertutil` 内部的 `exec.Command(windowsPowerShellExe, ...)` 同样改走 `runCommand`。加 `"context"` import。

- [ ] **Step 6: 运行测试与三平台编译**

```bash
go test ./internal/cursor/ -run TestSwapCommandRunner -v
gofmt -l ./internal/
GOOS=darwin  go build ./internal/cursor/
GOOS=windows go build ./internal/cursor/
GOOS=linux   go build ./internal/cursor/
```
Expected: 测试 PASS；三个 GOOS 全部编译通过；gofmt 空

- [ ] **Step 7: 提交**

```bash
git add internal/cursor/
git commit -m "refactor(cursor): 外部命令走可注入 seam，为证书路径解锁测试"
```

---

### Task 2: internal/certs 的公共原语（CA 主题常量 + SHA-256 指纹）

**Files:**
- Modify: `internal/certs/local_ca.go`（主题字面量提成常量）
- Create: `internal/certs/fingerprint.go`
- Create: `internal/certs/fingerprint_test.go`

**Interfaces:**
- Produces: `const CASubjectCommonName = "CursorHub Local Relay CA"`；`func FingerprintSHA256(certPEM []byte) (string, error)`（大写无分隔 hex，over `cert.Raw`）

- [ ] **Step 1: 写失败测试**

创建 `internal/certs/fingerprint_test.go`：

```go
package certs

import (
	"os"
	"path/filepath"
	"testing"
)

// 两张 testdata 证书的 SHA-256 是已知定值，用它们锁死指纹算法与大小写格式。
func TestFingerprintSHA256MatchesKnownValues(t *testing.T) {
	cases := map[string]string{
		"legacy_shared_ca.crt":    "836E6BB84F6C3E63316DBB4EC257223AF09F7490E7AAE09030B8515ED61EE9FF",
		"legacy_cursorhub_ca.crt": "D12446E8A6D5D4431F43C47E9186B172F3677D89C918BF1D2963A76046FE120C",
	}
	for name, want := range cases {
		pemBytes, err := os.ReadFile(filepath.Join("testdata", name))
		if err != nil {
			t.Fatalf("read %s: %v", name, err)
		}
		got, err := FingerprintSHA256(pemBytes)
		if err != nil {
			t.Fatalf("FingerprintSHA256(%s): %v", name, err)
		}
		if got != want {
			t.Fatalf("%s fingerprint = %q, want %q", name, got, want)
		}
	}
}

// 指纹必须 over cert.Raw，不能 over PEM 文本：
// internal/cursor/settings.go:54 就是对 PEM 文本做的哈希，数值不同，混用会静默出错。
func TestFingerprintSHA256IsOverDERNotPEM(t *testing.T) {
	pemBytes, err := os.ReadFile(filepath.Join("testdata", "legacy_shared_ca.crt"))
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}
	withExtraNewline := append(append([]byte(nil), pemBytes...), '\n')
	a, err := FingerprintSHA256(pemBytes)
	if err != nil {
		t.Fatalf("first: %v", err)
	}
	b, err := FingerprintSHA256(withExtraNewline)
	if err != nil {
		t.Fatalf("second: %v", err)
	}
	if a != b {
		t.Fatalf("PEM 文本变化不应改变指纹：%q vs %q", a, b)
	}
}

func TestFingerprintSHA256RejectsGarbage(t *testing.T) {
	if _, err := FingerprintSHA256([]byte("not a pem")); err == nil {
		t.Fatal("expected error for non-PEM input")
	}
}

func TestCASubjectCommonNameMatchesGeneratedCA(t *testing.T) {
	dir := t.TempDir()
	_, certPEM, err := LoadOrCreateManager(filepath.Join(dir, "ca.crt"), filepath.Join(dir, "ca.key"))
	if err != nil {
		t.Fatalf("LoadOrCreateManager: %v", err)
	}
	cert := parseCertificatePEM(t, certPEM)
	if cert.Subject.CommonName != CASubjectCommonName {
		t.Fatalf("生成的 CA CN = %q，与常量 %q 不一致", cert.Subject.CommonName, CASubjectCommonName)
	}
}
```

- [ ] **Step 2: 运行测试确认失败**

Run: `go test ./internal/certs/ -run "TestFingerprint|TestCASubject" -v`
Expected: FAIL，`undefined: FingerprintSHA256`、`undefined: CASubjectCommonName`

- [ ] **Step 3: 实现**

创建 `internal/certs/fingerprint.go`：

```go
package certs

import (
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"strings"
)

// CASubjectCommonName 是本机 CA 的 Subject CN。
//
// 它同时是信任库按主题枚举的查询键（见 internal/cursor 的 ListOurCACerts），
// 所以生成端与探测端必须共用这一个来源，不能各写一份字面量。
const CASubjectCommonName = "CursorHub Local Relay CA"

// FingerprintSHA256 返回证书 DER（cert.Raw）的 SHA-256，大写、无分隔符。
//
// 注意与 internal/cursor/settings.go 里对 PEM 文本做的哈希区分：那个哈希的是文件内容，
// 换行/空白变化就会变，不能当证书身份。系统命令（security / certutil）另有 SHA-1 口径。
func FingerprintSHA256(certPEM []byte) (string, error) {
	block, _ := pem.Decode(certPEM)
	if block == nil {
		return "", errors.New("无法解析证书 PEM")
	}
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		return "", fmt.Errorf("解析证书失败: %w", err)
	}
	sum := sha256.Sum256(cert.Raw)
	return strings.ToUpper(hex.EncodeToString(sum[:])), nil
}
```

修改 `internal/certs/local_ca.go` 的 `generateCA`，把第 129 行的字面量换成常量：

```go
		Subject: pkix.Name{
			CommonName:         CASubjectCommonName,
			Organization:       []string{"CursorHub"},
			OrganizationalUnit: []string{"Local Relay"},
		},
```

- [ ] **Step 4: 运行测试确认通过**

Run: `go test ./internal/certs/ -v`
Expected: 全部 PASS（含既有的 8 条 CA 测试）

- [ ] **Step 5: 提交**

```bash
git add internal/certs/
git commit -m "feat(certs): 提取 CA 主题常量与跨平台 SHA-256 指纹函数"
```

---

### Task 3: macOS 按 CN 枚举信任库 + 按指纹删除 + 强制安装

`security verify-cert` **不能**用作信任探测：实测对未安装的 legacy CursorHub CA 也返回 rc=0 成功，因为它与当前 CA 的 Subject 相同，链构建按名字找到了已信任的锚点。而 CA 轮换恰恰产生一串同 Subject 的证书。正确原语是按 CN 枚举后比对指纹。

**Files:**
- Create: `internal/cursor/trust_types.go`（无 build tag，三平台共用的类型与哨兵错误）
- Modify: `internal/cursor/darwin_cert.go`
- Create: `internal/cursor/darwin_cert_test.go`

**Interfaces:**
- Consumes: Task 1 的 `runCommand` / `swapCommandRunner`
- Produces（函数三平台同签名，Task 4/5 各实现一份；类型与哨兵错误只声明一次，放共享文件）：
  - `internal/cursor/trust_types.go`（无 build tag）：`type InstalledCACert struct { FingerprintSHA1, Keychain string }`、`var ErrTrustAuthorizationDeclined error`
  - `func ListOurCACerts(ctx context.Context) ([]InstalledCACert, error)`
  - `func RemoveCACertByFingerprint(ctx context.Context, sha1Fingerprint string) error`
  - `func InstallCACert(ctx context.Context, certPEM []byte, certPath string) error`
  - `func PlatformSupportsCAInstall() bool`

- [ ] **Step 1: 写失败测试**

创建 `internal/cursor/darwin_cert_test.go`：

```go
//go:build darwin

package cursor

import (
	"context"
	"errors"
	"strings"
	"testing"
)

// security find-certificate -a -Z -c "<CN>" 的真实输出形状（本机实测截取）。
const fakeFindCertificateOutput = `SHA-1 hash: 556F94D1F23087CF7AA3EBD58348E53495DA3D04
SHA-256 hash: BD657EACBB7CA68359ACE1D3591419C26BC38000000000000000000000000000
keychain: "/Users/tester/Library/Keychains/login.keychain-db"
    "labl"<blob>="CursorHub Local Relay CA"
SHA-1 hash: AA11BB22CC33DD44EE55FF66778899AABBCCDDEE
SHA-256 hash: 1111111111111111111111111111111111111111111111111111111111111111
keychain: "/Users/tester/Library/Keychains/login.keychain-db"
    "labl"<blob>="CursorHub Local Relay CA"
`

func TestListOurCACertsParsesAllFingerprints(t *testing.T) {
	swapCommandRunner(t, func(_ context.Context, name string, args ...string) ([]byte, error) {
		if name != darwinSecurityExe {
			t.Fatalf("unexpected command %q", name)
		}
		joined := strings.Join(args, " ")
		if !strings.Contains(joined, "find-certificate") || !strings.Contains(joined, "-c") {
			t.Fatalf("expected CN enumeration, got args %q", joined)
		}
		return []byte(fakeFindCertificateOutput), nil
	})

	certs, err := ListOurCACerts(context.Background())
	if err != nil {
		t.Fatalf("ListOurCACerts: %v", err)
	}
	if len(certs) != 2 {
		t.Fatalf("got %d certs, want 2: %#v", len(certs), certs)
	}
	if certs[0].FingerprintSHA1 != "556F94D1F23087CF7AA3EBD58348E53495DA3D04" {
		t.Fatalf("first fingerprint = %q", certs[0].FingerprintSHA1)
	}
	if certs[1].FingerprintSHA1 != "AA11BB22CC33DD44EE55FF66778899AABBCCDDEE" {
		t.Fatalf("second fingerprint = %q", certs[1].FingerprintSHA1)
	}
}

// 一张都没有时 security 退出码非零，这不是错误，是「空集」。
func TestListOurCACertsTreatsNotFoundAsEmpty(t *testing.T) {
	swapCommandRunner(t, func(context.Context, string, ...string) ([]byte, error) {
		return []byte("security: SecKeychainSearchCopyNext: The specified item could not be found in the keychain.\n"),
			&fakeExitError{code: 44}
	})
	certs, err := ListOurCACerts(context.Background())
	if err != nil {
		t.Fatalf("空集不应返回错误: %v", err)
	}
	if len(certs) != 0 {
		t.Fatalf("want empty, got %#v", certs)
	}
}

// 命令根本没跑起来（二进制不存在）必须冒泡。
func TestListOurCACertsPropagatesSpawnFailure(t *testing.T) {
	boom := errors.New("exec: \"security\": executable file not found in $PATH")
	swapCommandRunner(t, func(context.Context, string, ...string) ([]byte, error) {
		return nil, boom
	})
	if _, err := ListOurCACerts(context.Background()); err == nil {
		t.Fatal("expected error to propagate")
	}
}

// 命令跑了但以非 44 的码退出（权限不足、钥匙串被锁）同样必须冒泡。
// 这是最容易被写错的一支：*exec.ExitError 也实现 ExitCode()，
// 若不校验具体码就会把真实故障静默吞成「一张证书都没装」，
// 上层随即判 Trusted=false 并关闭 Cursor 接管，且无从排查。
func TestListOurCACertsPropagatesNonNotFoundExit(t *testing.T) {
	swapCommandRunner(t, func(context.Context, string, ...string) ([]byte, error) {
		return []byte("SecKeychainCopySearchList: User interaction is not allowed."), &fakeExitError{code: 1}
	})
	if _, err := ListOurCACerts(context.Background()); err == nil {
		t.Fatal("非 errSecItemNotFound 的退出码必须冒泡，不能当成空集")
	}
}

// InstallCACert 不得因「证书已在库」而短路 —— 证书在钥匙串但信任被改成「永不信任」时，
// 旧的 EnsureCACertInstalled 会永久跳过重装，用户侧表现为 Cursor 永远 TLS 失败而应用显示已安装。
func TestInstallCACertAlwaysRunsAddTrustedCert(t *testing.T) {
	var sawAddTrusted bool
	swapCommandRunner(t, func(_ context.Context, _ string, args ...string) ([]byte, error) {
		joined := strings.Join(args, " ")
		if strings.Contains(joined, "add-trusted-cert") {
			sawAddTrusted = true
		}
		return []byte(fakeFindCertificateOutput), nil
	})
	if err := InstallCACert(context.Background(), []byte("unused"), "/tmp/ca.crt"); err != nil {
		t.Fatalf("InstallCACert: %v", err)
	}
	if !sawAddTrusted {
		t.Fatal("add-trusted-cert 未被执行 —— 不允许因已安装而短路")
	}
}

func TestRemoveCACertByFingerprintIssuesBothSteps(t *testing.T) {
	var steps []string
	swapCommandRunner(t, func(_ context.Context, _ string, args ...string) ([]byte, error) {
		steps = append(steps, args[0])
		return nil, nil
	})
	if err := RemoveCACertByFingerprint(context.Background(), "AA11BB22"); err != nil {
		t.Fatalf("RemoveCACertByFingerprint: %v", err)
	}
	want := []string{"remove-trusted-cert", "delete-certificate"}
	if len(steps) != 2 || steps[0] != want[0] || steps[1] != want[1] {
		t.Fatalf("steps = %v, want %v（只做 delete-certificate 会留 admin 域孤儿信任条目）", steps, want)
	}
}

type fakeExitError struct{ code int }

func (e *fakeExitError) Error() string { return "exit status" }
func (e *fakeExitError) ExitCode() int { return e.code }
```

- [ ] **Step 2: 运行测试确认失败**

Run: `go test ./internal/cursor/ -run "TestListOurCACerts|TestInstallCACert|TestRemoveCACert" -v`
Expected: FAIL，`undefined: ListOurCACerts` 等

- [ ] **Step 3: 实现**

先创建 `internal/cursor/trust_types.go`（**无 build tag**，三平台共用；不要在每个平台文件里各写一份）：

```go
package cursor

import "errors"

// InstalledCACert 是信任库里一张属于我们的 CA。
//
// 三平台的 ListOurCACerts 返回同一个类型，所以它必须放在无 build tag 的文件里；
// 在 darwin/windows/stub 各写一份会是三份必须手工保持同步的重复声明。
type InstalledCACert struct {
	FingerprintSHA1 string // 大写、无分隔符；系统命令只认 SHA-1 口径
	Keychain        string // macOS 是钥匙串路径，Windows 是存储名
}

// ErrTrustAuthorizationDeclined 表示用户在系统授权框里取消了操作。
//
// 它与「操作失败」语义不同：取消是用户的选择，界面上应显示为「未完成，可重试」。
// 注意 macOS 侧无法可靠区分（错误文本走 SecCopyErrorMessageString 会被本地化，
// 英文子串匹配在非英文系统上必然失效），只有 Windows 能靠退出码 1223 判定。
var ErrTrustAuthorizationDeclined = errors.New("用户取消了系统授权")
```

再在 `internal/cursor/darwin_cert.go` 追加（并把 import 补上 `"cursor/internal/certs"`、`"bufio"`）：

```go
// darwinSecurityItemNotFound 是 security 找不到匹配条目时的退出码（errSecItemNotFound）。
// 只有这个码代表「空集」；其余非零码都是真实故障，必须冒泡。
const darwinSecurityItemNotFound = 44

// PlatformSupportsCAInstall 报告当前平台能否自动安装 CA。
func PlatformSupportsCAInstall() bool { return true }

// ListOurCACerts 按 Subject CN 枚举登录钥匙串里所有属于我们的 CA。
//
// 这是判定 Trusted 与孤儿残留的唯一原语。不要用 security verify-cert 代替：
// 实测它对「未安装但与已安装证书同 Subject」的证书返回成功（链构建按名字找锚点），
// 而 CA 轮换恰恰产生一串同 Subject 的证书 —— 那正是我们要检出的失败模式。
func ListOurCACerts(ctx context.Context) ([]InstalledCACert, error) {
	out, err := runCommand(ctx, darwinSecurityExe,
		"find-certificate", "-a", "-Z", "-c", certs.CASubjectCommonName, darwinLoginKeychainName)
	if err != nil {
		// security 找不到匹配条目时以 44（errSecItemNotFound）退出，那是空集不是故障。
		// 其余非零退出码（权限不足、登录钥匙串被锁、MDM 限制）必须冒泡：
		// 把它们一律当成空集，会让上层判成 Trusted=false 并静默关闭 Cursor 接管，
		// 而 spec §2.2 的 ProbeFailed 分支正是为这种情况设计的——吞掉错误等于让那一支永远走不到。
		var exitErr interface{ ExitCode() int }
		if errors.As(err, &exitErr) && exitErr.ExitCode() == darwinSecurityItemNotFound {
			return nil, nil
		}
		return nil, fmt.Errorf("枚举 macOS 登录钥匙串失败: %w: %s", err, strings.TrimSpace(string(out)))
	}
	return parseSecurityFingerprints(string(out)), nil
}

func parseSecurityFingerprints(output string) []InstalledCACert {
	var found []InstalledCACert
	var pending string
	scanner := bufio.NewScanner(strings.NewReader(output))
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		switch {
		case strings.HasPrefix(line, "SHA-1 hash:"):
			pending = strings.ToUpper(strings.TrimSpace(strings.TrimPrefix(line, "SHA-1 hash:")))
		case strings.HasPrefix(line, "keychain:") && pending != "":
			found = append(found, InstalledCACert{
				FingerprintSHA1: pending,
				Keychain:        strings.Trim(strings.TrimSpace(strings.TrimPrefix(line, "keychain:")), `"`),
			})
			pending = ""
		}
	}
	if pending != "" {
		found = append(found, InstalledCACert{FingerprintSHA1: pending})
	}
	return found
}

// RemoveCACertByFingerprint 从登录钥匙串删除指定指纹的证书。
//
// 必须两步：只做 delete-certificate 会在 admin 域留下孤儿信任条目，
// 而 find-certificate 查不到它 —— 状态显示 missing 但系统仍带残留。
func RemoveCACertByFingerprint(ctx context.Context, sha1Fingerprint string) error {
	if out, err := runCommand(ctx, darwinSecurityExe,
		"remove-trusted-cert", "-d", "-Z", sha1Fingerprint); err != nil {
		logger.Infof("removeCACertByFingerprint: remove-trusted-cert 失败（可能本就没有信任设置）fingerprint=%s err=%v out=%s",
			sha1Fingerprint, err, strings.TrimSpace(string(out)))
	}
	out, err := runCommand(ctx, darwinSecurityExe,
		"delete-certificate", "-Z", sha1Fingerprint, "-t", darwinLoginKeychainName)
	if err != nil {
		return fmt.Errorf("从 macOS 登录钥匙串删除证书 %s 失败: %w: %s", sha1Fingerprint, err, strings.TrimSpace(string(out)))
	}
	return nil
}

// InstallCACert 无条件执行 add-trusted-cert。
//
// 不做「已安装就跳过」的短路：证书在钥匙串但信任被用户改成「永不信任」时，
// 短路会让重装永远不发生，用户侧表现为 Cursor 永远 TLS 失败而应用显示已安装。
func InstallCACert(ctx context.Context, certPEM []byte, certPath string) error {
	fingerprint, err := getCertSHA1Fingerprint(certPEM)
	if err != nil {
		logger.Infof("installCACert: 无法计算指纹，仍继续安装 err=%v", err)
	}
	logger.Infof("installCACert: installing cert into login keychain, path=%s fingerprint=%s", certPath, fingerprint)
	out, err := runCommand(ctx, darwinSecurityExe,
		"add-trusted-cert", "-d", "-r", "trustRoot", "-p", "ssl", "-k", darwinLoginKeychainName, certPath)
	if err != nil {
		return fmt.Errorf("安装 CA 到 macOS 登录钥匙串失败: %w: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}
```

**旧函数暂时保留，不要在本任务删。** `EnsureCACertInstalled` / `installCACertToDarwinKeychain` / `isCACertInstalled`
虽然被新原语取代，但 `internal/client/cursor.go:29-41` 的 `switch goruntime.GOOS` 仍在调用 `EnsureCACertInstalled`
——那是**运行期 switch 而非 build tag**，两个 GOOS case 的符号在编译期都必须存在。现在删会让 `go build ./...` 直接断，
违反「每步都能独立 build+test 通过」。删除动作放在 Task 7（它同时改掉调用方）。

本任务只做加法：新增 `trust_types.go` 与四个新原语，旧函数原样留着并加一行注释说明它们将由 Task 7 移除。

- [ ] **Step 4: 运行测试确认通过**

Run: `go test ./internal/cursor/ -v`
Expected: 全部 PASS

- [ ] **Step 5: 提交**

```bash
git add internal/cursor/
git commit -m "feat(cursor): macOS 按 CN 枚举信任库，安装不再因已存在而短路"
```

---

### Task 4: Windows 侧同签名实现

**Files:**
- Modify: `internal/cursor/windows_cert.go`
- Create: `internal/cursor/windows_cert_test.go`

**Interfaces:**
- Consumes: Task 1 `runCommand`、Task 2 `certs.CASubjectCommonName`
- Produces: 与 Task 3 完全同名同签名的 `InstalledCACert` / `ListOurCACerts` / `RemoveCACertByFingerprint` / `InstallCACert` / `PlatformSupportsCAInstall`

- [ ] **Step 1: 写失败测试**

创建 `internal/cursor/windows_cert_test.go`：

```go
//go:build windows

package cursor

import (
	"context"
	"errors"
	"strings"
	"testing"
)

// certutil -store Root 的输出形状（截取）：每张证书一段，指纹在 "Cert Hash(sha1):" 行。
const fakeCertutilStoreOutput = `================ Certificate 12 ================
Subject: CN=CursorHub Local Relay CA, OU=Local Relay, O=CursorHub
Cert Hash(sha1): 556f94d1f23087cf7aa3ebd58348e53495da3d04
================ Certificate 13 ================
Subject: CN=Some Other Root
Cert Hash(sha1): ffffffffffffffffffffffffffffffffffffffff
================ Certificate 14 ================
Subject: CN=CursorHub Local Relay CA, OU=Local Relay, O=CursorHub
Cert Hash(sha1): aa11bb22cc33dd44ee55ff66778899aabbccddee
`

func TestListOurCACertsFiltersBySubject(t *testing.T) {
	swapCommandRunner(t, func(context.Context, string, ...string) ([]byte, error) {
		return []byte(fakeCertutilStoreOutput), nil
	})
	got, err := ListOurCACerts(context.Background())
	if err != nil {
		t.Fatalf("ListOurCACerts: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("want 2 CursorHub certs, got %d: %#v", len(got), got)
	}
	if got[0].FingerprintSHA1 != "556F94D1F23087CF7AA3EBD58348E53495DA3D04" {
		t.Fatalf("指纹必须归一化成大写: %q", got[0].FingerprintSHA1)
	}
}

// certutil -store Root 枚举的是整个存储（永远非空），任何非零退出都是真实故障。
// 把它当成空集会让上层判成 Trusted=false 并静默关闭 Cursor 接管。
func TestListOurCACertsPropagatesCertutilFailure(t *testing.T) {
	swapCommandRunner(t, func(context.Context, string, ...string) ([]byte, error) {
		return []byte("CertUtil: -store command FAILED: 0x80070005 (Access is denied)"), &fakeExitError{code: 1}
	})
	if _, err := ListOurCACerts(context.Background()); err == nil {
		t.Fatal("certutil 非零退出必须冒泡，不能当成空集")
	}
}

// 存储里没有我们的证书时，命令成功退出、输出里只有别人的根 —— 这才是真正的空集。
func TestListOurCACertsReturnsEmptyWhenNoneOfOurs(t *testing.T) {
	swapCommandRunner(t, func(context.Context, string, ...string) ([]byte, error) {
		return []byte("================ Certificate 0 ================\nSubject: CN=Microsoft Root\nCert Hash(sha1): 1111111111111111111111111111111111111111\n"), nil
	})
	got, err := ListOurCACerts(context.Background())
	if err != nil || len(got) != 0 {
		t.Fatalf("want empty+nil, got %#v / %v", got, err)
	}
}

// 用户在 UAC 弹框点取消 → 1223。必须能被上层识别成「未完成」而不是「失败」。
func TestInstallCACertReportsUserCancel(t *testing.T) {
	swapCommandRunner(t, func(context.Context, string, ...string) ([]byte, error) {
		return nil, &fakeExitError{code: windowsUserCancelCode}
	})
	err := InstallCACert(context.Background(), []byte("unused"), `C:\ca.crt`)
	if !errors.Is(err, ErrTrustAuthorizationDeclined) {
		t.Fatalf("want ErrTrustAuthorizationDeclined, got %v", err)
	}
}

func TestInstallCACertPropagatesRealFailure(t *testing.T) {
	swapCommandRunner(t, func(context.Context, string, ...string) ([]byte, error) {
		return []byte("access denied"), &fakeExitError{code: 5}
	})
	err := InstallCACert(context.Background(), []byte("unused"), `C:\ca.crt`)
	if err == nil || errors.Is(err, ErrTrustAuthorizationDeclined) {
		t.Fatalf("退出码 5 不是用户取消: %v", err)
	}
	if !strings.Contains(err.Error(), "access denied") {
		t.Fatalf("原始输出应被带上: %v", err)
	}
}

type fakeExitError struct{ code int }

func (e *fakeExitError) Error() string { return "exit status" }
func (e *fakeExitError) ExitCode() int { return e.code }
```

- [ ] **Step 2: 运行测试确认失败**

Run: `GOOS=windows go vet ./internal/cursor/`
Expected: FAIL，`undefined: ListOurCACerts`、`undefined: ErrTrustAuthorizationDeclined`

（无 Windows 机器时用 `go vet` 做编译级验证；真机执行留给 Task 12 的探针。）

- [ ] **Step 3: 实现**

在 `internal/cursor/windows_cert.go` 追加：

```go
// PlatformSupportsCAInstall 报告当前平台能否自动安装 CA。
func PlatformSupportsCAInstall() bool { return true }

// ListOurCACerts 枚举 Root 存储并按 Subject CN 过滤出我们的 CA。
//
// 不能用 certutil -verifystore <thumbprint>：它只回答「这个指纹在不在」，
// 给不出 CN 维度，因而检不出 CA 轮换留下的同名孤儿。
func ListOurCACerts(ctx context.Context) ([]InstalledCACert, error) {
	out, err := runCommand(ctx, windowsCertutilExe, "-store", windowsRootStoreName)
	if err != nil {
		// 与 macOS 不同：这里枚举的是整个 Root 存储（永远非空，至少有微软自带根），
		// 过滤在 Go 侧按 Subject 做。所以 certutil 的任何非零退出都是真实故障，
		// 没有「空集」这一支——一律冒泡，让上层的 ProbeFailed 生效。
		return nil, fmt.Errorf("枚举 Windows 系统信任存储失败: %w: %s", err, strings.TrimSpace(string(out)))
	}
	return parseCertutilStore(string(out)), nil
}

func parseCertutilStore(output string) []InstalledCACert {
	var found []InstalledCACert
	var isOurs bool
	scanner := bufio.NewScanner(strings.NewReader(output))
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		switch {
		case strings.HasPrefix(line, "================"):
			isOurs = false
		case strings.HasPrefix(line, "Subject:"):
			isOurs = strings.Contains(line, certs.CASubjectCommonName)
		case isOurs && strings.HasPrefix(line, "Cert Hash(sha1):"):
			fp := strings.ToUpper(strings.ReplaceAll(
				strings.TrimSpace(strings.TrimPrefix(line, "Cert Hash(sha1):")), " ", ""))
			found = append(found, InstalledCACert{FingerprintSHA1: fp, Keychain: windowsRootStoreName})
			isOurs = false
		}
	}
	return found
}

// RemoveCACertByFingerprint 从 Root 存储删除指定指纹的证书（需 UAC 提权）。
func RemoveCACertByFingerprint(ctx context.Context, sha1Fingerprint string) error {
	return runElevatedCertutilCtx(ctx, "-delstore", windowsRootStoreName, sha1Fingerprint)
}

// InstallCACert 无条件执行 -addstore（需 UAC 提权），不因已存在而短路。
func InstallCACert(ctx context.Context, _ []byte, certPath string) error {
	return runElevatedCertutilCtx(ctx, "-addstore", windowsRootStoreName, certPath)
}
```

`ErrTrustAuthorizationDeclined` 与 `InstalledCACert` 已由 Task 3 放在 `internal/cursor/trust_types.go`（无 build tag），本任务直接使用，**不要**再声明一遍。

把 `runElevatedCertutil` 改造成带 ctx 且能识别 1223 的版本：

```go
func runElevatedCertutilCtx(ctx context.Context, args ...string) error {
	quoted := make([]string, 0, len(args))
	for _, arg := range args {
		quoted = append(quoted, quotePowerShellLiteral(arg))
	}
	script := "try { $p = Start-Process -FilePath '" + windowsCertutilExe +
		"' -ArgumentList " + strings.Join(quoted, ",") +
		" -Verb RunAs -Wait -PassThru -WindowStyle Hidden -ErrorAction Stop; exit $p.ExitCode } catch { exit 1223 }"
	out, err := runCommand(ctx, windowsPowerShellExe,
		"-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-Command", script)
	if err == nil {
		return nil
	}
	var exitErr interface{ ExitCode() int }
	if errors.As(err, &exitErr) && exitErr.ExitCode() == windowsUserCancelCode {
		return ErrTrustAuthorizationDeclined
	}
	return fmt.Errorf("提权执行 certutil 失败: %w: %s", err, strings.TrimSpace(string(out)))
}
```

> `try/catch` + `exit $p.ExitCode` 是必需的：不显式捕获时用户在 UAC 点取消，PowerShell 不会把 1223 传出来，`ErrTrustAuthorizationDeclined` 永远走不到。

**旧函数暂时保留**，理由同 Task 3：`internal/client/cursor.go` 的运行期 switch 在编译期需要 `EnsureCACertInstalled` 这个符号存在。删除放 Task 7。

- [ ] **Step 4: 编译与静态检查**

```bash
GOOS=windows go vet ./internal/cursor/
GOOS=windows go build ./internal/cursor/
gofmt -l ./internal/
```
Expected: 全部通过

- [ ] **Step 5: 提交**

```bash
git add internal/cursor/
git commit -m "feat(cursor): Windows 按 CN 枚举 Root 存储，UAC 取消可识别"
```

---

### Task 5: 非 macOS/Windows 平台的 stub

不补 stub 会让 `GOOS=linux go build` 直接断 —— 现有验证基线只跑宿主 GOOS，测不出来。

**Files:**
- Modify: `internal/cursor/windows_cert_stub.go`
- Create: `internal/cursor/stub_cert_test.go`

**Interfaces:**
- Produces: 与 Task 3/4 同名同签名的五个符号，语义为「不支持」

- [ ] **Step 1: 写失败测试**

创建 `internal/cursor/stub_cert_test.go`：

```go
//go:build !windows && !darwin

package cursor

import (
	"context"
	"testing"
)

func TestPlatformReportsUnsupported(t *testing.T) {
	if PlatformSupportsCAInstall() {
		t.Fatal("非 macOS/Windows 平台不支持自动安装 CA")
	}
}

// 枚举返回空集而不是错误：上层据此把 Trusted 判为 false，
// 但门禁会因 Supported=false 放行，不影响 Linux 现有行为。
func TestListOurCACertsReturnsEmptyOnUnsupported(t *testing.T) {
	got, err := ListOurCACerts(context.Background())
	if err != nil || len(got) != 0 {
		t.Fatalf("want empty+nil, got %#v / %v", got, err)
	}
}

func TestInstallCACertFailsLoudlyOnUnsupported(t *testing.T) {
	if err := InstallCACert(context.Background(), nil, "/tmp/ca.crt"); err == nil {
		t.Fatal("不支持的平台上安装必须报错，不能静默成功")
	}
}
```

- [ ] **Step 2: 运行测试确认失败**

Run: `GOOS=linux go vet ./internal/cursor/`
Expected: FAIL，`undefined: PlatformSupportsCAInstall` 等

- [ ] **Step 3: 实现**

改写 `internal/cursor/windows_cert_stub.go`（文件名保持不变以减小 diff）：

```go
//go:build !windows && !darwin

package cursor

import (
	"context"
	"fmt"
)

// PlatformSupportsCAInstall 报告当前平台能否自动安装 CA。
//
// Linux 各发行版信任库路径与工具差异大且需要 sudo，本项目不做自动安装。
// 上层门禁对 Supported=false 一律放行（维持现状），不因此关闭 Cursor 接管。
func PlatformSupportsCAInstall() bool { return false }

// ListOurCACerts 在不支持的平台上恒返回空集。
func ListOurCACerts(context.Context) ([]InstalledCACert, error) { return nil, nil }

// RemoveCACertByFingerprint 在不支持的平台上是 no-op。
func RemoveCACertByFingerprint(context.Context, string) error { return nil }

// InstallCACert 在不支持的平台上显式报错，不静默成功。
func InstallCACert(_ context.Context, _ []byte, certPath string) error {
	return fmt.Errorf("当前平台暂不支持自动安装 CA，请手动导入 %s", certPath)
}

// EnsureLegacySharedCACertRemoved is a no-op on unsupported platforms.
func EnsureLegacySharedCACertRemoved() error { return nil }
```

- [ ] **Step 4: 三平台编译与测试**

```bash
GOOS=linux   go vet ./internal/cursor/ && GOOS=linux   go build ./internal/cursor/
GOOS=darwin  go build ./internal/cursor/
GOOS=windows go build ./internal/cursor/
go test ./internal/cursor/ -v
```
Expected: 全部通过

- [ ] **Step 5: 提交**

```bash
git add internal/cursor/
git commit -m "feat(cursor): 补齐非 macOS/Windows 平台的证书能力 stub"
```

---

### Task 6: CursorCAStatus 采集 + 5 态派生 + 门禁判定

**Files:**
- Create: `internal/client/cursor_ca.go`
- Create: `internal/client/cursor_ca_test.go`

**Interfaces:**
- Consumes: Task 3/4/5 的 `ListOurCACerts` / `PlatformSupportsCAInstall`；Task 2 的 `certs.FingerprintSHA256`
- Produces:
  - `type CursorCAStatus struct{...}`（字段见下）
  - `type CursorCAState string` 与 5 个常量
  - `func DeriveCursorCAState(status CursorCAStatus) CursorCAState`
  - `func shouldApplyProxySettings(status CursorCAStatus) bool`

- [ ] **Step 1: 写失败测试**

创建 `internal/client/cursor_ca_test.go`：

```go
package client

import "testing"

func TestDeriveCursorCAState(t *testing.T) {
	cases := []struct {
		name   string
		status CursorCAStatus
		want   CursorCAState
	}{
		{"不支持的平台优先于一切", CursorCAStatus{Supported: false, ProbeFailed: true}, CursorCAStateUnsupported},
		{"探测失败", CursorCAStatus{Supported: true, ProbeFailed: true}, CursorCAStateError},
		{"未安装", CursorCAStatus{Supported: true}, CursorCAStateUntrusted},
		{"未安装且有孤儿仍是未安装", CursorCAStatus{Supported: true, Orphans: []string{"AA"}}, CursorCAStateUntrusted},
		{"已安装无残留", CursorCAStatus{Supported: true, Trusted: true}, CursorCAStateOK},
		{"已安装但有孤儿", CursorCAStatus{Supported: true, Trusted: true, Orphans: []string{"AA"}}, CursorCAStateNeedsAttention},
		{"已安装但有 legacy", CursorCAStatus{Supported: true, Trusted: true, LegacyShared: []string{"BB"}}, CursorCAStateNeedsAttention},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := DeriveCursorCAState(tc.status); got != tc.want {
				t.Fatalf("DeriveCursorCAState() = %q, want %q", got, tc.want)
			}
		})
	}
}

// 门禁三支：不支持=放行（否则 Linux 从「写代理设置」退化成「不写」，是行为回归）；
// 探测失败=不放行（维持现状，既不写也不清）；未信任=不放行。
func TestShouldApplyProxySettings(t *testing.T) {
	cases := []struct {
		name   string
		status CursorCAStatus
		want   bool
	}{
		{"不支持的平台放行", CursorCAStatus{Supported: false}, true},
		{"已信任放行", CursorCAStatus{Supported: true, Trusted: true}, true},
		{"探测失败不放行", CursorCAStatus{Supported: true, ProbeFailed: true}, false},
		{"未信任不放行", CursorCAStatus{Supported: true}, false},
		{"探测失败优先于 Trusted 残值", CursorCAStatus{Supported: true, Trusted: true, ProbeFailed: true}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := shouldApplyProxySettings(tc.status); got != tc.want {
				t.Fatalf("shouldApplyProxySettings() = %v, want %v", got, tc.want)
			}
		})
	}
}
```

- [ ] **Step 2: 运行测试确认失败**

Run: `go test ./internal/client/ -run "TestDeriveCursorCAState|TestShouldApplyProxySettings" -v`
Expected: FAIL，`undefined: CursorCAStatus`

- [ ] **Step 3: 实现**

创建 `internal/client/cursor_ca.go`：

```go
package client

// CursorCAStatus 是 Cursor MITM 根证书在本机的可观测状态。
//
// 只有 Cursor 需要这张 CA：Claude Code / Codex / Claude Desktop 走 18081 明文中继，
// 未安装证书不影响它们。
type CursorCAStatus struct {
	Platform     string   `json:"platform"`     // darwin | windows | other
	Supported    bool     `json:"supported"`    // 该平台能否自动安装
	Trusted      bool     `json:"trusted"`      // 当前 CA 的指纹在信任库中
	ProbeFailed  bool     `json:"probeFailed"`  // 探测本身失败，区别于「未信任」
	Fingerprint  string   `json:"fingerprint"`  // 当前 CA 的 SHA-256，大写无分隔
	NotAfter     string   `json:"notAfter"`     // RFC3339，展示用
	Orphans      []string `json:"orphans"`      // 同 CN 但指纹不等于当前值的残留（SHA-1）
	LegacyShared []string `json:"legacyShared"` // 两张私钥已泄露的旧共享 CA 中仍在库的
	LastError    string   `json:"lastError"`

	// State 是 DeriveCursorCAState 的结果，随结构体一起序列化给前端。
	//
	// 它存在的唯一理由是消除双写：不带它，前端就得用 JS 抄一份派生逻辑，
	// 而 CLAUDE.md 明确把「Go 侧与前端一一对应、改一处必须同步另一处」列为架构风险。
	// 派生是对已在服务端采集好的结构体做的纯计算，没有任何理由算两遍。
	State CursorCAState `json:"state"`
}

// CursorCAState 是给界面用的粗粒度派生态。
type CursorCAState string

const (
	CursorCAStateUnsupported    CursorCAState = "unsupported"
	CursorCAStateError          CursorCAState = "error"
	CursorCAStateUntrusted      CursorCAState = "untrusted"
	CursorCAStateNeedsAttention CursorCAState = "needs_attention"
	CursorCAStateOK             CursorCAState = "ok"
)

// DeriveCursorCAState 是纯函数：入参是已采集的结构体，内部不执行任何外部命令。
func DeriveCursorCAState(status CursorCAStatus) CursorCAState {
	switch {
	case !status.Supported:
		return CursorCAStateUnsupported
	case status.ProbeFailed:
		return CursorCAStateError
	case !status.Trusted:
		return CursorCAStateUntrusted
	case len(status.Orphans) > 0 || len(status.LegacyShared) > 0:
		return CursorCAStateNeedsAttention
	default:
		return CursorCAStateOK
	}
}

// withDerivedState 回填 State 字段。
//
// 所有对外返回 CursorCAStatus 的路径都必须经过它，否则前端会拿到空的 state
// 而静默显示成 unsupported。DeriveCursorCAState 本身保持纯函数不变。
func (status CursorCAStatus) withDerivedState() CursorCAStatus {
	status.State = DeriveCursorCAState(status)
	return status
}

// shouldApplyProxySettings 是启动时「要不要写 Cursor 代理设置」的门禁。
//
// 三支缺一不可：
//   - 不支持的平台放行 —— 否则 Linux 会从「写了代理设置」退化成「不写」，是行为回归
//   - 探测失败不放行 —— 既不写也不清，维持现状。fail-closed 会让 Cursor 静默直连，
//     fail-open 会写了代理设置却没信任导致全部 TLS 失败，两边都坏
//   - 未信任不放行 —— Cursor 保持直连官方，Claude/Codex 不受影响
func shouldApplyProxySettings(status CursorCAStatus) bool {
	if !status.Supported {
		return true
	}
	if status.ProbeFailed {
		return false
	}
	return status.Trusted
}
```

- [ ] **Step 4: 运行测试确认通过**

Run: `go test ./internal/client/ -run "TestDeriveCursorCAState|TestShouldApplyProxySettings" -v`
Expected: 全部 PASS（12 个子测试）

- [ ] **Step 5: 提交**

```bash
git add internal/client/cursor_ca.go internal/client/cursor_ca_test.go
git commit -m "feat(client): 新增 Cursor CA 状态模型与门禁判定"
```

---

### Task 7: 三段职责拆分 + 启动路径改造

**Files:**
- Modify: `internal/client/service.go`（声明 `certMu`，见 Step 0）
- Modify: `internal/client/cursor.go`（拆 `ApplyCursorSettings`）
- Modify: `internal/client/lifecycle_start.go:105`
- Modify: `internal/certs/fingerprint.go`（补 `FingerprintSHA1` / `NotAfterRFC3339`）
- Modify: `internal/cursor/{darwin_cert,windows_cert,windows_cert_stub}.go`（补 `InstalledLegacySharedCAs`）
- Create: `internal/client/cursor_trust.go`

**Interfaces:**
- Consumes: Task 6 的 `CursorCAStatus` / `shouldApplyProxySettings`；Task 3/4/5 的平台原语
- Produces:
  - `func (s *ProxyService) collectCursorCAStatus(ctx context.Context) CursorCAStatus`
  - `func (s *ProxyService) EnsureCursorCATrust(ctx context.Context) (CursorCAStatus, error)`
  - `func (s *ProxyService) RemoveCursorCATrust(ctx context.Context) (CursorCAStatus, error)`
  - `func (s *ProxyService) ApplyCursorProxySettings() error`

- [ ] **Step 0: 先声明 `certMu`（否则本任务的代码编译不过）**

`internal/client/service.go` 在既有的 `quitting atomic.Bool`（第 63 行）之后追加：

```go
	// certMu 只串行化证书的探测 / 安装 / 移除。
	//
	// 刻意不复用 lifecycleMu：ShutdownForQuit 持 lifecycleMu 且无超时，
	// 被 Wails OnShutdown 同步调用。证书操作会阻塞在系统授权框上（用户不作为可无限久），
	// 一旦共用同一把锁，用户点了安装再点退出就会让应用永久挂死。
	// 与 docs/spec/common-mistakes.md「退出钩子不与启动流程串行」同族但解法相反：
	// 那条要求串行，这条要求隔离。
	certMu sync.Mutex
```

`service.go` 已经 import 了 `sync`（既有的 `lifecycleMu sync.Mutex` 说明如此）。
Task 8 会为这把锁补并发契约的断言测试，本步只做声明。

- [ ] **Step 1: 写失败测试**

在 `internal/client/cursor_ca_test.go` 追加：

```go
// 拆分后 ApplyCursorProxySettings 不得再触碰信任库：
// 启动流程里任何 install/remove 都会让「用户点击后才装证书」的承诺失效。
func TestApplyCursorProxySettingsDoesNotTouchTrustStore(t *testing.T) {
	source, err := os.ReadFile("cursor.go")
	if err != nil {
		t.Fatalf("read cursor.go: %v", err)
	}
	body := applyProxySettingsBody(t, string(source))
	for _, forbidden := range []string{"InstallCACert", "RemoveCACertByFingerprint", "EnsureLegacySharedCACertRemoved"} {
		if strings.Contains(body, forbidden) {
			t.Fatalf("ApplyCursorProxySettings 不得调用 %s —— 证书操作只能由用户显式触发", forbidden)
		}
	}
}

// SetSystemNodeExtraCACerts 在 Windows 返回错误，拆分时不得把它提到 switch GOOS 之外。
func TestNodeExtraCACertsStaysPlatformGuarded(t *testing.T) {
	source, err := os.ReadFile("cursor.go")
	if err != nil {
		t.Fatalf("read cursor.go: %v", err)
	}
	body := applyProxySettingsBody(t, string(source))
	idx := strings.Index(body, "SetSystemNodeExtraCACerts")
	if idx < 0 {
		t.Fatal("ApplyCursorProxySettings 必须仍然设置 NODE_EXTRA_CA_CERTS（与退出时的 Clear 对称）")
	}
	if !strings.Contains(body[:idx], `"darwin"`) {
		t.Fatal("SetSystemNodeExtraCACerts 必须留在 darwin 分支内 —— 它在 Windows 返回错误，提出去会让启动失败")
	}
}

func applyProxySettingsBody(t *testing.T, source string) string {
	t.Helper()
	const marker = "func (s *ProxyService) ApplyCursorProxySettings() error {"
	start := strings.Index(source, marker)
	if start < 0 {
		t.Fatal("未找到 ApplyCursorProxySettings")
	}
	rest := source[start+len(marker):]
	end := strings.Index(rest, "\nfunc ")
	if end < 0 {
		return rest
	}
	return rest[:end]
}
```

在文件顶部补 import：`"os"`、`"strings"`。

- [ ] **Step 2: 运行测试确认失败**

Run: `go test ./internal/client/ -run "TestApplyCursorProxySettings|TestNodeExtraCACerts" -v`
Expected: FAIL，源码里找不到 `ApplyCursorProxySettings`

- [ ] **Step 3: 改写 internal/client/cursor.go**

把 `ApplyCursorSettings`（第 12-48 行）整体替换为：

```go
// ApplyCursorProxySettings 是「会话态」单元：随服务 start / stop，不触碰信任库。
//
// 与 ClearCursorSettings 严格对称。NODE_EXTRA_CA_CERTS 归这里而不是信任单元，
// 依据就是这个对称性：ClearCursorSettings 在每次退出无条件清它，
// 若把 set 挪进「用户点击才跑」的信任单元，会形成「退出清、启动不设」的不对称，
// 导致 Cursor 的 Node 侧丢掉 CA 而 Electron 侧仍正常 —— 半坏且极难归因。
func (s *ProxyService) ApplyCursorProxySettings() error {
	if s == nil || s.proxy == nil {
		return fmt.Errorf("proxy is not initialized")
	}
	s.caFileMu.Lock()
	caCertPath, err := cursor.EnsureCACertFile(s.caCertPEM, s.caFilePath)
	if err == nil {
		s.caFilePath = caCertPath
	}
	s.caFileMu.Unlock()
	if err != nil {
		return fmt.Errorf("ensure ca cert file: %w", err)
	}

	// SetSystemNodeExtraCACerts 在 Windows 返回「不支持的系统」错误，
	// 必须留在 darwin 分支内，不能提到外面。
	if goruntime.GOOS == "darwin" {
		if err := cursor.SetSystemNodeExtraCACerts(caCertPath); err != nil {
			return fmt.Errorf("set node extra ca certs: %w", err)
		}
	}

	if err := cursor.WriteUserProxySettings(cursor.ProxyURLFromListenAddr(s.proxy.Snapshot().ListenAddr)); err != nil {
		return err
	}
	s.setCursorSettingsApplied(true)
	return nil
}
```

`ClearCursorSettings`（第 51 行起）保持不变。

**本步同时接手 Task 3/4 推迟的删除**：调用方改完之后，`internal/cursor` 里这些函数就真正没人用了，删掉它们
（darwin：`EnsureCACertInstalled` / `installCACertToDarwinKeychain` / `isCACertInstalled`；
windows：`EnsureCACertInstalled` / `installCACertToWindowsStore` / `isCACertInstalled`）。
保留 `getCertSHA1Fingerprint`、`getCertThumbprint`、`isCACertFingerprintInstalled`、`isCACertThumbprintInstalled`、
`EnsureLegacySharedCACertRemoved` —— 它们仍被 `InstalledLegacySharedCAs` 与启动路径使用。
删完后必须三平台交叉编译验证。

- [ ] **Step 4: 新建 internal/client/cursor_trust.go**

```go
package client

import (
	"context"
	"fmt"
	goruntime "runtime"
	"strings"

	"cursor/internal/appdata"
	"cursor/internal/certs"
	"cursor/internal/cursor"
	"cursor/internal/logger"
)

// collectCursorCAStatus 采集证书状态。只读，不改动任何系统状态。
func (s *ProxyService) collectCursorCAStatus(ctx context.Context) CursorCAStatus {
	status := CursorCAStatus{
		Platform:  goruntime.GOOS,
		Supported: cursor.PlatformSupportsCAInstall(),
	}
	if !status.Supported {
		return status
	}

	fingerprint, err := certs.FingerprintSHA256(s.caCertPEM)
	if err != nil {
		status.ProbeFailed = true
		status.LastError = fmt.Sprintf("计算当前 CA 指纹失败: %v", err)
		return status
	}
	status.Fingerprint = fingerprint
	status.NotAfter = certs.NotAfterRFC3339(s.caCertPEM)

	currentSHA1, err := certs.FingerprintSHA1(s.caCertPEM)
	if err != nil {
		status.ProbeFailed = true
		status.LastError = fmt.Sprintf("计算当前 CA SHA-1 失败: %v", err)
		return status
	}

	installed, err := cursor.ListOurCACerts(ctx)
	if err != nil {
		status.ProbeFailed = true
		status.LastError = fmt.Sprintf("枚举信任库失败: %v", err)
		return status
	}
	for _, item := range installed {
		if strings.EqualFold(item.FingerprintSHA1, currentSHA1) {
			status.Trusted = true
			continue
		}
		status.Orphans = append(status.Orphans, item.FingerprintSHA1)
	}
	status.LegacyShared = cursor.InstalledLegacySharedCAs(ctx)
	return status
}

// EnsureCursorCATrust 是「持久信任」单元，只由用户显式点击驱动。
//
// 五步复合操作，缺一不可：落盘 → 清 legacy → 清孤儿 → 强制安装 → 重新探测。
// 清 legacy 与清孤儿放在这里，是为了让 Windows 用一次 UAC 授权把三件事做完
// （Windows 不能在启动时静默弹 UAC，见 spec §2.1）。
func (s *ProxyService) EnsureCursorCATrust(ctx context.Context) (CursorCAStatus, error) {
	s.certMu.Lock()
	defer s.certMu.Unlock()
	if s.quitting.Load() {
		return s.collectCursorCAStatus(ctx), fmt.Errorf("应用正在退出，已取消证书操作")
	}

	s.caFileMu.Lock()
	caCertPath, err := cursor.EnsureCACertFile(s.caCertPEM, s.caFilePath)
	if err == nil {
		s.caFilePath = caCertPath
	}
	s.caFileMu.Unlock()
	if err != nil {
		return s.collectCursorCAStatus(ctx), fmt.Errorf("ensure ca cert file: %w", err)
	}

	before := s.collectCursorCAStatus(ctx)
	for _, fingerprint := range append(append([]string{}, before.LegacyShared...), before.Orphans...) {
		if err := cursor.RemoveCACertByFingerprint(ctx, fingerprint); err != nil {
			logger.Errorf("移除残留证书失败 fingerprint=%s err=%v", fingerprint, err)
		}
	}

	if s.quitting.Load() {
		return s.collectCursorCAStatus(ctx), fmt.Errorf("应用正在退出，已取消证书操作")
	}
	if err := cursor.InstallCACert(ctx, s.caCertPEM, caCertPath); err != nil {
		return s.collectCursorCAStatus(ctx), err
	}
	return s.collectCursorCAStatus(ctx), nil
}

// RemoveCursorCATrust 移除证书。顺序是硬要求：先清代理设置，再删信任。
//
// 反过来会留一个窗口：Cursor 仍指向 127.0.0.1:18080、MITM 仍在跑并用一张
// 不再被信任的根签叶证书 → 用户看到 TLS 报错，而不是「退回官方」。
func (s *ProxyService) RemoveCursorCATrust(ctx context.Context) (CursorCAStatus, error) {
	s.certMu.Lock()
	defer s.certMu.Unlock()

	if err := s.ClearCursorSettings(); err != nil {
		logger.Errorf("移除证书前清理 Cursor 代理设置失败: %v", err)
	}

	status := s.collectCursorCAStatus(ctx)
	targets := append(append([]string{}, status.LegacyShared...), status.Orphans...)
	if current, err := certs.FingerprintSHA1(s.caCertPEM); err == nil {
		targets = append(targets, current)
	}

	var firstErr error
	for _, fingerprint := range targets {
		if err := cursor.RemoveCACertByFingerprint(ctx, fingerprint); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	// 不删 ~/.cursorhub/data/ 下的 ca.crt / ca.key：那是应用自己的资产，
	// 删了下次启动会重新生成，反而产生新的孤儿。
	_ = appdata.CACertFilePath
	return s.collectCursorCAStatus(ctx), firstErr
}
```

补充 `internal/certs/fingerprint.go` 里两个新导出（与 Task 2 同文件）：

```go
// FingerprintSHA1 返回证书 DER 的 SHA-1，大写无分隔。
// 系统命令（security / certutil）只认这个口径，展示一律用 FingerprintSHA256。
func FingerprintSHA1(certPEM []byte) (string, error) {
	block, _ := pem.Decode(certPEM)
	if block == nil {
		return "", errors.New("无法解析证书 PEM")
	}
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		return "", fmt.Errorf("解析证书失败: %w", err)
	}
	sum := sha1.Sum(cert.Raw)
	return strings.ToUpper(hex.EncodeToString(sum[:])), nil
}

// NotAfterRFC3339 返回证书有效期终点，解析失败时返回空串（展示用，不参与判定）。
func NotAfterRFC3339(certPEM []byte) string {
	block, _ := pem.Decode(certPEM)
	if block == nil {
		return ""
	}
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		return ""
	}
	return cert.NotAfter.Format(time.RFC3339)
}
```

import 补 `"crypto/sha1"`、`"time"`。

在 `internal/cursor` 三个平台文件各加一个 `InstalledLegacySharedCAs`：

darwin / windows 版本：
```go
// InstalledLegacySharedCAs 返回仍在信任库里的、私钥已泄露的旧共享 CA 指纹。
func InstalledLegacySharedCAs(ctx context.Context) []string {
	var found []string
	for _, fingerprint := range legacySharedCASHA1s {
		installed, err := isCACertFingerprintInstalled(fingerprint)
		if err != nil {
			continue
		}
		if installed {
			found = append(found, fingerprint)
		}
	}
	return found
}
```
（Windows 版把 `isCACertFingerprintInstalled` 换成 `isCACertThumbprintInstalled`，并让两者都接受 ctx。）

stub 版本：
```go
// InstalledLegacySharedCAs 在不支持的平台上恒为空。
func InstalledLegacySharedCAs(context.Context) []string { return nil }
```

- [ ] **Step 5: 改造启动路径**

`internal/client/lifecycle_start.go` 第 105-108 行：

```go
	if err := s.ApplyCursorSettings(); err != nil {
		startErr := fmt.Errorf("服务已启动，但注入 Cursor 配置失败: %w", err)
		return fail("apply_cursor_settings", startErr, true)
	}
```

替换为：

```go
	// legacy 清理是删除操作，保护用户免受已泄露私钥的影响，必须无条件执行、
	// 不设同意门。macOS 的 delete-certificate 未提权可无感执行；
	// Windows 需要 UAC，那边由 EnsureCursorCATrust 在用户点击时一并处理。
	if goruntime.GOOS == "darwin" {
		if err := cursor.EnsureLegacySharedCACertRemoved(); err != nil {
			logger.Errorf("清理旧版共享 CA 失败，继续启动: %v", err)
		}
	}

	// 证书未安装不是错误：Cursor 保持直连官方，Claude / Codex 走 18081 明文中继不受影响。
	// 跳过状态经 GetCursorCAStatus 独立表达，不写进 lastError
	// （emitState 在 Running 为真时会清空 LastError，它承载不了运行期软警告）。
	caStatus := s.collectCursorCAStatus(ctx)
	if shouldApplyProxySettings(caStatus) {
		if err := s.ApplyCursorProxySettings(); err != nil {
			startErr := fmt.Errorf("服务已启动，但注入 Cursor 配置失败: %w", err)
			return fail("apply_cursor_settings", startErr, true)
		}
	} else {
		logger.Infof("跳过 Cursor 代理设置注入：CA 状态 =%s", DeriveCursorCAState(caStatus))
	}
```

确认该文件已 import `goruntime "runtime"` 与 `"cursor/internal/cursor"`，缺则补。

- [ ] **Step 6: 运行测试与编译**

```bash
go test ./internal/client/ -v
go build ./... && GOOS=linux go build ./internal/cursor/ && GOOS=windows go build ./internal/cursor/
gofmt -l ./internal/
```
Expected: 全部 PASS / 通过

- [ ] **Step 7: 提交**

```bash
git add internal/client/ internal/certs/ internal/cursor/
git commit -m "feat(client): 证书安装与服务启动解耦，启动只写代理设置且以信任为门禁"
```

---

### Task 8: 证书编排的依赖注入 seam + 行为测试 + 并发契约

Task 7 的三个编排函数（`collectCursorCAStatus` / `EnsureCursorCATrust` / `RemoveCursorCATrust`）是整个功能里最容易静默出错的地方，而它们目前只有源码文本子串断言——那能抗住「有人把调用删了」，抗不住「有人把两行调序了」。而这两个函数的正确性主要就在顺序上。

本任务先加一层依赖注入 seam，再补真正的行为测试，最后把并发契约钉住。

**Files:**
- Create: `internal/client/cursor_trust_deps.go`
- Modify: `internal/client/cursor_trust.go`（把 `cursor.X(...)` 换成 `trustOps.X(...)`）
- Create: `internal/client/cursor_trust_test.go`（行为测试）
- Create: `internal/client/cursor_trust_concurrency_test.go`（并发契约的源码断言）
- Modify: `internal/cursor/{darwin_cert,windows_cert}.go`（`InstalledLegacySharedCAs` 内部的探测改为透传 ctx）

**Interfaces:**
- Consumes: Task 7 声明的 `ProxyService.certMu`、`collectCursorCAStatus` / `EnsureCursorCATrust` / `RemoveCursorCATrust`
- Produces: `type trustBackend struct{...}`、`var trustOps trustBackend`、`func swapTrustBackend(t *testing.T, fake trustBackend)`

- [ ] **Step 1: 建立依赖注入 seam**

创建 `internal/client/cursor_trust_deps.go`：

```go
package client

import (
	"context"

	"cursor/internal/cursor"
)

// trustBackend 把 cursor_trust.go 依赖的平台调用收拢成一个可替换的结构体。
//
// 存在的理由是可测性：EnsureCursorCATrust / RemoveCursorCATrust 的正确性主要在
// 「调用顺序」上——先清代理设置再删信任、先清残留再装新证书。顺序无法用源码文本
// 断言验证：那只能证明某行字符串还在文件里，不能证明两行的先后关系。
//
// 只收拢有副作用的平台调用。certs.FingerprintSHA256 / FingerprintSHA1 /
// NotAfterRFC3339 是对 s.caCertPEM 的纯函数，喂不同的 PEM 就能覆盖，不需要注入。
type trustBackend struct {
	PlatformSupportsCAInstall func() bool
	ListOurCACerts            func(context.Context) ([]cursor.InstalledCACert, error)
	InstalledLegacySharedCAs  func(context.Context) []string
	EnsureCACertFile          func(certPEM []byte, currentPath string) (string, error)
	RemoveCACertByFingerprint func(context.Context, string) error
	InstallCACert             func(ctx context.Context, certPEM []byte, certPath string) error
	ClearCursorSettings       func(*ProxyService) error
}

func defaultTrustBackend() trustBackend {
	return trustBackend{
		PlatformSupportsCAInstall: cursor.PlatformSupportsCAInstall,
		ListOurCACerts:            cursor.ListOurCACerts,
		InstalledLegacySharedCAs:  cursor.InstalledLegacySharedCAs,
		EnsureCACertFile:          cursor.EnsureCACertFile,
		RemoveCACertByFingerprint: cursor.RemoveCACertByFingerprint,
		InstallCACert:             cursor.InstallCACert,
		ClearCursorSettings:       (*ProxyService).ClearCursorSettings,
	}
}

var trustOps = defaultTrustBackend()
```

- [ ] **Step 2: 把 cursor_trust.go 改走 seam**

`internal/client/cursor_trust.go` 里逐个替换（只换调用方式，不改任何逻辑与顺序）：

| 原 | 改成 |
|---|---|
| `cursor.PlatformSupportsCAInstall()` | `trustOps.PlatformSupportsCAInstall()` |
| `cursor.ListOurCACerts(ctx)` | `trustOps.ListOurCACerts(ctx)` |
| `cursor.InstalledLegacySharedCAs(ctx)` | `trustOps.InstalledLegacySharedCAs(ctx)` |
| `cursor.EnsureCACertFile(s.caCertPEM, s.caFilePath)` | `trustOps.EnsureCACertFile(s.caCertPEM, s.caFilePath)` |
| `cursor.RemoveCACertByFingerprint(ctx, fp)` | `trustOps.RemoveCACertByFingerprint(ctx, fp)` |
| `cursor.InstallCACert(ctx, s.caCertPEM, caCertPath)` | `trustOps.InstallCACert(ctx, s.caCertPEM, caCertPath)` |
| `s.ClearCursorSettings()` | `trustOps.ClearCursorSettings(s)` |

替换后 `cursor_trust.go` 可能不再需要 import `cursor`；由 goimports / 手工清理。

顺带删掉 Task 7 遗留的 `_ = appdata.CACertFilePath` 这行空操作（review 的 Minor）：它不保护任何东西，真正的保护是「这里没有任何删除该路径的代码」。把它换成一行注释，并移除随之无用的 `appdata` import。

- [ ] **Step 3: 写行为测试（先失败）**

创建 `internal/client/cursor_trust_test.go`：

```go
package client

import (
	"context"
	"errors"
	"strings"
	"testing"

	"cursor/internal/cursor"
)

// swapTrustBackend 在测试期间替换平台调用，并在测试结束时自动恢复。
func swapTrustBackend(t *testing.T, fake trustBackend) {
	t.Helper()
	original := trustOps
	trustOps = fake
	t.Cleanup(func() { trustOps = original })
}

// recordingBackend 记录调用顺序。顺序是这两个函数唯一的正确性来源。
type recordingBackend struct {
	calls     []string
	installed []cursor.InstalledCACert
	legacy    []string
	listErr   error
	installErr error
}

func (r *recordingBackend) backend() trustBackend {
	return trustBackend{
		PlatformSupportsCAInstall: func() bool { return true },
		ListOurCACerts: func(context.Context) ([]cursor.InstalledCACert, error) {
			r.calls = append(r.calls, "list")
			return r.installed, r.listErr
		},
		InstalledLegacySharedCAs: func(context.Context) []string {
			r.calls = append(r.calls, "legacy")
			return r.legacy
		},
		EnsureCACertFile: func([]byte, string) (string, error) {
			r.calls = append(r.calls, "certfile")
			return "/tmp/ca.crt", nil
		},
		RemoveCACertByFingerprint: func(_ context.Context, fp string) error {
			r.calls = append(r.calls, "remove:"+fp)
			return nil
		},
		InstallCACert: func(context.Context, []byte, string) error {
			r.calls = append(r.calls, "install")
			return r.installErr
		},
		ClearCursorSettings: func(*ProxyService) error {
			r.calls = append(r.calls, "clearsettings")
			return nil
		},
	}
}

// testCertPEM 是 internal/certs/testdata 里那张 legacy 证书，指纹已知且稳定。
// 用真实证书而不是造假串，是为了让 certs.FingerprintSHA1/SHA256 走真实解析路径。
const testCertSHA1 = "91D513898BAB438BCF1CA9971F1082CFE54BF9A1"

func loadTestCertPEM(t *testing.T) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "certs", "testdata", "legacy_cursorhub_ca.crt"))
	if err != nil {
		t.Fatalf("read test cert: %v", err)
	}
	return data
}

// 移除的顺序是硬要求：先清代理设置，再删信任。
// 反过来会留一个窗口——Cursor 仍指向本地代理、MITM 仍在跑并用一张不再被信任的根签叶证书，
// 用户看到的是 TLS 报错而不是「退回官方」。
func TestRemoveCursorCATrustClearsSettingsBeforeDeletingTrust(t *testing.T) {
	rec := &recordingBackend{installed: []cursor.InstalledCACert{{FingerprintSHA1: testCertSHA1}}}
	swapTrustBackend(t, rec.backend())
	service := &ProxyService{caCertPEM: loadTestCertPEM(t)}

	if _, err := service.RemoveCursorCATrust(context.Background()); err != nil {
		t.Fatalf("RemoveCursorCATrust: %v", err)
	}

	clearAt := indexOf(rec.calls, "clearsettings")
	removeAt := firstIndexWithPrefix(rec.calls, "remove:")
	if clearAt < 0 {
		t.Fatalf("未清理 Cursor 代理设置: %v", rec.calls)
	}
	if removeAt < 0 {
		t.Fatalf("未删除信任库证书: %v", rec.calls)
	}
	if clearAt > removeAt {
		t.Fatalf("顺序错误：必须先清代理设置再删信任，实际 %v", rec.calls)
	}
}

// 移除不得删除应用自己的 ca.crt / ca.key —— 删了下次启动会重新生成，反而产生新孤儿。
func TestRemoveCursorCATrustOnlyTouchesTrustStore(t *testing.T) {
	rec := &recordingBackend{installed: []cursor.InstalledCACert{{FingerprintSHA1: testCertSHA1}}}
	swapTrustBackend(t, rec.backend())
	service := &ProxyService{caCertPEM: loadTestCertPEM(t)}

	if _, err := service.RemoveCursorCATrust(context.Background()); err != nil {
		t.Fatalf("RemoveCursorCATrust: %v", err)
	}
	for _, call := range rec.calls {
		if call == "certfile" {
			t.Fatal("移除路径不应触碰 ca.crt 落盘")
		}
	}
}

// 安装是复合操作：先清 legacy 与孤儿，再装当前证书。
// 反过来会让刚装好的证书被随后的清理误删。
func TestEnsureCursorCATrustRemovesResidueBeforeInstalling(t *testing.T) {
	rec := &recordingBackend{
		installed: []cursor.InstalledCACert{{FingerprintSHA1: "AAAA1111"}},
		legacy:    []string{"BBBB2222"},
	}
	swapTrustBackend(t, rec.backend())
	service := &ProxyService{caCertPEM: loadTestCertPEM(t)}

	if _, err := service.EnsureCursorCATrust(context.Background()); err != nil {
		t.Fatalf("EnsureCursorCATrust: %v", err)
	}

	installAt := indexOf(rec.calls, "install")
	if installAt < 0 {
		t.Fatalf("未执行安装: %v", rec.calls)
	}
	for i, call := range rec.calls {
		if strings.HasPrefix(call, "remove:") && i > installAt {
			t.Fatalf("残留清理必须在安装之前，实际 %v", rec.calls)
		}
	}
	if !contains(rec.calls, "remove:AAAA1111") || !contains(rec.calls, "remove:BBBB2222") {
		t.Fatalf("孤儿与 legacy 都必须被清理，实际 %v", rec.calls)
	}
}

// 退出中必须拒绝新的证书操作：外部命令会阻塞在系统授权框上，用户不作为可无限久。
func TestEnsureCursorCATrustRefusesWhileQuitting(t *testing.T) {
	rec := &recordingBackend{}
	swapTrustBackend(t, rec.backend())
	service := &ProxyService{caCertPEM: loadTestCertPEM(t)}
	service.quitting.Store(true)

	if _, err := service.EnsureCursorCATrust(context.Background()); err == nil {
		t.Fatal("退出中应拒绝证书安装")
	}
	if contains(rec.calls, "install") {
		t.Fatalf("退出中不应执行安装: %v", rec.calls)
	}
}

// 探测失败必须设 ProbeFailed，不能静默返回零值。
// 零值意味着 Trusted=false 且 ProbeFailed=false，门禁会把「探测失败」误判成
// 「明确未安装」，于是静默关闭 Cursor 接管而不给任何提示。
func TestCollectCursorCAStatusSetsProbeFailedOnListError(t *testing.T) {
	rec := &recordingBackend{listErr: errors.New("keychain is locked")}
	swapTrustBackend(t, rec.backend())
	service := &ProxyService{caCertPEM: loadTestCertPEM(t)}

	status := service.collectCursorCAStatus(context.Background())
	if !status.ProbeFailed {
		t.Fatalf("枚举失败必须设 ProbeFailed，实际 %#v", status)
	}
	if status.LastError == "" {
		t.Fatal("ProbeFailed 时必须带上原因，否则用户无从排查")
	}
	if shouldApplyProxySettings(status) {
		t.Fatal("探测失败时门禁必须不放行")
	}
}

// 证书 PEM 损坏同样是探测失败，不是「未安装」。
func TestCollectCursorCAStatusSetsProbeFailedOnBadPEM(t *testing.T) {
	rec := &recordingBackend{}
	swapTrustBackend(t, rec.backend())
	service := &ProxyService{caCertPEM: []byte("not a pem")}

	status := service.collectCursorCAStatus(context.Background())
	if !status.ProbeFailed {
		t.Fatalf("PEM 解析失败必须设 ProbeFailed，实际 %#v", status)
	}
}

// 当前证书归 Trusted，其余同 CN 的归 Orphans —— 这是 5 态派生的输入，分错会全盘错。
func TestCollectCursorCAStatusSeparatesTrustedFromOrphans(t *testing.T) {
	rec := &recordingBackend{installed: []cursor.InstalledCACert{
		{FingerprintSHA1: testCertSHA1},
		{FingerprintSHA1: "DEADBEEF00000000000000000000000000000000"},
	}}
	swapTrustBackend(t, rec.backend())
	service := &ProxyService{caCertPEM: loadTestCertPEM(t)}

	status := service.collectCursorCAStatus(context.Background())
	if !status.Trusted {
		t.Fatalf("当前证书在库中却未判为 Trusted: %#v", status)
	}
	if len(status.Orphans) != 1 || status.Orphans[0] != "DEADBEEF00000000000000000000000000000000" {
		t.Fatalf("孤儿识别错误: %#v", status.Orphans)
	}
	if got := DeriveCursorCAState(status); got != CursorCAStateNeedsAttention {
		t.Fatalf("有孤儿时应派生成 needs_attention，实际 %q", got)
	}
}

// 不支持的平台不应执行任何探测——那些平台上探测本来就不可能成功。
func TestCollectCursorCAStatusSkipsProbeOnUnsupportedPlatform(t *testing.T) {
	rec := &recordingBackend{}
	backend := rec.backend()
	backend.PlatformSupportsCAInstall = func() bool { return false }
	swapTrustBackend(t, backend)
	service := &ProxyService{caCertPEM: loadTestCertPEM(t)}

	status := service.collectCursorCAStatus(context.Background())
	if status.Supported || status.ProbeFailed {
		t.Fatalf("不支持的平台应是 Supported=false 且非探测失败: %#v", status)
	}
	if len(rec.calls) != 0 {
		t.Fatalf("不支持的平台不应发起任何探测调用: %v", rec.calls)
	}
	if !shouldApplyProxySettings(status) {
		t.Fatal("不支持的平台门禁必须放行，否则是行为回归")
	}
}

func indexOf(items []string, want string) int {
	for i, item := range items {
		if item == want {
			return i
		}
	}
	return -1
}

func firstIndexWithPrefix(items []string, prefix string) int {
	for i, item := range items {
		if strings.HasPrefix(item, prefix) {
			return i
		}
	}
	return -1
}

func contains(items []string, want string) bool { return indexOf(items, want) >= 0 }
```

import 里补 `"os"`、`"path/filepath"`。

- [ ] **Step 4: 运行测试确认失败**

Run: `go test ./internal/client/ -run "TestRemoveCursorCATrust|TestEnsureCursorCATrust|TestCollectCursorCAStatus" -v`
Expected: FAIL，`undefined: trustBackend` / `undefined: trustOps`（Step 1、2 未做时）。若 Step 1、2 已做，这一步应能编译并暴露真实的行为差异。

- [ ] **Step 5: 让测试通过**

Step 1、2 做完后这些测试应当直接通过 —— 它们描述的是 Task 7 已实现的行为。**如果哪条挂了，那是 Task 7 的真实缺陷**，修 `cursor_trust.go` 而不是改测试的断言。

Run: `go test ./internal/client/ -run "TestRemoveCursorCATrust|TestEnsureCursorCATrust|TestCollectCursorCAStatus" -v`
Expected: 全部 PASS

- [ ] **Step 6: 并发契约的源码断言**

创建 `internal/client/cursor_trust_concurrency_test.go`：

```go
package client

import (
	"os"
	"strings"
	"testing"
)

// 证书操作必须用独立的 certMu，不能进 lifecycleMu：
// ShutdownForQuit 是裸锁无超时且被 Wails OnShutdown 同步调用，
// 用户在系统授权框前不作为时会让整个应用挂死。
//
// 这条只能用源码断言：死锁没法在单测里安全复现，而这个约束一旦被违反，
// 表现是「应用退出时卡住」——最难归因的一类故障。
func TestCertOperationsUseDedicatedMutex(t *testing.T) {
	source, err := os.ReadFile("cursor_trust.go")
	if err != nil {
		t.Fatalf("read cursor_trust.go: %v", err)
	}
	text := string(source)
	if !strings.Contains(text, "s.certMu.Lock()") {
		t.Fatal("EnsureCursorCATrust / RemoveCursorCATrust 必须持 certMu")
	}
	if strings.Contains(text, "s.lifecycleMu") {
		t.Fatal("证书路径不得触碰 lifecycleMu —— 会与退出流程死锁")
	}
	if !strings.Contains(text, "s.quitting.Load()") {
		t.Fatal("外部命令前必须检查 quitting，退出时要能拒绝新的证书操作")
	}
}

func TestCertMuIsDeclaredWithRationale(t *testing.T) {
	source, err := os.ReadFile("service.go")
	if err != nil {
		t.Fatalf("read service.go: %v", err)
	}
	text := string(source)
	if !strings.Contains(text, "certMu") {
		t.Fatal("ProxyService 需要声明 certMu")
	}
	// 注释是这条约束唯一的传承载体：下一个人照抄「退出钩子要串行」那条坑就会死锁。
	if !strings.Contains(text, "lifecycleMu") || !strings.Contains(text, "挂死") {
		t.Fatal("certMu 的声明必须带上「为什么不复用 lifecycleMu」的注释")
	}
}
```

- [ ] **Step 7: `InstalledLegacySharedCAs` 透传 ctx**

`internal/cursor/darwin_cert.go` 与 `windows_cert.go` 里的 `InstalledLegacySharedCAs(ctx)` 目前内部调用的探测函数用的是各自的 `context.Background()`。改成把传入的 `ctx` 透传下去，让证书路径可被取消：

- darwin：`isCACertFingerprintInstalled(fingerprint)` → `isCACertFingerprintInstalled(ctx, fingerprint)`，函数签名加 ctx，内部 `runCommand(ctx, ...)`
- windows：`isCACertThumbprintInstalled(thumbprint)` → 同样加 ctx

`EnsureLegacySharedCACertRemoved()` 没有 ctx 参数（它由启动路径调用），内部继续用 `context.Background()` 即可 —— 保持签名不变，避免波及调用方。

- [ ] **Step 8: 全量验证**

```bash
gofmt -l ./internal/
go build ./... && go test ./...
GOOS=linux go build ./internal/cursor/ && GOOS=windows go build ./internal/cursor/
```
Expected: 全部通过

- [ ] **Step 9: 提交**

```bash
git add internal/client/ internal/cursor/
git commit -m "test(client): 证书编排加注入 seam 并补顺序与失败路径的行为测试"
```

---

### Task 9: bridge 三方法 + 清理死字段 + 生成绑定

**Files:**
- Modify: `internal/bridge/proxy.go`
- Modify: `internal/client/lifecycle.go`（删 `CursorSettingsApplied`）
- Modify: `frontend/src/state/appState.js`（删 3 处死引用）
- Modify: `frontend/src/services/clientApi.js`

**Interfaces:**
- Consumes: Task 7 的 `EnsureCursorCATrust` / `RemoveCursorCATrust` / `collectCursorCAStatus`
- Produces（bridge 侧，供前端调用）：
  - `func (s *ProxyService) GetCursorCAStatus() client.CursorCAStatus`
  - `func (s *ProxyService) InstallCursorCA() (client.CursorCAStatus, error)`
  - `func (s *ProxyService) RemoveCursorCA() (client.CursorCAStatus, error)`
- Produces（前端 clientApi）：`getCursorCAStatus()` / `installCursorCA()` / `removeCursorCA()`

- [ ] **Step 1: 写失败测试**

在 `internal/client/cursor_ca_test.go` 追加：

```go
// CursorSettingsApplied 是死字段：经 proxy:state 抵达前端并写进 localStorage，
// 但全前端无任何组件消费它。删掉而不是再加一个。
func TestCursorSettingsAppliedFieldRemoved(t *testing.T) {
	source, err := os.ReadFile("lifecycle.go")
	if err != nil {
		t.Fatalf("read lifecycle.go: %v", err)
	}
	if strings.Contains(string(source), "CursorSettingsApplied") {
		t.Fatal("CursorSettingsApplied 应已删除")
	}
}
```

- [ ] **Step 2: 运行测试确认失败**

Run: `go test ./internal/client/ -run TestCursorSettingsAppliedFieldRemoved -v`
Expected: FAIL，字段仍在

- [ ] **Step 3: 删死字段**

- `internal/client/lifecycle.go:18` 删除 `CursorSettingsApplied bool \`json:"cursorSettingsApplied"\`` 及所有赋值点（`grep -rn "CursorSettingsApplied\|setCursorSettingsApplied" internal/` 逐个清理，包括 `setCursorSettingsApplied` 方法本身与 `internal/client/lifecycle_shutdown_test.go:74-76` 的断言）
- `frontend/src/state/appState.js` 删除 `:986`、`:1197`、`:1244` 三处 `cursorSettingsApplied` 引用

> 注意：Task 7 写的 `ApplyCursorProxySettings` 里有 `s.setCursorSettingsApplied(true)`，`RemoveCursorCATrust` 注释里提到置 false —— 本步一并删除这两处调用。

- [ ] **Step 4: 加 bridge 三方法**

`internal/bridge/proxy.go` 删除 `ApplyCursorSettings`（第 191-198 行，无前端消费者），追加：

```go
// GetCursorCAStatus 返回 Cursor MITM 根证书在本机的状态。
func (s *ProxyService) GetCursorCAStatus() client.CursorCAStatus {
	return s.core.GetCursorCAStatus()
}

// InstallCursorCA 在用户显式确认后安装本机 CA 并清理残留证书。
func (s *ProxyService) InstallCursorCA() (client.CursorCAStatus, error) {
	return s.core.EnsureCursorCATrust(context.Background())
}

// RemoveCursorCA 移除本机 CA，Cursor 随之回到直连官方。
func (s *ProxyService) RemoveCursorCA() (client.CursorCAStatus, error) {
	return s.core.RemoveCursorCATrust(context.Background())
}
```

在 `internal/client` 补一个带缓存的公开入口（`cursor_trust.go`）：

```go
// GetCursorCAStatus 是给 bridge 的只读入口，带 3 秒 TTL 缓存。
//
// 禁止把它挂进 GetState / emitState：那是 10 秒心跳，
// 等于每 10 秒 fork 一个 security / certutil 子进程。
//
// 关键：它**绝不能阻塞等 certMu**。安装/移除会停在系统授权框上，用户不作为可无限久；
// 若状态查询也去抢同一把锁，「点安装 → 授权框弹出 → 切走再切回触发刷新」就会让
// 那次前端调用永不返回（clientApi.js 的 withApiLogging 没有超时）。
// 所以这里用 TryLock：抢不到就说明有写操作在跑，直接返回上次缓存。
// 这样做安全的前提是它只服务展示——启动门禁走的是 collectCursorCAStatus 直调，不经这里。
func (s *ProxyService) GetCursorCAStatus() CursorCAStatus {
	s.caStatusMu.Lock()
	cached, cachedAt := s.caStatusCache, s.caStatusAt
	s.caStatusMu.Unlock()
	if cached != nil && time.Since(cachedAt) < 3*time.Second {
		return *cached
	}

	if !s.certMu.TryLock() {
		// 有安装/移除在跑（很可能正停在系统授权框上）。返回已知的最后状态，
		// 操作结束后前端会主动再拉一次，那时缓存已被 defer 失效。
		if cached != nil {
			return *cached
		}
		return CursorCAStatus{
			Platform:  goruntime.GOOS,
			Supported: cursor.PlatformSupportsCAInstall(),
			LastError: "证书操作进行中，状态稍后刷新",
		}.withDerivedState()
	}
	status := s.collectCursorCAStatus(context.Background())
	s.certMu.Unlock()

	s.caStatusMu.Lock()
	s.caStatusCache, s.caStatusAt = &status, time.Now()
	s.caStatusMu.Unlock()
	return status
}
```

在 `service.go` 的 `ProxyService` 补三个字段：`caStatusMu sync.Mutex`、`caStatusCache *CursorCAStatus`、`caStatusAt time.Time`。

`caStatusMu` 只保护这两个缓存字段，**与 `certMu` 是两把不同用途的锁**：`certMu` 串行化会阻塞在
系统授权框上的写操作，`caStatusMu` 只保护两次内存赋值、绝不会长时间持有。合并成一把就等于
让读操作继承写操作的阻塞时长。

`EnsureCursorCATrust` / `RemoveCursorCATrust` 在拿到 `certMu` 之后立即
`defer` 让缓存失效（`defer func() { s.caStatusMu.Lock(); s.caStatusCache = nil; s.caStatusMu.Unlock() }()`），
覆盖含错误路径在内的所有 return。

- [ ] **Step 5: 生成绑定并加前端封装**

```bash
cd ~/codes/cursorhub && wails3 generate bindings -f '' -clean=true
```

`frontend/src/services/clientApi.js` 追加（照抄该文件既有的 `withApiLogging` 写法）：

```js
export function getCursorCAStatus() {
  return withApiLogging("GetCursorCAStatus", undefined, () => GetCursorCAStatus());
}

export function installCursorCA() {
  return withApiLogging("InstallCursorCA", undefined, () => InstallCursorCA());
}

export function removeCursorCA() {
  return withApiLogging("RemoveCursorCA", undefined, () => RemoveCursorCA());
}
```

并在该文件顶部的 import 里加入这三个生成绑定。

- [ ] **Step 6: 验证**

```bash
go build ./... && go test ./...
cd frontend && npm run build
```
Expected: 全部通过

- [ ] **Step 7: 提交**

```bash
git add internal/ frontend/
git commit -m "feat(bridge): 暴露 Cursor CA 状态与安装移除接口，清理死字段"
```

---

### Task 10: 前端状态选择器扩展

**Files:**
- Modify: `frontend/src/state/uiClients.js`
- Modify: `frontend/tests/uiClients.test.mjs`
- Modify: `frontend/src/layouts/MainLayout.vue:51`
- Modify: `frontend/src/views/Relay.vue:35-36`
- Modify: `frontend/src/views/CursorClient.vue:21,26-27,34-37`

**Interfaces:**
- Consumes: Task 6 的 5 个态字符串
- Produces: `cursorStatusTone(serviceRunning, routingMode, caState)`、`cursorStatusText(serviceRunning, routingMode, caState)`

- [ ] **Step 1: 写失败测试**

`frontend/tests/uiClients.test.mjs` 追加：

```js
test("证书未安装优先于旁路判定，且文案不复用「已旁路」", () => {
  assert.equal(cursorStatusTone(true, "local", "untrusted"), "warn");
  assert.equal(cursorStatusText(true, "local", "untrusted"), "未安装证书");
  // 用户没装证书时看到「已关闭本地中继」会以为是自己关的
  assert.notEqual(cursorStatusText(true, "upstream", "untrusted"), "已旁路");
  assert.equal(cursorStatusText(true, "upstream", "untrusted"), "未安装证书");
});

test("服务未启动仍优先显示", () => {
  assert.equal(cursorStatusText(false, "local", "untrusted"), "服务未启动");
});

test("不支持的平台不报警", () => {
  assert.equal(cursorStatusTone(true, "local", "unsupported"), "ok");
  assert.equal(cursorStatusText(true, "local", "unsupported"), "转发中");
});

test("探测失败是 danger", () => {
  assert.equal(cursorStatusTone(true, "local", "error"), "danger");
  assert.equal(cursorStatusText(true, "local", "error"), "证书状态未知");
});

test("有残留证书时提示但不阻断", () => {
  assert.equal(cursorStatusTone(true, "local", "needs_attention"), "warn");
  assert.equal(cursorStatusText(true, "local", "needs_attention"), "检测到残留证书");
});

test("缺省参数保持旧行为", () => {
  assert.equal(cursorStatusTone(true, "local"), "ok");
  assert.equal(cursorStatusText(true, "upstream"), "已旁路");
});
```

- [ ] **Step 2: 运行测试确认失败**

Run: `cd frontend && npm test`
Expected: FAIL，返回 `"转发中"` 而不是 `"未安装证书"`

- [ ] **Step 3: 实现**

`frontend/src/state/uiClients.js` 替换第 20-30 行：

```js
// cursorStatusTone:值域与 clientStatusTone 一致(ok/warn/danger/idle),侧栏与中继页共用同一套色映射。
// caState 来自后端 DeriveCursorCAState,取值 unsupported/error/untrusted/needs_attention/ok。
// 判定优先级:服务未启动 > 证书异常 > 旁路 > 正常。
// 证书态优先于旁路是刻意的——两者语义正交,不能合并:用户没装证书时若显示
// 「已关闭本地中继」,他会以为是自己关的。
export function cursorStatusTone(serviceRunning, routingMode, caState) {
  if (!serviceRunning) return "idle";
  if (caState === "error") return "danger";
  if (caState === "untrusted" || caState === "needs_attention") return "warn";
  return routingMode === "upstream" ? "warn" : "ok";
}

export function cursorStatusText(serviceRunning, routingMode, caState) {
  if (!serviceRunning) return "服务未启动";
  if (caState === "error") return "证书状态未知";
  if (caState === "untrusted") return "未安装证书";
  if (caState === "needs_attention") return "检测到残留证书";
  return routingMode === "upstream" ? "已旁路" : "转发中";
}
```

- [ ] **Step 4: 更新三个调用点**

- `MainLayout.vue:51`、`Relay.vue:35-36`、`CursorClient.vue:26-27`：第三个实参传 `appState.cursorCAState`
- `CursorClient.vue:21` 的 `TONE_BADGE` 补 danger：
  ```js
  const TONE_BADGE = { ok: "accent", warn: "warn", danger: "danger", idle: "neutral" };
  ```
- `CursorClient.vue:34-37` 的 `scrollToRelayCard` 判据从 tone 改成显式 bypassed，避免证书态（也是 warn）滚到错误的卡：
  ```js
  const bypassed = computed(() => appState.routingMode === "upstream");
  const certNeedsAction = computed(() =>
    ["untrusted", "needs_attention", "error"].includes(appState.cursorCAState));

  function scrollToStatusSource() {
    if (certNeedsAction.value) {
      certCardRef.value?.$el?.scrollIntoView({ behavior: "smooth", block: "center" });
      return;
    }
    if (!bypassed.value) return;
    relayCardRef.value?.$el?.scrollIntoView({ behavior: "smooth", block: "center" });
  }
  ```
  模板里 `@click="scrollToRelayCard"` 改成 `@click="scrollToStatusSource"`，`:disabled` 改成 `:disabled="!bypassed && !certNeedsAction"`。

在 `appState.js` 增加 `cursorCAStatus` 响应式字段（**不进 localStorage** —— 跨进程轮换后会显示
上一枚 CA 的指纹，与 `relayRunning` 同规矩），并在三个时机刷新：`CursorClient.vue` 的 `onMounted`、
Install / Remove 之后、`handleProxyStateEvent` 之后。

**不要在 JS 里再派生一次 5 态。** `CursorCAStatus` 带 `state` 字段随结构体一起过来
（Go 侧 `withDerivedState()` 已填好），前端直接读 `status.state`。
`cursorCAState` 只是 `computed(() => appState.cursorCAStatus.state)` 这种转发，
**不得**出现 switch/if 链形式的派生逻辑——那就是 CLAUDE.md 点名的 Go/前端双写风险。

- [ ] **Step 5: 运行测试确认通过**

```bash
cd frontend && npm test && npm run build
```
Expected: 全部 PASS

- [ ] **Step 6: 提交**

```bash
git add frontend/
git commit -m "feat(ui): Cursor 状态选择器纳入证书态，优先于旁路显示"
```

---

### Task 11: CursorCertificateCard 组件

**Files:**
- Create: `frontend/src/components/cursor/CursorCertificateCard.vue`
- Create: `frontend/src/state/cursorCaSelectors.js`
- Create: `frontend/tests/cursorCaSelectors.test.mjs`
- Modify: `frontend/src/views/CursorClient.vue`（插入组件）

**Interfaces:**
- Consumes: Task 9 的 `getCursorCAStatus` / `installCursorCA` / `removeCursorCA`；Task 6 的 5 个态
- Produces: `cursorCaCardModel(status)` → `{ state, tone, title, detail, primaryAction, canRemove }`

- [ ] **Step 1: 写失败测试**

创建 `frontend/tests/cursorCaSelectors.test.mjs`：

```js
import test from "node:test";
import assert from "node:assert/strict";
import { cursorCaCardModel } from "../src/state/cursorCaSelectors.js";

test("未安装时主动作是安装", () => {
  const model = cursorCaCardModel({ supported: true, trusted: false });
  assert.equal(model.state, "untrusted");
  assert.equal(model.primaryAction, "install");
  assert.equal(model.canRemove, false);
});

test("已安装且有孤儿时主动作是重新安装，且可移除", () => {
  const model = cursorCaCardModel({ supported: true, trusted: true, orphans: ["AA"] });
  assert.equal(model.state, "needs_attention");
  assert.equal(model.primaryAction, "reinstall");
  assert.equal(model.canRemove, true);
});

test("正常态没有主动作但可移除", () => {
  const model = cursorCaCardModel({ supported: true, trusted: true });
  assert.equal(model.state, "ok");
  assert.equal(model.primaryAction, null);
  assert.equal(model.canRemove, true);
});

test("不支持的平台既不能装也不能移除", () => {
  const model = cursorCaCardModel({ supported: false });
  assert.equal(model.state, "unsupported");
  assert.equal(model.primaryAction, null);
  assert.equal(model.canRemove, false);
});

test("探测失败可重试", () => {
  const model = cursorCaCardModel({ supported: true, probeFailed: true });
  assert.equal(model.state, "error");
  assert.equal(model.primaryAction, "retry");
});
```

- [ ] **Step 2: 运行测试确认失败**

Run: `cd frontend && npm test`
Expected: FAIL，模块不存在

- [ ] **Step 3: 实现选择器**

创建 `frontend/src/state/cursorCaSelectors.js`：

```js
// Cursor CA 证书卡的展示模型。
// 与 uiClients.js 同规则:零依赖(不 import vue/wails/appState),可被 node --test 直接单测。

// 5 态由 Go 侧 DeriveCursorCAState 算好、随 CursorCAStatus 的 state 字段一起过来。
// 这里只读，不重算 —— 在 JS 里抄一份派生逻辑就是 CLAUDE.md 点名的双写风险。
export function cursorCaState(status) {
  return (status && status.state) || "unsupported";
}

const MODEL = {
  unsupported: { tone: "idle", title: "该平台暂不支持自动安装", primaryAction: null, canRemove: false },
  error: { tone: "danger", title: "无法检测证书状态", primaryAction: "retry", canRemove: false },
  untrusted: { tone: "warn", title: "未安装证书", primaryAction: "install", canRemove: false },
  needs_attention: { tone: "warn", title: "已安装，但检测到残留证书", primaryAction: "reinstall", canRemove: true },
  ok: { tone: "accent", title: "已安装", primaryAction: null, canRemove: true },
};

export function cursorCaCardModel(status) {
  const state = cursorCaState(status);
  return { state, ...MODEL[state], detail: cursorCaDetail(state, status) };
}

function cursorCaDetail(state, status) {
  const s = status || {};
  if (state === "unsupported") return "该平台暂不支持自动安装 CA，需手动导入后 Cursor 才能中继。";
  if (state === "error") return s.lastError || "证书状态探测失败。";
  if (state === "untrusted") return "Cursor 需要一张本机签发的证书才能改用你自己的模型渠道。Claude Code / Codex 不受影响。";
  if (state === "needs_attention") {
    const count = (s.orphans || []).length + (s.legacyShared || []).length;
    return `信任库里还留着 ${count} 张旧证书，重新安装会一并清理。`;
  }
  return "";
}
```

- [ ] **Step 4: 实现卡片组件**

创建 `frontend/src/components/cursor/CursorCertificateCard.vue`。外壳照抄 `RelayModeCard.vue:33`，异步范式照抄 `TakeoverControls.vue:44-63`，告警条照抄 `TakeoverControls.vue:127-130`：

```vue
<script setup>
import Badge from "@/components/ui/Badge.vue";
import Button from "@/components/ui/Button.vue";
import { useMessage } from "@/composables/useMessage";
import { showModal } from "@/composables/useModal";
import { appState, refreshCursorCAStatus, toUserError } from "@/state/appState";
import { cursorCaCardModel } from "@/state/cursorCaSelectors";
import { installCursorCA, removeCursorCA } from "@/services/clientApi";
import { computed, ref } from "vue";

const message = useMessage();
const busy = ref(false);
const model = computed(() => cursorCaCardModel(appState.cursorCAStatus));

const TONE_BADGE = { accent: "accent", warn: "warn", danger: "danger", idle: "neutral" };
const ACTION_LABEL = { install: "安装证书", reinstall: "重新安装证书", retry: "重新检测" };

// 说明写成单个 \n 字符串:i18n 静态扫描要求整段作为一个翻译单元,
// 在模板里用 <span> 或 {{ }} 切句子会被拆成互不相关的碎片。
const SAFETY_NOTICE = [
  "Cursor 用私有加密协议与官方服务器通信。要让它改用你自己的模型渠道，CursorHub 必须在本机充当中间人 —— 这需要一张由本机签发、且被系统信任的证书。",
  "",
  "只解密哪些流量：仅 *.cursor.sh（任意子域）。Cursor 的其余请求以 CONNECT 隧道原样转发，不解密、不落盘 —— CursorHub 只能看到目标主机名和字节数，看不到内容。",
  "",
  "接管范围：不修改操作系统的全局代理设置，只写 Cursor 自己的 settings.json。注意 Cursor 的全部 HTTP 流量都会经由 127.0.0.1:18080，只是非 *.cursor.sh 的部分不解密。",
  "",
  "这张证书：每台设备首次使用时独立生成，私钥只存在 ~/.cursorhub/data/ca.key（文件权限 600），不随安装包分发、不上传。",
  "",
  "能力边界：扩展密钥用法只有服务器认证（serverAuth），且 pathlen:0 不能再签发下级 CA；macOS 上信任策略只勾选 SSL。",
  "",
  "撤销：随时点「移除证书」，或在钥匙串访问里搜索 CursorHub Local Relay CA 手动删除。移除后 Cursor 自动回到直连官方。",
].join("\n");

async function run(action, successText, failTitle) {
  busy.value = true;
  try {
    await action();
    await refreshCursorCAStatus();
    message.success(successText);
  } catch (error) {
    await showModal({ title: failTitle, content: toUserError(error), showCancel: false });
  } finally {
    busy.value = false;
  }
}

async function handlePrimary() {
  if (model.value.primaryAction === "retry") {
    await run(() => Promise.resolve(), "已重新检测", "检测失败");
    return;
  }
  const confirmed = await showModal({
    title: "安装本机证书",
    kicker: "需要系统授权",
    content: SAFETY_NOTICE,
    confirmText: "我已了解，继续安装",
  });
  if (!confirmed) return;
  await run(installCursorCA, "证书已安装", "安装证书失败");
}

async function handleRemove() {
  const confirmed = await showModal({
    title: "移除本机证书",
    kicker: "需要系统授权",
    content: "移除后 Cursor 会立即回到直连官方上游，Claude Code / Codex 不受影响。\n\n随时可以重新安装。",
    confirmText: "移除",
    danger: true,
  });
  if (!confirmed) return;
  await run(removeCursorCA, "证书已移除", "移除证书失败");
}
</script>

<template>
  <section class="flex flex-col rounded-2xl bg-card px-6 py-[22px] shadow-card">
    <div class="flex items-center gap-3">
      <h3 class="text-[15px] font-semibold">本机证书</h3>
      <Badge :tone="TONE_BADGE[model.tone]" size="sm">{{ model.title }}</Badge>
      <div class="ml-auto flex items-center gap-2">
        <Button
          v-if="model.primaryAction"
          variant="secondary"
          size="sm"
          :disabled="busy"
          @click="handlePrimary"
        >{{ busy ? "处理中..." : ACTION_LABEL[model.primaryAction] }}</Button>
        <Button v-if="model.canRemove" variant="text" size="sm" :disabled="busy" @click="handleRemove">移除证书</Button>
      </div>
    </div>

    <p v-if="model.detail" class="mt-1.5 text-[13.5px] leading-[1.65] text-ink-2">{{ model.detail }}</p>

    <div
      v-if="model.state === 'needs_attention'"
      class="mt-3 rounded-lg border border-warn bg-warn-tint px-3 py-2.5"
    >
      <div class="text-[12px] font-bold text-warn-ink">检测到残留证书</div>
      <div class="mt-0.5 text-[11px] leading-5 text-warn-ink">重新安装会先清理它们，再装当前证书。会请求一次系统授权。</div>
    </div>

    <div v-if="appState.cursorCAStatus?.fingerprint" class="mt-3 flex items-center gap-3">
      <span class="w-[76px] shrink-0 text-[13.5px] text-ink-2">指纹</span>
      <span class="font-num text-[12.5px] text-ink-3">SHA-256 {{ appState.cursorCAStatus.fingerprint }}</span>
    </div>
  </section>
</template>
```

- [ ] **Step 5: 插入 CursorClient.vue**

在 `CursorClient.vue` 的 grid（第 62-65 行）之后、`<RelayModeCard>`（第 66 行）之前插入：

```vue
        <CursorCertificateCard ref="certCardRef" />
```

并在 `<script setup>` 里 `import CursorCertificateCard from "@/components/cursor/CursorCertificateCard.vue";` 与 `const certCardRef = ref(null);`。

- [ ] **Step 6: 验证**

```bash
cd frontend && npm test && npm run build
```
Expected: 全部 PASS

- [ ] **Step 7: 提交**

```bash
git add frontend/
git commit -m "feat(ui): Cursor 页新增本机证书卡片与安装前安全说明"
```

---

### Task 12: i18n 三语 + 真机往返测试 + 验证基线

**Files:**
- Modify: `frontend/src/i18n/locales/{en-US,ja-JP,ru-RU}.json`
- Create: `internal/cursor/cert_probe_darwin_test.go`
- Modify: `CLAUDE.md`（验证基线加交叉编译）
- Modify: `docs/spec/common-mistakes.md`（记录真机测试模板）

**Interfaces:**
- Consumes: 前面所有任务

- [ ] **Step 1: 重建 catalog 并取得新 ID**

```bash
cd frontend && npm run build
git diff --stat src/i18n/generated/catalog.json
```

新增文案的 ID 是 sha256 前 16 位，由扫描生成。**顺序不能颠倒**：先写中文字面量 → 扫描生成 ID → 再按 ID 填译文。先填 locale 无效（ID 还不存在，会被 `mergeLocaleMessages` 丢掉）。

- [ ] **Step 2: 按新 ID 补三语译文**

从 `catalog.json` 里取出本次新增的所有 ID，往 `en-US.json` / `ja-JP.json` / `ru-RU.json` 各补一条。`zh-CN.json` 由扫描自动带入，不手改。

关键文案的英文参考：

```json
{
  "本机证书": "Local certificate",
  "未安装证书": "Certificate not installed",
  "已安装": "Installed",
  "已安装，但检测到残留证书": "Installed, but leftover certificates detected",
  "无法检测证书状态": "Cannot determine certificate status",
  "该平台暂不支持自动安装": "Automatic installation is not supported on this platform",
  "安装证书": "Install certificate",
  "重新安装证书": "Reinstall certificate",
  "移除证书": "Remove certificate",
  "重新检测": "Re-check"
}
```

- [ ] **Step 3: 写真机往返测试**

创建 `internal/cursor/cert_probe_darwin_test.go`。这是本仓库**第一条**证书真机测试，它同时是模板：

```go
//go:build darwin

package cursor

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestProbeRealKeychainRoundTrip 是 env-gated 真机往返测试：install → 校验 → remove → 校验。
//
// 默认跳过。启用：CURSORHUB_PROBE_CERT=1 go test ./internal/cursor/ -run TestProbeRealKeychain -v
//
// 它会真的动本机登录钥匙串并弹出授权框，所以：
//   - 必须用一次性生成的自签证书，绝不能用应用的真实 CA
//   - 必须 t.Cleanup 收尾删除，即使断言失败也要删
//   - 绝不能在 CI 或无人值守环境跑
//
// 存在的理由见 docs/spec/common-mistakes.md「用 fake 命令测系统集成，真机路径从未跑过」：
// fake-command 单测只能覆盖编排顺序，覆盖不了 security 对入参的真实约束。
func TestProbeRealKeychainRoundTrip(t *testing.T) {
	if os.Getenv("CURSORHUB_PROBE_CERT") != "1" {
		t.Skip("set CURSORHUB_PROBE_CERT=1 to run（会动真实钥匙串并弹授权框）")
	}

	dir := t.TempDir()
	certPath := filepath.Join(dir, "probe-ca.crt")
	keyPath := filepath.Join(dir, "probe-ca.key")
	gen := exec.Command("openssl", "req", "-x509", "-newkey", "rsa:2048",
		"-keyout", keyPath, "-out", certPath, "-days", "1", "-nodes",
		"-subj", "/CN=CursorHub Probe DO NOT TRUST")
	if out, err := gen.CombinedOutput(); err != nil {
		t.Fatalf("生成探针证书失败: %v: %s", err, out)
	}
	certPEM, err := os.ReadFile(certPath)
	if err != nil {
		t.Fatalf("read probe cert: %v", err)
	}
	fingerprint, err := getCertSHA1Fingerprint(certPEM)
	if err != nil {
		t.Fatalf("fingerprint: %v", err)
	}

	// 无论断言是否失败都要清理，绝不能在开发机上留下探针证书。
	t.Cleanup(func() {
		if err := RemoveCACertByFingerprint(context.Background(), fingerprint); err != nil {
			t.Errorf("清理探针证书失败，请手动执行: security delete-certificate -Z %s -t login.keychain-db（err=%v）",
				fingerprint, err)
		}
	})

	ctx := context.Background()
	if err := InstallCACert(ctx, certPEM, certPath); err != nil {
		t.Fatalf("InstallCACert: %v", err)
	}
	installed, err := isCACertFingerprintInstalled(fingerprint)
	if err != nil || !installed {
		t.Fatalf("安装后应能查到: installed=%v err=%v", installed, err)
	}

	if err := RemoveCACertByFingerprint(ctx, fingerprint); err != nil {
		t.Fatalf("RemoveCACertByFingerprint: %v", err)
	}
	installed, err = isCACertFingerprintInstalled(fingerprint)
	if err != nil {
		t.Fatalf("移除后探测失败: %v", err)
	}
	if installed {
		t.Fatal("移除后仍能查到证书")
	}
	// 信任设置也必须清干净：只做 delete-certificate 会在 admin 域留孤儿。
	out, err := exec.Command("security", "dump-trust-settings", "-d").CombinedOutput()
	if err == nil && strings.Contains(string(out), "CursorHub Probe") {
		t.Fatal("admin 域仍留有探针证书的信任设置 —— remove-trusted-cert 未生效")
	}
}
```

- [ ] **Step 4: 更新验证基线**

`CLAUDE.md` 的「验证基线」**已经在 main 上补过跨编译那一行**（commit `86198e4`，
连同修掉 `internal/usage/agent` 的 Linux 编译断裂），本分支已 merge 进来。现状：

```bash
go build ./... && go test ./...
GOOS=linux go build ./internal/usage/... ./internal/cursor/ ./internal/certs/
cd frontend && npm run build
git diff --check
```

**本步只做两处增量，不要重写整块**（重写会丢掉 usage 那段）：

1. 补 `GOOS=windows` 的对称检查 —— 现在只验了 linux，而 `internal/cursor` 是
   darwin / windows / 其他三分支，只验一边同样漏得掉
2. 前端那行补 `&& npm test` —— 本次新增了 `frontend/tests/cursorCaSelectors.test.mjs`，
   基线不跑它等于没有回归保护

改完后的完整基线：

```bash
go build ./... && go test ./...
GOOS=linux   go build ./internal/usage/... ./internal/cursor/ ./internal/certs/
GOOS=windows go build ./internal/cursor/ ./internal/certs/
cd frontend && npm run build && npm test
git diff --check
```

跨编译行的存在理由写进注释：只跑宿主 GOOS 测不出 build tag 分平台的包漏写 stub。
`internal/usage/agent` 的 `unsupportedInstaller` 缺 `Restart` 就这样潜伏了很久。

`docs/spec/common-mistakes.md` 的「用 fake 命令测系统集成」条目下追加一段，指明 `internal/cursor/cert_probe_darwin_test.go` 是本仓库第一条真机往返测试模板，并强调三条约束：一次性自签证书、`t.Cleanup` 无条件收尾、env-gated 不进 CI。

- [ ] **Step 5: 全量验证**

```bash
cd ~/codes/cursorhub
gofmt -l ./internal/ && go vet ./internal/...
go build ./... && go test ./...
GOOS=linux go build ./internal/cursor/ ./internal/certs/ && GOOS=windows go build ./internal/cursor/ ./internal/certs/
cd frontend && npm run build && npm test
git diff --check
```
Expected: 全部通过，`go test ./...` 无 FAIL

- [ ] **Step 6: 真机手工验收（macOS）**

1. 删掉本机 CA 让状态回到未安装：`security delete-certificate -c "CursorHub Local Relay CA" -t login.keychain-db`
2. 启动应用，进 Cursor 页 → 证书卡应显示「未安装证书」，中继页 Cursor 行显示同样文案
3. 启动服务 → **不应**弹任何系统授权框；Claude Code / Codex 接管正常
4. 点「安装证书」→ 看到安全说明 → 确认 → 弹一次钥匙串授权 → 卡片变「已安装」
5. 重启服务 → Cursor 正常走中继
6. 点「移除证书」→ Cursor 立即回到直连官方，`~/.cursorhub/data/ca.crt` 与 `ca.key` **仍在**

- [ ] **Step 7: 提交**

```bash
git add .
git commit -m "feat(cursor): 补齐三语文案、真机往返测试与交叉编译基线"
```

---

## 自查记录

**Spec 覆盖**：§0 差异 → Task 6/11（无自动修复、无同意推断）；§2 三段拆分 → Task 7；§2.1 legacy 平台不对称 → Task 7 Step 5；§2.2 门禁三支 → Task 6；§2.3 NODE_EXTRA_CA_CERTS 归属 → Task 7 Step 3 + 测试；§3 状态模型 → Task 6；§3.0 两个动作契约 → Task 7；§4 CN 枚举 → Task 3/4；§4.3 前置重构 → Task 2；§5 并发 → Task 8；§5.1 移除顺序 → Task 7；§6 接口 → Task 9；§7 前端 → Task 10/11；§8 安全说明 → Task 11；§9 seam 与测试 → Task 1/12；§10 验证基线 → Task 12。

**类型一致性**：`InstalledCACert` / `ListOurCACerts` / `RemoveCACertByFingerprint` / `InstallCACert` / `PlatformSupportsCAInstall` / `InstalledLegacySharedCAs` 六个符号在 Task 3（darwin）、Task 4（windows）、Task 5（stub）三处签名完全一致；`CursorCAStatus` 字段名在 Task 6 定义后，Task 7/9/10/11 均按同名使用；前端 `cursorCaState` 的 5 个返回值与 Go 侧 `CursorCAState` 常量字符串逐字对应。

**已知缺口**：Windows 的 UAC 取消语义（`ErrTrustAuthorizationDeclined`）只有 fake 单测覆盖，无 Windows 真机验证 —— 见 spec §12.3，需在有 Windows 机器时补一条同形状的探针。
