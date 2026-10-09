package pricing

import (
	"context"
	"testing"
	"time"

	"cursor/internal/appdata"
)

// repairCases:上游带 ETag(会回 304)与不带 ETag(回同样的内容)两种形态。
var repairCases = []struct {
	name string
	etag string
}{
	{"etag_304", `"v1"`},
	{"no_etag", ""},
}

// 本地副本坏了而上游没变:不能带 If-None-Match 换来 304,要拿完整内容重写副本,Current 回到下载的副本。
func TestRefreshRepairsCorruptCopyWhenUpstreamIsUnchanged(t *testing.T) {
	for _, tc := range repairCases {
		t.Run(tc.name, func(t *testing.T) {
			payload := communityFixture(t, fixtureEntryCount(t), "repair")
			rig := newRefreshRig(t, serveCommunity(payload, tc.etag))
			ctx := context.Background()
			if _, err := rig.fetcher.Refresh(ctx, true); err != nil {
				t.Fatal(err)
			}
			if err := publishCommunityFile(appdata.UsageCommunityPricePath(), []byte("{}")); err != nil {
				t.Fatal(err)
			}
			fresh := newTestCommunityFetcher(t, rig.server, rig.clock.Now)
			assertCurrentIsBundled(t, fresh)
			changed, err := fresh.Refresh(ctx, true)
			if err != nil || !changed {
				t.Fatalf("repair refresh changed=%v err=%v; want the corrupt copy rewritten", changed, err)
			}
			if got := rig.handler.last().Header.Get("If-None-Match"); got != "" {
				t.Fatalf("corrupt copy still sent If-None-Match %q", got)
			}
			assertCurrentIsDownloaded(t, fresh, payload)
			onDisk, _, err := (communityStorage{}).readPayload()
			if err != nil || sha256Hex(onDisk) != sha256Hex(payload) {
				t.Fatalf("corrupt copy on disk was not rewritten: %v", err)
			}
		})
	}
}

// 一时读失败(副本本身完好):304 或同内容的成功拉取核对过副本后,Current 要重读,不能整个进程停在内置副本。
func TestRefreshClearsReadFailureOnceCopyIsVerified(t *testing.T) {
	for _, tc := range repairCases {
		t.Run(tc.name, func(t *testing.T) {
			payload := communityFixture(t, fixtureEntryCount(t), "transient")
			rig := newRefreshRig(t, serveCommunity(payload, tc.etag))
			ctx := context.Background()
			if _, err := rig.fetcher.Refresh(ctx, true); err != nil {
				t.Fatal(err)
			}
			fresh := newTestCommunityFetcher(t, rig.server, rig.clock.Now)
			failCurrentOnce(t, fresh, payload)
			changed, err := fresh.Refresh(ctx, true)
			if err != nil || changed {
				t.Fatalf("intact copy refresh changed=%v err=%v; want nothing rewritten", changed, err)
			}
			if got := rig.handler.last().Header.Get("If-None-Match"); got != tc.etag {
				t.Fatalf("intact copy If-None-Match = %q, want %q", got, tc.etag)
			}
			assertCurrentIsDownloaded(t, fresh, payload)
		})
	}
}

// 读失败的标记有期限:期限内不反复读盘、刷日志;过了期限重读,一时的读失败不会把进程钉在内置副本上。
func TestCurrentRereadsFailedCopyAfterReloadInterval(t *testing.T) {
	payload := communityFixture(t, fixtureEntryCount(t), "reload")
	rig := newRefreshRig(t, serveCommunity(payload, ""))
	if _, err := rig.fetcher.Refresh(context.Background(), true); err != nil {
		t.Fatal(err)
	}
	fresh := newTestCommunityFetcher(t, rig.server, rig.clock.Now)
	failCurrentOnce(t, fresh, payload)
	rig.clock.set(testCommunityNow.Add(communityReloadInterval - time.Second))
	assertCurrentIsBundled(t, fresh)
	rig.clock.set(testCommunityNow.Add(communityReloadInterval))
	assertCurrentIsDownloaded(t, fresh, payload)
}

// failCurrentOnce 让 fetcher 读一次坏副本(记下读失败),再把完好的副本放回去,模拟一时的读失败。
func failCurrentOnce(t *testing.T, fetcher *CommunityFetcher, payload []byte) {
	t.Helper()
	path := appdata.UsageCommunityPricePath()
	if err := publishCommunityFile(path, []byte("{}")); err != nil {
		t.Fatal(err)
	}
	assertCurrentIsBundled(t, fetcher)
	if err := publishCommunityFile(path, payload); err != nil {
		t.Fatal(err)
	}
	assertCurrentIsBundled(t, fetcher)
}

func assertCurrentIsBundled(t *testing.T, fetcher *CommunityFetcher) {
	t.Helper()
	bundled, err := bundledCommunityTable()
	if err != nil {
		t.Fatal(err)
	}
	if table, err := fetcher.Current(context.Background()); err != nil || table != bundled {
		t.Fatalf("current sha256 = %s, err = %v; want the bundled copy", communityTableSHA(table), err)
	}
}

func assertCurrentIsDownloaded(t *testing.T, fetcher *CommunityFetcher, payload []byte) {
	t.Helper()
	table, err := fetcher.Current(context.Background())
	if err != nil || communityTableSHA(table) != sha256Hex(payload) {
		t.Fatalf("current sha256 = %s, err = %v; want the downloaded copy %s",
			communityTableSHA(table), err, sha256Hex(payload))
	}
}

func communityTableSHA(table *CommunityTable) string {
	if table == nil {
		return "<nil>"
	}
	return table.SHA256
}
