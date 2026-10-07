package reqdiag

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func readLines(t *testing.T, path string) []string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	text := strings.TrimSuffix(string(data), "\n")
	if text == "" {
		return nil
	}
	return strings.Split(text, "\n")
}

func assertOwnerOnly(t *testing.T, path string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		return
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat: %v", err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Fatalf("requests.log 权限应为 0600: %o", perm)
	}
}

func TestRequestsLogLineWindowAndPermissions(t *testing.T) {
	path := filepath.Join(t.TempDir(), "logs", "requests.log")
	writer, err := openLineWindowFile(path, 10, 2)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	for i := 0; i < 25; i++ {
		if err := writer.writeLines([]byte(fmt.Sprintf("line-%d\n", i)), 1); err != nil {
			t.Fatalf("write: %v", err)
		}
	}
	writer.close()
	lines := readLines(t, path)
	if len(lines) > 10 || lines[len(lines)-1] != "line-24" {
		t.Fatalf("行数窗口未生效: %d %q", len(lines), lines)
	}
	assertOwnerOnly(t, path)

	// 已存在的超长文件在打开时就截到窗口内,且权限被收紧到 0600。
	var builder strings.Builder
	for i := 0; i < 30; i++ {
		fmt.Fprintf(&builder, "old-%d\n", i)
	}
	if err := os.WriteFile(path, []byte(builder.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	reopened, err := openLineWindowFile(path, 10, 2)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	reopened.close()
	if lines := readLines(t, path); len(lines) != 10 || lines[9] != "old-29" {
		t.Fatalf("打开时应截到最后 10 行: %q", lines)
	}
	assertOwnerOnly(t, path)
}

func TestStartSinkWritesRedactedJSONLines(t *testing.T) {
	path := filepath.Join(t.TempDir(), "requests.log")
	recorder := NewRecorder()
	recorder.SetSecretSource(func() []string { return []string{"config-secret-value"} })
	if err := recorder.StartSink(SinkOptions{Path: path}); err != nil {
		t.Fatalf("start sink: %v", err)
	}
	t.Cleanup(recorder.stopSink)
	recorder.Record(Summary{Client: ClientCodex, Class: ClassOK, Status: 200, Route: "/codex/v1/responses"})
	recorder.Record(Summary{Client: ClientCodex, Class: ClassAuthInvalid, Status: 401,
		Error: "bad key config-secret-value per-request-secret"}, "per-request-secret")
	deadline := time.Now().Add(5 * time.Second)
	for {
		if data, _ := os.ReadFile(path); strings.Count(string(data), "\n") >= 2 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("requests.log 未写入两条摘要")
		}
		time.Sleep(10 * time.Millisecond)
	}
	data, _ := os.ReadFile(path)
	if strings.Contains(string(data), "secret") {
		t.Fatalf("requests.log 含秘密: %s", data)
	}
	scanner := bufio.NewScanner(strings.NewReader(string(data)))
	var classes []Class
	for scanner.Scan() {
		var item Summary
		if err := json.Unmarshal(scanner.Bytes(), &item); err != nil {
			t.Fatalf("每行必须是一个 JSON: %v %q", err, scanner.Text())
		}
		classes = append(classes, item.Class)
	}
	if len(classes) != 2 || classes[0] != ClassOK || classes[1] != ClassAuthInvalid {
		t.Fatalf("成功与失败都进 requests.log: %v", classes)
	}
	assertOwnerOnly(t, path)
}
