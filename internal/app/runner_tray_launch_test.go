package app

import (
	"fmt"
	"testing"
)

// 启动残留必须在后台自启之前同步拍下:自启成功会按开关重新接管,之后再拍就分不清
// 哪些是上次退出留下的。用记录顺序的 spawn 替身做确定性断言,不靠时间窗。
func TestLaunchResidueCapturedBeforeAutostart(t *testing.T) {
	var order []string
	original := spawnAutostart
	t.Cleanup(func() { spawnAutostart = original })
	spawnAutostart = func(autostart func()) {
		order = append(order, "spawn-autostart")
		autostart()
	}

	captureResidueThenAutostart(
		func() { order = append(order, "capture") },
		func() { order = append(order, "autostart") },
	)
	if got := fmt.Sprint(order); got != "[capture spawn-autostart autostart]" {
		t.Fatalf("应先拍启动残留、再在后台自启, got %s", got)
	}
}
