package promptcache

import "testing"

func TestResolveOpenAIAutoUsesHybridOnlyForTrustedGPT56Responses(t *testing.T) {
	for _, modelID := range []string{"gpt-5.6-sol", "gpt-5.7", "gpt-6", "gpt-6.1-preview"} {
		trusted := ResolveOpenAI(modelID, "/v1/responses", "https://api.openai.com/v1", "auto")
		if trusted.Mode != ModeHybrid || !trusted.Implicit || !trusted.Explicit || trusted.TTL != "30m" {
			t.Fatalf("%s trusted policy = %#v", modelID, trusted)
		}
	}
	compatible := ResolveOpenAI("gpt-5.6-sol", "/v1/responses", "https://relay.example/v1", "auto")
	if compatible.Mode != ModeImplicit || !compatible.Implicit || compatible.Explicit || compatible.TTL != "" || compatible.Reason != "auto_compatible_implicit" {
		t.Fatalf("compatible policy = %#v", compatible)
	}
}

func TestResolveOpenAIExplicitOverrideIsCapabilityGated(t *testing.T) {
	legacy := ResolveOpenAI("gpt-5.5", "/v1/responses", "https://api.openai.com/v1", "hybrid")
	if legacy.Mode != ModeImplicit || legacy.Explicit || legacy.Reason != "explicit_unsupported_fallback" {
		t.Fatalf("legacy policy = %#v", legacy)
	}
	chat := ResolveOpenAI("gpt-5.6", "/v1/chat/completions", "https://api.openai.com/v1", "hybrid")
	if chat.Mode != ModeImplicit || chat.Explicit {
		t.Fatalf("chat policy = %#v", chat)
	}
}

func TestResolveAnthropicImagePlacementDefaultsToPreserve(t *testing.T) {
	if got := ResolveAnthropicImagePlacement("auto"); got != ImagePlacementPreserve {
		t.Fatalf("auto placement = %q", got)
	}
	if got := ResolveAnthropicImagePlacement("relocate-last-user"); got != ImagePlacementRelocateLastUser {
		t.Fatalf("override placement = %q", got)
	}
}

func TestDomainIDIsStableAndSeparatesEndpoints(t *testing.T) {
	left := DomainID("openai", "channel", "https://EXAMPLE.com/v1/", "/v1/responses", "gpt-5.6")
	right := DomainID("openai", "channel", "https://example.com/v1", "/v1/responses", "gpt-5.6")
	other := DomainID("openai", "channel", "https://example.com/v1", "/v1/chat/completions", "gpt-5.6")
	if left == "" || left != right || left == other {
		t.Fatalf("domain ids left=%q right=%q other=%q", left, right, other)
	}
}

func TestRouteIDSeparatesRegionButNotChannelOrModel(t *testing.T) {
	base := RouteID("openai", "https://east.example/v1", "https://east.example/v1/responses")
	same := RouteID("OPENAI", "https://EAST.example/v1/", "https://east.example/v1/responses/")
	otherRegion := RouteID("openai", "https://west.example/v1", "https://west.example/v1/responses")
	if base == "" || base != same || base == otherRegion {
		t.Fatalf("route ids base=%q same=%q other=%q", base, same, otherRegion)
	}
	firstDomain := DomainID("openai", "channel-a", "https://east.example/v1", "/v1/responses", "gpt-5.6")
	secondDomain := DomainID("openai", "channel-b", "https://east.example/v1", "/v1/responses", "gpt-5.7")
	if firstDomain == secondDomain {
		t.Fatal("domain must still separate channel/model within one route")
	}
}
