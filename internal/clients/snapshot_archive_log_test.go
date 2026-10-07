package clients

import (
	"context"
	"log/slog"
	"os"
	"strings"
	"sync"
	"testing"

	"cursor/internal/logger"
)

// infoRecorder 收集 slog 记录的消息文本。
type infoRecorder struct {
	mu       sync.Mutex
	messages []string
}

func (recorder *infoRecorder) Enabled(context.Context, slog.Level) bool { return true }
func (recorder *infoRecorder) WithAttrs([]slog.Attr) slog.Handler       { return recorder }
func (recorder *infoRecorder) WithGroup(string) slog.Handler            { return recorder }

func (recorder *infoRecorder) Handle(_ context.Context, record slog.Record) error {
	recorder.mu.Lock()
	defer recorder.mu.Unlock()
	recorder.messages = append(recorder.messages, record.Message)
	return nil
}

func (recorder *infoRecorder) joined() string {
	recorder.mu.Lock()
	defer recorder.mu.Unlock()
	return strings.Join(recorder.messages, "\n")
}

// captureLogs 把默认 logger 换成 infoRecorder,测试结束恢复。先 Init,免得首次打日志时被覆盖回去。
func captureLogs(t *testing.T) *infoRecorder {
	t.Helper()
	logger.Init()
	previous := slog.Default()
	recorder := &infoRecorder{}
	slog.SetDefault(slog.New(recorder))
	t.Cleanup(func() { slog.SetDefault(previous) })
	return recorder
}

// TestDeletedLiveRecaptureArchivesSnapshotAndLogsPath:接管期间 settings.json 被删、随后「检测并修复」
// 重新接管时,条目按陈旧重拍(删除视为用户改动),原快照只挪进归档;app.log 必须写明归档文件的位置,
// 否则用户与排障方都找不到它。
func TestDeletedLiveRecaptureArchivesSnapshotAndLogsPath(t *testing.T) {
	setTempHome(t)
	path, _ := claudeSettingsPath()
	original := `{"env":{"FOO":"bar"},"hooks":{}}`
	writeFileT(t, path, original)
	applyClaudeForTest(t)
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	recorder := captureLogs(t)
	applyClaudeForTest(t)
	archived := archivedSnapshotsT(t, "claude-settings.json")
	if len(archived) != 1 || archived[0] != original {
		t.Fatalf("原快照应完整挪进归档: %v", archived)
	}
	logs := recorder.joined()
	if !strings.Contains(logs, backupsDirPath()) || !strings.Contains(logs, snapshotArchivePrefix+"claude-settings.json-") {
		t.Fatalf("app.log 应写明归档快照的位置: %q", logs)
	}
}
