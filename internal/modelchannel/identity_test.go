package modelchannel

import "testing"

func TestIsChannelHashRef(t *testing.T) {
	cases := []struct {
		name  string
		input string
		want  bool
	}{
		{"合法渠道 hash", "08b23669dff4a927", true},
		{"带空白的合法 hash", "  b8bea630e89c0570  ", true},
		{"meta alias", "fast", false},
		{"普通 modelID", "gpt-4o", false},
		{"长度不足", "08b23669dff4a92", false},
		{"长度超出", "08b23669dff4a9270", false},
		{"含非 hex 字符", "08b23669dff4a92g", false},
		{"大写 hex 不视为渠道 hash", "08B23669DFF4A927", false},
		{"空字符串", "", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := IsChannelHashRef(tc.input); got != tc.want {
				t.Fatalf("IsChannelHashRef(%q) = %v, want %v", tc.input, got, tc.want)
			}
		})
	}
}
