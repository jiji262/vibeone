package pricing

import (
	_ "embed"
	"fmt"
	"sync"
)

// bundledCommunityJSON 是发版时用 scripts/litellm-subset 从 LiteLLM 原表过滤出的内置副本,
// 版权声明见 community/NOTICE(MIT)。下载的好副本永远优先于它,它也永远不会写回磁盘。
//
//go:embed community/litellm-subset.json
var bundledCommunityJSON []byte

var bundledCommunity = sync.OnceValues(func() (*CommunityTable, error) {
	table, report, err := ParseCommunityTable(bundledCommunityJSON)
	if err != nil {
		return nil, fmt.Errorf("parse bundled community prices: %w", err)
	}
	// 与下载副本同一个校验入口;内置副本没有「上次的好副本」可比。
	if err := ValidateCommunityReport(report, 0); err != nil {
		return nil, fmt.Errorf("bundled community prices: %w", err)
	}
	return &table, nil
})

// bundledCommunityTable 返回内置副本;整个进程只解析一次。
func bundledCommunityTable() (*CommunityTable, error) {
	return bundledCommunity()
}
