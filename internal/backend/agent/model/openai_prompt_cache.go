package modeladapter

import (
	"fmt"
	"strconv"
	"strings"

	"cursor/internal/promptcache"
)

type openAICacheFrontier struct {
	CanonicalBodyHash       string
	FrontierHash            string
	FrontierPath            string
	BreakpointPositions     []string
	BreakpointCount         int
	ExpectedCacheRead       bool
	PreviousFrontierMatched bool
	ResetReason             string
}

func finalizeOpenAIChatPromptCache(body map[string]any, req StreamRequest, modelID string, baseURL string) openAICacheFrontier {
	effectiveModelID := providerBodyModelID(body, modelID)
	policy := promptcache.ResolveOpenAI(effectiveModelID, req.OpenAIEndpoint, baseURL, req.PromptCacheMode)
	requestURL := OpenAIEndpointURL(baseURL, req.OpenAIEndpoint)
	current := cacheIdentity{
		Provider:  "openai",
		ChannelID: strings.TrimSpace(req.ResolvedChannelID),
		RouteID:   promptcache.RouteID("openai", baseURL, requestURL),
		Endpoint:  strings.TrimSpace(req.OpenAIEndpoint),
		ModelID:   effectiveModelID,
		Policy:    string(policy.Mode),
		DomainID:  promptcache.DomainID("openai", req.ResolvedChannelID, baseURL, requestURL, effectiveModelID),
	}
	delete(body, "prompt_cache_options")
	if policy.Mode == promptcache.ModeOff {
		delete(body, "prompt_cache_key")
	} else {
		applyOpenAIPromptCacheKeyOverride(body, req, effectiveModelID)
	}
	frontier := openAICacheFrontier{CanonicalBodyHash: promptcache.CanonicalHash(body)}
	if policy.Mode != promptcache.ModeOff {
		if messages, ok := body["messages"].([]any); ok && len(messages) > 0 {
			frontier.FrontierPath = fmt.Sprintf("messages[%d]", len(messages)-1)
			frontier.FrontierHash = openAIChatCanonicalPrefixHash(body, frontier.FrontierPath)
		}
	}
	previousHash := previousCacheFrontierHash(req.RequestKnobs)
	previousPath := previousCacheFrontierPath(req.RequestKnobs)
	previous := previousCacheIdentity(req.RequestKnobs)
	currentPreviousFrontierHash := openAIChatCanonicalPrefixHash(body, previousPath)
	domainMatched := previous.DomainID != "" && previous.DomainID == current.DomainID
	frontier.PreviousFrontierMatched = domainMatched && previousHash != "" && currentPreviousFrontierHash == previousHash
	frontier.ResetReason = cacheResetReason(previousHash, previousPath, previous, current, currentPreviousFrontierHash)
	if policy.Mode == promptcache.ModeOff {
		frontier.ResetReason = "policy_off"
	}
	frontier.ExpectedCacheRead = policy.Mode != promptcache.ModeOff && frontier.PreviousFrontierMatched && frontier.FrontierPath != "" && frontier.ResetReason == ""
	if req.RequestKnobs != nil {
		req.RequestKnobs["prompt_cache_policy"] = map[string]any{
			"mode":           string(policy.Mode),
			"implicit":       policy.Implicit,
			"explicit":       false,
			"reason":         policy.Reason,
			"endpoint_shape": "chat_completions",
		}
		req.RequestKnobs["cache_frontier"] = map[string]any{
			"canonical_body_hash":          frontier.CanonicalBodyHash,
			"frontier_hash":                frontier.FrontierHash,
			"frontier_path":                frontier.FrontierPath,
			"cache_domain_id":              current.DomainID,
			"cache_route_id":               current.RouteID,
			"cache_policy":                 current.Policy,
			"provider":                     current.Provider,
			"resolved_channel_id":          current.ChannelID,
			"resolved_model_id":            current.ModelID,
			"endpoint":                     current.Endpoint,
			"reset_reason":                 frontier.ResetReason,
			"breakpoint_positions":         append([]string(nil), frontier.BreakpointPositions...),
			"breakpoint_count":             frontier.BreakpointCount,
			"expected_cache_read":          frontier.ExpectedCacheRead,
			"previous_frontier_matched":    frontier.PreviousFrontierMatched,
			"previous_frontier_hash":       previousHash,
			"previous_frontier_path":       previousPath,
			"previous_cache_domain_id":     previous.DomainID,
			"previous_cache_route_id":      previous.RouteID,
			"previous_resolved_channel_id": previous.ChannelID,
			"previous_model_id":            previous.ModelID,
			"previous_endpoint":            previous.Endpoint,
			"previous_cache_policy":        previous.Policy,
			"cache_domain_matched":         domainMatched,
			"current_previous_prefix_hash": currentPreviousFrontierHash,
		}
	}
	return frontier
}

func openAIChatCanonicalPrefixHash(body map[string]any, frontierPath string) string {
	const prefix = "messages["
	path := strings.TrimSpace(frontierPath)
	if !strings.HasPrefix(path, prefix) || !strings.HasSuffix(path, "]") {
		return ""
	}
	index, err := strconv.Atoi(strings.TrimSuffix(strings.TrimPrefix(path, prefix), "]"))
	if err != nil {
		return ""
	}
	cloned := cloneRequestBodyOverride(body)
	messages, ok := cloned["messages"].([]any)
	if !ok || index < 0 || index >= len(messages) {
		return ""
	}
	cloned["messages"] = messages[:index+1]
	return promptcache.CanonicalHash(cloned)
}

func finalizeOpenAIResponsesPromptCache(
	body map[string]any,
	req StreamRequest,
	modelID string,
	baseURL string,
	stableInstructions string,
	stableInput []map[string]any,
) openAICacheFrontier {
	effectiveModelID := providerBodyModelID(body, modelID)
	policy := promptcache.ResolveOpenAI(effectiveModelID, req.OpenAIEndpoint, baseURL, req.PromptCacheMode)
	if isLocalCodexRequest(req) {
		policy = promptcache.Policy{Mode: promptcache.ModeOff, Reason: "local_codex_cache_fields_unsupported"}
	}
	requestURL := resolveResponsesRequestURL(req, baseURL)
	current := cacheIdentity{
		Provider:  "openai",
		ChannelID: strings.TrimSpace(req.ResolvedChannelID),
		RouteID:   promptcache.RouteID("openai", baseURL, requestURL),
		Endpoint:  strings.TrimSpace(req.OpenAIEndpoint),
		ModelID:   effectiveModelID,
		Policy:    string(policy.Mode),
		DomainID:  promptcache.DomainID("openai", req.ResolvedChannelID, baseURL, requestURL, effectiveModelID),
	}
	clearOpenAIResponsesCacheBreakpoints(body)

	explicitPath := ""
	explicitReason := "policy_not_explicit"
	if policy.Mode == promptcache.ModeOff {
		delete(body, "prompt_cache_key")
		delete(body, "prompt_cache_options")
		explicitReason = policy.Reason
	} else {
		applyOpenAIPromptCacheKeyOverride(body, req, effectiveModelID)
		if policy.TTL != "" {
			body["prompt_cache_options"] = map[string]any{
				"mode": "implicit",
				"ttl":  policy.TTL,
			}
		} else {
			delete(body, "prompt_cache_options")
		}
		if policy.Explicit {
			explicitPath, explicitReason = applyOpenAIResponsesStableBreakpoint(body, stableInstructions, stableInput)
		}
	}

	implicitPath := ""
	positions := make([]string, 0, 1)
	if policy.Mode != promptcache.ModeOff {
		implicitPath = openAIResponsesLatestEligiblePath(body)
		if explicitPath != "" {
			positions = append(positions, explicitPath)
		}
	}
	frontierPath := explicitPath
	if frontierPath == "" {
		frontierPath = implicitPath
	}
	frontier := openAICacheFrontier{
		CanonicalBodyHash:   promptcache.CanonicalHash(body),
		FrontierPath:        frontierPath,
		BreakpointPositions: positions,
		BreakpointCount:     len(positions),
	}
	if frontierPath != "" {
		frontier.FrontierHash = openAIResponsesCanonicalPrefixHash(body, frontierPath)
	}

	previousHash := previousCacheFrontierHash(req.RequestKnobs)
	previousPath := previousCacheFrontierPath(req.RequestKnobs)
	previous := previousCacheIdentity(req.RequestKnobs)
	currentPreviousFrontierHash := ""
	if previousPath != "" {
		currentPreviousFrontierHash = openAIResponsesCanonicalPrefixHash(body, previousPath)
	}
	domainMatched := previous.DomainID != "" && previous.DomainID == current.DomainID
	frontier.PreviousFrontierMatched = domainMatched && previousHash != "" && currentPreviousFrontierHash == previousHash
	frontier.ResetReason = cacheResetReason(previousHash, previousPath, previous, current, currentPreviousFrontierHash)
	if policy.Mode == promptcache.ModeOff {
		frontier.ResetReason = "policy_off"
	}
	frontier.ExpectedCacheRead = policy.Mode != promptcache.ModeOff && frontier.PreviousFrontierMatched && frontier.FrontierPath != "" && frontier.ResetReason == ""

	if req.RequestKnobs != nil {
		req.RequestKnobs["prompt_cache_policy"] = map[string]any{
			"mode":                string(policy.Mode),
			"implicit":            policy.Implicit,
			"explicit":            policy.Explicit,
			"ttl":                 policy.TTL,
			"minimum_tokens":      policy.MinimumTokens,
			"max_explicit_writes": policy.MaxExplicitWrites,
			"reason":              policy.Reason,
			"explicit_reason":     explicitReason,
		}
		req.RequestKnobs["cache_frontier"] = map[string]any{
			"canonical_body_hash":          frontier.CanonicalBodyHash,
			"frontier_hash":                frontier.FrontierHash,
			"frontier_path":                frontier.FrontierPath,
			"cache_domain_id":              current.DomainID,
			"cache_route_id":               current.RouteID,
			"cache_policy":                 current.Policy,
			"provider":                     current.Provider,
			"resolved_channel_id":          current.ChannelID,
			"resolved_model_id":            current.ModelID,
			"endpoint":                     current.Endpoint,
			"reset_reason":                 frontier.ResetReason,
			"breakpoint_positions":         append([]string(nil), frontier.BreakpointPositions...),
			"breakpoint_count":             frontier.BreakpointCount,
			"expected_cache_read":          frontier.ExpectedCacheRead,
			"previous_frontier_matched":    frontier.PreviousFrontierMatched,
			"previous_frontier_hash":       previousHash,
			"previous_frontier_path":       previousPath,
			"previous_cache_domain_id":     previous.DomainID,
			"previous_cache_route_id":      previous.RouteID,
			"previous_resolved_channel_id": previous.ChannelID,
			"previous_model_id":            previous.ModelID,
			"previous_endpoint":            previous.Endpoint,
			"previous_cache_policy":        previous.Policy,
			"cache_domain_matched":         domainMatched,
			"current_previous_prefix_hash": currentPreviousFrontierHash,
		}
	}
	return frontier
}

func applyOpenAIResponsesStableBreakpoint(body map[string]any, stableInstructions string, stableInput []map[string]any) (string, string) {
	if len(stableInput) == 0 {
		return "", "empty_stable_provider_snapshot"
	}
	if !promptcache.CanonicalEqual(openAIResponsesInstructionsValue(body), stableInstructions) {
		return "", "final_instructions_mismatch"
	}
	input, ok := body["input"].([]any)
	if !ok {
		return "", "final_input_unreadable"
	}
	candidateBody := cloneRequestBodyOverride(map[string]any{"input": stableInput})
	candidate, ok := candidateBody["input"].([]any)
	if !ok {
		return "", "stable_input_unreadable"
	}
	if len(candidate) > len(input) {
		return "", "stable_input_longer_than_full"
	}
	for index := range candidate {
		if !promptcache.CanonicalEqual(candidate[index], input[index]) {
			return "", fmt.Sprintf("provider_input_mismatch_at_%d", index)
		}
	}
	path, block := openAIResponsesExplicitBreakpointTarget(input[:len(candidate)])
	if block == nil {
		return "", "stable_input_has_no_cacheable_content_block"
	}
	block["prompt_cache_breakpoint"] = map[string]any{"mode": "explicit"}
	return path, "verified"
}

func openAIResponsesInstructionsValue(body map[string]any) string {
	value, _ := body["instructions"].(string)
	return value
}

func clearOpenAIResponsesCacheBreakpoints(value any) {
	switch item := value.(type) {
	case map[string]any:
		delete(item, "prompt_cache_breakpoint")
		for _, child := range item {
			clearOpenAIResponsesCacheBreakpoints(child)
		}
	case []any:
		for _, child := range item {
			clearOpenAIResponsesCacheBreakpoints(child)
		}
	}
}

func openAIResponsesExplicitBreakpointTarget(input []any) (string, map[string]any) {
	for itemIndex := len(input) - 1; itemIndex >= 0; itemIndex-- {
		item, ok := input[itemIndex].(map[string]any)
		if !ok {
			continue
		}
		for _, field := range []string{"content", "output"} {
			blocks, ok := item[field].([]any)
			if !ok {
				continue
			}
			for blockIndex := len(blocks) - 1; blockIndex >= 0; blockIndex-- {
				block, ok := blocks[blockIndex].(map[string]any)
				if !ok || !openAIResponsesCacheableContentBlock(block) {
					continue
				}
				return fmt.Sprintf("input[%d].%s[%d]", itemIndex, field, blockIndex), block
			}
		}
	}
	return "", nil
}

func openAIResponsesCacheableContentBlock(block map[string]any) bool {
	switch strings.TrimSpace(fmt.Sprint(block["type"])) {
	case "input_text", "output_text":
		return strings.TrimSpace(fmt.Sprint(block["text"])) != ""
	case "input_image":
		return strings.TrimSpace(fmt.Sprint(block["image_url"])) != ""
	case "input_file":
		return block["file_id"] != nil || block["file_data"] != nil
	default:
		return false
	}
}

func openAIResponsesLatestEligiblePath(body map[string]any) string {
	input, ok := body["input"].([]any)
	if !ok {
		return ""
	}
	if path, _ := openAIResponsesExplicitBreakpointTarget(input); path != "" {
		return path
	}
	for index := len(input) - 1; index >= 0; index-- {
		if _, ok := input[index].(map[string]any); ok {
			return fmt.Sprintf("input[%d]", index)
		}
	}
	return ""
}

func openAIResponsesCanonicalPrefixHash(body map[string]any, frontierPath string) string {
	prefix := cloneRequestBodyOverride(body)
	if prefix == nil || !trimOpenAIResponsesBodyAfterFrontier(prefix, frontierPath) {
		return ""
	}
	clearOpenAIResponsesCacheBreakpoints(prefix)
	return promptcache.CanonicalHash(prefix)
}

func trimOpenAIResponsesBodyAfterFrontier(body map[string]any, frontierPath string) bool {
	itemIndex, field, blockIndex, ok := parseOpenAIResponsesFrontierPath(frontierPath)
	if !ok {
		return false
	}
	input, ok := body["input"].([]any)
	if !ok || itemIndex < 0 || itemIndex >= len(input) {
		return false
	}
	input = input[:itemIndex+1]
	if field != "" {
		item, ok := input[itemIndex].(map[string]any)
		if !ok {
			return false
		}
		blocks, ok := item[field].([]any)
		if !ok || blockIndex < 0 || blockIndex >= len(blocks) {
			return false
		}
		item[field] = blocks[:blockIndex+1]
	}
	body["input"] = input
	return true
}

func parseOpenAIResponsesFrontierPath(path string) (int, string, int, bool) {
	const prefix = "input["
	trimmed := strings.TrimSpace(path)
	if !strings.HasPrefix(trimmed, prefix) {
		return 0, "", 0, false
	}
	closeIndex := strings.Index(trimmed, "]")
	if closeIndex < len(prefix) {
		return 0, "", 0, false
	}
	itemIndex, err := strconv.Atoi(trimmed[len(prefix):closeIndex])
	if err != nil {
		return 0, "", 0, false
	}
	rest := trimmed[closeIndex+1:]
	if rest == "" {
		return itemIndex, "", 0, true
	}
	for _, field := range []string{"content", "output"} {
		fieldPrefix := "." + field + "["
		if !strings.HasPrefix(rest, fieldPrefix) || !strings.HasSuffix(rest, "]") {
			continue
		}
		blockIndex, err := strconv.Atoi(strings.TrimSuffix(strings.TrimPrefix(rest, fieldPrefix), "]"))
		if err != nil {
			return 0, "", 0, false
		}
		return itemIndex, field, blockIndex, true
	}
	return 0, "", 0, false
}
