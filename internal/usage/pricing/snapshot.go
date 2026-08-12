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

func (catalog Catalog) snapshotID(entry Entry) string {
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
	payload, err := json.Marshal(snapshotDocument{CatalogVersion: catalog.Version, Entry: normalized})
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(payload)
	return fmt.Sprintf("sha256:%x", sum)
}
