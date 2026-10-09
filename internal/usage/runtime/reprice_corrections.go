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
		document, judged := judgeableSnapshot(catalog, snapshot.CatalogJSON)
		if judged && !pricing.SnapshotEntryStillApplies(catalog, document.Entry) {
			ids = append(ids, snapshot.ID)
		}
	}
	sort.Strings(ids)
	return ids
}

// judgeableSnapshot 只放行精选表冻结、且冻结它的表不比当前表新的快照。
// 已安装的更新表读不了时 CurrentCatalog 回退到较旧的内置表;这时把更新表冻结的价当成
// 「被修正」改回旧价,等文件恢复又会改回来,历史费用随文件能否读取来回摆。
// 精选表版本是 YYYY-MM-DD,按字符串比较即按日期比较(与安装时的防回滚判定一致)。
func judgeableSnapshot(catalog pricing.Catalog, payload string) (publicSnapshotDocument, bool) {
	document, curated := decodeCuratedSnapshot(payload)
	return document, curated && document.CatalogVersion <= catalog.Version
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
