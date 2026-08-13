package appdata

import (
	"os"
	"path/filepath"
	"testing"
)

func countEnsureCalls(t *testing.T) *int {
	t.Helper()
	calls := 0
	original := ensureAssistantHomeOnce
	ensureAssistantHomeOnce = func() error {
		calls++
		return original()
	}
	t.Cleanup(func() { ensureAssistantHomeOnce = original })
	return &calls
}

func isolatedHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	resetAssistantHomeMemo()
	t.Cleanup(resetAssistantHomeMemo)
	return home
}

// CPU 剖析(真机全量扫描 180s)显示 store.prepareBlobPut 对**每一次 blob 写入**都调
// EnsureAssistantHome,而它会做 legacy 目录迁移检查 + 重建整层布局 + 逐级 Fchmod。
// appdata.openDirAt 因此占掉 Openat 系统调用的 59%,ensureDirsAt 占掉几乎全部 Fchmod;
// 合计约 9s 的文件生命周期系统调用(Openat/Fchmod/Mkdirat/Renameat),而这些调用是阻塞的。
// 布局是一次性 bootstrap,每次写 blob 重做一遍是纯浪费。
func TestEnsureAssistantHomeRunsOncePerRoot(t *testing.T) {
	isolatedHome(t)
	calls := countEnsureCalls(t)

	for i := 0; i < 5; i++ {
		if err := EnsureAssistantHome(); err != nil {
			t.Fatal(err)
		}
	}
	if *calls != 1 {
		t.Fatalf("ensureAssistantHome ran %d times, want 1: 布局是一次性 bootstrap", *calls)
	}
}

// HOME 变了就是另一个 root,必须重新建立——否则测试之间会互相污染。
func TestEnsureAssistantHomeRerunsForANewRoot(t *testing.T) {
	isolatedHome(t)
	calls := countEnsureCalls(t)

	if err := EnsureAssistantHome(); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", t.TempDir())
	if err := EnsureAssistantHome(); err != nil {
		t.Fatal(err)
	}
	if *calls != 2 {
		t.Fatalf("ensureAssistantHome ran %d times across two roots, want 2", *calls)
	}
}

// 失败不得被记忆化,否则第一次瞬时故障会让后续所有写入都跳过 bootstrap。
func TestEnsureAssistantHomeDoesNotMemoizeFailure(t *testing.T) {
	home := isolatedHome(t)
	calls := countEnsureCalls(t)

	// 用一个同名普通文件占住 root,使建目录必定失败。
	if err := os.WriteFile(filepath.Join(home, appDirName), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := EnsureAssistantHome(); err == nil {
		t.Fatal("expected EnsureAssistantHome to fail when the root is a regular file")
	}
	if err := os.Remove(filepath.Join(home, appDirName)); err != nil {
		t.Fatal(err)
	}
	if err := EnsureAssistantHome(); err != nil {
		t.Fatalf("retry after a failure must re-run the bootstrap: %v", err)
	}
	if *calls != 2 {
		t.Fatalf("ensureAssistantHome ran %d times, want 2 (失败不缓存)", *calls)
	}
}
