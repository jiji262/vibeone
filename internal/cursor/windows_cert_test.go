//go:build windows

package cursor

import (
	"context"
	"errors"
	"strings"
	"testing"

	"cursor/internal/certs"
)

// Get-ChildItem Cert:\LocalMachine\Root | ... | ForEach-Object { $_.Thumbprint }
// 的输出形状：一行一个大写 hex 指纹，别的什么都没有 —— 不受显示语言影响。
const fakeThumbprintOutput = "556F94D1F23087CF7AA3EBD58348E53495DA3D04\r\nAA11BB22CC33DD44EE55FF66778899AABBCCDDEE\r\n"

// recordArgs 记录最后一次外部命令的完整参数，供「命令形态」断言使用。
func recordArgs(t *testing.T, out []byte, runErr error) *[]string {
	t.Helper()
	var seen []string
	swapCommandRunner(t, func(_ context.Context, name string, args ...string) ([]byte, error) {
		seen = append([]string{name}, args...)
		return out, runErr
	})
	return &seen
}

func TestListOurCACertsFiltersBySubject(t *testing.T) {
	seen := recordArgs(t, []byte(fakeThumbprintOutput), nil)
	got, err := ListOurCACerts(context.Background())
	if err != nil {
		t.Fatalf("ListOurCACerts: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("want 2 of our certs, got %d: %#v", len(got), got)
	}
	if got[0].FingerprintSHA1 != "556F94D1F23087CF7AA3EBD58348E53495DA3D04" {
		t.Fatalf("指纹必须归一化成大写: %q", got[0].FingerprintSHA1)
	}
	script := strings.Join(*seen, " ")
	if !strings.Contains(script, certs.CASubjectCommonName) {
		t.Fatalf("过滤必须交给 PowerShell 按 Subject 做: %s", script)
	}
}

func TestListOurCACertsIncludesPersistedCN(t *testing.T) {
	const persistedCN = "Previous [Relay] CA's *?`"
	var scripts []string
	swapCommandRunner(t, func(_ context.Context, _ string, args ...string) ([]byte, error) {
		script := args[len(args)-1]
		scripts = append(scripts, script)
		if strings.Contains(script, powerShellContainsPattern(persistedCN)) {
			return []byte(fakeThumbprintOutput), nil
		}
		return nil, nil
	})
	got, err := ListOurCACerts(context.Background(), persistedCN, persistedCN, "")
	if err != nil || len(got) != 2 || len(scripts) != 2 {
		t.Fatalf("persisted CN must be queried once with escaped pattern: %#v, %v, %v", got, err, scripts)
	}
	if !strings.Contains(scripts[0], certs.CASubjectCommonName) {
		t.Fatalf("new CN must remain in the query set: %v", scripts)
	}
}

func TestListOurCACertsDedupesOverlappingCNResults(t *testing.T) {
	recordArgs(t, []byte(fakeThumbprintOutput), nil)
	got, err := ListOurCACerts(context.Background(), "Previous Installation CA")
	if err != nil || len(got) != 2 {
		t.Fatalf("overlapping queries must not duplicate fingerprints: %#v, %v", got, err)
	}
}

// I4 的核心回归：探测绝不能依赖 certutil 的本地化文本。
// 认死 "Subject:" / "Cert Hash(sha1):" 会在中文/日文 Windows 上恒返回空集，
// 于是「点安装 → 装成功 → 仍说未安装 → 再点」的 UAC 死循环。
func TestListOurCACertsDoesNotParseLocalizedCertutilText(t *testing.T) {
	seen := recordArgs(t, []byte(fakeThumbprintOutput), nil)
	if _, err := ListOurCACerts(context.Background()); err != nil {
		t.Fatalf("ListOurCACerts: %v", err)
	}
	script := strings.Join(*seen, " ")
	for _, localized := range []string{"Cert Hash(sha1):", "-store"} {
		if strings.Contains(script, localized) {
			t.Fatalf("探测不得依赖 certutil 的本地化输出，实际命令: %s", script)
		}
	}
	if !strings.Contains(script, windowsRootStorePath) {
		t.Fatalf("必须读 %s（语言无关的指纹列表）: %s", windowsRootStorePath, script)
	}
}

// 读 Cert:\LocalMachine\Root 本来就不需要提权。探测路径一旦弹 UAC，
// 每次状态刷新都会打断用户 —— 这是硬约束，不是优化。
func TestProbePathNeverElevates(t *testing.T) {
	seen := recordArgs(t, []byte(fakeThumbprintOutput), nil)
	if _, err := ListOurCACerts(context.Background()); err != nil {
		t.Fatalf("ListOurCACerts: %v", err)
	}
	ours := strings.Join(*seen, " ")
	legacySeen := recordArgs(t, []byte(fakeThumbprintOutput), nil)
	InstalledLegacySharedCAs(context.Background())
	for _, script := range []string{ours, strings.Join(*legacySeen, " ")} {
		if strings.Contains(script, "RunAs") {
			t.Fatalf("探测路径不得提权: %s", script)
		}
	}
}

// PowerShell 进程本身失败（起不来、执行策略拒绝、读不到存储）必须冒泡。
// 当成空集会让上层判成 Trusted=false 并静默关闭 Cursor 接管。
func TestListOurCACertsPropagatesPowerShellFailure(t *testing.T) {
	swapCommandRunner(t, func(context.Context, string, ...string) ([]byte, error) {
		return []byte("Cannot find drive. A drive with the name 'Cert' does not exist."), &fakeExitError{code: 1}
	})
	if _, err := ListOurCACerts(context.Background()); err == nil {
		t.Fatal("PowerShell 非零退出必须冒泡，不能当成空集")
	}
}

// 存储里没有我们的证书时管道输出为空、退出码为 0 —— 这才是真正的空集。
func TestListOurCACertsReturnsEmptyWhenNoneOfOurs(t *testing.T) {
	swapCommandRunner(t, func(context.Context, string, ...string) ([]byte, error) {
		return []byte("\r\n"), nil
	})
	got, err := ListOurCACerts(context.Background())
	if err != nil || got != nil {
		t.Fatalf("want nil+nil, got %#v / %v", got, err)
	}
}

// 新原语的三种返回必须互不相同：空集 / 多张 / 进程失败。
func TestListRootStoreThumbprintsDistinguishesEmptyAndFailure(t *testing.T) {
	t.Run("空集", func(t *testing.T) {
		swapCommandRunner(t, func(context.Context, string, ...string) ([]byte, error) { return nil, nil })
		got, err := listRootStoreThumbprints(context.Background(), "")
		if got != nil || err != nil {
			t.Fatalf("空结果必须是 nil, nil，实际 %#v / %v", got, err)
		}
	})
	t.Run("多张证书", func(t *testing.T) {
		swapCommandRunner(t, func(context.Context, string, ...string) ([]byte, error) {
			return []byte(fakeThumbprintOutput), nil
		})
		got, err := listRootStoreThumbprints(context.Background(), "")
		if err != nil || len(got) != 2 {
			t.Fatalf("want 2 thumbprints, got %#v / %v", got, err)
		}
	})
	t.Run("进程失败", func(t *testing.T) {
		swapCommandRunner(t, func(context.Context, string, ...string) ([]byte, error) {
			return []byte("execution policy denied"), &fakeExitError{code: 1}
		})
		got, err := listRootStoreThumbprints(context.Background(), "")
		if err == nil {
			t.Fatalf("进程失败必须冒泡，实际 %#v", got)
		}
		if !strings.Contains(err.Error(), "execution policy denied") {
			t.Fatalf("原始输出应被带上: %v", err)
		}
	})
}

// legacy 的 CN 与我们不同（whistle CA），加 CN 过滤会全漏。
func TestInstalledLegacySharedCAsEnumeratesWholeStore(t *testing.T) {
	seen := recordArgs(t, []byte(legacySharedCASHA1s[0]+"\r\nFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFF\r\n"), nil)
	got := InstalledLegacySharedCAs(context.Background())
	if len(got) != 1 || got[0] != legacySharedCASHA1s[0] {
		t.Fatalf("按指纹取交集失败: %#v", got)
	}
	if strings.Contains(strings.Join(*seen, " "), certs.CASubjectCommonName) {
		t.Fatalf("legacy 枚举不得按我们的 CN 过滤: %v", *seen)
	}
}

// 枚举失败时按「无残留」处理：签名里没有 error，真正的探测失败由
// 同一轮的 ListOurCACerts 冒泡成 ProbeFailed，这里再报一次只会重复。
func TestInstalledLegacySharedCAsTreatsFailureAsNoResidue(t *testing.T) {
	swapCommandRunner(t, func(context.Context, string, ...string) ([]byte, error) {
		return nil, &fakeExitError{code: 1}
	})
	if got := InstalledLegacySharedCAs(context.Background()); got != nil {
		t.Fatalf("枚举失败不应臆造 legacy 残留: %#v", got)
	}
}

// -like 的通配元字符必须转义，否则 CN 里的 [ ] * ? 会改变匹配语义。
func TestPowerShellContainsPatternEscapesWildcards(t *testing.T) {
	got := powerShellContainsPattern("a[b]*c?d'e`f")
	want := "'*a`[b`]`*c`?d''e``f*'"
	if got != want {
		t.Fatalf("got %s, want %s", got, want)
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

// I8：catch 里必须区分「真取消」与其他终止性错误。
// 无条件 exit 1223 会把 certutil 缺失、组策略禁止 RunAs 都说成「用户取消」。
func TestElevationCatchOnlyMapsRealCancel(t *testing.T) {
	seen := recordArgs(t, nil, nil)
	if err := InstallCACert(context.Background(), nil, `C:\ca.crt`); err != nil {
		t.Fatalf("InstallCACert: %v", err)
	}
	script := strings.Join(*seen, " ")
	if strings.Contains(script, "catch { exit 1223 }") {
		t.Fatal("catch 不得无条件把任何失败都映射成用户取消")
	}
	for _, want := range []string{"NativeErrorCode", "InnerException", "[Console]::Error.WriteLine"} {
		if !strings.Contains(script, want) {
			t.Fatalf("catch 缺少 %q，非取消的失败会丢掉原因: %s", want, script)
		}
	}
}

// wrapper 自身失败走 exit 1：必须是普通 error 并带上原始输出，不能是「用户取消」。
func TestElevationWrapperFailureIsNotUserCancel(t *testing.T) {
	swapCommandRunner(t, func(context.Context, string, ...string) ([]byte, error) {
		return []byte("This command cannot be run due to the error: The system cannot find the file specified."),
			&fakeExitError{code: 1}
	})
	err := InstallCACert(context.Background(), nil, `C:\ca.crt`)
	if err == nil || errors.Is(err, ErrTrustAuthorizationDeclined) {
		t.Fatalf("wrapper 自身失败不是用户取消: %v", err)
	}
	if !strings.Contains(err.Error(), "cannot find the file") {
		t.Fatalf("原始输出应被带上: %v", err)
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
