package app

import "testing"

func TestSystemIANATimezonePrefersRealZoneName(t *testing.T) {
	t.Setenv("TZ", "Asia/Shanghai")
	if got := systemIANATimezone(); got != "Asia/Shanghai" {
		t.Fatalf("TZ 环境变量应被采纳, 得到 %q", got)
	}
}

// 关键回归:time.Local.String() 在未设 TZ 时返回字面量 "Local",拿它去建缓存
// 等于建了一份前端永远不会查的桶(前端用 Intl 给出的 IANA 名)。
func TestSystemIANATimezoneNeverReturnsLocalLiteral(t *testing.T) {
	t.Setenv("TZ", "")
	got := systemIANATimezone()
	if got == "Local" {
		t.Fatal("返回了字面量 Local,前端不会用这个名字查缓存")
	}
	if got != "" && !validIANAZone(got) {
		t.Fatalf("返回了不可解析的时区 %q", got)
	}
}

func TestSystemIANATimezoneIgnoresPosixStyleTZ(t *testing.T) {
	t.Setenv("TZ", "CST-8")
	if got := systemIANATimezone(); got == "CST-8" {
		t.Fatal("POSIX 风格 TZ 不是 IANA 名,不该直接采纳")
	}
}
