package runtime

import "testing"

// 渠道与能力表都没给值时的兜底：Cursor 路径的渠道解析与界面「自动」展示共用这两个常量，数值不得漂移。
func TestChannelTokenDefaultsUnchanged(t *testing.T) {
	if DefaultContextWindowTokens != 200_000 {
		t.Fatalf("DefaultContextWindowTokens = %d, want 200000", DefaultContextWindowTokens)
	}
	if DefaultMaxOutputTokens != 65_536 {
		t.Fatalf("DefaultMaxOutputTokens = %d, want 65536", DefaultMaxOutputTokens)
	}
}
