package main

import (
	"strings"
	"testing"
)

func TestValidateFixtureManifestRejectsDuplicateMaterializedTargets(t *testing.T) {
	item := manifest{
		SchemaVersion: 1, Fixture: "frozen", Topology: fixtureTopology{ClaudeRoots: []string{"claude"}, CodexRoots: []string{"codex"}},
		Files: []manifestFile{
			{Source: "claude/one.jsonl", Target: "claude/fixture.jsonl", SHA256: strings.Repeat("a", 64)},
			{Source: "claude/two.jsonl", Target: "claude/fixture.jsonl", SHA256: strings.Repeat("b", 64)},
		},
	}
	if err := validateFixtureManifest(item); err == nil {
		t.Fatal("fixture manifest accepted duplicate target topology")
	}
}
