package testhome

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const trustedNonce = "nonce-from-parent"

// writeOwnerRecord 在 dir 下写属主记录。
func writeOwnerRecord(t *testing.T, dir string, record owner) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := writeOwner(dir, record); err != nil {
		t.Fatal(err)
	}
}

// markerEnv 返回一组继承标记:标记目录里写入属主记录 record,环境导出 trustedNonce。
func markerEnv(t *testing.T, realHome string, record owner) []string {
	t.Helper()
	marker := t.TempDir()
	writeOwnerRecord(t, marker, record)
	return []string{IsolatedHomeEnv + "=" + marker, RealHomeEnv + "=" + realHome, NonceEnv + "=" + trustedNonce}
}

// trusted 返回属主为本进程、nonce 与环境一致的记录。
func trusted() owner { return owner{pid: os.Getpid(), nonce: trustedNonce} }

// exitedPid 返回一个已退出进程的 pid。
func exitedPid(t *testing.T) int {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^$")
	cmd.Env = inheritedEnv()
	if err := cmd.Run(); err != nil {
		t.Fatalf("启动短命子进程: %v", err)
	}
	return cmd.Process.Pid
}

// 父测试进程已隔离时,重入测试二进制的子进程(helper)沿用父进程给定的环境:
// 父进程常刻意为子进程指定共享的临时 HOME,二次隔离会让多个子进程各用各的目录。
func TestMainChildInheritsParentIsolation(t *testing.T) {
	run := runHelper(t, "report", markerEnv(t, t.TempDir(), trusted())...)
	if run.err != nil {
		t.Fatalf("helper 失败: %v\n%s", run.err, run.output)
	}
	assertEnvKept(t, run, "继承隔离时")
	if run.report[RealHomeAllowedEnv] != "" {
		t.Fatalf("继承隔离不是放行,守卫必须保持生效, got %s=%q", RealHomeAllowedEnv, run.report[RealHomeAllowedEnv])
	}
}

// 残留或伪造的隔离标记不能让测试跑在真实主目录上。
func TestMainReisolatesDespiteUntrustworthyMarker(t *testing.T) {
	cases := map[string]func(marker map[string]string) []string{
		"标记目录不存在": func(map[string]string) []string {
			gone := filepath.Join(t.TempDir(), "gone")
			return []string{IsolatedHomeEnv + "=" + gone, RealHomeEnv + "=" + t.TempDir(), NonceEnv + "=" + trustedNonce}
		},
		"HOME 即真实主目录": func(marker map[string]string) []string {
			return markerEnv(t, marker["HOME"], trusted())
		},
		"缺少真实主目录": func(map[string]string) []string {
			return markerEnv(t, "", trusted())
		},
		"缺少 nonce": func(map[string]string) []string {
			return append(markerEnv(t, t.TempDir(), trusted()), NonceEnv+"=")
		},
		"nonce 不符": func(map[string]string) []string {
			return markerEnv(t, t.TempDir(), owner{pid: os.Getpid(), nonce: "forged"})
		},
		"属主进程已退出": func(map[string]string) []string {
			return markerEnv(t, t.TempDir(), owner{pid: exitedPid(t), nonce: trustedNonce})
		},
		"CODEX_HOME 落在真实主目录下": func(map[string]string) []string {
			realHome := t.TempDir()
			// 子进程的 TMPDIR 另指一处:临时目录下的路径不算真实数据。
			return append(markerEnv(t, realHome, trusted()),
				"CODEX_HOME="+filepath.Join(realHome, ".codex"), "TMPDIR="+t.TempDir(), "TMP="+t.TempDir(), "TEMP="+t.TempDir())
		},
	}
	for name, extraEnv := range cases {
		t.Run(name, func(t *testing.T) {
			assertReisolated(t, runHelperSpec(t, helperSpec{mode: "report", extra: extraEnv}))
		})
	}
}

// macOS 默认文件系统不区分大小写:HOME 写成真实主目录的大小写变体仍是同一目录,必须重新隔离。
func TestMainReisolatesWhenHomeAliasesRealHome(t *testing.T) {
	realHome := filepath.Join(t.TempDir(), "RealHome")
	if err := os.Mkdir(realHome, 0o700); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(filepath.Dir(realHome), "realhome")
	if _, err := os.Stat(alias); err != nil {
		t.Skip("文件系统区分大小写,不存在大小写别名")
	}
	run := runHelperSpec(t, helperSpec{mode: "report", extra: func(map[string]string) []string {
		return append(markerEnv(t, realHome, trusted()), "HOME="+alias)
	}})
	assertReisolated(t, run)
}

func assertReisolated(t *testing.T, run helperRun) {
	t.Helper()
	if run.err != nil {
		t.Fatalf("helper 失败: %v\n%s", run.err, run.output)
	}
	home := run.report["HOME"]
	if home == run.marker["HOME"] || strings.HasPrefix(home, run.markerRoot) || run.report[IsolatedHomeEnv] != home {
		t.Fatalf("必须重新隔离: HOME=%q marker=%q %s=%q", home, run.marker["HOME"], IsolatedHomeEnv, run.report[IsolatedHomeEnv])
	}
	assertRemoved(t, home)
}

// panic 或 -timeout 会跳过收尾删除;下次 Main 启动时清理属主已退出的遗留目录,
// 没有属主记录的目录(旧版本遗留或其他进程正在创建)一律不动。
func TestMainRemovesStaleHomesOfExitedOwners(t *testing.T) {
	tmp := t.TempDir()
	dead := owner{pid: exitedPid(t), nonce: trustedNonce}
	keep := map[string]bool{
		homePrefix + "dead":   false,
		homePrefix + "legacy": true,
		homePrefix + "alive":  true,
		"unrelated-dead":      true,
	}
	writeOwnerRecord(t, filepath.Join(tmp, homePrefix+"dead"), dead)
	writeOwnerRecord(t, filepath.Join(tmp, homePrefix+"alive"), trusted())
	writeOwnerRecord(t, filepath.Join(tmp, "unrelated-dead"), dead)
	if err := os.Mkdir(filepath.Join(tmp, homePrefix+"legacy"), 0o700); err != nil {
		t.Fatal(err)
	}
	run := runHelperSpec(t, helperSpec{mode: "report", extra: tempDirEnv(tmp)})
	if run.err != nil {
		t.Fatalf("helper 失败: %v\n%s", run.err, run.output)
	}
	for name, want := range keep {
		if _, err := os.Stat(filepath.Join(tmp, name)); (err == nil) != want {
			t.Errorf("%s: 保留=%v, want %v (stat err=%v)", name, err == nil, want, err)
		}
	}
}
