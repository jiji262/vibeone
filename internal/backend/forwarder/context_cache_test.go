package forwarder

import (
	"encoding/json"
	"os"
	"testing"
	"time"
)

func contextCacheEntry(seq int64, text string) HistoryEntry {
	payload, _ := json.Marshal(map[string]string{"type": "assistant_text", "text": text})
	return HistoryEntry{
		Seq:       seq,
		TurnSeq:   1,
		RequestID: "request-1",
		Role:      "assistant",
		Kind:      "assistant_text",
		Payload:   json.RawMessage(payload),
		CreatedAt: time.Unix(1700000000, 0).UTC(),
	}
}

// 缓存命中不能改变 append 的语义：读回来的历史必须与磁盘一致。
func TestConversationContextCacheKeepsAppendConsistent(t *testing.T) {
	store := NewConversationFileStore(t.TempDir())
	conversationID := "conversation-1"
	for index := 1; index <= 5; index++ {
		if _, _, err := store.AppendEntries(conversationID, []HistoryEntry{contextCacheEntry(0, "text")}); err != nil {
			t.Fatalf("append %d: %v", index, err)
		}
	}
	conversation, err := store.LoadConversation(conversationID)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if conversation == nil || len(conversation.Entries) != 5 {
		t.Fatalf("expected 5 entries, got %v", conversation)
	}

	// 绕过缓存直接读盘，确认落盘内容与缓存视图一致。
	fresh := NewConversationFileStore(store.HistoryDir())
	onDisk, err := fresh.LoadConversation(conversationID)
	if err != nil {
		t.Fatalf("reload: %v", err)
	}
	if onDisk == nil || len(onDisk.Entries) != 5 {
		t.Fatalf("expected 5 persisted entries, got %v", onDisk)
	}
}

// 外部写者改写 context.json 后，缓存必须失效——否则会一直返回旧历史。
func TestConversationContextCacheInvalidatesOnExternalWrite(t *testing.T) {
	store := NewConversationFileStore(t.TempDir())
	conversationID := "conversation-1"
	if _, _, err := store.AppendEntries(conversationID, []HistoryEntry{contextCacheEntry(0, "first")}); err != nil {
		t.Fatalf("append: %v", err)
	}
	if _, err := store.LoadConversation(conversationID); err != nil {
		t.Fatalf("warm cache: %v", err)
	}

	replacement := conversationContextFile{
		SchemaVersion:  conversationSchemaVersion,
		ConversationID: conversationID,
		Version:        2,
		UpdatedAt:      time.Now().UTC(),
		Items:          []HistoryEntry{contextCacheEntry(1, "first"), contextCacheEntry(2, "external")},
	}
	body, err := json.Marshal(replacement)
	if err != nil {
		t.Fatalf("marshal replacement: %v", err)
	}
	// 直接覆盖写：size 与 mtime 都会变，指纹必然对不上。
	if err := os.WriteFile(store.contextPath(conversationID), body, 0o644); err != nil {
		t.Fatalf("external write: %v", err)
	}

	conversation, err := store.LoadConversation(conversationID)
	if err != nil {
		t.Fatalf("load after external write: %v", err)
	}
	if conversation == nil || len(conversation.Entries) != 2 {
		t.Fatalf("expected external history to win, got %v", conversation)
	}
}

// 返回给调用方的切片被改动，不能污染缓存里的权威副本。
func TestConversationContextCacheReturnsIsolatedCopies(t *testing.T) {
	store := NewConversationFileStore(t.TempDir())
	conversationID := "conversation-1"
	if _, _, err := store.AppendEntries(conversationID, []HistoryEntry{contextCacheEntry(0, "original")}); err != nil {
		t.Fatalf("append: %v", err)
	}
	first, err := store.LoadConversation(conversationID)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	first.Entries[0].Kind = "mutated"

	second, err := store.LoadConversation(conversationID)
	if err != nil {
		t.Fatalf("reload: %v", err)
	}
	if second.Entries[0].Kind != "assistant_text" {
		t.Fatalf("cache was polluted by caller mutation: %q", second.Entries[0].Kind)
	}
}

func TestConversationContextCacheEvictsByBytes(t *testing.T) {
	cache := newConversationContextCache()
	cache.maxBytes = 100
	cache.Put("a", contextFileStamp{size: 1}, []HistoryEntry{contextCacheEntry(1, "a")}, 60)
	cache.Put("b", contextFileStamp{size: 2}, []HistoryEntry{contextCacheEntry(1, "b")}, 60)
	if _, ok := cache.Get("a", contextFileStamp{size: 1}); ok {
		t.Fatalf("expected oldest entry to be evicted")
	}
	if _, ok := cache.Get("b", contextFileStamp{size: 2}); !ok {
		t.Fatalf("expected newest entry to survive")
	}
	if cache.bytes != 60 {
		t.Fatalf("byte accounting drifted: %d", cache.bytes)
	}
}

func TestConversationContextCacheStampMismatchMisses(t *testing.T) {
	cache := newConversationContextCache()
	stamp := contextFileStamp{size: 10, modTimeUnixNano: 20}
	cache.Put("a", stamp, []HistoryEntry{contextCacheEntry(1, "a")}, 10)
	if _, ok := cache.Get("a", contextFileStamp{size: 10, modTimeUnixNano: 21}); ok {
		t.Fatalf("expected stamp mismatch to miss")
	}
	if _, ok := cache.Get("a", stamp); !ok {
		t.Fatalf("expected matching stamp to hit")
	}
}
