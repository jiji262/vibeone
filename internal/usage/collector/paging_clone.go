package collector

import (
	"bytes"

	"cursor/internal/usage"
)

func cloneScanPage(batch usage.IngestBatch, report usage.CollectReport) (usage.IngestBatch, usage.CollectReport) {
	result := cloneScanFacts(batch)
	result.Artifacts = cloneScanArtifacts(batch.Artifacts)
	result.ArtifactManifests = cloneScanManifests(batch.ArtifactManifests)
	result.Events = append([]usage.Event(nil), batch.Events...)
	result.Observations = append([]usage.Observation(nil), batch.Observations...)
	result.PricingSnapshots = append([]usage.PricingSnapshot(nil), batch.PricingSnapshots...)
	if batch.Checkpoint != nil {
		checkpoint := *batch.Checkpoint
		result.Checkpoint = &checkpoint
	}
	report.Warnings = append([]string(nil), report.Warnings...)
	return result, report
}

func cloneScanFacts(batch usage.IngestBatch) usage.IngestBatch {
	result := batch
	result.Sessions = append([]usage.Session(nil), batch.Sessions...)
	for index := range result.Sessions {
		result.Sessions[index].Models = append([]string(nil), batch.Sessions[index].Models...)
		result.Sessions[index].TokenUsage = cloneScanTokens(batch.Sessions[index].TokenUsage)
	}
	result.Requests = append([]usage.LogicalRequest(nil), batch.Requests...)
	for index := range result.Requests {
		result.Requests[index].TokenUsage = cloneScanTokens(batch.Requests[index].TokenUsage)
	}
	result.Attempts = append([]usage.NetworkAttempt(nil), batch.Attempts...)
	for index := range result.Attempts {
		result.Attempts[index].TokenUsage = cloneScanTokens(batch.Attempts[index].TokenUsage)
		result.Attempts[index].CostMicroUSD = cloneScanInt64(batch.Attempts[index].CostMicroUSD)
	}
	result.LegacyDaily = append([]usage.LegacyDailyUsage(nil), batch.LegacyDaily...)
	for index := range result.LegacyDaily {
		result.LegacyDaily[index].TokenUsage = cloneScanTokens(batch.LegacyDaily[index].TokenUsage)
		result.LegacyDaily[index].TotalTokens = cloneScanInt64(batch.LegacyDaily[index].TotalTokens)
	}
	return result
}

func cloneScanArtifacts(items []usage.Artifact) []usage.Artifact {
	result := append([]usage.Artifact(nil), items...)
	for index := range result {
		result[index].Content = bytes.Clone(items[index].Content)
	}
	return result
}

func cloneScanManifests(items []usage.ArtifactManifest) []usage.ArtifactManifest {
	result := append([]usage.ArtifactManifest(nil), items...)
	for index := range result {
		result[index].Segments = append([]usage.ArtifactSegment(nil), items[index].Segments...)
		for segment := range result[index].Segments {
			source := items[index].Segments[segment]
			result[index].Segments[segment].Content = bytes.Clone(source.Content)
			result[index].Segments[segment].Lines = append([]usage.ArtifactLineOwnership(nil), source.Lines...)
		}
	}
	return result
}

func cloneScanTokens(tokens usage.TokenUsage) usage.TokenUsage {
	return usage.TokenUsage{
		InputNonCached: cloneScanInt64(tokens.InputNonCached), InputCacheRead: cloneScanInt64(tokens.InputCacheRead),
		InputCacheWrite: cloneScanInt64(tokens.InputCacheWrite), InputCacheWrite5m: cloneScanInt64(tokens.InputCacheWrite5m),
		InputCacheWrite1h: cloneScanInt64(tokens.InputCacheWrite1h), InputCacheWriteUnknown: cloneScanInt64(tokens.InputCacheWriteUnknown),
		OutputNonReasoning: cloneScanInt64(tokens.OutputNonReasoning), OutputReasoning: cloneScanInt64(tokens.OutputReasoning),
	}
}

func cloneScanInt64(value *int64) *int64 {
	if value == nil {
		return nil
	}
	result := *value
	return &result
}
