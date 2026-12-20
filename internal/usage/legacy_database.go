package usage

// LegacyDatabaseRemoval 是删除旧用量库的结果。Changed 表示旧库不是(或不再是)转换时对过账的
// 那个文件,里面可能有账本没有的记录,所以一个文件都没有删。
type LegacyDatabaseRemoval struct {
	FreedBytes int64 `json:"freedBytes"`
	Changed    bool  `json:"changed"`
}
