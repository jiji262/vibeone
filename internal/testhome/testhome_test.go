package testhome

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

const (
	helperModeEnv  = "VIBEONE_TESTHOME_HELPER"
	helperProbeEnv = "VIBEONE_TESTHOME_HELPER_PROBE"
	reportPrefix   = "TESTHOME_REPORT "
	duringPrefix   = "TESTHOME_DURING "
	goenvPrefix    = "TESTHOME_GOENV "
	userHomeDirKey = "os.UserHomeDir"
	homeExistsKey  = "home_exists"
	canonicalKey   = "home_canonical"
	pidKey         = "pid"
)

// isolatedKeys 是 Main 负责改写的主目录类环境变量。
var isolatedKeys = []string{"HOME", "USERPROFILE", "CLAUDE_CONFIG_DIR", "CODEX_HOME", "XDG_CONFIG_HOME", "APPDATA", "LOCALAPPDATA"}

// markerKeys 是 Main 导出给子进程的隔离标记。
var markerKeys = []string{RealHomeAllowedEnv, IsolatedHomeEnv, RealHomeEnv, NonceEnv}

func TestMain(m *testing.M) {
	Main(m)
}

// TestHelperReport 只在子进程里运行:把 Main 处理后的环境报告给父进程。
func TestHelperReport(t *testing.T) {
	mode := os.Getenv(helperModeEnv)
	if mode == "" {
		t.Skip("仅作为子进程 helper 运行")
	}
	switch mode {
	case "realhome":
		t.Run("probe", func(t *testing.T) {
			RealHome(t, helperProbeEnv, "helper 未启用探针")
			printEnvReport(t, duringPrefix)
		})
	case "goenv":
		printGoEnv(t)
	case "readonly":
		makeReadOnlyModuleCache(t)
	}
	printEnvReport(t, reportPrefix)
	if mode == "fail" {
		t.Fatal("helper 按要求失败")
	}
}

// printEnvReport 以 JSON 输出当前进程的主目录相关环境。
func printEnvReport(t *testing.T, prefix string) {
	t.Helper()
	report := map[string]string{pidKey: strconv.Itoa(os.Getpid())}
	for _, key := range append(slices.Clone(isolatedKeys), markerKeys...) {
		report[key] = os.Getenv(key)
	}
	report[userHomeDirKey], _ = os.UserHomeDir()
	if info, err := os.Stat(report["HOME"]); err == nil && info.IsDir() {
		report[homeExistsKey] = "yes"
	}
	report[canonicalKey], _ = filepath.EvalSymlinks(report["HOME"])
	printJSON(t, prefix, report)
}

func printJSON(t *testing.T, prefix string, report map[string]string) {
	t.Helper()
	payload, err := json.Marshal(report)
	if err != nil {
		t.Fatal(err)
	}
	fmt.Println(prefix + string(payload))
}

type helperRun struct {
	marker     map[string]string
	markerRoot string
	report     map[string]string
	during     map[string]string
	goenv      map[string]string
	output     string
	err        error
}

// helperSpec 描述一次 helper 子进程运行。
type helperSpec struct {
	mode  string
	run   string                                  // -test.run 过滤值,空则只跑 TestHelperReport
	drop  []string                                // 额外从继承环境中去掉的变量
	extra func(marker map[string]string) []string // 追加环境,可引用子进程的标记主目录
}

// runHelper 以预设的标记环境重入测试二进制,返回子进程看到的环境。
func runHelper(t *testing.T, mode string, extraEnv ...string) helperRun {
	t.Helper()
	return runHelperSpec(t, helperSpec{mode: mode, extra: func(map[string]string) []string { return extraEnv }})
}

func runHelperSpec(t *testing.T, spec helperSpec) helperRun {
	t.Helper()
	markerRoot := t.TempDir()
	marker := map[string]string{}
	env := []string{helperModeEnv + "=" + spec.mode}
	for _, key := range isolatedKeys {
		marker[key] = filepath.Join(markerRoot, "marker-"+key)
		env = append(env, key+"="+marker[key])
	}
	if spec.extra != nil {
		env = append(env, spec.extra(marker)...)
	}
	if spec.run == "" {
		spec.run = "^TestHelperReport$"
	}
	cmd := exec.Command(os.Args[0], "-test.run="+spec.run, "-test.count=1", "-test.v")
	cmd.Env = append(inheritedEnv(spec.drop...), env...)
	out, err := cmd.CombinedOutput()
	run := helperRun{marker: marker, markerRoot: markerRoot, output: string(out), err: err}
	run.report = parseReport(t, run.output, reportPrefix)
	run.during = parseReport(t, run.output, duringPrefix)
	run.goenv = parseReport(t, run.output, goenvPrefix)
	if run.report == nil {
		t.Fatalf("helper 未输出报告 (err=%v):\n%s", err, run.output)
	}
	return run
}

func parseReport(t *testing.T, output, prefix string) map[string]string {
	t.Helper()
	var report map[string]string
	for _, line := range strings.Split(output, "\n") {
		if payload, ok := strings.CutPrefix(line, prefix); ok {
			if err := json.Unmarshal([]byte(payload), &report); err != nil {
				t.Fatalf("解析 helper 报告: %v\n%s", err, output)
			}
		}
	}
	return report
}

// inheritedEnv 去掉会干扰断言的变量(及 extraDrop),其余沿用父进程环境。
func inheritedEnv(extraDrop ...string) []string {
	drop := map[string]bool{helperModeEnv: true, helperProbeEnv: true}
	for _, key := range slices.Concat(isolatedKeys, markerKeys, extraDrop) {
		drop[key] = true
	}
	var env []string
	for _, entry := range os.Environ() {
		key, _, _ := strings.Cut(entry, "=")
		if !drop[key] {
			env = append(env, entry)
		}
	}
	return env
}

func TestMainIsolatesHomeAndRemovesItAfterRun(t *testing.T) {
	run := runHelper(t, "report")
	if run.err != nil {
		t.Fatalf("helper 失败: %v\n%s", run.err, run.output)
	}
	home := run.report["HOME"]
	if home == run.marker["HOME"] || !filepath.IsAbs(home) {
		t.Fatalf("HOME 未被改写为临时目录: %q", home)
	}
	if run.report[canonicalKey] != home {
		t.Fatalf("HOME 必须是解析过软链的真实路径: %q -> %q", home, run.report[canonicalKey])
	}
	want := map[string]string{
		"USERPROFILE":       home,
		"CLAUDE_CONFIG_DIR": filepath.Join(home, ".claude"),
		"CODEX_HOME":        filepath.Join(home, ".codex"),
		"XDG_CONFIG_HOME":   filepath.Join(home, ".config"),
		"APPDATA":           filepath.Join(home, "AppData", "Roaming"),
		"LOCALAPPDATA":      filepath.Join(home, "AppData", "Local"),
		userHomeDirKey:      home,
		homeExistsKey:       "yes",
		RealHomeAllowedEnv:  "",
		IsolatedHomeEnv:     home,
		RealHomeEnv:         run.marker["HOME"],
	}
	for key, value := range want {
		if run.report[key] != value {
			t.Errorf("%s = %q, want %q", key, run.report[key], value)
		}
	}
	if run.report[NonceEnv] == "" {
		t.Errorf("%s 必须导出属主 nonce", NonceEnv)
	}
	assertRemoved(t, home)
}

func TestMainPropagatesFailureAndStillRemovesHome(t *testing.T) {
	run := runHelper(t, "fail")
	var exitErr *exec.ExitError
	if !errors.As(run.err, &exitErr) || exitErr.ExitCode() == 0 {
		t.Fatalf("测试失败必须以非零码退出, err=%v\n%s", run.err, run.output)
	}
	assertRemoved(t, run.report["HOME"])
}

func TestMainMarksIsolationForChildProcesses(t *testing.T) {
	home, ok := os.LookupEnv(IsolatedHomeEnv)
	if !ok || home != os.Getenv("HOME") {
		t.Fatalf("隔离后须导出 %s=<临时主目录>, got %q (HOME=%q)", IsolatedHomeEnv, home, os.Getenv("HOME"))
	}
	if realHome := os.Getenv(RealHomeEnv); realHome == "" || realHome == home {
		t.Fatalf("隔离后须导出 %s=<真实主目录>, got %q", RealHomeEnv, realHome)
	}
}

// assertEnvKept 断言子进程的主目录类变量保持父进程给定的标记值。
func assertEnvKept(t *testing.T, run helperRun, context string) {
	t.Helper()
	for _, key := range isolatedKeys {
		if run.report[key] != run.marker[key] {
			t.Errorf("%s %s 不得改写: got %q, want %q", context, key, run.report[key], run.marker[key])
		}
	}
}

func assertRemoved(t *testing.T, home string) {
	t.Helper()
	if _, err := os.Stat(home); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("测试结束后临时主目录必须删除: %s (stat err=%v)", home, err)
	}
}
