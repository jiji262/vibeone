package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"cursor/internal/testhome"
)

func TestMain(m *testing.M) {
	testhome.Main(m)
}

func TestReleaseVersionMatchesTagFormat(t *testing.T) {
	for _, input := range []string{"0.2.0", "v0.2.0", "0.2", "../current", "0.2.0-rc", "0.2.0 extra", "1.2.3/asset", ""} {
		t.Run(input, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "config.yml")
			content := "info:\n  version: '" + input + "'\n"
			if err := os.WriteFile(path, []byte(content), 0600); err != nil {
				t.Fatal(err)
			}
			version, err := readVersion(path)
			want := input == "0.2.0" || input == "v0.2.0"
			if want != (err == nil) || (want && version != "0.2.0") {
				t.Fatalf("readVersion(%q) = %q, %v", input, version, err)
			}
		})
	}
}

func TestManifestAssetOnlyAcceptsNonemptyRegularFile(t *testing.T) {
	dir := t.TempDir()
	const name = "vibeone-0.2.0-linux-amd64.tar.gz"
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := buildManifestAsset(path, "jiji262/vibeone", "0.2.0"); err == nil {
		t.Error("不能发布空文件")
	}
	if err := os.WriteFile(path, []byte("abc"), 0600); err != nil {
		t.Fatal(err)
	}
	asset, err := buildManifestAsset(path, "jiji262/vibeone", "0.2.0")
	if err != nil {
		t.Fatal(err)
	}
	const checksum = "sha256:ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad"
	if asset.Size != 3 || asset.Checksum != checksum || !strings.HasSuffix(asset.URL, "/v0.2.0/"+name) {
		t.Fatalf("错误的清单条目 %+v", asset)
	}
	link := filepath.Join(dir, "link")
	if err := os.Symlink(path, link); err == nil {
		if _, err := buildManifestAsset(link, "jiji262/vibeone", "0.2.0"); err == nil {
			t.Error("不能发布符号链接指向的文件")
		}
	}
}
