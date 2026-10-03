package testhome

import (
	"os"
	"strconv"
	"strings"
	"testing"
)

func probeEnabled(map[string]string) []string { return []string{helperProbeEnv + "=1"} }

// 探针放行只作用于调用 RealHome 的那一个测试:期间还原隔离前的环境并仅对本进程放行守卫,
// 测试结束后恢复隔离。同一测试二进制里的其他测试始终跑在临时主目录上。
func TestRealHomeRestoresPreIsolationEnvOnlyInsideProbe(t *testing.T) {
	run := runHelperSpec(t, helperSpec{mode: "realhome", run: "^TestHelperReport$/^probe$", extra: probeEnabled})
	if run.err != nil || run.during == nil {
		t.Fatalf("helper 失败: %v\n%s", run.err, run.output)
	}
	for _, key := range isolatedKeys {
		if run.during[key] != run.marker[key] {
			t.Errorf("探针内 %s 须还原为隔离前的值: got %q, want %q", key, run.during[key], run.marker[key])
		}
	}
	if run.during[RealHomeAllowedEnv] != run.during[pidKey] {
		t.Errorf("探针内放行值须为本进程 pid: got %q, pid %q", run.during[RealHomeAllowedEnv], run.during[pidKey])
	}
	for _, key := range []string{IsolatedHomeEnv, RealHomeEnv, NonceEnv} {
		if run.during[key] != "" {
			t.Errorf("探针内 %s 须还原为隔离前(未设置),否则其子进程会误以为已隔离: got %q", key, run.during[key])
		}
	}
	if home := run.report["HOME"]; home == run.marker["HOME"] || run.report[IsolatedHomeEnv] != home {
		t.Errorf("探针结束后须恢复隔离: HOME=%q", home)
	}
	if run.report[RealHomeAllowedEnv] != "" {
		t.Errorf("探针结束后须撤销放行: got %q", run.report[RealHomeAllowedEnv])
	}
}

// 开关只认 "1":其余任何值(包括 "0"、"true")都跳过探针,且不改动环境。
func TestRealHomeSkipsUnlessEnabledExactly(t *testing.T) {
	const gate = "VIBEONE_TESTHOME_GATE_PROBE"
	home := os.Getenv("HOME")
	for _, value := range []string{"", "0", "true", " 1"} {
		t.Run(strconv.Quote(value), func(t *testing.T) {
			t.Setenv(gate, value)
			var probe *testing.T
			t.Run("probe", func(t *testing.T) {
				probe = t
				RealHome(t, gate, "未启用")
				t.Error("开关未启用时 RealHome 必须跳过")
			})
			if !probe.Skipped() {
				t.Fatalf("%s=%q 时探针必须被跳过", gate, value)
			}
			if os.Getenv("HOME") != home || os.Getenv(RealHomeAllowedEnv) != "" {
				t.Fatalf("跳过时不得改动环境: HOME=%q %s=%q", os.Getenv("HOME"), RealHomeAllowedEnv, os.Getenv(RealHomeAllowedEnv))
			}
		})
	}
}

// 探针期间初始化的进程级缓存(logger 的 app.log 句柄等)不会随环境变量还原,
// 所以 RealHome 只在 -run 恰好选中该探针时放行,否则跳过并给出可复制的单独运行命令。
func TestRealHomeRequiresRunningProbeAlone(t *testing.T) {
	for _, pattern := range []string{"^TestHelperReport$", "TestHelperReport/probe", "^TestHelperReport/probe$", "^TestHelperReport/probe$|^TestOther$"} {
		t.Run(pattern, func(t *testing.T) {
			run := runHelperSpec(t, helperSpec{mode: "realhome", run: pattern, extra: probeEnabled})
			if run.err != nil || run.during != nil {
				t.Fatalf("-run=%s 未单独选中探针时必须跳过: err=%v\n%s", pattern, run.err, run.output)
			}
			hint := helperProbeEnv + "=1 go test -run '^TestHelperReport$/^probe$'"
			if !strings.Contains(run.output, hint) {
				t.Errorf("跳过信息须给出单独运行命令 %q:\n%s", hint, run.output)
			}
			if run.report[RealHomeAllowedEnv] != "" || run.report[IsolatedHomeEnv] != run.report["HOME"] {
				t.Errorf("跳过时不得改动环境: %v", run.report)
			}
		})
	}
}
