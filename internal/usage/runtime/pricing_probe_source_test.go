package runtime

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const (
	probeDatabaseName = "ledger.db"
	probeVibeOneDir   = ".vibeone"
)

// probeCompanionFiles 是 WAL 模式下与主库一起拷的两个文件;已 checkpoint 时可以不存在。
var probeCompanionFiles = []string{"ledger.db-wal", "ledger.db-shm"}

func TestProbeSourceDirRejectsVibeOneDirectories(t *testing.T) {
	root := t.TempDir()
	live := filepath.Join(root, ".vibeone", "data", "usage")
	if err := os.MkdirAll(live, 0o700); err != nil {
		t.Fatal(err)
	}
	rejected := []string{live}
	if link := filepath.Join(root, "copy"); os.Symlink(live, link) == nil {
		rejected = append(rejected, link)
	}
	// macOS 默认的 APFS 不区分大小写:.VibeOne、.VIBEONE 就是 live 目录。
	for _, name := range []string{".VibeOne", ".VIBEONE"} {
		rejected = append(rejected, probeTempDir(t, name))
	}
	for _, dir := range rejected {
		if _, err := probeSourceDir(dir); err == nil {
			t.Fatalf("%s 指向 .vibeone,应被拒绝", dir)
		}
	}
	for _, dir := range []string{root, probeTempDir(t, ".vibeone-copy")} {
		if _, err := probeSourceDir(dir); err != nil {
			t.Fatalf("普通副本目录被拒: %v", err)
		}
	}
}

func probeTempDir(t *testing.T, name string) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), name)
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	return dir
}

// probeSourceDir 解开符号链接后拒绝任何 .vibeone 下的目录:外部连接打开 live 库会让应用 SIGBUS。
func probeSourceDir(sourceDir string) (string, error) {
	resolved, err := filepath.EvalSymlinks(sourceDir)
	if err != nil {
		return "", err
	}
	if slices.ContainsFunc(strings.Split(filepath.ToSlash(resolved), "/"), isProbeVibeOneSegment) {
		return "", fmt.Errorf("%s 位于 %s 目录下:只能指向用 cp 拷出来的副本目录", resolved, probeVibeOneDir)
	}
	return resolved, nil
}

// isProbeVibeOneSegment 按整段、不区分大小写比对:EvalSymlinks 不会把 .VibeOne 规范成 .vibeone。
func isProbeVibeOneSegment(segment string) bool {
	return strings.EqualFold(segment, probeVibeOneDir)
}

// copyProbeDatabase 把副本目录里的三件套再拷进测试临时目录,返回其中 ledger.db 的路径。
func copyProbeDatabase(t *testing.T, sourceDir string) string {
	t.Helper()
	resolved, err := probeSourceDir(sourceDir)
	if err != nil {
		t.Fatal(err)
	}
	source := filepath.Join(resolved, probeDatabaseName)
	// 目录里没有 ledger.db 时直接失败:store.Open 会新建空库,探针会在空库上假通过。
	if _, err := os.Stat(source); err != nil {
		t.Fatalf("%s=%s 里没有 %s 副本: %v", pricingProbeEnv, sourceDir, probeDatabaseName, err)
	}
	targetDir := t.TempDir()
	target := filepath.Join(targetDir, probeDatabaseName)
	if err := copyProbeFile(source, target); err != nil {
		t.Fatal(err)
	}
	for _, name := range probeCompanionFiles {
		err := copyProbeFile(filepath.Join(resolved, name), filepath.Join(targetDir, name))
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			t.Fatal(err)
		}
	}
	return target
}

func copyProbeFile(source, target string) error {
	input, err := os.Open(source)
	if err != nil {
		return err
	}
	defer input.Close()
	output, err := os.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	if _, err := io.Copy(output, input); err != nil {
		_ = output.Close()
		return err
	}
	return output.Close()
}
