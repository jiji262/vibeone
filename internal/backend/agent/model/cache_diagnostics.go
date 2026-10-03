package modeladapter

import (
	"encoding/json"
	"fmt"
	"net/url"
	"strconv"
	"strings"
)

func cacheDiagnosticsFromRequest(req StreamRequest, requestURL string) CacheDiagnostics {
	diagnostics := CacheDiagnostics{
		Provider:          strings.ToLower(strings.TrimSpace(req.Provider)),
		ResolvedChannelID: strings.TrimSpace(req.ResolvedChannelID),
		ResolvedModelID:   strings.TrimSpace(req.ProviderModelID),
		Endpoint:          strings.TrimSpace(req.OpenAIEndpoint),
		RequestPath:       providerRequestPath(requestURL),
	}
	if diagnostics.Endpoint == "" {
		diagnostics.Endpoint = diagnostics.RequestPath
	}
	frontier, _ := req.RequestKnobs["cache_frontier"].(map[string]any)
	diagnostics.CacheDomainID = cacheDiagnosticString(frontier["cache_domain_id"])
	diagnostics.CacheRouteID = cacheDiagnosticString(frontier["cache_route_id"])
	if modelID := cacheDiagnosticString(frontier["resolved_model_id"]); modelID != "" {
		diagnostics.ResolvedModelID = modelID
	}
	diagnostics.CachePolicy = cacheDiagnosticString(frontier["cache_policy"])
	diagnostics.CanonicalBodyHash = cacheDiagnosticString(frontier["canonical_body_hash"])
	diagnostics.StableFrontierHash = cacheDiagnosticString(frontier["frontier_hash"])
	diagnostics.StableFrontierPath = cacheDiagnosticString(frontier["frontier_path"])
	diagnostics.BreakpointCount = cacheDiagnosticInt(frontier["breakpoint_count"])
	diagnostics.ExpectedCacheRead = cacheDiagnosticBool(frontier["expected_cache_read"])
	diagnostics.PreviousFrontierMatched = cacheDiagnosticBool(frontier["previous_frontier_matched"])
	diagnostics.ResetReason = cacheDiagnosticString(frontier["reset_reason"])
	if diagnostics.CachePolicy == "" {
		if policy, ok := req.RequestKnobs["prompt_cache_policy"].(map[string]any); ok {
			diagnostics.CachePolicy = cacheDiagnosticString(policy["mode"])
		}
	}
	return diagnostics
}

func cacheDiagnosticsWithUsage(diagnostics CacheDiagnostics, cacheReadPresent bool, cacheReadTokens int64) CacheDiagnostics {
	diagnostics.ActualCacheRead = cacheReadPresent && cacheReadTokens > 0
	return diagnostics
}

func providerRequestPath(rawURL string) string {
	parsed, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return strings.TrimSpace(rawURL)
	}
	path := parsed.EscapedPath()
	if path == "" {
		path = "/"
	}
	return path
}

func providerBodyModelID(body map[string]any, fallback string) string {
	if modelID := cacheDiagnosticString(body["model"]); modelID != "" {
		return modelID
	}
	return strings.TrimSpace(fallback)
}

func cacheDiagnosticString(value any) string {
	switch typed := value.(type) {
	case string:
		return strings.TrimSpace(typed)
	case fmt.Stringer:
		return strings.TrimSpace(typed.String())
	default:
		return ""
	}
}

func cacheDiagnosticInt(value any) int {
	switch typed := value.(type) {
	case int:
		return typed
	case int64:
		return int(typed)
	case float64:
		return int(typed)
	case json.Number:
		parsed, _ := strconv.Atoi(string(typed))
		return parsed
	default:
		parsed, _ := strconv.Atoi(cacheDiagnosticString(value))
		return parsed
	}
}

func cacheDiagnosticBool(value any) bool {
	switch typed := value.(type) {
	case bool:
		return typed
	case string:
		parsed, _ := strconv.ParseBool(strings.TrimSpace(typed))
		return parsed
	default:
		return false
	}
}
