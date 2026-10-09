package usage

// RepriceSelector 选出需要重新定价的 attempts,各条件之间取并集;全部为空时不选任何行。
type RepriceSelector struct {
	// Unpriced 选中还没有精确费用的行(cost_covered=0 且 cost_micro_usd 为空)。
	Unpriced bool `json:"unpriced"`
	// SnapshotIDs 选中冻结价引用这些定价快照的行,用于精选价被修正后的重算。
	SnapshotIDs []string `json:"snapshotIds,omitempty"`
}
