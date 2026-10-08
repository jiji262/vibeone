package config

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"testing"
	"time"

	"gopkg.in/yaml.v3"
)

// marshalRestoreTestConfig 生成一份按 Store.Save 同样方式序列化的配置文本。
func marshalRestoreTestConfig(t *testing.T, providers ...ProviderConfig) string {
	t.Helper()
	cfg := DefaultConfig()
	cfg.Providers = providers
	normalized, err := NormalizeConfig(cfg)
	if err != nil {
		t.Fatalf("normalize: %v", err)
	}
	data, err := yaml.Marshal(normalized)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	return string(data)
}

// futureVersionConfig 模拟更新版本写出的恢复点:凭据来源是本版本不认识的取值。
const futureVersionConfig = `providers:
  - displayName: Future
    type: openai
    baseURL: https://api.example.com/v1
    apiKey: sk-future
    credentialSource: future-source
    models:
      - modelID: gpt-future
        displayName: gpt-future
        enabled: true
`

// TestListRestorePointsNewestFirst 钉住:列表按时间从新到旧,带渠道数;读不了的标成不可用;用户文件不在列表里。
func TestListRestorePointsNewestFirst(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	store := NewStore(path, "")
	older := restoreTestBaseStamp
	newer := restoreTestBaseStamp + 1
	seedRestorePoint(t, path, older, marshalRestoreTestConfig(t, restoreTestProvider("alpha", "sk-a"), restoreTestProvider("beta", "sk-b")))
	seedRestorePoint(t, path, newer, futureVersionConfig)
	if err := os.WriteFile(path+".bak-mine", []byte("mine\n"), 0o600); err != nil {
		t.Fatalf("write user file: %v", err)
	}

	points, err := store.ListRestorePoints()
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	want := []RestorePoint{
		{ID: strconv.FormatInt(newer, 10), CreatedAt: time.Unix(0, newer), Loadable: false},
		{ID: strconv.FormatInt(older, 10), CreatedAt: time.Unix(0, older), ProviderCount: 2, Loadable: true},
	}
	if len(points) != len(want) {
		t.Fatalf("恢复点数量不符: %+v", points)
	}
	for index := range want {
		got := points[index]
		if got.ID != want[index].ID || !got.CreatedAt.Equal(want[index].CreatedAt) ||
			got.ProviderCount != want[index].ProviderCount || got.Loadable != want[index].Loadable {
			t.Fatalf("第 %d 个恢复点不符: got %+v want %+v", index, got, want[index])
		}
	}
}

// TestReadRestorePointReturnsNormalizedConfig 钉住:能加载的恢复点读出归一化后的配置。
func TestReadRestorePointReturnsNormalizedConfig(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	stamp := restoreTestBaseStamp
	seedRestorePoint(t, path, stamp, marshalRestoreTestConfig(t, restoreTestProvider("alpha", "sk-a")))
	cfg, err := NewStore(path, "").ReadRestorePoint(strconv.FormatInt(stamp, 10))
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if len(cfg.Providers) != 1 || cfg.Providers[0].APIKey != "sk-a" || cfg.Providers[0].ID == "" {
		t.Fatalf("读出的配置不符: %+v", cfg.Providers)
	}
}

// TestReadRestorePointRejectsNewerVersionWithoutWriting 钉住:过不了 NormalizeConfig 的恢复点被拒绝,且零写入。
func TestReadRestorePointRejectsNewerVersionWithoutWriting(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	store := NewStore(path, "")
	if _, err := store.Save(context.Background(), DefaultConfig()); err != nil {
		t.Fatalf("seed: %v", err)
	}
	stamp := restoreTestBaseStamp
	seedRestorePoint(t, path, stamp, futureVersionConfig)
	before := readBytes(t, path)
	namesBefore := dirNames(t, dir)

	if _, err := store.ReadRestorePoint(strconv.FormatInt(stamp, 10)); err == nil {
		t.Fatalf("更新版本的恢复点应被拒绝")
	}
	if string(readBytes(t, path)) != string(before) || !slices.Equal(dirNames(t, dir), namesBefore) {
		t.Fatalf("拒绝时不应有任何写入")
	}
}

// TestReadRestorePointRejectsInvalidIDs 钉住:ID 只认 19 位数字,防止经 ID 读到恢复点以外的文件。
func TestReadRestorePointRejectsInvalidIDs(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	store := NewStore(path, "")
	if _, err := store.Save(context.Background(), DefaultConfig()); err != nil {
		t.Fatalf("seed: %v", err)
	}
	for _, id := range []string{"", "mine", "20240101", "../config.yaml", "1000000000000000000/../x", "-100000000000000000", "1000000000000000099"} {
		if _, err := store.ReadRestorePoint(id); err == nil {
			t.Fatalf("ID %q 应被拒绝", id)
		}
	}
}

// TestCreateRestorePointCopiesCurrentFileOnce 钉住:强制留恢复点时复制当前文件,同样内容只留一份;文件不存在时什么都不做。
func TestCreateRestorePointCopiesCurrentFileOnce(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	store := NewStore(path, "")
	if created, err := store.CreateRestorePoint(); err != nil || created != "" {
		t.Fatalf("文件不存在时不应留恢复点: %q %v", created, err)
	}
	if _, err := store.Save(context.Background(), DefaultConfig()); err != nil {
		t.Fatalf("seed: %v", err)
	}
	first, err := store.CreateRestorePoint()
	if err != nil || first == "" {
		t.Fatalf("create: %q %v", first, err)
	}
	second, err := store.CreateRestorePoint()
	if err != nil || second != first {
		t.Fatalf("同样内容应复用已有恢复点: %q vs %q (%v)", second, first, err)
	}
	if string(readBytes(t, first)) != string(readBytes(t, path)) {
		t.Fatalf("恢复点应与当前文件逐字节一致")
	}
	assertOwnerOnly(t, first)
}
