package otel

import (
	"encoding/base64"
	"testing"

	"cursor/internal/usage/overlay"
)

func TestDeriveSourceTokensIsStableDistinctAndVersioned(t *testing.T) {
	raw := make([]byte, localTokenBytes)
	for index := range raw {
		raw[index] = byte(index)
	}
	master := base64.RawURLEncoding.EncodeToString(raw)
	first, err := DeriveSourceTokens(master)
	if err != nil {
		t.Fatal(err)
	}
	second, err := DeriveSourceTokens(master)
	if err != nil {
		t.Fatal(err)
	}
	if first[overlay.Claude] != second[overlay.Claude] || first[overlay.Codex] != second[overlay.Codex] {
		t.Fatalf("source tokens are unstable: %#v / %#v", first, second)
	}
	if first[overlay.Claude] == first[overlay.Codex] || len(first[overlay.Claude]) != 43 || len(first[overlay.Codex]) != 43 {
		t.Fatalf("source tokens are not distinct 32-byte rawurl values: %#v", first)
	}
	if first[overlay.Claude] != "GwQPHFyovAQN_goXjfY_3eHS2lnVS6IZtnHoCe4XVHc" ||
		first[overlay.Codex] != "3CdRmJ5anpO5lh-ZbMCRbsXd-SU5Tu9aD_kIJ7lfyo4" {
		t.Fatalf("versioned source token vector changed: %#v", first)
	}
}

func TestDeriveSourceTokensRejectsInvalidMaster(t *testing.T) {
	for _, master := range []string{
		"", "not-base64!", base64.RawURLEncoding.EncodeToString(make([]byte, 31)),
		"AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAB",
	} {
		if _, err := DeriveSourceTokens(master); err == nil {
			t.Fatalf("invalid master token accepted: %q", master)
		}
	}
}
