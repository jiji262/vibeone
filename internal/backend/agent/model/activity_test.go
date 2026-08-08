package modeladapter

import (
	"context"
	"testing"
	"time"

	legacyruntime "cursor/internal/runtime"
)

// TestMarkProviderActivityRecordsAndReadsBack 验证登记表本身的读写语义:空 key
// 跳过登记、非空 key 写入后可读回、未登记 key 恒返回 0。用测试专属 key,避免
// 与包内其它测试共享的全局登记表产生跨用例污染。
func TestMarkProviderActivityRecordsAndReadsBack(t *testing.T) {
	const key = "activity-test-only-key"
	if got := ProviderActivityUnix(key); got != 0 {
		t.Fatalf("未登记的 key 应返回 0,得到 %d", got)
	}
	MarkProviderActivity("")
	if got := ProviderActivityUnix(""); got != 0 {
		t.Fatalf("空 key 不应被登记,得到 %d", got)
	}
	startUnix := time.Now().Unix()
	MarkProviderActivity(key)
	if got := ProviderActivityUnix(key); got < startUnix {
		t.Fatalf("登记后应可读回时间戳,得到 %d,测试开始于 %d", got, startUnix)
	}
}

// fakeActivityAdapter 是仅用于验证 Router.Stream 是否登记活跃度的哑适配器,
// 不发出任何真实请求。
type fakeActivityAdapter struct{}

func (fakeActivityAdapter) Stream(context.Context, StreamRequest, func(ModelEvent) error) error {
	return nil
}

// fakeActivityResolver 返回固定的已解析渠道,CredentialSource 用测试专属值,
// 避免与生产的 local-codex 常量共享登记表键。
type fakeActivityResolver struct {
	channel *legacyruntime.ResolvedChannel
}

func (f *fakeActivityResolver) SelectChannelForModel(context.Context, string) (*legacyruntime.ResolvedChannel, error) {
	return f.channel, nil
}

func (f *fakeActivityResolver) ProviderStreamIdleTimeout(context.Context) time.Duration {
	return 0
}

// TestRouterStreamMarksProviderActivity 验证 Cursor 私有协议路径的汇合点
// (Router.Stream)在真正派发给适配器前登记了渠道级活跃度。
func TestRouterStreamMarksProviderActivity(t *testing.T) {
	const credentialSource = "router-activity-test-only"
	router := &Router{
		openai:    fakeActivityAdapter{},
		anthropic: fakeActivityAdapter{},
		resolver: &fakeActivityResolver{channel: &legacyruntime.ResolvedChannel{
			Provider:         "openai",
			CredentialSource: credentialSource,
			Model:            "test-model",
		}},
	}
	startUnix := time.Now().Unix()
	if err := router.Stream(context.Background(), StreamRequest{ModelID: "test-model"}, func(ModelEvent) error { return nil }); err != nil {
		t.Fatalf("Stream 不应报错: %v", err)
	}
	if got := ProviderActivityUnix(credentialSource); got < startUnix {
		t.Fatalf("Stream 后应登记渠道活跃度,得到 %d,测试开始于 %d", got, startUnix)
	}
}
