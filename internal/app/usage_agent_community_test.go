package app

import (
	"context"
	"testing"
	"time"

	"cursor/internal/appdata"
	"cursor/internal/usage/pricing"
	"cursor/internal/usage/store"
)

// 生产接线:适配器带着社区价格表拉取器,设置投影能读到内置副本(还没下载过,没有拉取时间)。
func TestUsageAgentAdaptersProjectBundledCommunityTable(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	if err := appdata.EnsureAssistantHome(); err != nil {
		t.Fatal(err)
	}
	database, err := store.Open(context.Background(), appdata.UsageDatabasePath())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = database.Close() })
	database.AwaitStartupMaintenance()
	adapters, err := buildUsageAgentAdapters(database, store.NewBlobStore())
	if err != nil {
		t.Fatal(err)
	}
	if adapters.community == nil {
		t.Fatal("usage adapters are missing the community price fetcher")
	}
	view, err := adapters.pricing.ProjectRoot(context.Background(), pricing.SettingsProjectionInput{At: time.Now().UTC()})
	if err != nil {
		t.Fatal(err)
	}
	if view.CommunityTable.Entries < pricing.MinCommunityEntries || view.CommunityTable.FetchedAt != nil {
		t.Fatalf("community table = %#v", view.CommunityTable)
	}
}
