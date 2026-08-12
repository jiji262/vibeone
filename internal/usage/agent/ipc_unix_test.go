//go:build !windows

package agent

import (
	"context"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func TestUnixIPCIsOwnerOnlyAndConnectable(t *testing.T) {
	dir, err := os.MkdirTemp("/tmp", "cu-usage-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	paths := IPCPaths{Endpoint: filepath.Join(dir, "agent.sock"), Leader: filepath.Join(dir, "leader.lock")}
	listener, err := ListenIPC(paths)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	info, err := os.Stat(paths.Endpoint)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("socket mode = %o", info.Mode().Perm())
	}

	accepted := make(chan error, 1)
	go func() {
		conn, acceptErr := listener.Accept()
		if acceptErr != nil {
			accepted <- acceptErr
			return
		}
		defer conn.Close()
		_, acceptErr = io.CopyN(io.Discard, conn, 1)
		accepted <- acceptErr
	}()
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	conn, err := DialIPC(ctx, paths)
	if err != nil {
		t.Fatal(err)
	}
	_, err = conn.Write([]byte("x"))
	_ = conn.Close()
	if err != nil {
		t.Fatal(err)
	}
	if err := <-accepted; err != nil {
		t.Fatal(err)
	}
}

func TestUnixIPCRefusesSymlinkEndpoint(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "target")
	if err := os.WriteFile(target, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	endpoint := filepath.Join(dir, "agent.sock")
	if err := os.Symlink(target, endpoint); err != nil {
		t.Fatal(err)
	}
	if _, err := ListenIPC(IPCPaths{Endpoint: endpoint, Leader: filepath.Join(dir, "leader.lock")}); err == nil {
		t.Fatal("symlink endpoint accepted")
	}
}

func TestUnixIPCDoesNotUnlinkActiveEndpoint(t *testing.T) {
	dir, err := os.MkdirTemp("/tmp", "cu-usage-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	paths := IPCPaths{Endpoint: filepath.Join(dir, "agent.sock"), Leader: filepath.Join(dir, "leader.lock")}
	listener, err := ListenIPC(paths)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	if second, err := ListenIPC(paths); !errors.Is(err, ErrLeaderAlreadyRunning) {
		if second != nil {
			_ = second.Close()
		}
		t.Fatalf("second listener error = %v", err)
	}
	if _, err := os.Lstat(paths.Endpoint); err != nil {
		t.Fatalf("active endpoint removed: %v", err)
	}
}

func TestRemoveStaleSocketDoesNotUnlinkReplacement(t *testing.T) {
	dir, err := os.MkdirTemp("/tmp", "cu-usage-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	endpoint := filepath.Join(dir, "agent.sock")
	stale, err := net.ListenUnix("unix", &net.UnixAddr{Name: endpoint, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	stale.SetUnlinkOnClose(false)
	if err := stale.Close(); err != nil {
		t.Fatal(err)
	}
	parentFD, err := unix.Open(dir, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer unix.Close(parentFD)

	var replacement *net.UnixListener
	err = removeStaleSocketAt(parentFD, filepath.Base(endpoint), endpoint, func(string) error {
		if err := os.Remove(endpoint); err != nil {
			return err
		}
		replacement, err = net.ListenUnix("unix", &net.UnixAddr{Name: endpoint, Net: "unix"})
		return err
	})
	if err == nil {
		t.Fatal("replacement socket was treated as stale")
	}
	defer replacement.Close()
	if info, err := os.Lstat(endpoint); err != nil || info.Mode()&os.ModeSocket == 0 {
		t.Fatalf("replacement socket removed: info=%v err=%v", info, err)
	}
}

func TestRestrictUnixListenerDoesNotFollowReplacementSymlink(t *testing.T) {
	dir, err := os.MkdirTemp("/tmp", "cu-usage-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	endpoint := filepath.Join(dir, "agent.sock")
	target := filepath.Join(dir, "target")
	if err := os.WriteFile(target, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: endpoint, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	listener.SetUnlinkOnClose(false)
	defer listener.Close()
	if err := os.Remove(endpoint); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, endpoint); err != nil {
		t.Fatal(err)
	}

	if err := restrictUnixListener(listener, endpoint); err == nil {
		t.Fatal("replacement symlink accepted")
	}
	info, err := os.Stat(target)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o644 {
		t.Fatalf("replacement target mode = %o, want 644", info.Mode().Perm())
	}
}
