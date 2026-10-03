package forwarder

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	modeladapter "cursor/internal/backend/agent/model"
)

// 指纹记下之后 transcript 被删:transcript 的 stamp 变了,必须重新判定并补回。
// 补回被删的 transcript 正是回填存在的理由。
func TestBackfillRewritesTranscriptDeletedAfterIndexing(t *testing.T) {
	historyRoot := filepath.Join(t.TempDir(), "history")
	transcriptsFolder := filepath.Join(t.TempDir(), "agent-transcripts")
	path := seedBackfillConversation(t, historyRoot, transcriptsFolder, "conversation-1")
	simulateProcessRestart(transcriptsFolder)
	runBackfill(t, historyRoot)
	if err := os.Remove(path); err != nil {
		t.Fatalf("remove transcript: %v", err)
	}

	if report := runBackfill(t, historyRoot); report.Written != 1 {
		t.Fatalf("被删的 transcript 应补回: %+v", report)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("transcript 未补回: %v", err)
	}
}

// 首次判定时 agent-transcripts 目录还不存在(Cursor 之后才建):目录出现后必须重新判定。
func TestBackfillWritesWhenTranscriptFolderAppearsLater(t *testing.T) {
	historyRoot := filepath.Join(t.TempDir(), "history")
	transcriptsFolder := filepath.Join(t.TempDir(), "agent-transcripts")
	path := seedBackfillConversation(t, historyRoot, transcriptsFolder, "conversation-1")
	if err := os.RemoveAll(transcriptsFolder); err != nil {
		t.Fatalf("remove transcript folder: %v", err)
	}
	simulateProcessRestart(transcriptsFolder)
	if report := runBackfill(t, historyRoot); report.Written != 0 || report.Unchanged != 1 {
		t.Fatalf("目录不存在时不应写入: %+v", report)
	}
	if err := os.MkdirAll(transcriptsFolder, 0o755); err != nil {
		t.Fatalf("create transcript folder: %v", err)
	}

	if report := runBackfill(t, historyRoot); report.Written != 1 {
		t.Fatalf("目录出现后应补写: %+v", report)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("transcript 未补写: %v", err)
	}
}

// state.json / context.json 任一变化(这里只动 mtime)都必须让指纹失效、重新判定。
func TestBackfillReevaluatesWhenConversationFilesChange(t *testing.T) {
	for _, name := range []string{"state.json", "context.json"} {
		t.Run(name, func(t *testing.T) {
			historyRoot := filepath.Join(t.TempDir(), "history")
			transcriptsFolder := filepath.Join(t.TempDir(), "agent-transcripts")
			seedBackfillConversation(t, historyRoot, transcriptsFolder, "conversation-1")
			simulateProcessRestart(transcriptsFolder)
			runBackfill(t, historyRoot)
			later := time.Now().Add(time.Hour)
			if err := os.Chtimes(filepath.Join(historyRoot, "conversation-1", name), later, later); err != nil {
				t.Fatalf("touch %s: %v", name, err)
			}

			report := runBackfill(t, historyRoot)
			if report.Skipped != 0 || report.Unchanged != 1 {
				t.Fatalf("%s 变化后应重新判定: %+v", name, report)
			}
		})
	}
}

// 索引版本不认识(格式或投影输出变了,见下一个测试)就整份作废,所有会话重新判定。
func TestBackfillIgnoresIndexWithOtherVersion(t *testing.T) {
	historyRoot := filepath.Join(t.TempDir(), "history")
	transcriptsFolder := filepath.Join(t.TempDir(), "agent-transcripts")
	seedBackfillConversation(t, historyRoot, transcriptsFolder, "conversation-1")
	simulateProcessRestart(transcriptsFolder)
	runBackfill(t, historyRoot)
	indexPath := filepath.Join(historyRoot, transcriptBackfillIndexName)
	var index backfillIndexFile
	body, err := os.ReadFile(indexPath)
	if err == nil {
		err = json.Unmarshal(body, &index)
	}
	if err != nil {
		t.Fatalf("read index: %v", err)
	}
	index.Version = transcriptBackfillIndexVersion - 1
	if body, err = json.Marshal(index); err != nil || os.WriteFile(indexPath, body, 0o600) != nil {
		t.Fatalf("write stale index: %v", err)
	}

	if report := runBackfill(t, historyRoot); report.Skipped != 0 || report.Unchanged != 1 {
		t.Fatalf("旧版本索引应被忽略: %+v", report)
	}
}

// 指纹只覆盖输入文件,不覆盖投影代码。投影输出一变,未变化的历史会话仍会凭旧指纹跳过、
// 拿不到新输出——所以输出变化时必须 bump transcriptBackfillIndexVersion 让全量重判。
// 本测试把回填的全部输出分支钉住(用户/助手文本、工具调用、导入的 model_message、
// 成功/出错/取消三种状态行及其兜底文案、preserve 保留 Cursor 追加行);它失败时:bump 版本号,
// 再把下面两个常量一起更新。
func TestTranscriptProjectionChangeRequiresIndexVersionBump(t *testing.T) {
	const pinnedIndexVersion = 1
	const pinnedProjectionSHA256 = "d2edbbd203427f7bda52172b500f941be92cee0cfc1bb3186d7657cb9fe42de4"
	conversation := transcriptTestConversation(goldenProjectionEntries(t))
	projected, err := projectCursorTranscriptJSONLWithLatestStatus(conversation, true)
	if err != nil {
		t.Fatalf("project transcript: %v", err)
	}
	cursorAppended := append(append([]byte(nil), projected...), `{"type":"turn_ended","status":"success"}`+"\n"...)
	preserved := preserveCursorAppendedTurnEnded(cursorAppended, projected)
	sum := sha256.Sum256(append(append([]byte(nil), projected...), preserved...))
	got := hex.EncodeToString(sum[:])
	if transcriptBackfillIndexVersion != pinnedIndexVersion || got != pinnedProjectionSHA256 {
		t.Fatalf("transcript 投影输出或索引版本变了(index version=%d, projection sha256=%s)。\n"+
			"投影输出变化时必须 bump transcriptBackfillIndexVersion,再同步更新本测试的两个常量。\n%s",
			transcriptBackfillIndexVersion, got, projected)
	}
}

func goldenProjectionEntries(t *testing.T) []HistoryEntry {
	t.Helper()
	toolCall := transcriptTestEditToolCall(t, "file.txt")
	imported, ok, err := newModelMessageEntry(2, "request-2", modeladapter.Message{
		Role:             "assistant",
		Content:          "imported answer",
		ContentParts:     []modeladapter.ContentPart{{Type: "text", Text: "part text"}, {Type: "image"}},
		ReasoningContent: "imported reasoning",
		ToolCalls: []modeladapter.ToolCallDescriptor{{
			ID: "call-2", Type: "function",
			Function: modeladapter.ToolCallFunctionShape{Name: "Read", Arguments: `{"path":"b.txt"}`},
		}},
	})
	if err != nil || !ok {
		t.Fatalf("model message entry: ok=%v err=%v", ok, err)
	}
	return []HistoryEntry{
		transcriptTestUserMessageEntry(t, 1, "request-1", "<user_info>hidden</user_info>\n\nchange the file"),
		newAssistantTextEntry(1, "request-1", "<thinking>hidden</thinking>\nDone", "checked carefully", ""),
		newToolCallEntry(1, "request-1", "call-1", "Edit", "", "", toolCall),
		newToolResultEntry(1, "request-1", "call-1", "Edit", `{"path":"file.txt"}`, "edited", "", toolCall),
		newMetadataEntry(1, "request-1", "turn_completed", nil),
		transcriptTestUserMessageEntry(t, 2, "request-2", "import this"),
		imported,
		newMetadataEntry(2, "request-2", "provider_error", map[string]any{"error": "upstream 502"}),
		transcriptTestUserMessageEntry(t, 3, "request-3", "stop please"),
		newMetadataEntry(3, "request-3", "control", map[string]any{"status": "canceled", "reason": "user"}),
		transcriptTestUserMessageEntry(t, 4, "request-4", "retry"),
		newMetadataEntry(4, "request-4", "failed", nil),
		transcriptTestUserMessageEntry(t, 5, "request-5", "abort again"),
		newMetadataEntry(5, "request-5", "control", map[string]any{"status": "canceled"}),
	}
}

// 退出时在会话边界停下:已写的算数,没轮到的会话沿用旧指纹,不因一次取消全部作废。
func TestBackfillCancelledMidRunKeepsIndexForUnvisitedConversations(t *testing.T) {
	historyRoot := filepath.Join(t.TempDir(), "history")
	transcriptsFolder := filepath.Join(t.TempDir(), "agent-transcripts")
	var paths []string
	for _, id := range []string{"conversation-1", "conversation-2", "conversation-3"} {
		paths = append(paths, seedBackfillConversation(t, historyRoot, transcriptsFolder, id))
	}
	simulateProcessRestart(transcriptsFolder)
	runBackfill(t, historyRoot)
	for _, path := range paths {
		if err := os.Remove(path); err != nil {
			t.Fatalf("remove transcript: %v", err)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	backfillBeforeWriteHook = func(string) { cancel() }
	t.Cleanup(func() { backfillBeforeWriteHook = nil })

	report, err := BackfillCursorTranscripts(ctx, historyRoot)
	if !errors.Is(err, context.Canceled) || report.Written != 1 {
		t.Fatalf("应在写完第一个会话后停下: report=%+v err=%v", report, err)
	}
	if entries := loadBackfillIndex(historyRoot); len(entries) != len(paths) {
		t.Fatalf("取消后索引条目 = %d, want %d(未轮到的会话应沿用旧指纹)", len(entries), len(paths))
	}
}
