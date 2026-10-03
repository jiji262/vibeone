package forwarder

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
)

// benchConversationEntries 造出一个「真机量级」的会话：默认 1 MB 左右的 context，
// 与 ~/.vibeone/history 上活跃子代理会话的中位数同数量级。
func benchConversationEntries(count int, payloadBytes int) []HistoryEntry {
	filler := strings.Repeat("x", payloadBytes)
	entries := make([]HistoryEntry, 0, count)
	for index := 0; index < count; index++ {
		payload, _ := json.Marshal(map[string]string{
			"type": "assistant_text",
			"text": fmt.Sprintf("%d-%s", index, filler),
		})
		entries = append(entries, HistoryEntry{
			Seq:            int64(index + 1),
			TurnSeq:        1,
			RequestID:      "bench-request",
			IdempotencyKey: fmt.Sprintf("bench-key-%d", index),
			Role:           "assistant",
			Kind:           "assistant_text",
			Payload:        json.RawMessage(payload),
			CreatedAt:      time.Unix(1700000000, 0).UTC(),
		})
	}
	return entries
}

func benchSeedConversation(b *testing.B, entryCount int, payloadBytes int) (*ConversationFileStore, string) {
	b.Helper()
	store := NewConversationFileStore(b.TempDir())
	conversationID := "bench-conversation"
	if _, _, err := store.AppendEntries(conversationID, benchConversationEntries(entryCount, payloadBytes)); err != nil {
		b.Fatalf("seed conversation: %v", err)
	}
	info, err := os.Stat(store.contextPath(conversationID))
	if err != nil {
		b.Fatalf("stat context: %v", err)
	}
	b.Logf("context.json size = %.2f MB", float64(info.Size())/(1024*1024))
	return store, conversationID
}

// BenchmarkAppendEntryToLargeConversation 度量「往一个已有 1 MB context 的会话
// 追加一条事件」的真实成本——这是 BidiAppend 的热路径，真机上 ~150 个并发子代理
// 每秒重复上百次。
func BenchmarkAppendEntryToLargeConversation(b *testing.B) {
	store, conversationID := benchSeedConversation(b, 900, 1100)
	appended := benchConversationEntries(1, 1100)
	b.ReportAllocs()
	b.ResetTimer()
	for index := 0; index < b.N; index++ {
		entry := appended[0]
		entry.Seq = 0
		entry.IdempotencyKey = fmt.Sprintf("bench-append-%d", index)
		if _, _, err := store.AppendEntries(conversationID, []HistoryEntry{entry}); err != nil {
			b.Fatalf("append: %v", err)
		}
	}
}

// BenchmarkConcurrentConversationAppends 复现真机形态：Cursor 的 plan 模式会同时
// 开上百个子代理会话，每个都在自己的 conversation 上持续 append。一个 op = 一轮
// 「所有会话各追加一条」，ns/op 即这一轮的墙钟。
func BenchmarkConcurrentConversationAppends(b *testing.B) {
	const conversations = 48
	store := NewConversationFileStore(b.TempDir())
	ids := make([]string, 0, conversations)
	seed := benchConversationEntries(350, 1100)
	for index := 0; index < conversations; index++ {
		conversationID := fmt.Sprintf("bench-conversation-%d", index)
		ids = append(ids, conversationID)
		if _, _, err := store.AppendEntries(conversationID, seed); err != nil {
			b.Fatalf("seed %s: %v", conversationID, err)
		}
	}
	b.ReportAllocs()
	b.ResetTimer()
	for round := 0; round < b.N; round++ {
		var wg sync.WaitGroup
		errs := make([]error, len(ids))
		for index, conversationID := range ids {
			wg.Add(1)
			go func(index int, conversationID string) {
				defer wg.Done()
				entry := benchConversationEntries(1, 1100)[0]
				entry.Seq = 0
				entry.IdempotencyKey = fmt.Sprintf("bench-%s-%d", conversationID, round)
				_, _, errs[index] = store.AppendEntries(conversationID, []HistoryEntry{entry})
			}(index, conversationID)
		}
		wg.Wait()
		for _, err := range errs {
			if err != nil {
				b.Fatalf("concurrent append: %v", err)
			}
		}
	}
}

// BenchmarkLoadLargeConversation 度量读路径（provider 每轮编译 prompt 前都要读一次）。
func BenchmarkLoadLargeConversation(b *testing.B) {
	store, conversationID := benchSeedConversation(b, 900, 1100)
	b.ReportAllocs()
	b.ResetTimer()
	for index := 0; index < b.N; index++ {
		conversation, err := store.LoadConversation(conversationID)
		if err != nil {
			b.Fatalf("load: %v", err)
		}
		if conversation == nil || len(conversation.Entries) == 0 {
			b.Fatalf("unexpected empty conversation")
		}
	}
}
