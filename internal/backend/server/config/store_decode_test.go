package config

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"gopkg.in/yaml.v3"
)

// semanticInvalidYAML 能通过 YAML 解析,但会被 NormalizeConfig 拒绝(未知 client)。
const semanticInvalidYAML = "clients:\n  not-a-client:\n    enabled: true\n"

// TestArchiveAgreesWithLoadOnLoadability 钉住:ArchiveIfUnloadable 与 Load 对「能否加载」用同一判据,
// 语法错误、语义错误、正常三类各判一次。只做 YAML 解析的判据会漏掉语义错误。
func TestArchiveAgreesWithLoadOnLoadability(t *testing.T) {
	cases := map[string]struct {
		body       string
		unloadable bool
	}{
		"语法错误": {body: "providers: [oops\n", unloadable: true},
		"语义错误": {body: semanticInvalidYAML, unloadable: true},
		"正常":   {body: healthTestProviderYAML, unloadable: false},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "config.yaml")
			writeConfigFile(t, path, tc.body)
			archived, err := NewStore(path, "").ArchiveIfUnloadable()
			if err != nil {
				t.Fatalf("archive: %v", err)
			}
			_, loadErr := NewStore(path, "").Load(context.Background())
			var corrupt *CorruptConfigError
			loadFailed := errors.As(loadErr, &corrupt)
			if loadFailed != tc.unloadable || (archived != "") != tc.unloadable {
				t.Fatalf("判据不一致: Load 失败=%v 另存副本=%q 期望无法加载=%v", loadFailed, archived, tc.unloadable)
			}
		})
	}
}

// TestLoadNormalPathWritesBackOnlyWhenNeeded 钉住 Load 正常路径的写回行为:缺监听地址时写回归一化结果,
// 写回后的文件再次加载逐字节不变。抽取共用判据前后都必须成立。
func TestLoadNormalPathWritesBackOnlyWhenNeeded(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	writeConfigFile(t, path, healthTestProviderYAML)
	loaded, err := NewStore(path, "").Load(context.Background())
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	want, err := yaml.Marshal(loaded)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	written, _ := os.ReadFile(path)
	if string(written) != string(want) {
		t.Fatalf("缺监听地址时应写回归一化结果:\n%s", written)
	}
	if _, err := NewStore(path, "").Load(context.Background()); err != nil {
		t.Fatalf("reload: %v", err)
	}
	if again, _ := os.ReadFile(path); string(again) != string(written) {
		t.Fatalf("已归一化的文件再次加载不应改写:\n%s", again)
	}
}
