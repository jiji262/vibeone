package claude

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"cursor/internal/usage"
	usagecollector "cursor/internal/usage/collector"
)

func TestDiscoverIncludesConfiguredProfilesDesktopAndCustomRoots(t *testing.T) {
	home := t.TempDir()
	configured := filepath.Join(home, "configured")
	profile := filepath.Join(home, ".claude-work")
	desktop := filepath.Join(home, "desktop")
	cowork := filepath.Join(desktop, "local-agent-mode-sessions", "account", "org", "session", ".claude")
	custom := filepath.Join(home, "custom")
	for index, root := range []string{filepath.Join(home, ".claude"), configured, profile, cowork, custom} {
		writeJSONL(t, filepath.Join(root, "projects", "project", sessionName(index)), validUserLine)
	}
	collector := New(Options{
		HomeDir:         home,
		Env:             map[string]string{"CLAUDE_CONFIG_DIR": configured},
		DesktopDataDirs: []string{desktop},
	})
	settings := usage.DefaultSettings()
	settings.Sources.ClaudeCode.Roots = []string{custom}

	candidates, err := collector.Discover(context.Background(), settings)
	if err != nil {
		t.Fatal(err)
	}
	if len(candidates) != 5 {
		t.Fatalf("candidate count = %d, want 5: %#v", len(candidates), candidates)
	}
}

func TestDiscoverPrefersLargerTranscriptOverSmallerProject(t *testing.T) {
	base := t.TempDir()
	roots := make([]string, 2)
	for index := range roots {
		roots[index] = filepath.Join(base, sessionName(index))
	}
	projectSmall := filepath.Join(roots[0], "projects", "p", "same.jsonl")
	transcriptLarge := filepath.Join(roots[1], "transcripts", "same.jsonl")
	writeJSONL(t, projectSmall, validUserLine)
	writeJSONL(t, transcriptLarge, validUserLine, validAssistantLine)
	setMtime(t, projectSmall, 2)
	setMtime(t, transcriptLarge, 1)

	instance, candidates := discoverInstance(t, roots)
	candidates = prepareDiscoveredCandidates(t, instance, candidates)
	if len(candidates) != 1 || candidates[0].Path != transcriptLarge {
		t.Fatalf("selected = %#v, want larger transcript %s", candidates, transcriptLarge)
	}
	if candidates[0].Scope != "same" {
		t.Fatalf("scope = %q, want native ID", candidates[0].Scope)
	}
	wantIdentity, err := usagecollector.NewCandidateIdentity(usage.SourceClaude, "same")
	if err != nil {
		t.Fatal(err)
	}
	if candidates[0].Identity != wantIdentity {
		t.Fatalf("identity = %q, want stable session identity %q", candidates[0].Identity, wantIdentity)
	}
}

func TestDiscoverBreaksEqualSizeTieByMtimeAcrossSourceKinds(t *testing.T) {
	base := t.TempDir()
	projectRoot := filepath.Join(base, "project-root")
	transcriptRoot := filepath.Join(base, "transcript-root")
	project := filepath.Join(projectRoot, "projects", "p", "same.jsonl")
	transcript := filepath.Join(transcriptRoot, "transcripts", "same.jsonl")
	writeJSONL(t, project, validUserLine)
	writeJSONL(t, transcript, validUserLine)
	setMtime(t, project, 1)
	setMtime(t, transcript, 2)

	candidates := discoverWithRoots(t, []string{projectRoot, transcriptRoot})
	if len(candidates) != 1 || candidates[0].Path != transcript {
		t.Fatalf("selected = %#v, want newer transcript %s", candidates, transcript)
	}
}

func TestDiscoverBreaksEqualSizeMtimeTieByPathAcrossSourceKinds(t *testing.T) {
	base := t.TempDir()
	leftRoot := filepath.Join(base, "a")
	rightRoot := filepath.Join(base, "b")
	left := filepath.Join(leftRoot, "transcripts", "tie.jsonl")
	right := filepath.Join(rightRoot, "projects", "p", "tie.jsonl")
	writeJSONL(t, left, validUserLine)
	writeJSONL(t, right, validUserLine)
	setMtime(t, left, 3)
	setMtime(t, right, 3)
	candidates := discoverWithRoots(t, []string{leftRoot, rightRoot})
	if len(candidates) != 1 || candidates[0].Path != left {
		t.Fatalf("selected = %#v, want lexical path %s", candidates, left)
	}
}

func TestDiscoverNormalizesCustomRootPathsToAbsolute(t *testing.T) {
	root := filepath.Join(t.TempDir(), "relative-root")
	writeJSONL(t, filepath.Join(root, "projects", "p", "relative.jsonl"), validUserLine)
	workingDir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	relative, err := filepath.Rel(workingDir, root)
	if err != nil {
		t.Fatal(err)
	}
	candidates := discoverWithRoots(t, []string{relative})
	if len(candidates) != 1 || !filepath.IsAbs(candidates[0].Path) {
		t.Fatalf("candidate path = %#v, want one absolute path", candidates)
	}
}

func TestDiscoverSkipsEmptyJSONLFiles(t *testing.T) {
	root := t.TempDir()
	writeJSONL(t, filepath.Join(root, "projects", "p", "empty.jsonl"))
	if candidates := discoverWithRoots(t, []string{root}); len(candidates) != 0 {
		t.Fatalf("empty JSONL candidates = %#v, want none", candidates)
	}
}

func discoverWithRoots(t *testing.T, roots []string) []usagecollector.Candidate {
	t.Helper()
	settings := usage.DefaultSettings()
	settings.Sources.ClaudeCode.Roots = roots
	instance := New(Options{HomeDir: filepath.Join(t.TempDir(), "empty"), Env: map[string]string{}, DesktopDataDirs: []string{}})
	candidates, err := instance.Discover(context.Background(), settings)
	if err != nil {
		t.Fatal(err)
	}
	return candidates
}

func writeJSONL(t *testing.T, path string, lines ...string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	content := ""
	for _, line := range lines {
		content += line + "\n"
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func setMtime(t *testing.T, path string, seconds int64) {
	t.Helper()
	at := testTime(seconds)
	if err := os.Chtimes(path, at, at); err != nil {
		t.Fatal(err)
	}
}

func sessionName(index int) string { return string(rune('a'+index)) + ".jsonl" }

const validUserLine = `{"type":"user","timestamp":"2026-08-09T01:00:00Z","cwd":"/work/project"}`
const validAssistantLine = `{"type":"assistant","timestamp":"2026-08-09T01:00:01Z","uuid":"u","message":{"model":"claude-test","usage":{"input_tokens":1,"output_tokens":1}}}`
