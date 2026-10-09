package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"cursor/internal/usage/pricing"
)

func priced(provider, mode string) map[string]any {
	return map[string]any{"litellm_provider": provider, "mode": mode,
		"input_cost_per_token": 1e-06, "output_cost_per_token": 2e-06}
}

func writeInput(t *testing.T, entries map[string]any) string {
	t.Helper()
	payload, err := json.Marshal(entries)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "full.json")
	if err := os.WriteFile(path, payload, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestRunKeepsOnlyUnprefixedAnthropicAndOpenAIChatEntries(t *testing.T) {
	entries := map[string]any{
		"sample_spec":                 priced("openai", "chat"),
		"azure/gpt-6-sol":             priced("azure", "chat"),
		"openrouter/openai/gpt-6-sol": priced("openai", "chat"),
		"text-embedding-9":            priced("openai", "embedding"),
		"gemini-9":                    priced("vertex_ai", "chat"),
		"claude-opus-5-5":             priced("anthropic", "chat"),
		"gpt-6-sol":                   priced("openai", "responses"),
	}
	for index := range pricing.MinCommunityEntries {
		entries[fmt.Sprintf("gpt-pad-%03d", index)] = priced("openai", "chat")
	}
	output := filepath.Join(t.TempDir(), "subset.json")
	var stdout bytes.Buffer
	if err := run([]string{"-in", writeInput(t, entries), "-out", output}, &stdout); err != nil {
		t.Fatal(err)
	}
	payload, err := os.ReadFile(output)
	if err != nil {
		t.Fatal(err)
	}
	var subset map[string]json.RawMessage
	if err := json.Unmarshal(payload, &subset); err != nil {
		t.Fatal(err)
	}
	for _, kept := range []string{"claude-opus-5-5", "gpt-6-sol"} {
		if _, ok := subset[kept]; !ok {
			t.Errorf("subset dropped %s", kept)
		}
	}
	for _, dropped := range []string{"sample_spec", "azure/gpt-6-sol", "openrouter/openai/gpt-6-sol", "text-embedding-9", "gemini-9"} {
		if _, ok := subset[dropped]; ok {
			t.Errorf("subset kept %s", dropped)
		}
	}
	if len(subset) != pricing.MinCommunityEntries+2 || !strings.Contains(stdout.String(), "kept=") {
		t.Fatalf("subset size = %d, stdout = %q", len(subset), stdout.String())
	}
}

func TestRunRefusesSubsetBelowMinimumAndWritesNothing(t *testing.T) {
	output := filepath.Join(t.TempDir(), "subset.json")
	input := writeInput(t, map[string]any{"gpt-6-sol": priced("openai", "chat")})
	if err := run([]string{"-in", input, "-out", output}, &bytes.Buffer{}); err == nil {
		t.Fatal("subset below MinCommunityEntries accepted")
	}
	if _, err := os.Stat(output); !os.IsNotExist(err) {
		t.Fatalf("output written on failure: %v", err)
	}
}

func TestRunRequiresInputAndOutput(t *testing.T) {
	if err := run([]string{"-in", "x.json"}, &bytes.Buffer{}); err == nil {
		t.Fatal("missing -out accepted")
	}
}
