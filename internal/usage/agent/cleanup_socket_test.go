//go:build !windows

package agent

import (
	"net"
	"os"
	"path/filepath"
	"testing"

	"cursor/internal/appdata"
)

// SecureRemove opens its target with O_RDWR and rejects anything that is not a
// regular file, so unlinking the live IPC socket returned EOPNOTSUPP
// ("operation not supported on socket"). removeRuntimeFiles then failed,
// uninstallKnownLocked rolled back, and the agent was re-registered: once the
// agent had ever run, disabling usage collection could never succeed.
func TestRemoveUsageRuntimePathUnlinksTheLiveIPCSocket(t *testing.T) {
	// sun_path is 104 bytes on macOS, so the socket must live under a short root.
	home, err := os.MkdirTemp("/tmp", "cu-rm-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(home) })
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	if err := appdata.EnsureUsageSubdir("."); err != nil {
		t.Fatal(err)
	}
	endpoint := filepath.Join(appdata.UsageDataRootPath(), "agent.sock")
	listener, listenErr := net.ListenUnix("unix", &net.UnixAddr{Name: endpoint, Net: "unix"})
	if listenErr != nil {
		t.Fatal(listenErr)
	}
	listener.SetUnlinkOnClose(false)
	defer listener.Close()

	if err := removeUsageRuntimePath(endpoint); err != nil {
		t.Fatalf("removeUsageRuntimePath(socket) = %v, want nil", err)
	}
	if _, err := os.Lstat(endpoint); !os.IsNotExist(err) {
		t.Fatalf("socket still present after removal: %v", err)
	}
}

func TestRemoveUsageRuntimePathStillRejectsDirectories(t *testing.T) {
	// sun_path is 104 bytes on macOS, so the socket must live under a short root.
	home, err := os.MkdirTemp("/tmp", "cu-rm-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(home) })
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	if err := appdata.EnsureUsageSubdir("nested"); err != nil {
		t.Fatal(err)
	}
	directory := filepath.Join(appdata.UsageDataRootPath(), "nested")
	if err := removeUsageRuntimePath(directory); err == nil {
		t.Fatal("removeUsageRuntimePath(directory) = nil, want a refusal")
	}
	if _, err := os.Lstat(directory); err != nil {
		t.Fatalf("directory was removed: %v", err)
	}
}
