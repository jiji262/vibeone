package runtime

import "cursor/internal/usage"

func inferredAttempts(batch usage.IngestBatch) []usage.NetworkAttempt {
	hasAttempt := make(map[string]struct{}, len(batch.Attempts))
	for _, attempt := range batch.Attempts {
		hasAttempt[attempt.RequestID] = struct{}{}
	}
	result := make([]usage.NetworkAttempt, 0)
	for _, request := range batch.Requests {
		if _, found := hasAttempt[request.ID]; found {
			continue
		}
		if attempt, ok := inferredAttempt(request); ok {
			result = append(result, attempt)
		}
	}
	return result
}

func inferredAttempt(request usage.LogicalRequest) (usage.NetworkAttempt, bool) {
	provider, surface := inferredPricingRoute(request)
	if !reliableRequestUsage(request) || provider == "" {
		return usage.NetworkAttempt{}, false
	}
	return usage.NetworkAttempt{
		ID: usage.RequestInferredAttemptID(request.ID), RequestID: request.ID,
		SourceID: request.SourceID, Provider: provider, BillingSurface: surface, Model: request.Model,
		Device: request.Device, Terminal: request.Terminal, AttemptNumber: 1,
		CaptureLevel: usage.CaptureLevelRequestInferred,
		StartedAt:    request.StartedAt, EndedAt: request.StartedAt,
		TokenUsage: cloneTokenUsage(request.TokenUsage),
	}, true
}

// reliableRequestUsage is the synthesis gate: identity/model/time, request-level
// provenance, at least one explicit token component, and valid exclusive totals.
func reliableRequestUsage(request usage.LogicalRequest) bool {
	if request.ID == "" || request.Model == "" || request.StartedAt.IsZero() {
		return false
	}
	switch request.CaptureLevel {
	case usage.CaptureLevelRequestInferred, usage.CaptureLevelRequestReported,
		usage.CaptureLevelTransportFull:
	default:
		return false
	}
	if !hasKnownTokenComponent(request.TokenUsage) {
		return false
	}
	return usage.ValidateTokenUsage(request.TokenUsage) == nil
}

func hasKnownTokenComponent(tokens usage.TokenUsage) bool {
	values := []*int64{
		tokens.InputNonCached, tokens.InputCacheRead, tokens.InputCacheWrite,
		tokens.InputCacheWrite5m, tokens.InputCacheWrite1h, tokens.InputCacheWriteUnknown,
		tokens.OutputNonReasoning, tokens.OutputReasoning,
	}
	for _, value := range values {
		if value != nil {
			return true
		}
	}
	return false
}

func inferredPricingRoute(request usage.LogicalRequest) (string, string) {
	if request.Provider != "" {
		return request.Provider, "api"
	}
	switch request.SourceID {
	case usage.SourceClaude:
		return "anthropic", "api"
	case usage.SourceCodex:
		return "openai", "api"
	default:
		return "", ""
	}
}
