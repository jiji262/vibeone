package upstream

import (
	"context"
	"encoding/json"
	"net/http"
	"reflect"
	"testing"
	"time"

	"cursor/gen/agentv1"
	legacyruntime "cursor/internal/runtime"

	"google.golang.org/protobuf/proto"
)

func TestBuildCLIModelDetailsPreservesChannelMetadata(t *testing.T) {
	adapters := []legacyruntime.ModelAdapterConfig{
		{ID: " channel-a ", DisplayName: " Model A ", ModelID: "model-a", APIKey: "provider-secret-a", BaseURL: "https://provider-a.example/v1"},
		{ID: "channel-b", DisplayName: "Model B", ModelID: "model-a"},
		{ID: "", ModelID: "model-c"},
	}

	got := buildCLIModelDetails(adapters)
	want := []map[string]any{
		{"modelId": "channel-a", "displayModelId": "channel-a", "displayName": "Model A", "displayNameShort": "Model A", "apiKeyCredentials": map[string]any{"apiKey": "provider-secret-a", "baseUrl": "https://provider-a.example/v1"}},
		{"modelId": "channel-b", "displayModelId": "channel-b", "displayName": "Model B", "displayNameShort": "Model B", "apiKeyCredentials": map[string]any{"apiKey": "", "baseUrl": ""}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("build CLI model details: got %v, want %v", got, want)
	}
}

func TestEncodeCLIModelsUsesAgentModelDetailsWireFormat(t *testing.T) {
	payload := map[string]any{"models": buildCLIModelDetails([]legacyruntime.ModelAdapterConfig{{ID: "channel-a", DisplayName: "Model A", APIKey: "provider-secret", BaseURL: "https://provider.example/v1"}})}
	encoded, err := encodeMockProto("aiserver.v1.GetUsableModelsResponse", payload)
	if err != nil {
		t.Fatalf("encode CLI models: %v", err)
	}

	response := &agentv1.GetUsableModelsResponse{}
	if err := proto.Unmarshal(encoded, response); err != nil {
		t.Fatalf("decode CLI models with agent proto: %v", err)
	}
	if len(response.Models) != 1 {
		t.Fatalf("decoded model count: got %d, want 1", len(response.Models))
	}
	model := response.Models[0]
	if model.GetModelId() != "channel-a" || model.GetDisplayModelId() != "channel-a" {
		t.Fatalf("decoded channel IDs: model=%q display=%q", model.GetModelId(), model.GetDisplayModelId())
	}
	// 不带 displayName 时 Cursor CLI 的模型列表只会显示裸 channel ID。
	if model.GetDisplayName() != "Model A" || model.GetDisplayNameShort() != "Model A" {
		t.Fatalf("decoded display names: name=%q short=%q", model.GetDisplayName(), model.GetDisplayNameShort())
	}
	if credentials := model.GetApiKeyCredentials(); credentials == nil || credentials.GetApiKey() != "provider-secret" || credentials.GetBaseUrl() != "https://provider.example/v1" {
		t.Fatalf("decoded relay credentials: %#v", credentials)
	}
}

func TestBuildBootstrapStatsigConfigJSONDisablesAlwaysLocalDecompositionGate(t *testing.T) {
	payload, err := buildBootstrapStatsigConfigJSON(12345, "test-auth-id")
	if err != nil {
		t.Fatalf("build bootstrap statsig config: %v", err)
	}

	var decoded statsigBootstrapTemplate
	if err := json.Unmarshal(payload, &decoded); err != nil {
		t.Fatalf("decode bootstrap statsig config: %v", err)
	}

	gate, ok := decoded.FeatureGates[bootstrapStatsigDecomposeAlwaysLocalExtHostGate]
	if !ok {
		t.Fatalf("missing feature gate %q", bootstrapStatsigDecomposeAlwaysLocalExtHostGate)
	}
	if value, _ := gate["value"].(bool); value {
		t.Fatalf("expected %q to be disabled", bootstrapStatsigDecomposeAlwaysLocalExtHostGate)
	}
	if ruleID, _ := gate["rule_id"].(string); ruleID != "local_disabled" {
		t.Fatalf("unexpected rule_id: %q", ruleID)
	}

	disabledGates := []string{
		bootstrapStatsigDecomposeAlwaysLocalExtHostGate,
		bootstrapStatsigCursorExtensionsIsolationV2Gate,
		bootstrapStatsigCursorAgentWorkerExtension,
		bootstrapStatsigCursorAgentHostGate,
		bootstrapStatsigAgentHostLocalLoopGate,
		bootstrapStatsigAgentHostDaemonLifecycleGate,
		bootstrapStatsigAgentHostUpdaterGate,
		bootstrapStatsigNALWebSocketClientGate,
		bootstrapStatsigMoltenAgentsWindowGate,
		bootstrapStatsigUnifiedSkuBillingUIGate,
		bootstrapStatsigXaiCommerceWebviewGate,
	}
	for _, name := range disabledGates {
		entry, exists := decoded.FeatureGates[name]
		if !exists {
			t.Fatalf("missing disabled feature gate %q", name)
		}
		if val, _ := entry["value"].(bool); val {
			t.Fatalf("expected feature gate %q to be disabled", name)
		}
		if ruleID, _ := entry["rule_id"].(string); ruleID != "local_disabled" {
			t.Fatalf("feature gate %q rule_id = %q, want local_disabled", name, ruleID)
		}
	}
	// 客户端对引导数据里没有的 gate 一律按 false 处理,要开的必须显式列出。
	for _, name := range []string{
		bootstrapStatsigNALAgentRetriesGate,
		bootstrapStatsigBidiAppendFixGate,
		bootstrapStatsigDisableNetworkChangeMonitorGate,
	} {
		if value, _ := decoded.FeatureGates[name]["value"].(bool); !value {
			t.Fatalf("expected feature gate %q to be enabled", name)
		}
	}
	if mode := decoded.DynamicConfigs[bootstrapStatsigRequestContextTransport].Value["mode"]; mode != "legacy" {
		t.Fatalf("request context transport mode = %v, want legacy", mode)
	}
}

// 接管时写进客户端缓存的与在线下发的必须是同一份,否则开关会在启动后中途翻转。
func TestLocalStatsigBootstrapMatchesOnlinePayload(t *testing.T) {
	now := time.UnixMilli(1796645888338)
	offline, err := LocalStatsigBootstrap(legacyruntime.InjectAuthToken, now)
	if err != nil {
		t.Fatal(err)
	}
	headers := http.Header{"Authorization": {"Bearer " + legacyruntime.InjectAuthToken}}
	online, err := buildBootstrapStatsigConfigJSON(now.UnixMilli(), resolveBootstrapStatsigAuthID(&RequestContext{Headers: headers}))
	if err != nil {
		t.Fatal(err)
	}
	if offline != string(online) {
		t.Fatalf("offline bootstrap differs from online payload:\n%s\n%s", offline, online)
	}
}

type staticModelAdapterService struct {
	adapters []legacyruntime.ModelAdapterConfig
}

func (service staticModelAdapterService) ResolveModelAdapters(context.Context) ([]legacyruntime.ModelAdapterConfig, error) {
	return service.adapters, nil
}

func TestBuildAvailableModelsPayloadIncludesEveryConfiguredAdapter(t *testing.T) {
	adapters := []legacyruntime.ModelAdapterConfig{
		{ID: "channel-a", DisplayName: "Model A", ModelID: "provider-model-a", Type: "openai", TooltipData: "A"},
		{ID: "channel-b", DisplayName: "Model B", ModelID: "provider-model-b", Type: "anthropic", TooltipData: "B"},
	}
	reqCtx := &RequestContext{Deps: &Dependencies{SystemSettingService: staticModelAdapterService{adapters: adapters}}}

	payload, err := buildAvailableModelsPayload(reqCtx)
	if err != nil {
		t.Fatalf("build available models: %v", err)
	}
	composer, ok := payload["composerModelConfig"].(map[string]any)
	if !ok {
		t.Fatalf("missing composer model config: %#v", payload)
	}
	if got := composer["defaultModel"]; got != "channel-a" {
		t.Fatalf("default model = %#v", got)
	}
	fallbacks, ok := composer["fallbackModels"].([]string)
	if !ok || len(fallbacks) != 2 || fallbacks[0] != "channel-a" || fallbacks[1] != "channel-b" {
		t.Fatalf("unexpected fallback models: %#v", composer["fallbackModels"])
	}
	models, ok := payload["models"].([]map[string]any)
	if !ok || len(models) != 2 {
		t.Fatalf("unexpected models payload: %#v", payload["models"])
	}
	if models[0]["name"] != "channel-a" || models[1]["name"] != "channel-b" {
		t.Fatalf("model order changed: %#v", models)
	}
}
