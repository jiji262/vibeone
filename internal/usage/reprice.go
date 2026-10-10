package usage

// RepriceSelector 选出需要重新定价的 attempts,各条件之间取并集;全部为空时不选任何行。
type RepriceSelector struct {
	// Unpriced 选中还没有精确费用的行(cost_covered=0 且 cost_micro_usd 为空)。
	Unpriced bool `json:"unpriced"`
	// SnapshotIDs 选中冻结价引用这些定价快照的行,用于精选价被修正后的重算。
	SnapshotIDs []string `json:"snapshotIds,omitempty"`
	// SnapshotModels 只选中「引用该快照且原始模型名为该值」的行,用于经用户别名定价、
	// 后来被精选表收录为官方模型的调用;同一快照下按其它模型名定价的行不动。
	SnapshotModels []SnapshotModel `json:"snapshotModels,omitempty"`
	// Sources 选中冻结价来源(cost_source)在列表里的行,如社区表更新后重算 litellm 行。
	Sources []string `json:"sources,omitempty"`
}

// SnapshotModel 是已定价行引用的一个定价快照,与按它定价的一个原始模型名。
type SnapshotModel struct {
	SnapshotID string `json:"snapshotId"`
	Model      string `json:"model"`
}
