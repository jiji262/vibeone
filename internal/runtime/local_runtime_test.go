package runtime

import (
	"context"
	"errors"
	"testing"

	"cursor/internal/modelchannel"
)

// newStaleHashTestSnapshot 构造两个渠道的运行时配置，供陈旧 hash 降级链测试使用。
func newStaleHashTestSnapshot(lastAgentModelHash string) RuntimeConfigSnapshot {
	return RuntimeConfigSnapshot{
		ModelAdapters: []ModelAdapterConfig{
			{
				DisplayName:     "Primary",
				Type:            "openai",
				BaseURL:         "https://api.primary.test/v1",
				APIKey:          "sk-primary",
				TooltipData:     "primary",
				ModelID:         "gpt-primary",
				ReasoningEffort: "medium",
				OpenAIEndpoint:  modelchannel.OpenAIEndpointResponses,
			},
			{
				DisplayName:     "Secondary",
				Type:            "openai",
				BaseURL:         "https://api.secondary.test/v1",
				APIKey:          "sk-secondary",
				TooltipData:     "secondary",
				ModelID:         "gpt-secondary",
				ReasoningEffort: "medium",
				OpenAIEndpoint:  modelchannel.OpenAIEndpointResponses,
			},
		},
		LastAgentModelHash: lastAgentModelHash,
	}
}

func newStaleHashTestService(snapshot RuntimeConfigSnapshot) *FixedChannelService {
	return NewConfigurableChannelService(func(context.Context) (RuntimeConfigSnapshot, error) {
		return snapshot, nil
	}, "")
}

// channelIDOf 计算 snapshot 中第 index 个渠道归一化后的渠道 ID。
func channelIDOf(t *testing.T, snapshot RuntimeConfigSnapshot, index int) string {
	t.Helper()
	normalized, err := NormalizeModelAdapterConfigs(snapshot.ModelAdapters)
	if err != nil {
		t.Fatalf("normalize adapters: %v", err)
	}
	return normalized[index].ID
}

func TestSelectChannelForModelValidHashHitsWithoutFallback(t *testing.T) {
	snapshot := newStaleHashTestSnapshot("")
	service := newStaleHashTestService(snapshot)

	secondaryID := channelIDOf(t, snapshot, 1)
	resolved, err := service.SelectChannelForModel(context.Background(), secondaryID)
	if err != nil {
		t.Fatalf("SelectChannelForModel: %v", err)
	}
	if resolved.Name != "Secondary" {
		t.Fatalf("resolved channel = %q, want Secondary", resolved.Name)
	}
}

func TestSelectChannelForModelStaleHashFallsBackToLastAgentChannel(t *testing.T) {
	staleHash := "08b23669dff4a927"
	snapshot := newStaleHashTestSnapshot("")
	snapshot.LastAgentModelHash = channelIDOf(t, snapshot, 1)
	service := newStaleHashTestService(snapshot)

	resolved, err := service.SelectChannelForModel(context.Background(), staleHash)
	if err != nil {
		t.Fatalf("SelectChannelForModel: %v", err)
	}
	if resolved.Name != "Secondary" {
		t.Fatalf("resolved channel = %q, want Secondary (lastAgentModelHash fallback)", resolved.Name)
	}
}

func TestSelectChannelForModelStaleHashFallsBackToFirstChannel(t *testing.T) {
	staleHash := "08b23669dff4a927"
	cases := []struct {
		name               string
		lastAgentModelHash string
	}{
		{"lastAgentModelHash 为空", ""},
		{"lastAgentModelHash 同样陈旧", "ffffffffffffffff"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			service := newStaleHashTestService(newStaleHashTestSnapshot(tc.lastAgentModelHash))
			resolved, err := service.SelectChannelForModel(context.Background(), staleHash)
			if err != nil {
				t.Fatalf("SelectChannelForModel: %v", err)
			}
			if resolved.Name != "Primary" {
				t.Fatalf("resolved channel = %q, want Primary (first-channel fallback)", resolved.Name)
			}
		})
	}
}

func TestSelectChannelForModelUnknownModelIDStillFails(t *testing.T) {
	// 普通 modelID（非 hash 形态）失配不允许静默降级，避免请求被路由到错误渠道。
	service := newStaleHashTestService(newStaleHashTestSnapshot(""))
	_, err := service.SelectChannelForModel(context.Background(), "gpt-nonexistent")
	if !errors.Is(err, ErrChannelNotAvailable) {
		t.Fatalf("err = %v, want ErrChannelNotAvailable", err)
	}
}
