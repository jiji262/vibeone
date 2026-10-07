package relay

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
)

// tuningMaxTokens 是夹具渠道的 AnthropicMaxTokens:请求的 max_tokens 更大,应用调参后被收紧到它。
const tuningMaxTokens = 10

// TestClaudeTuningAppliesWhereItDidBefore 是旧行为钉子(在收口前的代码上同样通过):
// 渠道调参按收口前的判据只作用于以 /v1/messages 结尾的子路径,边角路径照旧;
// 上游路径也不变(/v1/messages/ 仍落到 messages 端点)。
func TestClaudeTuningAppliesWhereItDidBefore(t *testing.T) {
	type arrival struct {
		path      string
		maxTokens float64
	}
	var mu sync.Mutex
	got := map[string]arrival{}
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var payload map[string]any
		_ = json.Unmarshal(body, &payload)
		maxTokens, _ := payload["max_tokens"].(float64)
		mu.Lock()
		got[r.URL.Query().Get("case")] = arrival{path: r.URL.Path, maxTokens: maxTokens}
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"msg_1"}`))
	}))
	defer upstream.Close()
	host := bindClaudeTuningFixture(t, upstream.URL)
	cases := []struct {
		path string
		want arrival
	}{
		{"/claude/v1/messages", arrival{"/v1/messages", tuningMaxTokens}},
		{"/claude/v1/messages/count_tokens", arrival{"/v1/messages/count_tokens", 100}},
		{"/claude/v1/messages/", arrival{"/v1/messages", 100}},
		{"/claude/x/v1/messages", arrival{"/x/v1/messages", tuningMaxTokens}},
	}
	for index, tc := range cases {
		request := httptest.NewRequest(http.MethodPost, tc.path+"?case="+strconv.Itoa(index),
			strings.NewReader(`{"model":"vibeone-haiku","max_tokens":100,"messages":[]}`))
		recorder := httptest.NewRecorder()
		host.mux.ServeHTTP(recorder, request)
		mu.Lock()
		arrived, ok := got[strconv.Itoa(index)]
		mu.Unlock()
		if recorder.Code != http.StatusOK || !ok || arrived != tc.want {
			t.Errorf("%s: status=%d 到达=%t got=%+v, want %+v", tc.path, recorder.Code, ok, arrived, tc.want)
		}
	}
}

// bindClaudeTuningFixture 在 bindClaudeFixture 上给全部模型设 AnthropicMaxTokens。
func bindClaudeTuningFixture(t *testing.T, upstreamURL string) *Host {
	t.Helper()
	host := bindClaudeFixture(t, upstreamURL)
	cfg := host.configs.Current()
	for index := range cfg.Providers[0].Models {
		cfg.Providers[0].Models[index].AnthropicMaxTokens = tuningMaxTokens
	}
	if _, err := host.configs.Save(context.Background(), cfg); err != nil {
		t.Fatalf("save tuning: %v", err)
	}
	return host
}
