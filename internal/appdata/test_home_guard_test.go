package appdata

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"cursor/internal/testhome"
)

const (
	guardHelperEnv = "VIBEONE_APPDATA_GUARD_HELPER"
	guardTargetEnv = "VIBEONE_APPDATA_GUARD_TARGET"
	capturedPrefix = "captured: "
	resolvedPrefix = "resolved: "
)

// TestRealHomeGuardHelper 只在子进程中运行:把 HOME 指向目标后解析 RootDir。
func TestRealHomeGuardHelper(t *testing.T) {
	mode := os.Getenv(guardHelperEnv)
	if mode == "" {
		t.Skip("仅作为子进程 helper 运行")
	}
	// 以子进程自己确定的真实主目录为准断言。
	captured := strings.Join(protectedRoots, string(os.PathListSeparator))
	fmt.Println(capturedPrefix + captured)
	target := guardHelperTarget(t, mode)
	if mode == "real-allowed" {
		t.Setenv(realHomeAllowedEnv, strconv.Itoa(os.Getpid()))
	}
	t.Setenv("HOME", target)
	t.Setenv("USERPROFILE", target)
	fmt.Println(resolvedPrefix + RootDir())
}

// guardHelperTarget 按模式选出 helper 要把 HOME 指向的目录。
func guardHelperTarget(t *testing.T, mode string) string {
	switch {
	case strings.HasPrefix(mode, "real") && len(protectedRoots) > 0:
		return protectedRoots[0]
	case mode == "given":
		return os.Getenv(guardTargetEnv)
	case mode == "alias" && len(protectedRoots) > 0:
		// macOS 默认文件系统不区分大小写:改写末级目录名的大小写仍是同一目录。
		root := protectedRoots[0]
		return filepath.Join(filepath.Dir(root), strings.ToUpper(filepath.Base(root)))
	}
	return t.TempDir()
}

// guardRun 是一次 helper 子进程的结果;captured 是子进程捕获的受保护根(PathListSeparator 分隔)。
type guardRun struct {
	out, captured string
	err           error
}

// firstRoot 返回子进程捕获的首个受保护根。
func (run guardRun) firstRoot() string {
	root, _, _ := strings.Cut(run.captured, string(os.PathListSeparator))
	return root
}

// runGuardHelper 重入测试二进制运行 helper。
func runGuardHelper(t *testing.T, mode string, extraEnv ...string) guardRun {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^TestRealHomeGuardHelper$", "-test.count=1")
	for _, entry := range os.Environ() {
		if !strings.HasPrefix(entry, realHomeAllowedEnv+"=") {
			cmd.Env = append(cmd.Env, entry)
		}
	}
	cmd.Env = append(append(cmd.Env, guardHelperEnv+"="+mode), extraEnv...)
	out, err := cmd.CombinedOutput()
	for _, line := range strings.Split(string(out), "\n") {
		if captured, ok := strings.CutPrefix(line, capturedPrefix); ok {
			return guardRun{out: string(out), captured: captured, err: err}
		}
	}
	t.Fatalf("helper 未报告捕获的主目录 (err=%v):\n%s", err, out)
	return guardRun{}
}

func requireRealHomeCaptured(t *testing.T) {
	t.Helper()
	if len(protectedRoots) == 0 {
		t.Skip("查不到真实主目录,守卫不生效")
	}
}

// assertGuardPanics 断言 helper 因解析到受保护根而 panic。
func assertGuardPanics(t *testing.T, run guardRun, context string) {
	t.Helper()
	var exitErr *exec.ExitError
	if !errors.As(run.err, &exitErr) || !strings.Contains(run.out, "测试解析到真实主目录") {
		t.Fatalf("%s必须 panic, err=%v\n%s", context, run.err, run.out)
	}
}

func TestRealHomeGuardPanicsWhenTestResolvesRealHome(t *testing.T) {
	requireRealHomeCaptured(t)
	run := runGuardHelper(t, "real")
	assertGuardPanics(t, run, "解析到真实主目录")
	for _, want := range []string{"测试解析到真实主目录 " + run.firstRoot(), "testhome.Main", "internal/testhome"} {
		if !strings.Contains(run.out, want) {
			t.Fatalf("panic 信息缺少 %q:\n%s", want, run.out)
		}
	}
}

// 测试进程启动时的 $HOME 与账户库主目录不同(CI、sudo -E、自定义 HOME)时,生产 RootDir 写的是 $HOME,
// 必须同样受保护。子进程清掉隔离标记,模拟未经隔离的测试进程。
func TestRealHomeGuardProtectsHomeAtInit(t *testing.T) {
	home := t.TempDir()
	run := runGuardHelper(t, "given", "HOME="+home, "USERPROFILE="+home,
		isolatedHomeEnv+"=", realHomeEnv+"=", nonceEnv+"=", guardTargetEnv+"="+home)
	assertGuardPanics(t, run, "解析到启动时的 $HOME ")
}

func TestRealHomeGuardMatchesAliasOfRealHome(t *testing.T) {
	requireRealHomeCaptured(t)
	root := protectedRoots[0]
	alias := filepath.Join(filepath.Dir(root), strings.ToUpper(filepath.Base(root)))
	if _, err := os.Stat(alias); err != nil || alias == root {
		t.Skip("文件系统区分大小写或目录名无字母,不存在大小写别名")
	}
	assertGuardPanics(t, runGuardHelper(t, "alias"), "解析到真实主目录的大小写别名")
}

// 放行只认本进程 pid:继承自父进程或 shell 残留的放行值都不能关掉子进程的守卫。
func TestRealHomeGuardIgnoresInheritedOptIn(t *testing.T) {
	requireRealHomeCaptured(t)
	for _, value := range []string{"1", strconv.Itoa(os.Getpid())} {
		run := runGuardHelper(t, "real", realHomeAllowedEnv+"="+value)
		assertGuardPanics(t, run, fmt.Sprintf("继承的放行值 %q 不得关掉守卫:", value))
	}
}

func TestRealHomeGuardHonorsOptIn(t *testing.T) {
	requireRealHomeCaptured(t)
	run := runGuardHelper(t, "real-allowed")
	if run.err != nil {
		t.Fatalf("放行后不得 panic: %v\n%s", run.err, run.out)
	}
	if !strings.Contains(run.out, resolvedPrefix+filepath.Join(run.firstRoot(), appDirName)) {
		t.Fatalf("放行后应解析到真实主目录:\n%s", run.out)
	}
}

func TestRealHomeGuardAllowsTempHome(t *testing.T) {
	run := runGuardHelper(t, "temp")
	if run.err != nil || !strings.Contains(run.out, resolvedPrefix) {
		t.Fatalf("临时主目录不得 panic: %v\n%s", run.err, run.out)
	}
}

// 重入测试二进制的子进程里 $HOME 已是父进程的临时目录:改用父进程记录的主目录;
// 账户库结果与 $HOME 相同(os/user 回退读 $HOME)时不采信,否则一并保护。
func TestCaptureProtectedRoots(t *testing.T) {
	account, home, inherited := t.TempDir(), t.TempDir(), t.TempDir()
	cases := []struct {
		name                     string
		account, home, inherited string
		want                     []string
	}{
		{"未继承:账户库与 $HOME 都保护", account, home, "", []string{home, account}},
		{"未继承:两者相同只记一次", home, home, "", []string{home}},
		{"继承:父进程记录与账户库", account, home, inherited, []string{inherited, account}},
		{"继承:账户库回退读 $HOME 时不采信", home, home, inherited, []string{inherited}},
		{"账户库查不到", "", home, "", []string{home}},
	}
	for _, tc := range cases {
		got := captureProtectedRoots(tc.account, tc.home, tc.inherited)
		if strings.Join(got, "|") != strings.Join(canonicalAll(tc.want), "|") {
			t.Errorf("%s: got %v, want %v", tc.name, got, tc.want)
		}
	}
}

func canonicalAll(paths []string) []string {
	canonical := make([]string, len(paths))
	for i, path := range paths {
		canonical[i] = canonicalHome(path)
	}
	return canonical
}

// 残留或伪造的标记变量不能让守卫改信一个假的真实主目录:只有属主记录 nonce 一致时才采信。
func TestInheritedRealHomeRequiresMatchingNonce(t *testing.T) {
	parentReal, marker := t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(marker, ownerFileName), []byte("123 nonce-ok\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv(realHomeEnv, parentReal)
	cases := map[string][2]string{ // 名称 → {标记目录, nonce}
		"nonce 一致": {marker, "nonce-ok"},
		"nonce 不符": {marker, "forged"},
		"缺少 nonce": {marker, ""},
		"标记目录无记录":  {t.TempDir(), "nonce-ok"},
		"无隔离标记":    {"", "nonce-ok"},
	}
	for name, input := range cases {
		t.Setenv(isolatedHomeEnv, input[0])
		t.Setenv(nonceEnv, input[1])
		want := ""
		if name == "nonce 一致" {
			want = parentReal
		}
		if got := inheritedRealHome(); got != want {
			t.Errorf("%s: got %q, want %q", name, got, want)
		}
	}
}

func TestGuardEnvNamesMatchTesthome(t *testing.T) {
	pairs := map[string]string{
		realHomeAllowedEnv: testhome.RealHomeAllowedEnv,
		isolatedHomeEnv:    testhome.IsolatedHomeEnv,
		realHomeEnv:        testhome.RealHomeEnv,
		nonceEnv:           testhome.NonceEnv,
		ownerFileName:      testhome.OwnerFile,
	}
	for local, shared := range pairs {
		if local != shared {
			t.Errorf("名称不一致: appdata=%q testhome=%q", local, shared)
		}
	}
}
