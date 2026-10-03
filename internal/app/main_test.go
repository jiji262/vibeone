package app

import (
	"testing"

	"cursor/internal/testhome"
)

func TestMain(m *testing.M) {
	// 需要真实主目录的 env-gated 探针在测试内调用 testhome.RealHome,不在这里整包放行。
	testhome.Main(m)
}
