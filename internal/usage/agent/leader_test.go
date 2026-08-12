package agent

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"cursor/internal/appdata"
)

func TestLeaderRejectsConcurrentOwner(t *testing.T) {
	path := t.TempDir() + "/usage-agent.lock"
	first, err := acquireLeader(path)
	if err != nil {
		t.Fatalf("first leader: %v", err)
	}
	defer first.Release()
	second, err := acquireLeader(path)
	if !errors.Is(err, ErrLeaderAlreadyRunning) {
		if second != nil {
			_ = second.Release()
		}
		t.Fatalf("second leader error = %v", err)
	}
	if err := first.Release(); err != nil {
		t.Fatalf("release first: %v", err)
	}
	third, err := acquireLeader(path)
	if err != nil {
		t.Fatalf("leader after release: %v", err)
	}
	_ = third.Release()
}

func TestLeaderRejectsAnotherProcess(t *testing.T) {
	if os.Getenv("CURSORHUB_USAGE_LEADER_HELPER") == "1" {
		runLeaderHelper(t)
		return
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "usage-agent.lock")
	command := exec.Command(os.Args[0], "-test.run=TestLeaderRejectsAnotherProcess")
	command.Env = append(os.Environ(), "CURSORHUB_USAGE_LEADER_HELPER=1", "CURSORHUB_USAGE_LEADER_PATH="+path)
	stdout, err := command.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdin, err := command.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := command.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = command.Process.Kill() })
	if ready, err := bufio.NewReader(stdout).ReadString('\n'); err != nil || ready != "ready\n" {
		t.Fatalf("leader helper handshake = %q, %v", ready, err)
	}
	if leader, err := acquireLeader(path); !errors.Is(err, ErrLeaderAlreadyRunning) {
		if leader != nil {
			_ = leader.Release()
		}
		t.Fatalf("cross-process leader error = %v", err)
	}
	if err := stdin.Close(); err != nil {
		t.Fatal(err)
	}
	if err := command.Wait(); err != nil {
		t.Fatal(err)
	}
}

func runLeaderHelper(t *testing.T) {
	leader, err := acquireLeader(os.Getenv("CURSORHUB_USAGE_LEADER_PATH"))
	if err != nil {
		t.Fatal(err)
	}
	defer leader.Release()
	if _, err := fmt.Fprintln(os.Stdout, "ready"); err != nil {
		t.Fatal(err)
	}
	_, _ = bufio.NewReader(os.Stdin).ReadByte()
}

func TestAcquireLeaderUsesAppdataPath(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	if err := os.MkdirAll(appdata.UsageDataRootPath(), 0o700); err != nil {
		t.Fatal(err)
	}
	leader, err := AcquireLeader()
	if err != nil {
		t.Fatal(err)
	}
	defer leader.Release()
	if leader.path != filepath.Join(appdata.UsageDataRootPath(), "usage-agent.lock") {
		t.Fatalf("leader path = %q", leader.path)
	}
}
