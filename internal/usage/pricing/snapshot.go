package pricing

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"sort"
)

type snapshotDocument struct {
	CatalogVersion string `json:"catalogVersion"`
	Entry          Entry  `json:"entry"`
}

// snapshotIDFor 按「版本 + 规范化条目」算快照 ID;社区价的版本是 litellm:<sha 前 12 位>。
// runtime 的 buildPricingSnapshot 用同一份文档重算并校验,两边必须逐字节一致。
func snapshotIDFor(version string, entry Entry) string {
	normalized := cloneEntry(entry)
	normalized.Region = normalizedRegion(normalized.Region)
	normalized.Tier = normalizedTier(normalized.Tier)
	normalized.EffectiveFrom = normalized.EffectiveFrom.UTC()
	if normalized.EffectiveTo != nil {
		value := normalized.EffectiveTo.UTC()
		normalized.EffectiveTo = &value
	}
	sort.Strings(normalized.Aliases)
	sort.Strings(normalized.SourceURLs)
	payload, err := json.Marshal(snapshotDocument{CatalogVersion: version, Entry: normalized})
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(payload)
	return fmt.Sprintf("sha256:%x", sum)
}
