package bridge

import "testing"

// 桥接层只做转发：Wails 绑定从这里生成，前端调用的就是这个方法。
func TestResolveModelCapabilitiesDelegatesToClient(t *testing.T) {
	views := (&ProxyService{}).ResolveModelCapabilities([]ModelCapabilityQuery{{Type: "openai", ModelID: "gpt-4.1"}})
	if len(views) != 1 || views[0].EffectiveContextWindow != 1_047_576 || views[0].ContextSource != "exact" {
		t.Fatalf("views = %+v", views)
	}
}
