package pricing

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// maxBundledCommunityBytes 防止误把 3 MiB 的原表整份嵌进二进制。
const maxBundledCommunityBytes = 1 << 20

func TestBundledCommunitySubsetIsUsableAndSmall(t *testing.T) {
	if len(bundledCommunityJSON) > maxBundledCommunityBytes {
		t.Fatalf("bundled subset = %d bytes, cap %d", len(bundledCommunityJSON), maxBundledCommunityBytes)
	}
	table, err := bundledCommunityTable()
	if err != nil {
		t.Fatal(err)
	}
	if table.Len() < MinCommunityEntries || table.SourceURL != CommunityTableURL {
		t.Fatalf("bundled table entries=%d source=%q", table.Len(), table.SourceURL)
	}
	again, err := bundledCommunityTable()
	if err != nil || again != table {
		t.Fatal("bundled table must be parsed once and reused")
	}
	for _, probe := range []struct{ provider, model string }{
		{"anthropic", "claude-opus-5-5"}, {"openai", "gpt-6-sol"},
	} {
		if _, found := table.Lookup(probe.provider, probe.model); !found {
			t.Errorf("bundled subset is missing %s/%s", probe.provider, probe.model)
		}
	}
}

func TestBundledCommunityNoticeCarriesMITCopyright(t *testing.T) {
	notice, err := os.ReadFile(filepath.Join("community", "NOTICE"))
	if err != nil {
		t.Fatal(err)
	}
	for _, phrase := range []string{"MIT License", "Copyright (c) 2023 Berri AI", "Permission is hereby granted",
		"BerriAI/litellm", `"enterprise/"`} {
		if !strings.Contains(string(notice), phrase) {
			t.Errorf("NOTICE is missing %q", phrase)
		}
	}
}
