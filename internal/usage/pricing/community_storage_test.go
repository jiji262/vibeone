package pricing

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"

	"cursor/internal/appdata"
)

// storageGuardTimeout 只是挂起守卫:两把锁互不阻塞时立即拿到。
const storageGuardTimeout = 10 * time.Second

var testCommunityNow = time.Date(2026, 10, 9, 8, 0, 0, 0, time.UTC)

// useCommunityHome 让本测试走 appdata 的 secure 分支(生产唯一的分支)。
func useCommunityHome(t *testing.T) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	if err := appdata.EnsureUsageSubdir("tmp"); err != nil {
		t.Fatal(err)
	}
}

func TestCommunityStorageRoundTripsPayloadAndMeta(t *testing.T) {
	useCommunityHome(t)
	storage := communityStorage{}
	if meta, err := storage.readMeta(); err != nil || meta != (communityMeta{}) {
		t.Fatalf("missing meta = %#v, %v", meta, err)
	}
	if _, exists, err := storage.readPayload(); exists || err != nil || storage.payloadMatches(strings.Repeat("a", 64)) {
		t.Fatalf("missing payload exists=%v err=%v", exists, err)
	}
	payload := []byte(`{"gpt-x":{}}`)
	want := communityMeta{ETag: `"v1"`, LastAttemptAt: testCommunityNow, LastSuccessAt: testCommunityNow,
		SHA256: strings.Repeat("a", 64), Entries: 60}
	if err := storage.writePayload(payload); err != nil {
		t.Fatal(err)
	}
	if err := storage.writeMeta(want); err != nil {
		t.Fatal(err)
	}
	got, err := storage.readMeta()
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("meta = %#v, %v; want %#v", got, err, want)
	}
	own := sha256.Sum256(payload)
	read, exists, err := storage.readPayload()
	if err != nil || !exists || string(read) != string(payload) || !storage.payloadMatches(hex.EncodeToString(own[:])) {
		t.Fatalf("payload = %q exists=%v err=%v", read, exists, err)
	}
	if storage.payloadMatches(want.SHA256) || storage.payloadMatches("") {
		t.Fatal("payload matched a sha256 that is not its own")
	}
	if runtime.GOOS != "windows" {
		info, err := os.Stat(appdata.UsageCommunityPricePath())
		if err != nil || info.Mode().Perm() != appdata.UsageFileMode() {
			t.Fatalf("payload mode = %v, %v", info, err)
		}
	}
}

func TestCommunityStorageRejectsInvalidMeta(t *testing.T) {
	for name, raw := range map[string]string{
		"unknown_field": `{"entries":1,"etagX":"a"}`,
		"control_etag":  `{"etag":"\u0007"}`,
		"bad_sha":       `{"sha256":"XYZ"}`,
		"negative":      `{"entries":-1}`,
	} {
		t.Run(name, func(t *testing.T) {
			useCommunityHome(t)
			if err := publishCommunityFile(appdata.UsageCommunityPriceMetaPath(), []byte(raw)); err != nil {
				t.Fatal(err)
			}
			if _, err := (communityStorage{}).readMeta(); err == nil {
				t.Fatalf("invalid meta %s accepted", raw)
			}
		})
	}
}

// 社区价格表与精选表各有一把锁:拉取社区表时,手动「检查价格表」不被挡住。
func TestCommunityLockDoesNotBlockCatalogLock(t *testing.T) {
	useCommunityHome(t)
	ctx, cancel := context.WithTimeout(context.Background(), storageGuardTimeout)
	defer cancel()
	community, err := (communityStorage{}).lock(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer community.Release()
	catalog, err := secureCatalogStorage{}.acquire(ctx)
	if err != nil {
		t.Fatalf("catalog lock blocked by community lock: %v", err)
	}
	if err := catalog.Release(); err != nil {
		t.Fatal(err)
	}
}
