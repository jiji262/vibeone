package license

import (
	"testing"
	"time"
)

func TestParseKeyAcceptsRealKeyInAnyForm(t *testing.T) {
	// 该激活码由 License Hub 的 CursorHub 产品实际签发，用于锁定校验位算法。
	const issued = "CRHB-CAH9-F015-CB1G-8XQ9"
	cases := []string{
		issued,
		"crhb-cah9-f015-cb1g-8xq9",
		"CRHBCAH9F015CB1G8XQ9",
		"  CRHB-CAH9-F015-CB1G-8XQ9  ",
	}
	for _, input := range cases {
		got, err := ParseKey(input)
		if err != nil {
			t.Fatalf("ParseKey(%q) 返回错误: %v", input, err)
		}
		if want := "CRHBCAH9F015CB1G8XQ9"; got != want {
			t.Fatalf("ParseKey(%q) = %q, want %q", input, got, want)
		}
	}
}

func TestParseKeyRejectsBadInput(t *testing.T) {
	cases := map[string]string{
		"校验位错误":  "CRHB-CAH9-F015-CB1G-8XQ8",
		"前缀不符":   "DYDL-CAH9-F015-CB1G-8XQ9",
		"长度不足":   "CRHB-CAH9-F015-CB1G",
		"含非法字符U": "CRHB-CAH9-F015-CB1G-8XU9",
		"空串":     "",
	}
	for name, input := range cases {
		if _, err := ParseKey(input); err == nil {
			t.Fatalf("%s: ParseKey(%q) 期望失败但通过了", name, input)
		}
	}
}

func TestNormalizeKeyFixesAmbiguousCharsInBodyOnly(t *testing.T) {
	// Crockford 规则把 I/L 视作 1、O 视作 0，但只作用于主体，前缀不能被改写。
	got := NormalizeKey("crhb-caho-flis-cb1g-8xq9")
	if want := "CRHBCAH0F11SCB1G8XQ9"; got != want {
		t.Fatalf("NormalizeKey = %q, want %q", got, want)
	}
}

func TestFormatKeyRoundTrip(t *testing.T) {
	normalized, err := ParseKey("CRHB-CAH9-F015-CB1G-8XQ9")
	if err != nil {
		t.Fatalf("ParseKey 失败: %v", err)
	}
	if got, want := FormatKey(normalized), "CRHB-CAH9-F015-CB1G-8XQ9"; got != want {
		t.Fatalf("FormatKey = %q, want %q", got, want)
	}
}

func TestBumpObservedIsMonotonicAndCapped(t *testing.T) {
	const expiresAt int64 = 1_000
	// 正常推进
	if got := bumpObserved(100, 500, expiresAt); got != 500 {
		t.Fatalf("bumpObserved 正常推进 = %d, want 500", got)
	}
	// 时钟回拨不应让高水位下降
	if got := bumpObserved(500, 200, expiresAt); got != 500 {
		t.Fatalf("bumpObserved 回拨 = %d, want 500", got)
	}
	// 时钟被调到很远的未来时以到期时刻封顶，避免把用户永久锁死
	if got := bumpObserved(500, 9_999_999, expiresAt); got != expiresAt {
		t.Fatalf("bumpObserved 封顶 = %d, want %d", got, expiresAt)
	}
}

func TestEffectiveNowResistsClockRollback(t *testing.T) {
	future := time.Now().Add(48 * time.Hour).UnixMilli()
	stored := &storedLicense{MaxObservedTime: future}
	if got := effectiveNow(stored, 0); got < future {
		t.Fatalf("effectiveNow = %d, 应不小于高水位 %d", got, future)
	}
}

func TestMaskKeyHidesMiddle(t *testing.T) {
	got := maskKey("CRHBCAH9F015CB1G8XQ9")
	if want := "CRHB-••••-8XQ9"; got != want {
		t.Fatalf("maskKey = %q, want %q", got, want)
	}
}
