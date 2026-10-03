package forwarder

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// 在「判定之后、写入之前」起一个实时写入,并确定性地等到它二选一:
// 锁正确时它卡在会话锁上(等待者变成 2 个);锁被提前释放时它会先写完,
// 随后被回填的旧快照覆盖。不依赖时间窗口,高负载下同样可靠。
func TestBackfillHoldsConversationLockThroughWrite(t *testing.T) {
	historyRoot := filepath.Join(t.TempDir(), "history")
	transcriptsFolder := filepath.Join(t.TempDir(), "agent-transcripts")
	path := seedBackfillConversation(t, historyRoot, transcriptsFolder, "conversation-1")
	simulateProcessRestart(transcriptsFolder)
	store := NewConversationFileStore(historyRoot)
	appendDone := make(chan error, 1)
	backfillBeforeWriteHook = func(conversationID string) {
		go func() {
			_, _, err := store.AppendEntries(conversationID, []HistoryEntry{
				transcriptTestUserMessageEntry(t, 2, "request-2", "second"),
			})
			appendDone <- err
		}()
		waitAppendBlockedOrDone(t, store.lockPath(conversationID), appendDone)
	}
	t.Cleanup(func() { backfillBeforeWriteHook = nil })

	runBackfill(t, historyRoot)
	if err := <-appendDone; err != nil {
		t.Fatalf("AppendEntries() error = %v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read transcript: %v", err)
	}
	if !strings.Contains(string(data), "second") {
		t.Fatalf("回填用旧快照覆盖了实时写入: %s", data)
	}
}

// 负载下的端到端检查:回填与一批会话的实时追加并发,最终每个 transcript 都带着新一轮。
// 注意它守的是「实时跳过 + 会话锁」的组合结果;单独的锁属性由上面的确定性测试守护。
func TestBackfillDoesNotLoseConcurrentLiveAppends(t *testing.T) {
	const conversations = 24
	historyRoot := filepath.Join(t.TempDir(), "history")
	transcriptsFolder := filepath.Join(t.TempDir(), "agent-transcripts")
	ids := make([]string, conversations)
	for index := range ids {
		ids[index] = fmt.Sprintf("conversation-%02d", index)
		seedBackfillConversation(t, historyRoot, transcriptsFolder, ids[index])
	}
	simulateProcessRestart(transcriptsFolder)

	var wait sync.WaitGroup
	wait.Add(1)
	go func() {
		defer wait.Done()
		runBackfill(t, historyRoot)
	}()
	store := NewConversationFileStore(historyRoot)
	for _, id := range ids {
		if _, _, err := store.AppendEntries(id, []HistoryEntry{
			transcriptTestUserMessageEntry(t, 2, "request-2", "second-"+id),
			newAssistantTextEntry(2, "request-2", "reply-"+id, "", ""),
		}); err != nil {
			t.Fatalf("AppendEntries(%s) error = %v", id, err)
		}
	}
	wait.Wait()

	for _, id := range ids {
		data, err := os.ReadFile(filepath.Join(transcriptsFolder, id, id+".jsonl"))
		if err != nil {
			t.Fatalf("read transcript %s: %v", id, err)
		}
		if !strings.Contains(string(data), "second-"+id) || !strings.Contains(string(data), "reply-"+id) {
			t.Fatalf("transcript %s 丢失了实时写入的新一轮: %s", id, data)
		}
	}
}

// waitAppendBlockedOrDone 等到并发写入「已写完」或「正卡在这把会话锁上」。
func waitAppendBlockedOrDone(t *testing.T, lockPath string, appendDone chan error) {
	t.Helper()
	const pollInterval = time.Millisecond
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		select {
		case err := <-appendDone:
			appendDone <- err
			return
		default:
		}
		if conversationLockWaiters(lockPath) >= 2 {
			return
		}
		time.Sleep(pollInterval)
	}
	t.Fatal("并发写入既没写完也没卡在会话锁上")
}

func conversationLockWaiters(lockPath string) int {
	conversationProcessLocksMu.Lock()
	defer conversationProcessLocksMu.Unlock()
	if lock := conversationProcessLocks[filepath.Clean(lockPath)]; lock != nil {
		return lock.refs
	}
	return 0
}
