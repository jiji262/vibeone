package claude

import (
	"context"
	"testing"
	"time"

	"cursor/internal/usage"
	usagecollector "cursor/internal/usage/collector"
)

func TestWinnerIndexIncludesStreamingFile(t *testing.T) {
	repository := resolveDiscoveryRecords(Options{})
	commits := make([]usagecollector.DiscoveryRecordCommit, 0, 2)
	for _, item := range []struct {
		path  string
		score int64
	}{{"large", 100}, {"healthy", 5}} {
		metadata := usagecollector.DiscoveryIndexMetadata{SourceID: usage.SourceClaude,
			IndexVersion: discoveryIndexVersion, ParserVersion: parserVersion,
			Path: item.path, FileID: "file:" + item.path, Size: maxClaudeRawArtifactBytes + 1,
			ModifiedAt: time.Unix(1, 0).UTC(), ChangeToken: "change:" + item.path}
		stage, err := repository.BeginRecordStage(context.Background(), metadata)
		if err != nil {
			t.Fatal(err)
		}
		record := usagecollector.DiscoveryRecord{Ordinal: 0, Key: "shared",
			EndOffset: 100, LineNumber: 1, Score: item.score}
		if err := repository.AppendRecordPage(context.Background(), stage,
			[]usagecollector.DiscoveryRecord{record}); err != nil {
			t.Fatal(err)
		}
		commits = append(commits, usagecollector.DiscoveryRecordCommit{Stage: stage,
			Entry: usagecollector.DiscoveryIndexEntry{Metadata: metadata, Payload: []byte(`{"v":2}`)}})
	}
	if err := repository.CommitRecordStages(context.Background(), commits); err != nil {
		t.Fatal(err)
	}
	page, err := repository.LoadWinnerPage(context.Background(), usagecollector.DiscoveryWinnerQuery{
		DiscoveryIndexScope: commits[0].Stage.Metadata.Scope(), Path: "large", Limit: 1})
	if err != nil || len(page) != 1 || page[0].Score != 100 {
		t.Fatalf("streaming winner = %#v/%v", page, err)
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
