package forwarder

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func runBackfill(t *testing.T, historyRoot string) TranscriptBackfillReport {
	t.Helper()
	report, err := BackfillCursorTranscripts(context.Background(), historyRoot)
	if err != nil {
		t.Errorf("BackfillCursorTranscripts() error = %v", err)
	}
	return report
}

// simulateProcessRestart 抹掉本进程对这些 transcript 的实时写入记录,
// 相当于它们是上一个进程写下的。
func simulateProcessRestart(transcriptsFolder string) {
	liveCursorTranscripts.Range(func(key, _ any) bool {
		if path, ok := key.(string); ok && strings.HasPrefix(path, transcriptsFolder) {
			liveCursorTranscripts.Delete(key)
		}
		return true
	})
}

// stripStateTranscriptsFolder 把 state.json 还原成旧版本的样子:不带 transcript 目录字段。
func stripStateTranscriptsFolder(t *testing.T, statePath string) {
	t.Helper()
	body, err := os.ReadFile(statePath)
	if err != nil {
		t.Fatalf("read state: %v", err)
	}
	var state map[string]any
	if err := json.Unmarshal(body, &state); err != nil {
		t.Fatalf("decode state: %v", err)
	}
	delete(state, "agent_transcripts_folder")
	body, err = json.Marshal(state)
	if err != nil {
		t.Fatalf("encode state: %v", err)
	}
	if err := os.WriteFile(statePath, body, 0o600); err != nil {
		t.Fatalf("write state: %v", err)
	}
}

// seedBackfillConversation 经实时写入路径落一个已完成一轮的会话,返回其 transcript 路径。
func seedBackfillConversation(t *testing.T, historyRoot, transcriptsFolder, conversationID string) string {
	t.Helper()
	if err := os.MkdirAll(transcriptsFolder, 0o755); err != nil {
		t.Fatalf("create transcript root: %v", err)
	}
	store := NewConversationFileStore(historyRoot)
	conversation := transcriptTestConversation(nil)
	conversation.ConversationID = conversationID
	conversation.RootConversationID = conversationID
	conversation.AgentTranscriptsFolder = transcriptsFolder
	_, err := store.SaveConversationWithEntries(conversationID, conversation, []HistoryEntry{
		transcriptTestUserMessageEntry(t, 1, "request-1", "hello"),
		newAssistantTextEntry(1, "request-1", "hi", "", ""),
		newMetadataEntry(1, "request-1", "turn_completed", nil),
	})
	if err != nil {
		t.Fatalf("SaveConversationWithEntries() error = %v", err)
	}
	return filepath.Join(transcriptsFolder, conversationID, conversationID+".jsonl")
}

// waitHistoryMaintenanceDone 等 NewService 起的维护 goroutine 跑完:它会删掉根目录的
// 遗留 json(sentinel),收尾再删自己的锁文件。不等的话 t.TempDir 清理会与它赛跑。
func waitHistoryMaintenanceDone(t *testing.T, historyRoot, sentinel string) {
	t.Helper()
	lock := filepath.Join(historyRoot, ".history-maintenance.lock")
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		_, sentinelErr := os.Stat(sentinel)
		_, lockErr := os.Stat(lock)
		if os.IsNotExist(sentinelErr) && os.IsNotExist(lockErr) {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("history maintenance 未在 5s 内结束")
}
