package pricing

import (
	"context"
	"testing"

	"cursor/internal/appdata"
)

func TestUpdaterExposesConfiguredCommunityFetcher(t *testing.T) {
	useCommunityHome(t)
	ctx := context.Background()
	plain, err := NewUpdater(UpdateConfig{CatalogPath: appdata.UsagePriceCatalogPath()})
	if err != nil {
		t.Fatal(err)
	}
	if table, err := plain.CurrentCommunity(ctx); table != nil || err != nil {
		t.Fatalf("no fetcher: table=%v err=%v", table, err)
	}
	if status, err := plain.CommunityStatus(ctx); status != (CommunityStatus{}) || err != nil {
		t.Fatalf("no fetcher: status=%#v err=%v", status, err)
	}
	fetcher, err := NewCommunityFetcher(CommunityFetcherConfig{})
	if err != nil {
		t.Fatal(err)
	}
	updater, err := NewUpdater(UpdateConfig{CatalogPath: appdata.UsagePriceCatalogPath(), Community: fetcher})
	if err != nil {
		t.Fatal(err)
	}
	bundled, err := bundledCommunityTable()
	if err != nil {
		t.Fatal(err)
	}
	if table, err := updater.CurrentCommunity(ctx); err != nil || table != bundled {
		t.Fatalf("current community = %v, %v; want bundled", table, err)
	}
	status, err := updater.CommunityStatus(ctx)
	if err != nil || !status.Bundled || status.Entries != bundled.Len() {
		t.Fatalf("community status = %#v, %v", status, err)
	}
}
