package runtime

import (
	"encoding/json"
	"sort"
	"time"

	"cursor/internal/usage"
	"cursor/internal/usage/pricing"
)

// curatedCatalogVersionLayout 是精选表版本号格式;其它来源(如社区价表)冻结的快照不走精选价修正。
const curatedCatalogVersionLayout = "2006-01-02"

// correctedSnapshotIDs 找出冻结条目在当前精选表里已不再原样适用的快照。
// 判定按快照整体做,范围是逐行判定的超集:被选中、但调用时刻费率其实没变的行,重算后金额不变,
// 只是快照换成新版,下次启动就不会再被选中。
func correctedSnapshotIDs(catalog pricing.Catalog, snapshots []usage.PricingSnapshot) []string {
	ids := make([]string, 0)
	for _, snapshot := range snapshots {
		document, curated := decodeCuratedSnapshot(snapshot.CatalogJSON)
		if curated && !pricing.SnapshotEntryStillApplies(catalog, document.Entry) {
			ids = append(ids, snapshot.ID)
		}
	}
	sort.Strings(ids)
	return ids
}

// decodeCuratedSnapshot 解析不了的快照一律不判:拿不准就不重算已定价的行。
func decodeCuratedSnapshot(payload string) (publicSnapshotDocument, bool) {
	var document publicSnapshotDocument
	if err := json.Unmarshal([]byte(payload), &document); err != nil {
		return publicSnapshotDocument{}, false
	}
	if _, err := time.Parse(curatedCatalogVersionLayout, document.CatalogVersion); err != nil {
		return publicSnapshotDocument{}, false
	}
	return document, true
}
