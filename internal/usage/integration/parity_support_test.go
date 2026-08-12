package integration_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"testing"
	"time"

	"cursor/internal/usage"
	"cursor/internal/usage/collector"
	claudecollector "cursor/internal/usage/collector/claude"
	codexcollector "cursor/internal/usage/collector/codex"
)

func scanCorpus(t *testing.T, corpus frozenCorpus) []usage.IngestBatch {
	t.Helper()
	settings := usage.DefaultSettings()
	settings.Sources.ClaudeCode.Roots = corpus.ClaudeRoots
	settings.Sources.Codex.Roots = corpus.CodexRoots
	t.Setenv("CODEX_HOME", filepath.Join(corpus.Root, "empty-codex-home"))
	claude := claudecollector.New(claudecollector.Options{
		HomeDir: filepath.Join(corpus.Root, "empty-home"), Env: map[string]string{},
		DesktopDataDirs: []string{}, Now: func() time.Time { return time.Unix(0, 0).UTC() },
	})
	codex := codexcollector.New()
	return scanCollectors(t, settings, claude, codex)
}

func scanCollectors(t *testing.T, settings usage.Settings, sources ...collector.Collector) []usage.IngestBatch {
	t.Helper()
	var batches []usage.IngestBatch
	for _, source := range sources {
		candidates, err := source.Discover(context.Background(), settings)
		if err != nil {
			t.Fatal(err)
		}
		for _, candidate := range candidates {
			batch, _, err := source.Scan(context.Background(), candidate, usage.CollectorCheckpoint{})
			if err != nil {
				t.Fatal(err)
			}
			batches = append(batches, batch)
		}
	}
	return batches
}

func materializeFrozenCorpus(t *testing.T) frozenCorpus {
	t.Helper()
	manifest := loadManifest(t)
	root := t.TempDir()
	for _, file := range manifest.Files {
		content, err := os.ReadFile(filepath.Join(testdataRoot(t), file.Source))
		if err != nil {
			t.Fatal(err)
		}
		if sha256Hex(content) != file.SHA256 {
			t.Fatalf("fixture changed: %s", file.Source)
		}
		target := filepath.Join(root, file.Target)
		if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(target, content, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return frozenCorpus{Root: root, ClaudeRoots: topologyPaths(root, manifest.Topology.ClaudeRoots), CodexRoots: topologyPaths(root, manifest.Topology.CodexRoots), Manifest: manifest}
}

func loadManifest(t *testing.T) fixtureManifest {
	t.Helper()
	var manifest fixtureManifest
	readJSON(t, filepath.Join(testdataRoot(t), "manifest.json"), &manifest)
	return manifest
}

func loadReference(t *testing.T) sessionReference {
	t.Helper()
	var reference sessionReference
	readJSON(t, filepath.Join(testdataRoot(t), "reference", "session_ids.json"), &reference)
	if reference.SchemaVersion != 1 || reference.IDFormat != "vibe-usage-session-hash-sha256-16" {
		t.Fatal("unsupported vibe-usage session reference")
	}
	if !reflect.DeepEqual(reference.Topology, loadManifest(t).Topology) {
		t.Fatal("reference topology is not the frozen fixture topology")
	}
	return reference
}

func topologyPaths(root string, values []string) []string {
	paths := make([]string, 0, len(values))
	for _, value := range values {
		paths = append(paths, filepath.Join(root, filepath.FromSlash(value)))
	}
	return paths
}

func repositoryRoot(t *testing.T) string {
	t.Helper()
	root, err := filepath.Abs(filepath.Join("..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	return root
}

func vibeUsageRepository(t *testing.T) string {
	t.Helper()
	configured := os.Getenv("VIBE_USAGE_REPO")
	if configured == "" {
		t.Skip("set VIBE_USAGE_REPO to run the external vibe-usage parity generator")
		return ""
	}
	if info, err := os.Stat(configured); err != nil || !info.IsDir() {
		t.Fatalf("VIBE_USAGE_REPO %q is not a directory: %v", configured, err)
	}
	return configured
}

func readJSON(t *testing.T, path string, target any) {
	t.Helper()
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(content, target); err != nil {
		t.Fatal(err)
	}
}

func testdataRoot(t *testing.T) string {
	t.Helper()
	return filepath.Join("..", "testdata")
}

func sessionHashes(batches []usage.IngestBatch) map[string][]string {
	result := map[string][]string{}
	for _, batch := range batches {
		for _, session := range batch.Sessions {
			result[session.SourceID] = append(result[session.SourceID], vibeSessionHash(session.NativeID))
		}
	}
	return normalizeSessionHashes(result)
}

func normalizeSessionHashes(input map[string][]string) map[string][]string {
	result := make(map[string][]string, len(input))
	for source, values := range input {
		result[source] = append([]string(nil), values...)
		sort.Strings(result[source])
	}
	return result
}

func vibeSessionHash(nativeID string) string {
	sum := sha256.Sum256([]byte(nativeID))
	return hex.EncodeToString(sum[:])[:16]
}

func sessionsByNativeID(batches []usage.IngestBatch) map[string]usage.Session {
	result := map[string]usage.Session{}
	for _, batch := range batches {
		for _, session := range batch.Sessions {
			result[session.NativeID] = session
		}
	}
	return result
}

func assertSessionKeys(t *testing.T, sessions map[string]usage.Session, keys ...string) {
	t.Helper()
	for _, key := range keys {
		if _, found := sessions[key]; !found {
			t.Fatalf("missing session %q", key)
		}
	}
}

func sessionRequestCount(batches []usage.IngestBatch, nativeSessionID string) int {
	id := usage.CanonicalSessionID(usage.SourceCodex, nativeSessionID)
	count := 0
	for _, batch := range batches {
		for _, request := range batch.Requests {
			if request.SessionID == id {
				count++
			}
		}
	}
	return count
}

func totalTokens(tokens usage.TokenUsage) int64 {
	values := []*int64{tokens.InputNonCached, tokens.InputCacheRead, tokens.InputCacheWrite,
		tokens.InputCacheWrite5m, tokens.InputCacheWrite1h, tokens.InputCacheWriteUnknown,
		tokens.OutputNonReasoning, tokens.OutputReasoning}
	var total int64
	for _, value := range values {
		if value != nil {
			total += *value
		}
	}
	return total
}

func sha256Hex(content []byte) string {
	sum := sha256.Sum256(content)
	return hex.EncodeToString(sum[:])
}
