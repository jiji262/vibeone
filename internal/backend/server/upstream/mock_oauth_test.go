package upstream

import (
	"encoding/json"
	"net/http/httptest"
	"testing"

	legacyruntime "cursor/internal/runtime"
)

// 续期返回的 access token 客户端会立刻按 JWT 解析并存盘:解不开就全部请求失败,只重启客户端也恢复不了。
func TestMockOAuthAlwaysReturnsParsableAccessToken(t *testing.T) {
	legacySession := "eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiJhdXRoMHx1c2VyX3JlYWwifQ.sig"
	for _, test := range []struct{ name, refresh, want string }{
		{name: "旧版会话的 refresh token 就是 JWT", refresh: legacySession, want: legacySession},
		{name: "新版设备绑定会话", refresh: "session_rt_abc123", want: legacyruntime.InjectAuthToken},
		{name: "缺少 refresh token", want: legacyruntime.InjectAuthToken},
	} {
		t.Run(test.name, func(t *testing.T) {
			body, err := json.Marshal(map[string]string{"grant_type": "refresh_token", "refresh_token": test.refresh})
			if err != nil {
				t.Fatal(err)
			}
			recorder := httptest.NewRecorder()
			if err := handleMockOAuth(&RequestContext{ResponseWriter: recorder, RequestBody: body}, nil); err != nil {
				t.Fatal(err)
			}
			var response map[string]any
			if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
				t.Fatal(err)
			}
			if response["access_token"] != test.want || response["id_token"] != test.want || response["shouldLogout"] != false {
				t.Fatalf("response = %v, want access token %q", response, test.want)
			}
			// 带上 refresh_token 会让客户端换掉原来的设备绑定会话并删除设备密钥,还原后就登不回去了。
			if _, present := response["refresh_token"]; present {
				t.Fatalf("response must not replace the refresh token: %v", response)
			}
		})
	}
}
