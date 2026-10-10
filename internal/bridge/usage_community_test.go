package bridge

import (
	"strings"
	"testing"

	"cursor/internal/usage/pricing"
)

// 内置社区价副本的 MIT 声明经这个方法交给设置 › 用量显示;它是静态文本,不经用量 agent,
// agent 不可用时也要拿得到。
func TestGetUsageCommunityPriceNoticeReturnsBundledNotice(t *testing.T) {
	service := newBridgeForTest(t, &bridgeClientStub{}, &agentControlStub{}, UsageServiceConfig{})
	notice := service.GetUsageCommunityPriceNotice()
	if notice != pricing.CommunityNotice() {
		t.Fatalf("bridge notice differs from the embedded NOTICE (%d bytes)", len(notice))
	}
	for _, phrase := range []string{"Copyright (c) 2023 Berri AI", "Permission is hereby granted", "BerriAI/litellm"} {
		if !strings.Contains(notice, phrase) {
			t.Errorf("bridge notice is missing %q", phrase)
		}
	}
}
