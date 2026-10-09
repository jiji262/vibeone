package pricing

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"cursor/internal/appdata"
)

type testClock struct {
	mu  sync.Mutex
	now time.Time
}

func (clock *testClock) Now() time.Time {
	clock.mu.Lock()
	defer clock.mu.Unlock()
	return clock.now
}

func (clock *testClock) set(now time.Time) {
	clock.mu.Lock()
	clock.now = now
	clock.mu.Unlock()
}

type communityHandler struct {
	mu       sync.Mutex
	respond  http.HandlerFunc
	requests []*http.Request
}

func (handler *communityHandler) ServeHTTP(writer http.ResponseWriter, request *http.Request) {
	handler.mu.Lock()
	handler.requests = append(handler.requests, request.Clone(context.Background()))
	respond := handler.respond
	handler.mu.Unlock()
	respond(writer, request)
}

func (handler *communityHandler) set(respond http.HandlerFunc) {
	handler.mu.Lock()
	handler.respond = respond
	handler.mu.Unlock()
}

func (handler *communityHandler) count() int {
	handler.mu.Lock()
	defer handler.mu.Unlock()
	return len(handler.requests)
}

func (handler *communityHandler) last() *http.Request {
	handler.mu.Lock()
	defer handler.mu.Unlock()
	return handler.requests[len(handler.requests)-1]
}

func serveCommunity(payload []byte, etag string) http.HandlerFunc {
	return func(writer http.ResponseWriter, request *http.Request) {
		if etag != "" && request.Header.Get("If-None-Match") == etag {
			writer.WriteHeader(http.StatusNotModified)
			return
		}
		if etag != "" {
			writer.Header().Set("ETag", etag)
		}
		_, _ = writer.Write(payload)
	}
}

func serveStatus(status int) http.HandlerFunc {
	return func(writer http.ResponseWriter, _ *http.Request) { writer.WriteHeader(status) }
}

// fixtureEntryCount 让首次下载不触发「比内置副本少一半」的骤减校验。
func fixtureEntryCount(t *testing.T) int {
	t.Helper()
	bundled, err := bundledCommunityTable()
	if err != nil {
		t.Fatal(err)
	}
	return max(MinCommunityEntries, bundled.Len())
}

func sha256Hex(payload []byte) string {
	sum := sha256.Sum256(payload)
	return hex.EncodeToString(sum[:])
}

type refreshRig struct {
	handler *communityHandler
	clock   *testClock
	fetcher *CommunityFetcher
	server  *httptest.Server
}

func newRefreshRig(t *testing.T, respond http.HandlerFunc) refreshRig {
	t.Helper()
	useCommunityHome(t)
	rig := refreshRig{handler: &communityHandler{respond: respond}, clock: &testClock{now: testCommunityNow}}
	rig.server = httptest.NewServer(rig.handler)
	t.Cleanup(rig.server.Close)
	rig.fetcher = newTestCommunityFetcher(t, rig.server, rig.clock.Now)
	return rig
}

func TestRefreshInstallsCommunityTableAndPrefersItOverBundled(t *testing.T) {
	payload := communityFixture(t, fixtureEntryCount(t), "first")
	rig := newRefreshRig(t, serveCommunity(payload, `"v1"`))
	ctx := context.Background()
	if changed, err := rig.fetcher.Refresh(ctx, false); err != nil || !changed {
		t.Fatalf("first refresh changed=%v err=%v", changed, err)
	}
	table, err := rig.fetcher.Current(ctx)
	if err != nil || table.SHA256 != sha256Hex(payload) {
		t.Fatalf("current = %v, %v; want downloaded copy", table, err)
	}
	status, err := rig.fetcher.Status(ctx)
	if err != nil || status.Bundled || !status.FetchedAt.Equal(testCommunityNow) || status.Entries != table.Len() {
		t.Fatalf("status = %#v, %v", status, err)
	}
	reloaded, err := newTestCommunityFetcher(t, rig.server, rig.clock.Now).Current(ctx)
	if err != nil || reloaded.SHA256 != table.SHA256 {
		t.Fatalf("fresh process current = %v, %v", reloaded, err)
	}
}

func TestRefreshSendsETagAndKeepsCopyOnNotModified(t *testing.T) {
	payload := communityFixture(t, fixtureEntryCount(t), "etag")
	rig := newRefreshRig(t, serveCommunity(payload, `"v1"`))
	ctx := context.Background()
	if _, err := rig.fetcher.Refresh(ctx, false); err != nil {
		t.Fatal(err)
	}
	later := testCommunityNow.Add(25 * time.Hour)
	rig.clock.set(later)
	changed, err := rig.fetcher.Refresh(ctx, false)
	if err != nil || changed {
		t.Fatalf("304 refresh changed=%v err=%v", changed, err)
	}
	if got := rig.handler.last().Header.Get("If-None-Match"); got != `"v1"` {
		t.Fatalf("If-None-Match = %q", got)
	}
	status, err := rig.fetcher.Status(ctx)
	if err != nil || status.SHA256 != sha256Hex(payload) || !status.FetchedAt.Equal(later) {
		t.Fatalf("status after 304 = %#v, %v", status, err)
	}
}

// 任一校验不过都保留上次的好副本,并按「没拿到 / 拿到但不合格」分类,供「立即更新」报给用户。
func TestRefreshKeepsLastGoodCopyWhenCandidateIsRejected(t *testing.T) {
	good := max(4*MinCommunityEntries, fixtureEntryCount(t))
	cases := []struct {
		name    string
		respond http.HandlerFunc
		kind    error
		wantErr string
	}{
		{"http_error", serveStatus(http.StatusBadGateway), ErrCommunityFetchFailed, "HTTP 502"},
		{"oversize", serveCommunity(bytes.Repeat([]byte(" "), MaxCommunityTableBytes+1), ""), ErrCommunityTableRejected, "exceed"},
		{"invalid_json", serveCommunity([]byte("{"), ""), ErrCommunityTableRejected, "parse community prices"},
		{"not_object", serveCommunity([]byte("[]"), ""), ErrCommunityTableRejected, "parse community prices"},
		{"too_few", serveCommunity(communityFixture(t, MinCommunityEntries-1, "few"), ""), ErrCommunityTableRejected, "usable entries"},
		{"shrink", serveCommunity(communityFixture(t, good/communityShrinkDivisor-1, "shrink"), ""), ErrCommunityTableRejected, "shrank"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			goodPayload := communityFixture(t, good, "good")
			rig := newRefreshRig(t, serveCommunity(goodPayload, ""))
			ctx := context.Background()
			if _, err := rig.fetcher.Refresh(ctx, true); err != nil {
				t.Fatal(err)
			}
			rig.handler.set(tc.respond)
			_, err := rig.fetcher.Refresh(ctx, true)
			if !errors.Is(err, tc.kind) || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("rejected refresh err = %v, want %v containing %q", err, tc.kind, tc.wantErr)
			}
			table, err := rig.fetcher.Current(ctx)
			if err != nil || table.SHA256 != sha256Hex(goodPayload) {
				t.Fatalf("current after rejection = %v, %v", table, err)
			}
			onDisk, _, err := (communityStorage{}).readPayload()
			if err != nil || sha256Hex(onDisk) != sha256Hex(goodPayload) {
				t.Fatalf("good copy on disk was replaced: %v", err)
			}
		})
	}
}

func TestRefreshWaitsADayAfterSuccessAndAnHourAfterFailure(t *testing.T) {
	rig := newRefreshRig(t, serveCommunity(communityFixture(t, fixtureEntryCount(t), "due"), ""))
	ctx := context.Background()
	step := func(offset time.Duration, wantRequests int) {
		t.Helper()
		rig.clock.set(testCommunityNow.Add(offset))
		_, _ = rig.fetcher.Refresh(ctx, false)
		if got := rig.handler.count(); got != wantRequests {
			t.Fatalf("at +%s requests = %d, want %d", offset, got, wantRequests)
		}
	}
	step(0, 1)
	step(30*time.Minute, 1)
	step(23*time.Hour, 1)
	rig.handler.set(serveStatus(http.StatusBadGateway))
	step(24*time.Hour, 2)
	step(24*time.Hour+30*time.Minute, 2)
	step(25*time.Hour+time.Minute, 3)
}

func TestCurrentFallsBackToBundledWhenDownloadedCopyIsCorrupt(t *testing.T) {
	rig := newRefreshRig(t, serveCommunity(communityFixture(t, fixtureEntryCount(t), "corrupt"), ""))
	ctx := context.Background()
	bundled, err := bundledCommunityTable()
	if err != nil {
		t.Fatal(err)
	}
	if table, err := rig.fetcher.Current(ctx); err != nil || table != bundled {
		t.Fatalf("no download yet: current = %v, %v; want bundled", table, err)
	}
	if _, err := rig.fetcher.Refresh(ctx, true); err != nil {
		t.Fatal(err)
	}
	if err := publishCommunityFile(appdata.UsageCommunityPricePath(), []byte("{}")); err != nil {
		t.Fatal(err)
	}
	fresh := newTestCommunityFetcher(t, rig.server, rig.clock.Now)
	table, err := fresh.Current(ctx)
	if err != nil || table != bundled {
		t.Fatalf("corrupt copy: current = %v, %v; want bundled", table, err)
	}
	status, err := fresh.Status(ctx)
	if err != nil || !status.Bundled || !status.FetchedAt.IsZero() {
		t.Fatalf("corrupt copy status = %#v, %v", status, err)
	}
}

func TestCurrentParsesEachDownloadedCopyOnce(t *testing.T) {
	rig := newRefreshRig(t, serveCommunity(communityFixture(t, fixtureEntryCount(t), "cache"), ""))
	ctx := context.Background()
	if _, err := rig.fetcher.Refresh(ctx, true); err != nil {
		t.Fatal(err)
	}
	first, err := rig.fetcher.Current(ctx)
	if err != nil {
		t.Fatal(err)
	}
	second, err := rig.fetcher.Current(ctx)
	if err != nil || first != second {
		t.Fatal("same sha256 must reuse the parsed table")
	}
	rig.handler.set(serveCommunity(communityFixture(t, fixtureEntryCount(t), "cache-next"), ""))
	if changed, err := rig.fetcher.Refresh(ctx, true); err != nil || !changed {
		t.Fatalf("content change refresh changed=%v err=%v", changed, err)
	}
	if third, _ := rig.fetcher.Current(ctx); third == first {
		t.Fatal("changed content still served from the old cache")
	}
}
