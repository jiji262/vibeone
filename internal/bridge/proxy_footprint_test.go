package bridge

import (
	"reflect"
	"testing"
)

// ProxyService 的导出方法都会生成前端可调用的 Wails 绑定。启动残留只该由后端在 ApplicationStarted
// 里拍一次,前端只读 GetLaunchResidue;清单与全部还原照常导出。
func TestLaunchResidueCaptureIsNotABinding(t *testing.T) {
	typeOf := reflect.TypeOf((*ProxyService)(nil))
	if _, exported := typeOf.MethodByName("CaptureLaunchResidue"); exported {
		t.Fatal("CaptureLaunchResidue 不应是 ProxyService 的导出方法(会成为前端绑定)")
	}
	for _, name := range []string{"GetLaunchResidue", "GetManagedFootprint", "RestoreAllManaged"} {
		if _, exported := typeOf.MethodByName(name); !exported {
			t.Fatalf("%s 应导出给前端", name)
		}
	}
}
