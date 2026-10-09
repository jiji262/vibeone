package pricing

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
)

// 下载与内置副本在 Batch 4 接入;在那之前生产路径不得凭空出现社区价。
// Batch 4 删掉桩之后,没有配置拉取器的 Updater 仍返回 nil,本测试继续成立。
func TestUpdaterCurrentCommunityIsAbsentUntilFetcherLands(t *testing.T) {
	updater := currentCatalogUpdater(t, filepath.Join(t.TempDir(), "catalog.json"))
	table, err := updater.CurrentCommunity(context.Background())
	if err != nil || table != nil {
		t.Fatalf("community=%v err=%v", table, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := updater.CurrentCommunity(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled ctx err = %v", err)
	}
}
