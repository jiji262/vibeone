package runtime

import "cursor/internal/usage"

func cloneIngestBatch(input usage.IngestBatch) usage.IngestBatch {
	result := input
	result.Sessions = append([]usage.Session(nil), input.Sessions...)
	for index := range result.Sessions {
		result.Sessions[index].Models = append([]string(nil), input.Sessions[index].Models...)
		result.Sessions[index].TokenUsage = cloneTokenUsage(input.Sessions[index].TokenUsage)
	}
	result.Requests = append([]usage.LogicalRequest(nil), input.Requests...)
	for index := range result.Requests {
		result.Requests[index].TokenUsage = cloneTokenUsage(input.Requests[index].TokenUsage)
	}
	result.Attempts = append([]usage.NetworkAttempt(nil), input.Attempts...)
	for index := range result.Attempts {
		result.Attempts[index].TokenUsage = cloneTokenUsage(input.Attempts[index].TokenUsage)
		result.Attempts[index].CostMicroUSD = cloneInt64(input.Attempts[index].CostMicroUSD)
	}
	cloneBatchEvidence(&result, input)
	return result
}

func cloneBatchEvidence(result *usage.IngestBatch, input usage.IngestBatch) {
	result.Events = append([]usage.Event(nil), input.Events...)
	result.Artifacts = append([]usage.Artifact(nil), input.Artifacts...)
	for index := range result.Artifacts {
		if input.Artifacts[index].Content != nil {
			result.Artifacts[index].Content = append([]byte{}, input.Artifacts[index].Content...)
		}
	}
	result.Observations = append([]usage.Observation(nil), input.Observations...)
	result.LegacyDaily = append([]usage.LegacyDailyUsage(nil), input.LegacyDaily...)
	for index := range result.LegacyDaily {
		result.LegacyDaily[index].TokenUsage = cloneTokenUsage(input.LegacyDaily[index].TokenUsage)
		result.LegacyDaily[index].TotalTokens = cloneInt64(input.LegacyDaily[index].TotalTokens)
	}
	result.PricingSnapshots = append([]usage.PricingSnapshot(nil), input.PricingSnapshots...)
	if input.Checkpoint != nil {
		checkpoint := *input.Checkpoint
		result.Checkpoint = &checkpoint
	}
}

func cloneTokenUsage(input usage.TokenUsage) usage.TokenUsage {
	return usage.TokenUsage{
		InputNonCached:         cloneInt64(input.InputNonCached),
		InputCacheRead:         cloneInt64(input.InputCacheRead),
		InputCacheWrite:        cloneInt64(input.InputCacheWrite),
		InputCacheWrite5m:      cloneInt64(input.InputCacheWrite5m),
		InputCacheWrite1h:      cloneInt64(input.InputCacheWrite1h),
		InputCacheWriteUnknown: cloneInt64(input.InputCacheWriteUnknown),
		OutputNonReasoning:     cloneInt64(input.OutputNonReasoning),
		OutputReasoning:        cloneInt64(input.OutputReasoning),
	}
}
