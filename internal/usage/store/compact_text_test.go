package store

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"testing"
)

func TestPackedTextRoundTrips(t *testing.T) {
	long := `{"metricsVersion":4,"bucket":{"Source":"claude-code","Version":"v3"},"kpis":{"sessions":1}}`
	for name, text := range map[string]string{
		"empty": "", "short": "{}", "opaque cursor": "old", "json": long,
		"repeated": strings.Repeat(long, 50), "starts with the marker": "\x01plain",
		"unicode": "项目/会话\x00\xff",
	} {
		stored := packText(text)
		got, err := unpackText(stored)
		if err != nil || got != text {
			t.Errorf("%s: got %q, err %v", name, got, err)
		}
	}
	if stored := packText(long); len(stored) > len(long)/3 {
		t.Errorf("packed %d bytes into %d, want at most a third", len(long), len(stored))
	}
}

// 没有标记的内容就是原文:转换或手工写入的 JSON 不必先压缩。
func TestUnpackTextAcceptsPlainText(t *testing.T) {
	got, err := unpackText([]byte(`{"version":2}`))
	if err != nil || got != `{"version":2}` {
		t.Fatalf("got %q, err %v", got, err)
	}
}

func TestUnpackTextReportsDamage(t *testing.T) {
	stored := packText(strings.Repeat(`{"requests":1}`, 40))
	if _, err := unpackText(stored[:len(stored)-3]); err == nil {
		t.Fatal("truncated text decoded without an error")
	}
}

// 字典参与解码,改一个字节就读不回已落盘的行。
func TestPackedTextDictionaryIsFrozen(t *testing.T) {
	const want = "050ef8dc0c81eb18"
	sum := sha256.Sum256([]byte(packedTextDictionary))
	if got := hex.EncodeToString(sum[:8]); got != want {
		t.Fatalf("dictionary checksum = %s, want %s: add a new marker instead of editing it", got, want)
	}
}
