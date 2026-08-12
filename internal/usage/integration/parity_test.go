package integration_test

import (
	"crypto/sha256"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"cursor/internal/usage"
)

type fixtureTopology struct {
	ClaudeRoots []string `json:"claudeRoots"`
	CodexRoots  []string `json:"codexRoots"`
}

type fixtureManifest struct {
	SchemaVersion int             `json:"schemaVersion"`
	Fixture       string          `json:"fixture"`
	Topology      fixtureTopology `json:"topology"`
	Files         []fixtureFile   `json:"files"`
}

type fixtureFile struct {
	Source string `json:"source"`
	Target string `json:"target"`
	SHA256 string `json:"sha256"`
}

type sessionReference struct {
	SchemaVersion int                 `json:"schemaVersion"`
	IDFormat      string              `json:"idFormat"`
	Topology      fixtureTopology     `json:"topology"`
	Sessions      map[string][]string `json:"sessions"`
}

type frozenCorpus struct {
	Root        string
	ClaudeRoots []string
	CodexRoots  []string
	Manifest    fixtureManifest
}

func TestFrozenSnapshotSessionParity(t *testing.T) {
	corpus := materializeFrozenCorpus(t)
	reference := loadReference(t)
	batches := scanCorpus(t, corpus)
	got := sessionHashes(batches)
	want := normalizeSessionHashes(reference.Sessions)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("frozen session parity mismatch: got %v want %v", got, want)
	}
}

func TestFrozenSnapshotRetainsDuplicateForkAndSubagentSemantics(t *testing.T) {
	batches := scanCorpus(t, materializeFrozenCorpus(t))
	sessions := sessionsByNativeID(batches)
	assertSessionKeys(t, sessions, "session-low", "session-high", "fork-session", "subagent-session")
	if sessions["fork-session"].ParentID != usage.CanonicalSessionID(usage.SourceCodex, "parent-session") {
		t.Fatal("fork parent edge was not retained")
	}
	if sessions["subagent-session"].ParentID != usage.CanonicalSessionID(usage.SourceCodex, "parent-session") {
		t.Fatal("subagent parent edge was not retained")
	}
	if totalTokens(sessions["session-low"].TokenUsage) != 0 || totalTokens(sessions["session-high"].TokenUsage) == 0 {
		t.Fatal("Claude duplicate UUID did not keep exactly one winning usage record")
	}
	if sessionRequestCount(batches, "fork-session") != 1 || sessionRequestCount(batches, "subagent-session") != 1 {
		t.Fatal("fork or subagent requests are missing")
	}
}

func TestFrozenReferenceIsRegeneratedFromTopology(t *testing.T) {
	workspace := repositoryRoot(t)
	vibeRepo := vibeUsageRepository(t)
	output := t.TempDir()
	manifestPath := filepath.Join(workspace, "internal", "usage", "testdata", "manifest.json")
	referencePath := filepath.Join(output, "session_ids.json")
	command := exec.Command("go", "run", "./scripts/usagefixture",
		"--source", filepath.Join(workspace, "internal", "usage", "testdata"),
		"--fixture-manifest", manifestPath, "--manifest", filepath.Join(output, "manifest.json"), "--reference", referencePath)
	command.Dir = workspace
	command.Env = append(os.Environ(), "VIBE_USAGE_REPO="+vibeRepo)
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("regenerate frozen reference: %v: %s", err, output)
	}
	var got sessionReference
	readJSON(t, referencePath, &got)
	if want := loadReference(t); !reflect.DeepEqual(got, want) {
		t.Fatal("generated vibe-usage reference differs from frozen reference")
	}
	var generated fixtureManifest
	readJSON(t, filepath.Join(output, "manifest.json"), &generated)
	if !reflect.DeepEqual(generated.Topology, loadManifest(t).Topology) {
		t.Fatal("generator did not round-trip manifest target topology")
	}
	if !reflect.DeepEqual(generated.Files, loadManifest(t).Files) {
		t.Fatal("generator did not round-trip manifest target paths and hashes")
	}
}

func TestFrozenManifestContainsHashesOnly(t *testing.T) {
	manifest := loadManifest(t)
	if manifest.SchemaVersion != 1 || manifest.Fixture == "" || len(manifest.Files) == 0 {
		t.Fatal("invalid frozen fixture manifest")
	}
	for _, file := range manifest.Files {
		if strings.Contains(file.Source, "sensitive") || len(file.SHA256) != sha256.Size*2 {
			t.Fatalf("manifest has a non-frozen or unsafe fixture entry %q", file.Source)
		}
		content, err := os.ReadFile(filepath.Join(testdataRoot(t), file.Source))
		if err != nil || sha256Hex(content) != file.SHA256 {
			t.Fatalf("fixture hash mismatch for %s", file.Source)
		}
	}
}
