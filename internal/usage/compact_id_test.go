package usage

import (
	"strings"
	"testing"
)

func TestCompactIDFoldsDigestsIntoStableDecimals(t *testing.T) {
	digest := "sha256:ffffffffffffffff" + strings.Repeat("0", 48)
	if got := CompactID(digest); got != "9223372036854775807" {
		t.Fatalf("largest digest = %q, want the largest int64", got)
	}
	if got := CompactID("sha256:0000000000000003" + strings.Repeat("f", 48)); got != "1" {
		t.Fatalf("small digest = %q, want 1", got)
	}
	session := CanonicalSessionID(SourceClaude, "native")
	compact := CompactID(session)
	if compact == session || len(compact) > 19 {
		t.Fatalf("session id stayed %q", compact)
	}
	if CompactID(compact) != compact {
		t.Fatalf("compaction of %q is not idempotent", compact)
	}
}

// 库里的编号列是 INTEGER 亲和性:数字样的原始编号若原样写入,读回来就不是它自己了。
func TestCompactIDHashesOnlyNumberLikeRawIDs(t *testing.T) {
	for _, id := range []string{"", "req_011Ce4EG1MfzrtQYPTpgCTBC", "00ab1801-3852-49da-be16-c7c9694cae66",
		"request-1", "42", "-7", "9223372036854775807", "msg_1\x00req_1", "\x0012"} {
		if got := CompactID(id); got != id {
			t.Fatalf("raw id %q became %q", id, got)
		}
	}
	for _, id := range []string{"007", "1e5", "+5", " 5", "5 ", "1.0", ".5", "-0", "9223372036854775808", "12\x00b", "1e5\x00"} {
		got := CompactID(id)
		if got == id || CompactID(got) != got {
			t.Fatalf("number-like id %q became %q, want a stable fingerprint", id, got)
		}
	}
	if CompactID("007") == CompactID("7") {
		t.Fatal("distinct raw ids collapsed into one")
	}
}

func TestCompactIDKeepsMalformedDigestsReadable(t *testing.T) {
	for _, id := range []string{"sha256:short", "sha256:" + strings.Repeat("z", 64), "sha256:" + strings.Repeat("A", 64)} {
		if got := CompactID(id); got != id {
			t.Fatalf("malformed digest %q became %q", id, got)
		}
	}
}
