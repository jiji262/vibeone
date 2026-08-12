package claude

import (
	"testing"

	usagecollector "cursor/internal/usage/collector"
)

func TestWinnerIndexIncludesStreamingFile(t *testing.T) {
	files := []sourceFile{
		{
			fingerprint: usagecollector.FileFingerprint{Size: maxClaudeRawArtifactBytes + 1},
			winners:     map[string]usageWinner{"shared": {path: "large", line: 1, score: 100}},
		},
		{
			fingerprint: usagecollector.FileFingerprint{Size: 100},
			winners:     map[string]usageWinner{"shared": {path: "healthy", line: 1, score: 5}},
		},
	}
	winner := indexUsageWinners(files)["shared"]
	if winner.path != "large" || winner.score != 100 {
		t.Fatalf("streaming winner = %#v", winner)
	}
}

func candidateByScope(t *testing.T, candidates []usagecollector.Candidate, scope string) usagecollector.Candidate {
	t.Helper()
	for _, candidate := range candidates {
		if candidate.Scope == scope {
			return candidate
		}
	}
	t.Fatalf("candidate %q missing", scope)
	return usagecollector.Candidate{}
}
