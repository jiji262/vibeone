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

// supersededAliasModels 找出经用户别名按旧目标定价、而当前精选表已在同一路由上收录为官方模型的
// (快照, 原始模型名)。查价时官方条目优先于别名,新调用已按官方价算;这些历史行不重算,
// 同一个模型就会历史一个价、新调用一个价。同一快照下按其它模型名定价的行不受影响。
func supersededAliasModels(catalog pricing.Catalog, snapshots []usage.PricingSnapshot,
	models []usage.SnapshotModel) []usage.SnapshotModel {
	entries := make(map[string]pricing.Entry, len(snapshots))
	for _, snapshot := range snapshots {
		if document, judged := judgeableSnapshot(catalog, snapshot.CatalogJSON); judged {
			entries[snapshot.ID] = document.Entry
		}
	}
	selected := make([]usage.SnapshotModel, 0)
	for _, item := range models {
		entry, judged := entries[item.SnapshotID]
		if judged && pricing.SnapshotModelSuperseded(catalog, entry, item.Model) {
			selected = append(selected, item)
		}
	}
	return selected
}

// judgeableSnapshot 只放行精选表冻结、且冻结它的表比当前表旧的快照。
// 同一版本的表内容不变,冻结时已按同一规则查过价,重算只会原样重写。
// 已安装的更新表读不了时 CurrentCatalog 回退到较旧的内置表;这时把更新表冻结的价当成
// 「被修正」改回旧价,等文件恢复又会改回来,历史费用随文件能否读取来回摆。
// 精选表版本是 YYYY-MM-DD,按字符串比较即按日期比较(与安装时的防回滚判定一致)。
func judgeableSnapshot(catalog pricing.Catalog, payload string) (publicSnapshotDocument, bool) {
	document, curated := decodeCuratedSnapshot(payload)
	return document, curated && document.CatalogVersion < catalog.Version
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
