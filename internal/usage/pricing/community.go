package pricing

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
)

const (
	// CommunityTableURL 是社区价表唯一的下载地址,也是社区价快照的 sourceURL。
	CommunityTableURL = "https://raw.githubusercontent.com/BerriAI/litellm/main/model_prices_and_context_window.json"
	// CommunityVersionPrefix 让社区价快照的版本号与精选表的 YYYY-MM-DD 互不冲突。
	CommunityVersionPrefix = "litellm:"
	// MinCommunityEntries 是过滤后可用条目的下限,低于它说明拿到的不是完整原表。
	MinCommunityEntries = 50
	// MaxCommunityTableBytes 是解析前的体积上限,下载与存储读取都复用它。
	MaxCommunityTableBytes = 16 << 20

	communityVersionDigestChars = 12
	// communityShrinkDivisor:新表可用条目不得少于上次好副本的 1/2。
	communityShrinkDivisor = 2
)

type communityKey struct {
	provider string
	model    string
}

// CommunityTable 是解析后常驻内存的 LiteLLM 社区价表,按 provider + 归一化模型名索引。
type CommunityTable struct {
	Version     string
	SourceURL   string
	SHA256      string
	entries     map[communityKey]Entry
	snapshotIDs map[communityKey]string
}

// CommunityReport 只统计在范围内(Anthropic / OpenAI 的 chat、responses)的条目去向。
type CommunityReport struct {
	Usable  int
	Dropped int
}

// ParseCommunityTable 解析 LiteLLM 原版价格表;单条非法只丢该条,整表结构非法才报错。
func ParseCommunityTable(raw []byte) (CommunityTable, CommunityReport, error) {
	if len(raw) > MaxCommunityTableBytes {
		return CommunityTable{}, CommunityReport{},
			fmt.Errorf("community price table exceeds %d bytes", MaxCommunityTableBytes)
	}
	var document map[string]json.RawMessage
	if err := json.Unmarshal(raw, &document); err != nil {
		return CommunityTable{}, CommunityReport{}, fmt.Errorf("decode community price table: %w", err)
	}
	if document == nil {
		return CommunityTable{}, CommunityReport{}, errors.New("community price table must be a JSON object")
	}
	table := newCommunityTable(raw)
	var report CommunityReport
	for model, value := range document {
		entry, verdict := parseCommunityEntry(model, value)
		switch verdict {
		case communityUsable:
			table.add(entry)
			report.Usable++
		case communityDropped:
			report.Dropped++
		}
	}
	return table, report, nil
}

func newCommunityTable(raw []byte) CommunityTable {
	sum := sha256.Sum256(raw)
	digest := hex.EncodeToString(sum[:])
	return CommunityTable{
		Version:   CommunityVersionPrefix + digest[:communityVersionDigestChars],
		SourceURL: CommunityTableURL, SHA256: digest,
		entries: make(map[communityKey]Entry), snapshotIDs: make(map[communityKey]string),
	}
}

// add 在建索引时就算好快照 ID:社区表常驻内存,逐次摄入不再重复序列化与哈希。
func (table *CommunityTable) add(entry Entry) {
	key := communityKey{provider: entry.Provider, model: entry.CanonicalModel}
	table.entries[key] = entry
	table.snapshotIDs[key] = snapshotIDFor(table.Version, entry)
}

// Lookup 按 provider + 归一化模型名精确匹配;nil 表视为空表。
func (table *CommunityTable) Lookup(provider, model string) (Entry, bool) {
	entry, _, found := table.lookup(provider, model)
	return entry, found
}

func (table *CommunityTable) lookup(provider, model string) (Entry, string, bool) {
	if table == nil {
		return Entry{}, "", false
	}
	key := communityKey{provider: provider, model: NormalizeModelID(model)}
	entry, found := table.entries[key]
	if !found {
		return Entry{}, "", false
	}
	return cloneEntry(entry), table.snapshotIDs[key], true
}

// Len 返回可用条目数;nil 表为 0。
func (table *CommunityTable) Len() int {
	if table == nil {
		return 0
	}
	return len(table.entries)
}

// ValidateCommunityReport 判断一张新解析的社区表能否替换现有副本;previousUsable 为 0 表示没有旧副本。
func ValidateCommunityReport(report CommunityReport, previousUsable int) error {
	if report.Usable < MinCommunityEntries {
		return fmt.Errorf("community price table has %d usable entries, need at least %d",
			report.Usable, MinCommunityEntries)
	}
	if report.Usable*communityShrinkDivisor < previousUsable {
		return fmt.Errorf("community price table shrank from %d to %d usable entries",
			previousUsable, report.Usable)
	}
	return nil
}
