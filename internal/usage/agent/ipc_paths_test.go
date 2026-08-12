package agent

import (
	"os"
	"path/filepath"
	"sync"
	"testing"

	"cursor/internal/appdata"
)

func TestDefaultIPCPathsComeFromAppdata(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	paths, err := DefaultIPCPaths()
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Base(paths.Token) != "ipc.token" {
		t.Fatalf("token path = %q", paths.Token)
	}
	if paths.Endpoint == "" || paths.Leader == "" {
		t.Fatalf("paths = %#v", paths)
	}
}

func TestLoadOrCreateIPCTokenIsAtomicAcrossCallers(t *testing.T) {
	paths := testTokenPaths(t)
	const callers = 24
	values := make(chan string, callers)
	errors := make(chan error, callers)
	start := make(chan struct{})
	var group sync.WaitGroup
	for range callers {
		group.Add(1)
		go func() {
			defer group.Done()
			<-start
			value, err := LoadOrCreateIPCToken(paths)
			values <- value
			errors <- err
		}()
	}
	close(start)
	group.Wait()
	close(values)
	close(errors)
	for err := range errors {
		if err != nil {
			t.Fatalf("concurrent token creation: %v", err)
		}
	}
	want := ""
	for value := range values {
		if want == "" {
			want = value
		}
		if value != want {
			t.Fatalf("token = %q, want %q", value, want)
		}
	}
}

func TestLoadOrCreateIPCTokenIsStableAndOwnerOnly(t *testing.T) {
	paths := testTokenPaths(t)
	first, err := LoadOrCreateIPCToken(paths)
	if err != nil {
		t.Fatal(err)
	}
	second, err := LoadOrCreateIPCToken(paths)
	if err != nil {
		t.Fatal(err)
	}
	if first == "" || first != second {
		t.Fatalf("tokens = %q, %q", first, second)
	}
	info, err := os.Stat(paths.Token)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("token mode = %o", info.Mode().Perm())
	}
}

func TestIPCTokenRejectsTrailingBytesAndUsesConstantTimeVerifier(t *testing.T) {
	paths := testTokenPaths(t)
	token, err := LoadOrCreateIPCToken(paths)
	if err != nil {
		t.Fatal(err)
	}
	last := "A"
	if token[len(token)-1:] == last {
		last = "B"
	}
	if !VerifyIPCToken(token, token) || VerifyIPCToken(token, token[:len(token)-1]+last) {
		t.Fatal("constant-time token verifier returned wrong result")
	}
	if err := os.WriteFile(paths.Token, []byte(token+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadIPCToken(paths); err == nil {
		t.Fatal("token with trailing byte accepted")
	}
}

func testTokenPaths(t *testing.T) IPCPaths {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	if err := appdata.EnsureAssistantHome(); err != nil {
		t.Fatal(err)
	}
	paths, err := DefaultIPCPaths()
	if err != nil {
		t.Fatal(err)
	}
	return paths
}
