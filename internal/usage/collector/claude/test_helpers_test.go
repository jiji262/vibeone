package claude

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func copyFixtureRoot(t *testing.T, source string) string {
	t.Helper()
	destination := filepath.Join(t.TempDir(), "fixture")
	if err := os.CopyFS(destination, os.DirFS(source)); err != nil {
		t.Fatal(err)
	}
	return destination
}

func appendFile(t *testing.T, path, content string) {
	t.Helper()
	file, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	if _, err := file.WriteString(content); err != nil {
		t.Fatal(err)
	}
}

func rewriteWithRestoredMtime(t *testing.T, path, content string) {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, info.ModTime(), info.ModTime()); err != nil {
		t.Fatal(err)
	}
}

func paddedRewriteContent(request string) string {
	padding := `{"type":"summary","content":"` + strings.Repeat("x", int(fingerprintTailBytes)+1024) + `"}`
	return padding + "\n" + request + "\n" + padding + "\n"
}

func writeLargeSparseJSONL(t *testing.T, path string, lines ...string) {
	t.Helper()
	if len(lines) == 0 {
		t.Fatal("large sparse fixture requires at least one JSONL line")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	file, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	if _, err := file.WriteString(lines[0] + "\n"); err != nil {
		t.Fatal(err)
	}
	if _, err := file.Seek(maxClaudeRawArtifactBytes+4096, io.SeekStart); err != nil {
		t.Fatal(err)
	}
	if _, err := file.WriteString("\n" + strings.Join(lines[1:], "\n") + "\n"); err != nil {
		t.Fatal(err)
	}
}
