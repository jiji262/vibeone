package historymetrics

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"
)

// recentEventLimit 是给界面的明细条数上限；写入端最多留 500 条。
const recentEventLimit = 200

type usageFileCounters struct {
	ProviderCalls     int64 `json:"provider_calls"`
	TurnsTotal        int64 `json:"turns_total"`
	ValidTurnsTotal   int64 `json:"valid_turns_total"`
	InvalidTurnsTotal int64 `json:"invalid_turns_total"`
	InputTokens       int64 `json:"input_tokens"`
	OutputTokens      int64 `json:"output_tokens"`
	CacheReadTokens   int64 `json:"cache_read_tokens"`
	CacheWriteTokens  int64 `json:"cache_write_tokens"`
	TotalTokens       int64 `json:"total_tokens"`
}

type usageFileModel struct {
	Model    string `json:"model"`
	Provider string `json:"provider"`
	usageFileCounters
}

type usageFileDay struct {
	Date   string           `json:"date"`
	Models []usageFileModel `json:"models"`
	usageFileCounters
}

type usageFileEvent struct {
	Kind             string `json:"kind"`
	At               string `json:"at"`
	Model            string `json:"model"`
	Provider         string `json:"provider"`
	InputTokens      int64  `json:"input_tokens"`
	OutputTokens     int64  `json:"output_tokens"`
	CacheReadTokens  int64  `json:"cache_read_tokens"`
	CacheWriteTokens int64  `json:"cache_write_tokens"`
	TotalTokens      int64  `json:"total_tokens"`
	UsagePresent     bool   `json:"usage_present"`
}

type usageFileDocument struct {
	UpdatedAt    string            `json:"updated_at"`
	Totals       usageFileCounters `json:"totals"`
	Models       []usageFileModel  `json:"models"`
	Daily        []usageFileDay    `json:"daily"`
	RecentEvents []usageFileEvent  `json:"recent_events"`
}

func LoadUsageSummary(path string) (Summary, error) {
	body, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return Summary{}, nil
		}
		return Summary{}, fmt.Errorf("read usage file: %w", err)
	}
	var doc usageFileDocument
	if err := json.Unmarshal(body, &doc); err != nil {
		return Summary{}, fmt.Errorf("decode usage file: %w", err)
	}
	totals := Totals{
		InputTokens:        doc.Totals.InputTokens,
		OutputTokens:       doc.Totals.OutputTokens,
		CacheReadTokens:    doc.Totals.CacheReadTokens,
		CacheWriteTokens:   doc.Totals.CacheWriteTokens,
		PromptTokensTotal:  doc.Totals.InputTokens + doc.Totals.CacheReadTokens + doc.Totals.CacheWriteTokens,
		RequestTokensTotal: doc.Totals.TotalTokens,
	}
	return Summary{
		ProviderCallsTotal: int(doc.Totals.ProviderCalls),
		TurnsTotal:         int(doc.Totals.TurnsTotal),
		ValidTurnsTotal:    int(doc.Totals.ValidTurnsTotal),
		InvalidTurnsTotal:  int(doc.Totals.InvalidTurnsTotal),
		RequestTokensTotal: totals.RequestTokensTotal,
		PromptTokensTotal:  totals.PromptTokensTotal,
		CacheReadTokens:    totals.CacheReadTokens,
		CacheWriteTokens:   totals.CacheWriteTokens,
		CacheHitRate:       cacheHitRateFromTotals(totals),
		UpdatedAt:          doc.UpdatedAt,
		Models:             modelBuckets(doc.Models),
		Daily:              dailyBuckets(doc.Daily),
		RecentEvents:       recentEventRecords(doc.RecentEvents),
	}, nil
}

// recentEventRecords 取最近的上游调用明细（写入端只保留 500 条），
// 按时间倒序给界面直接渲染；没有 token 的调用不进明细，避免整屏 0。
func recentEventRecords(events []usageFileEvent) []EventRecord {
	if len(events) == 0 {
		return nil
	}
	records := make([]EventRecord, 0, len(events))
	for _, event := range events {
		if strings.TrimSpace(event.Kind) == "turn_finalized" {
			continue
		}
		if event.TotalTokens <= 0 {
			continue
		}
		records = append(records, EventRecord{
			At:               event.At,
			Model:            event.Model,
			Provider:         event.Provider,
			InputTokens:      event.InputTokens,
			OutputTokens:     event.OutputTokens,
			CacheReadTokens:  event.CacheReadTokens,
			CacheWriteTokens: event.CacheWriteTokens,
			TotalTokens:      event.TotalTokens,
		})
	}
	sort.Slice(records, func(i, j int) bool { return records[i].At > records[j].At })
	if len(records) > recentEventLimit {
		records = records[:recentEventLimit]
	}
	return records
}

// dailyBuckets 把文件里的按日记录整理成界面直接可用的升序序列。
// 写入端不保证顺序，图表要按时间轴画，所以在这里排一次序。
func dailyBuckets(days []usageFileDay) []DayBucket {
	if len(days) == 0 {
		return nil
	}
	buckets := make([]DayBucket, 0, len(days))
	for _, day := range days {
		counters := day.usageFileCounters
		totals := Totals{
			InputTokens:        counters.InputTokens,
			OutputTokens:       counters.OutputTokens,
			CacheReadTokens:    counters.CacheReadTokens,
			CacheWriteTokens:   counters.CacheWriteTokens,
			PromptTokensTotal:  counters.InputTokens + counters.CacheReadTokens + counters.CacheWriteTokens,
			RequestTokensTotal: counters.TotalTokens,
		}
		buckets = append(buckets, DayBucket{
			Date:               day.Date,
			ProviderCalls:      int(counters.ProviderCalls),
			TurnsTotal:         int(counters.TurnsTotal),
			ValidTurnsTotal:    int(counters.ValidTurnsTotal),
			InvalidTurnsTotal:  int(counters.InvalidTurnsTotal),
			InputTokens:        counters.InputTokens,
			OutputTokens:       counters.OutputTokens,
			CacheReadTokens:    counters.CacheReadTokens,
			CacheWriteTokens:   counters.CacheWriteTokens,
			TotalTokens:        counters.TotalTokens,
			PromptTokensTotal:  totals.PromptTokensTotal,
			RequestTokensTotal: totals.RequestTokensTotal,
			CacheHitRate:       cacheHitRateFromTotals(totals),
			Models:             modelBuckets(day.Models),
		})
	}
	sort.Slice(buckets, func(i, j int) bool { return buckets[i].Date < buckets[j].Date })
	return buckets
}

// modelBuckets 按 token 总量从多到少排，界面直接照序渲染排行。
func modelBuckets(models []usageFileModel) []ModelBucket {
	if len(models) == 0 {
		return nil
	}
	buckets := make([]ModelBucket, 0, len(models))
	for _, model := range models {
		counters := model.usageFileCounters
		totals := Totals{
			InputTokens:        counters.InputTokens,
			OutputTokens:       counters.OutputTokens,
			CacheReadTokens:    counters.CacheReadTokens,
			CacheWriteTokens:   counters.CacheWriteTokens,
			PromptTokensTotal:  counters.InputTokens + counters.CacheReadTokens + counters.CacheWriteTokens,
			RequestTokensTotal: counters.TotalTokens,
		}
		buckets = append(buckets, ModelBucket{
			Model:              model.Model,
			Provider:           model.Provider,
			ProviderCalls:      int(counters.ProviderCalls),
			InputTokens:        counters.InputTokens,
			OutputTokens:       counters.OutputTokens,
			CacheReadTokens:    counters.CacheReadTokens,
			CacheWriteTokens:   counters.CacheWriteTokens,
			TotalTokens:        counters.TotalTokens,
			PromptTokensTotal:  totals.PromptTokensTotal,
			RequestTokensTotal: totals.RequestTokensTotal,
			CacheHitRate:       cacheHitRateFromTotals(totals),
		})
	}
	sort.Slice(buckets, func(i, j int) bool { return buckets[i].TotalTokens > buckets[j].TotalTokens })
	return buckets
}
