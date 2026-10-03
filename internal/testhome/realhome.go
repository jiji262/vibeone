package testhome

import (
	"flag"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
)

// probeEnabledValue 是 env-gated 真机探针唯一接受的开关值。
const probeEnabledValue = "1"

// RealHome 供 env-gated 真机探针在单个测试内使用真实主目录,返回该目录。
//
// 开关变量 env 不等于 "1" 时以 skipReason 跳过。启用时把 Main 改写过的环境变量还原为
// 隔离前的值,并仅对本进程 pid 放行 appdata 守卫;测试结束后 t.Setenv 自动恢复环境变量。
//
// 进程级一次性状态不会被还原:探针期间初始化的 logger(sync.Once 打开的 app.log 句柄)等
// 会继续指向真实主目录,同一测试二进制里之后的测试会把日志写进真实 ~/.vibeone。因此只有
// -run 每一级都锚定到本探针(顶层 "^TestX$",子测试 "^TestX$/^sub$")时才放行,否则跳过
// 并给出单独运行的命令;go test 按 "/" 逐级匹配,只锚定末尾会让同名前缀的顶层测试一起运行。
// 不能用于并行测试。
func RealHome(t testing.TB, env, skipReason string) string {
	t.Helper()
	if os.Getenv(env) != probeEnabledValue {
		t.Skip(skipReason)
	}
	if want := anchoredRunPattern(t.Name()); runFilter() != want {
		t.Skipf("真机探针会把进程级缓存绑定到真实主目录,必须单独运行:\n\t%s=%s go test -run '%s' -v %s",
			env, probeEnabledValue, want, callerPackageDir())
	}
	if savedEnv == nil {
		t.Fatal("testhome.RealHome 需要本进程在 TestMain 中经 testhome.Main 亲自完成隔离")
	}
	for key, saved := range savedEnv {
		t.Setenv(key, saved.value)
		if !saved.set {
			// t.Setenv 已登记恢复隔离值,这里再删掉以还原「未设置」。
			if err := os.Unsetenv(key); err != nil {
				t.Fatalf("还原 %s: %v", key, err)
			}
		}
	}
	t.Setenv(RealHomeAllowedEnv, strconv.Itoa(os.Getpid()))
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatalf("解析真实主目录: %v", err)
	}
	return home
}

// runFilter 返回本测试进程的 -test.run 过滤值。
func runFilter() string {
	if run := flag.Lookup("test.run"); run != nil {
		return run.Value.String()
	}
	return ""
}

// callerPackageDir 返回调用 RealHome 的探针所在目录(-trimpath 时为包导入路径),两者都可直接作为 go test 参数。
func callerPackageDir() string {
	if _, file, _, ok := runtime.Caller(2); ok {
		return filepath.Dir(file)
	}
	return "<包路径>"
}

// anchoredRunPattern 返回只选中 name 这一个测试的 -run 值:每一级子测试名都首尾锚定。
func anchoredRunPattern(name string) string {
	return "^" + strings.ReplaceAll(name, "/", "$/^") + "$"
}
