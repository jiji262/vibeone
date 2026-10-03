package forwarder

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"google.golang.org/protobuf/encoding/protojson"

	"cursor/gen/agentv1"
)

// 启动路径:NewService 在 backend.NewHost 里同步构造,窗口要等它返回才出现。
// 全量 transcript 回填是 O(全部历史) 的工作,不能再挂在构造函数上。
func TestNewServiceDoesNotBackfillTranscripts(t *testing.T) {
	historyRoot := filepath.Join(t.TempDir(), "history")
	transcriptsFolder := filepath.Join(t.TempDir(), "agent-transcripts")
	path := seedBackfillConversation(t, historyRoot, transcriptsFolder, "conversation-1")
	if err := os.Remove(path); err != nil {
		t.Fatalf("remove transcript: %v", err)
	}
	// 必须模拟重启:否则会话带着本进程的实时写入标记,回填会跳过它,
	// 构造函数里即使塞回同步回填,本测试也照样通过。
	simulateProcessRestart(transcriptsFolder)
	sentinel := filepath.Join(historyRoot, "legacy-sentinel.json")
	if err := os.WriteFile(sentinel, []byte("{}"), 0o600); err != nil {
		t.Fatalf("write maintenance sentinel: %v", err)
	}

	NewService(historyRoot, nil)
	waitHistoryMaintenanceDone(t, historyRoot, sentinel)

	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("NewService 不应同步回填 transcript,stat err = %v", err)
	}
}

// history 维护会删根目录下的遗留 .json;回填索引放在同一目录,必须被显式保留,
// 否则每次启动都被删掉,指纹跳过永远不生效。
func TestHistoryMaintenanceKeepsTranscriptBackfillIndex(t *testing.T) {
	historyRoot := t.TempDir()
	index := filepath.Join(historyRoot, ".cursor-transcript-backfill.json")
	legacy := filepath.Join(historyRoot, "legacy.json")
	for _, path := range []string{index, legacy} {
		if err := os.WriteFile(path, []byte("{}"), 0o600); err != nil {
			t.Fatalf("write %s: %v", path, err)
		}
	}
	service := &Service{store: NewConversationFileStore(historyRoot)}
	if err := service.runHistoryMaintenance(); err != nil {
		t.Fatalf("runHistoryMaintenance() error = %v", err)
	}
	if _, err := os.Stat(legacy); !os.IsNotExist(err) {
		t.Fatalf("遗留 json 应被清理,stat err = %v", err)
	}
	if _, err := os.Stat(index); err != nil {
		t.Fatalf("回填索引不应被清理: %v", err)
	}
}

// 第二次启动:三个文件都没变时只凭指纹跳过,不读 context.json。
// context.json 被设成不可读,一旦被读就会记为失败。
func TestBackfillSecondRunSkipsWithoutReadingContext(t *testing.T) {
	historyRoot := filepath.Join(t.TempDir(), "history")
	transcriptsFolder := filepath.Join(t.TempDir(), "agent-transcripts")
	seedBackfillConversation(t, historyRoot, transcriptsFolder, "conversation-1")
	simulateProcessRestart(transcriptsFolder)
	if report := runBackfill(t, historyRoot); report.Written != 1 {
		t.Fatalf("首次回填应补上最后一轮状态行: %+v", report)
	}
	contextPath := filepath.Join(historyRoot, "conversation-1", "context.json")
	if err := os.Chmod(contextPath, 0); err != nil {
		t.Fatalf("chmod context: %v", err)
	}
	t.Cleanup(func() { _ = os.Chmod(contextPath, 0o644) })

	report := runBackfill(t, historyRoot)
	if report.Skipped != 1 || report.Failed != 0 || report.Written != 0 {
		t.Fatalf("未变化的会话应零 IO 跳过: %+v", report)
	}
}

// 没有索引(首次升级)但投影与现有字节相同:不写、不换 inode、不触发 F_FULLFSYNC。
func TestBackfillLeavesIdenticalTranscriptUntouched(t *testing.T) {
	historyRoot := filepath.Join(t.TempDir(), "history")
	transcriptsFolder := filepath.Join(t.TempDir(), "agent-transcripts")
	path := seedBackfillConversation(t, historyRoot, transcriptsFolder, "conversation-1")
	simulateProcessRestart(transcriptsFolder)
	runBackfill(t, historyRoot)
	before, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat transcript: %v", err)
	}
	if err := os.Remove(filepath.Join(historyRoot, transcriptBackfillIndexName)); err != nil {
		t.Fatalf("remove index: %v", err)
	}

	report := runBackfill(t, historyRoot)
	after, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat transcript: %v", err)
	}
	if report.Unchanged != 1 || report.Written != 0 {
		t.Fatalf("字节相同应跳过写入: %+v", report)
	}
	if !os.SameFile(before, after) || !before.ModTime().Equal(after.ModTime()) {
		t.Fatal("字节相同时 transcript 不应被替换")
	}
}

// 本进程实时写过的会话由实时路径维护。回填若补上最后一轮状态行,Cursor 随后再追加
// 自己的 turn_ended,同一轮就出现两个结束行。
func TestBackfillSkipsConversationsWrittenLiveInThisProcess(t *testing.T) {
	historyRoot := filepath.Join(t.TempDir(), "history")
	transcriptsFolder := filepath.Join(t.TempDir(), "agent-transcripts")
	path := seedBackfillConversation(t, historyRoot, transcriptsFolder, "conversation-1")

	report := runBackfill(t, historyRoot)
	if report.Written != 0 || report.Failed != 0 {
		t.Fatalf("实时写过的会话应跳过: %+v", report)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read transcript: %v", err)
	}
	if lines := decodeCursorTranscriptLines(t, data); len(lines) != 2 {
		t.Fatalf("不应补写最新一轮状态行: %s", data)
	}
}

// 没有 transcript 目录的会话同样记入指纹:第二遍不再解码 context.json。
func TestBackfillSecondRunSkipsConversationWithoutTranscriptFolder(t *testing.T) {
	historyRoot := filepath.Join(t.TempDir(), "history")
	store := NewConversationFileStore(historyRoot)
	conversation := transcriptTestConversation(nil)
	_, err := store.SaveConversationWithEntries(conversation.ConversationID, conversation, []HistoryEntry{
		transcriptTestUserMessageEntry(t, 1, "request-1", "hello"),
	})
	if err != nil {
		t.Fatalf("SaveConversationWithEntries() error = %v", err)
	}
	if report := runBackfill(t, historyRoot); report.Failed != 0 || report.Written != 0 {
		t.Fatalf("无 transcript 目录的会话不应写入: %+v", report)
	}
	contextPath := filepath.Join(historyRoot, conversation.ConversationID, "context.json")
	if err := os.Chmod(contextPath, 0); err != nil {
		t.Fatalf("chmod context: %v", err)
	}
	t.Cleanup(func() { _ = os.Chmod(contextPath, 0o644) })

	report := runBackfill(t, historyRoot)
	if report.Conversations != 1 || report.Skipped != 1 || report.Failed != 0 {
		t.Fatalf("第二遍应凭指纹跳过: %+v", report)
	}
}

// 旧会话的 state.json 里没有 transcript 目录,目录只存在于 context 的 request_context
// 条目里(真机 1262 个无目录会话中有 1243 个如此)。回填必须照样恢复并补写。
func TestBackfillRecoversTranscriptFolderFromContextEntries(t *testing.T) {
	historyRoot := filepath.Join(t.TempDir(), "history")
	transcriptsFolder := filepath.Join(t.TempDir(), "agent-transcripts")
	if err := os.MkdirAll(transcriptsFolder, 0o755); err != nil {
		t.Fatalf("create transcript root: %v", err)
	}
	requestContext, err := protojson.Marshal(&agentv1.RequestContext{
		Env: &agentv1.RequestContextEnv{AgentTranscriptsFolder: transcriptsFolder},
	})
	if err != nil {
		t.Fatalf("marshal request context: %v", err)
	}
	store := NewConversationFileStore(historyRoot)
	conversation := transcriptTestConversation(nil)
	_, err = store.SaveConversationWithEntries(conversation.ConversationID, conversation, []HistoryEntry{
		{TurnSeq: 1, RequestID: "request-1", Role: "user", Kind: "request_context", Payload: requestContext},
		transcriptTestUserMessageEntry(t, 1, "request-1", "hello"),
		newAssistantTextEntry(1, "request-1", "hi", "", ""),
		newMetadataEntry(1, "request-1", "turn_completed", nil),
	})
	if err != nil {
		t.Fatalf("SaveConversationWithEntries() error = %v", err)
	}
	stripStateTranscriptsFolder(t, filepath.Join(historyRoot, conversation.ConversationID, "state.json"))
	path := filepath.Join(transcriptsFolder, conversation.ConversationID, conversation.ConversationID+".jsonl")
	if err := os.Remove(path); err != nil {
		t.Fatalf("remove transcript: %v", err)
	}
	simulateProcessRestart(transcriptsFolder)

	if report := runBackfill(t, historyRoot); report.Written != 1 {
		t.Fatalf("目录只在 context 条目里的会话也应回填: %+v", report)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read backfilled transcript: %v", err)
	}
	if lines := decodeCursorTranscriptLines(t, data); len(lines) != 3 || lines[2].Type != "turn_ended" {
		t.Fatalf("backfilled transcript = %s", data)
	}
}

// 退出时取消:已取消的 ctx 不做任何写入并返回取消原因。
func TestBackfillStopsWhenContextCancelled(t *testing.T) {
	historyRoot := filepath.Join(t.TempDir(), "history")
	transcriptsFolder := filepath.Join(t.TempDir(), "agent-transcripts")
	path := seedBackfillConversation(t, historyRoot, transcriptsFolder, "conversation-1")
	if err := os.Remove(path); err != nil {
		t.Fatalf("remove transcript: %v", err)
	}
	simulateProcessRestart(transcriptsFolder)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	report, err := BackfillCursorTranscripts(ctx, historyRoot)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("应返回取消原因, err = %v", err)
	}
	if report.Written != 0 {
		t.Fatalf("取消后不应写入: %+v", report)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("取消后不应补写 transcript, stat err = %v", err)
	}
}
