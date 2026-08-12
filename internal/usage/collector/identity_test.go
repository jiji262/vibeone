package collector

import (
	"strings"
	"testing"
	"time"

	"cursor/internal/usage"
)

func TestCandidateIdentityDependsOnlyOnSourceAndNativeID(t *testing.T) {
	identity, err := NewCandidateIdentity(usage.SourceClaude, "session-1")
	if err != nil {
		t.Fatal(err)
	}
	before := Candidate{Path: "/old/session.jsonl", Size: 10, ModifiedAt: time.Unix(1, 0), Identity: identity}
	after := Candidate{Path: "/moved/session.jsonl", Size: 20, ModifiedAt: time.Unix(2, 0), Identity: identity}
	if before.Identity != after.Identity || string(identity) != usage.CanonicalSessionID(usage.SourceClaude, "session-1") {
		t.Fatalf("candidate identity changed with file metadata: %q / %q", before.Identity, after.Identity)
	}
}

func TestParseCandidateIdentityRejectsNonCanonicalValue(t *testing.T) {
	if _, err := ParseCandidateIdentity("session-1"); err == nil {
		t.Fatal("plain or file-derived values must not satisfy canonical identity contract")
	}
	identity, err := NewCandidateIdentity(usage.SourceCodex, "session-1")
	if err != nil {
		t.Fatal(err)
	}
	if parsed, err := ParseCandidateIdentity(string(identity)); err != nil || parsed != identity {
		t.Fatalf("parse canonical identity = %q, %v", parsed, err)
	}
}

func TestCandidateIdentityRejectsEmptyNativeAndEquivalentEncoding(t *testing.T) {
	if _, err := NewCandidateIdentity("", "session-1"); err == nil {
		t.Fatal("empty source must be rejected")
	}
	if _, err := NewCandidateIdentity(usage.SourceCodex, " "); err == nil {
		t.Fatal("blank native ID must be rejected")
	}
	identity, err := NewCandidateIdentity(usage.SourceCodex, "session-1")
	if err != nil {
		t.Fatal(err)
	}
	upper := "sha256:" + strings.ToUpper(strings.TrimPrefix(string(identity), "sha256:"))
	if _, err := ParseCandidateIdentity(upper); err == nil {
		t.Fatal("equivalent uppercase encoding must not bypass tombstone equality")
	}
}
