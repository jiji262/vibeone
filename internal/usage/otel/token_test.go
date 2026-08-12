package otel

import (
	"encoding/base64"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sync"
	"testing"
	"time"

	"cursor/internal/appdata"
)

func TestLoadOrCreateLocalTokenIsAtomicAcrossCallers(t *testing.T) {
	setOTelTokenTestHome(t)
	const callers = 100
	values := make(chan string, callers)
	errors := make(chan error, callers)
	start := make(chan struct{})
	var group sync.WaitGroup
	for range callers {
		group.Add(1)
		go func() {
			defer group.Done()
			<-start
			value, err := LoadOrCreateLocalToken()
			values <- value
			errors <- err
		}()
	}
	close(start)
	group.Wait()
	close(values)
	close(errors)

	want := ""
	for err := range errors {
		if err != nil {
			t.Fatalf("load or create local token: %v", err)
		}
	}
	for value := range values {
		if want == "" {
			want = value
		}
		if value != want {
			t.Fatalf("token = %q, want %q", value, want)
		}
	}
	assertLocalToken(t, want)
	if runtime.GOOS != "windows" {
		if info, err := os.Stat(appdata.UsageOTelTokenPath()); err != nil || info.Mode().Perm() != appdata.UsageFileMode() {
			t.Fatalf("OTel token mode = %v, %v", info.Mode(), err)
		}
	}
}

func TestLoadOrCreateLocalTokenRejectsInvalidOrTrailingData(t *testing.T) {
	setOTelTokenTestHome(t)
	if err := appdata.EnsureAssistantHome(); err != nil {
		t.Fatal(err)
	}
	valid, err := GenerateLocalToken()
	if err != nil {
		t.Fatal(err)
	}
	for _, value := range []string{"", valid[:42], valid + "\n", valid[:42] + "+"} {
		if err := os.WriteFile(appdata.UsageOTelTokenPath(), []byte(value), appdata.UsageFileMode()); err != nil {
			t.Fatal(err)
		}
		if _, err := LoadOrCreateLocalToken(); err == nil {
			t.Fatalf("invalid token %q accepted", value)
		}
	}
}

func TestLoadOrCreateLocalTokenUsesDedicatedOTelPath(t *testing.T) {
	setOTelTokenTestHome(t)
	first, err := LoadOrCreateLocalToken()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(appdata.UsageIPCTokenPath(), []byte("different"), appdata.UsageFileMode()); err != nil {
		t.Fatal(err)
	}
	second, err := LoadOrCreateLocalToken()
	if err != nil {
		t.Fatal(err)
	}
	if first != second || appdata.UsageOTelTokenPath() == appdata.UsageIPCTokenPath() {
		t.Fatalf("OTel and IPC token files must remain independent")
	}
}

func TestReadExactLocalTokenRequiresEOF(t *testing.T) {
	valid, err := GenerateLocalToken()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := readExactLocalToken(&eofReader{data: []byte(valid)}); err != nil {
		t.Fatalf("exact token rejected: %v", err)
	}
	if _, err := readExactLocalToken(&eofReader{data: []byte(valid + "x")}); err == nil {
		t.Fatal("trailing token data accepted")
	}
}

type eofReader struct{ data []byte }

func (reader *eofReader) Read(buffer []byte) (int, error) {
	if len(reader.data) == 0 {
		return 0, io.EOF
	}
	count := copy(buffer, reader.data)
	reader.data = reader.data[count:]
	return count, nil
}

func setOTelTokenTestHome(t *testing.T) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
}

func assertLocalToken(t *testing.T, value string) {
	t.Helper()
	decoded, err := base64.RawURLEncoding.DecodeString(value)
	if err != nil || len(value) != localTokenEncodedBytes || len(decoded) != localTokenBytes {
		t.Fatalf("token = %q, decoded = %d, err = %v", value, len(decoded), err)
	}
	if filepath.Base(appdata.UsageOTelTokenPath()) != "otel.token" {
		t.Fatalf("unexpected OTel token path %q", appdata.UsageOTelTokenPath())
	}
}

func TestLoadOrCreateLocalTokenIsAtomicAcrossProcesses(t *testing.T) {
	if os.Getenv("CURSORHUB_OTEL_TOKEN_HELPER") == "1" {
		waitForLocalTokenStart()
		value, err := LoadOrCreateLocalToken()
		if err != nil {
			os.Exit(2)
		}
		_, _ = os.Stdout.WriteString(value)
		os.Exit(0)
	}

	home := t.TempDir()
	start := filepath.Join(home, "start")
	const callers = 12
	commands := make([]*exec.Cmd, callers)
	for index := range commands {
		command := exec.Command(os.Args[0], "-test.run=^TestLoadOrCreateLocalTokenIsAtomicAcrossProcesses$")
		command.Env = append(os.Environ(), "CURSORHUB_OTEL_TOKEN_HELPER=1", "CURSORHUB_OTEL_TOKEN_START="+start,
			"HOME="+home, "USERPROFILE="+home)
		commands[index] = command
	}
	outputs := make(chan []byte, callers)
	errors := make(chan error, callers)
	for _, command := range commands {
		go func(command *exec.Cmd) {
			output, err := command.Output()
			outputs <- output
			errors <- err
		}(command)
	}
	if err := os.WriteFile(start, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	want := ""
	for range commands {
		if err := <-errors; err != nil {
			t.Fatalf("token helper: %v", err)
		}
		value := string(<-outputs)
		assertLocalToken(t, value)
		if want == "" {
			want = value
		}
		if value != want {
			t.Fatalf("process token = %q, want %q", value, want)
		}
	}
}

func waitForLocalTokenStart() {
	start := os.Getenv("CURSORHUB_OTEL_TOKEN_START")
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(start); err == nil {
			return
		}
		time.Sleep(time.Millisecond)
	}
	os.Exit(3)
}
