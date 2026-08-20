package client

import "testing"

func TestDeriveCursorCAState(t *testing.T) {
	cases := []struct {
		name   string
		status CursorCAStatus
		want   CursorCAState
	}{
		{"不支持的平台优先于一切", CursorCAStatus{Supported: false, ProbeFailed: true}, CursorCAStateUnsupported},
		{"探测失败", CursorCAStatus{Supported: true, ProbeFailed: true}, CursorCAStateError},
		{"未安装", CursorCAStatus{Supported: true}, CursorCAStateUntrusted},
		{"未安装且有孤儿仍是未安装", CursorCAStatus{Supported: true, Orphans: []string{"AA"}}, CursorCAStateUntrusted},
		{"已安装无残留", CursorCAStatus{Supported: true, Trusted: true}, CursorCAStateOK},
		{"已安装但有孤儿", CursorCAStatus{Supported: true, Trusted: true, Orphans: []string{"AA"}}, CursorCAStateNeedsAttention},
		{"已安装但有 legacy", CursorCAStatus{Supported: true, Trusted: true, LegacyShared: []string{"BB"}}, CursorCAStateNeedsAttention},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := DeriveCursorCAState(tc.status); got != tc.want {
				t.Fatalf("DeriveCursorCAState() = %q, want %q", got, tc.want)
			}
		})
	}
}

// 门禁三支：不支持=放行（否则 Linux 从「写代理设置」退化成「不写」，是行为回归）；
// 探测失败=不放行（维持现状，既不写也不清）；未信任=不放行。
func TestShouldApplyProxySettings(t *testing.T) {
	cases := []struct {
		name   string
		status CursorCAStatus
		want   bool
	}{
		{"不支持的平台放行", CursorCAStatus{Supported: false}, true},
		{"已信任放行", CursorCAStatus{Supported: true, Trusted: true}, true},
		{"探测失败不放行", CursorCAStatus{Supported: true, ProbeFailed: true}, false},
		{"未信任不放行", CursorCAStatus{Supported: true}, false},
		{"探测失败优先于 Trusted 残值", CursorCAStatus{Supported: true, Trusted: true, ProbeFailed: true}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := shouldApplyProxySettings(tc.status); got != tc.want {
				t.Fatalf("shouldApplyProxySettings() = %v, want %v", got, tc.want)
			}
		})
	}
}
