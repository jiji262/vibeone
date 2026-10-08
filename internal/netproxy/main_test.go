package netproxy

import (
	"testing"

	"cursor/internal/testhome"
)

// netproxy 经 logger 间接解析主目录(app.log 落在 ~/.vibeone/logs),必须隔离。
func TestMain(m *testing.M) {
	testhome.Main(m)
}
