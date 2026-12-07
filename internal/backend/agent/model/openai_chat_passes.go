package modeladapter

import (
	"fmt"
	"strings"
)

// Chat requires all parallel calls in one assistant message followed by their
// tool results. This projection only touches newly allocated wire maps: encrypted
// Responses reasoning has no Chat representation and remains in source messages.
func normalizeOpenAIChatToolPasses(items []map[string]any) ([]map[string]any, error) {
	projected := make([]map[string]any, 0, len(items))
	for index := 0; index < len(items); {
		end, hasCalls := openAIChatAssistantRun(items, index)
		if hasCalls && end < len(items) && items[end]["role"] == "tool" {
			combined, err := combineOpenAIChatCalls(items[index:end])
			if err != nil {
				return nil, err
			}
			index = openAIChatResultsEnd(items, end)
			projected = append(projected, combined)
			projected = append(projected, projectOpenAIChatResults(combined, items[end:index])...)
			continue
		}
		next := max(end, index+1)
		for _, item := range items[index:next] {
			if item["role"] != "assistant" || !openAIAssistantMessageIsEmpty(item["content"], nil) || len(openAIChatCalls(item)) > 0 {
				projected = append(projected, item)
			}
		}
		index = next
	}
	return projected, nil
}

func openAIChatCalls(item map[string]any) []providerToolCallDescriptor {
	calls, _ := item["tool_calls"].([]providerToolCallDescriptor)
	return calls
}

// openAIChatAssistantRun returns the end of the consecutive assistant messages starting
// at start, and whether any of them carries tool calls.
func openAIChatAssistantRun(items []map[string]any, start int) (int, bool) {
	end, hasCalls := start, false
	for end < len(items) && items[end]["role"] == "assistant" {
		hasCalls = hasCalls || len(openAIChatCalls(items[end])) > 0
		end++
	}
	return end, hasCalls
}

func combineOpenAIChatCalls(run []map[string]any) (map[string]any, error) {
	combined := map[string]any{"role": "assistant", "content": ""}
	var combinedCalls []providerToolCallDescriptor
	for _, item := range run {
		if item["name"] != run[0]["name"] || item["tool_call_id"] != nil {
			return nil, fmt.Errorf("cannot combine differently named assistant messages in a Chat tool pass")
		}
		combined["content"] = mergeOpenAIChatContent(combined["content"], item["content"])
		mergeOpenAIChatReasoning(combined, item)
		for _, call := range openAIChatCalls(item) {
			call.Index = len(combinedCalls)
			combinedCalls = append(combinedCalls, call)
		}
		if name, ok := item["name"]; ok {
			combined["name"] = name
		}
	}
	combined["tool_calls"] = combinedCalls
	return combined, nil
}

// openAIChatResultsEnd returns the end of the result block starting at start. Explanations
// between parallel results belong to it; a new call message (a separate pass), user, or
// system message never does.
func openAIChatResultsEnd(items []map[string]any, start int) int {
	end := start
	for scan := start; scan < len(items); scan++ {
		if items[scan]["role"] == "tool" {
			end = scan + 1
		} else if items[scan]["role"] != "assistant" || len(openAIChatCalls(items[scan])) > 0 {
			break
		}
	}
	return end
}

// projectOpenAIChatResults puts all results first: on Chat's strict wire, explanations
// emitted between parallel results must follow the complete result block.
func projectOpenAIChatResults(combined map[string]any, block []map[string]any) []map[string]any {
	results := make([]map[string]any, 0, len(block))
	explanations := make([]map[string]any, 0)
	for _, item := range block {
		switch {
		case item["role"] == "tool":
			results = append(results, item)
		case openAIAssistantMessageIsEmpty(item["content"], nil):
			// A reasoning-only item between results (e.g. the shell left after a suppressed
			// GenerateImage call) has no legal position of its own on Chat's wire. It belongs to
			// this pass, so fold it into the call message instead of failing: the history is
			// persisted, and an error here would break every later request of the conversation.
			mergeOpenAIChatReasoning(combined, item)
		default:
			explanations = append(explanations, item)
		}
	}
	return append(results, explanations...)
}

// mergeOpenAIChatReasoning folds one item's visible reasoning into the pass message.
// Calls of one response repeat the same reasoning, so identical text is kept once; text that
// needs no merging stays byte-for-byte, or every replayed prefix would differ from the original.
func mergeOpenAIChatReasoning(combined, item map[string]any) {
	reasoning, ok := item["reasoning_content"].(string)
	if !ok {
		return
	}
	previous, _ := combined["reasoning_content"].(string)
	if previous != "" && strings.TrimSpace(previous) == strings.TrimSpace(reasoning) {
		return
	}
	combined["reasoning_content"] = joinOpenAIChatText(previous, reasoning)
}

func joinOpenAIChatText(left, right string) string {
	if left == "" {
		return right
	}
	if right == "" {
		return left
	}
	return left + "\n\n" + right
}

func mergeOpenAIChatContent(left, right any) any {
	leftText, leftIsText := left.(string)
	rightText, rightIsText := right.(string)
	if leftIsText && rightIsText {
		return joinOpenAIChatText(leftText, rightText)
	}
	parts := make([]map[string]any, 0)
	for _, content := range []any{left, right} {
		if text, ok := content.(string); ok {
			if text != "" {
				parts = append(parts, map[string]any{"type": "text", "text": text})
			}
		} else if contentParts, ok := content.([]map[string]any); ok {
			parts = append(parts, contentParts...)
		}
	}
	return parts
}
