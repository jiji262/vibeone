package client

import (
	"encoding/json"
	"math"
	"sort"
	"strings"
	"sync"
	"time"

	"cursor/internal/logger"
)

const (
	// modelTestStoreVersion 是落盘格式版本;读到其他版本一律当作没有历史,下次写入覆盖。
	modelTestStoreVersion = 1
	// modelTestStoreMaxEntries 是最多保留的结果条数,按测试时间保留最新的。
	modelTestStoreMaxEntries = 300
	// modelTestStoreMaxAge 是结果的最长保留时间,更早的读入与写出时都丢掉。
	modelTestStoreMaxAge = 30 * 24 * time.Hour
)

// storedModelTestResult 是落盘字段的白名单:刻意不含 RawResponse(可能带上游错误体)。
type storedModelTestResult struct {
	AdapterID        string  `json:"adapterID"`
	RequestHash      string  `json:"requestHash"`
	Status           string  `json:"status"`
	TokensPerSecond  float64 `json:"tokensPerSecond"`
	FirstTextTokenMS int64   `json:"firstTextTokenMS"`
	TotalDurationMS  int64   `json:"totalDurationMS"`
	OutputTokens     int64   `json:"outputTokens"`
	TokensEstimated  bool    `json:"tokensEstimated"`
	SummaryText      string  `json:"summaryText"`
	Error            string  `json:"error"`
	TestedAt         string  `json:"testedAt"`
	HTTPStatus       int     `json:"httpStatus,omitempty"`
}

type modelTestStoreFile struct {
	Version int                     `json:"version"`
	Results []storedModelTestResult `json:"results"`
}

// modelTestStore 把测速终态写进独立的 JSON 文件。并发记录合并写盘:
// 写盘进行中到达的记录只登记,由正在写的一方补写,写盘期间不持锁。
type modelTestStore struct {
	path  string
	now   func() time.Time
	write func(path string, payload []byte) error

	mu      sync.Mutex
	entries map[string]storedModelTestResult
	dirty   bool
	writing bool
}

func newModelTestStore(path string) *modelTestStore {
	return &modelTestStore{
		path:    path,
		now:     time.Now,
		write:   writeModelTestStoreFile,
		entries: make(map[string]storedModelTestResult),
	}
}

// load 读盘并返回仍有效的结果;文件缺失、损坏或版本未知都当作没有历史,不报错。
func (store *modelTestStore) load() []ModelAdapterTestResult {
	retained := retainStoredModelTestResults(readModelTestStoreFile(store.path), store.now())
	results := make([]ModelAdapterTestResult, 0, len(retained))
	store.mu.Lock()
	defer store.mu.Unlock()
	for _, entry := range retained {
		if _, exists := store.entries[entry.AdapterID]; !exists {
			store.entries[entry.AdapterID] = entry
		}
		results = append(results, entry.result())
	}
	return results
}

// record 登记一条终态结果(失败文本按该渠道的 Key 脱敏)并写盘;非终态直接忽略。
func (store *modelTestStore) record(result ModelAdapterTestResult, apiKey string) {
	if !isTerminalModelTestStatus(result.Status) || strings.TrimSpace(result.AdapterID) == "" {
		return
	}
	entry := newStoredModelTestResult(result, apiKey)
	store.mu.Lock()
	store.entries[entry.AdapterID] = entry
	store.dirty = true
	if store.writing {
		store.mu.Unlock()
		return
	}
	store.writing = true
	store.mu.Unlock()
	store.flush()
}

// flush 由抢到写盘权的一方循环执行,直到没有新登记的记录。
func (store *modelTestStore) flush() {
	for {
		payload, more := store.takePayload()
		if !more {
			return
		}
		if payload == nil {
			continue
		}
		if err := store.write(store.path, payload); err != nil {
			logger.Errorf("保存模型测速结果失败 path=%s: %v", store.path, err)
		}
	}
}

// takePayload 在锁内取出待写快照;没有新记录时交出写盘权并返回 more=false。
func (store *modelTestStore) takePayload() ([]byte, bool) {
	store.mu.Lock()
	defer store.mu.Unlock()
	if !store.dirty {
		store.writing = false
		return nil, false
	}
	store.dirty = false
	current := make([]storedModelTestResult, 0, len(store.entries))
	for _, entry := range store.entries {
		current = append(current, entry)
	}
	retained := retainStoredModelTestResults(current, store.now())
	store.entries = make(map[string]storedModelTestResult, len(retained))
	for _, entry := range retained {
		store.entries[entry.AdapterID] = entry
	}
	payload, err := json.Marshal(modelTestStoreFile{Version: modelTestStoreVersion, Results: retained})
	if err != nil {
		logger.Errorf("编码模型测速结果失败: %v", err)
		return nil, true
	}
	return payload, true
}

func newStoredModelTestResult(result ModelAdapterTestResult, apiKey string) storedModelTestResult {
	entry := storedModelTestResult{
		AdapterID:        result.AdapterID,
		RequestHash:      result.RequestHash,
		Status:           result.Status,
		TokensPerSecond:  finiteOrZero(result.TokensPerSecond),
		FirstTextTokenMS: result.FirstTextTokenMS,
		TotalDurationMS:  result.TotalDurationMS,
		OutputTokens:     result.OutputTokens,
		TokensEstimated:  result.TokensEstimated,
		SummaryText:      result.SummaryText,
		Error:            result.Error,
		TestedAt:         result.TestedAt,
		HTTPStatus:       result.HTTPStatus,
	}
	if result.Status == string(ModelAdapterTestStatusError) {
		entry.Error = redactProviderDiscoverySecrets(entry.Error, apiKey, nil)
		entry.SummaryText = redactProviderDiscoverySecrets(entry.SummaryText, apiKey, nil)
	}
	return entry
}

func (entry storedModelTestResult) result() ModelAdapterTestResult {
	return ModelAdapterTestResult{
		AdapterID:        entry.AdapterID,
		RequestHash:      entry.RequestHash,
		Status:           entry.Status,
		TokensPerSecond:  entry.TokensPerSecond,
		FirstTextTokenMS: entry.FirstTextTokenMS,
		TotalDurationMS:  entry.TotalDurationMS,
		OutputTokens:     entry.OutputTokens,
		TokensEstimated:  entry.TokensEstimated,
		SummaryText:      entry.SummaryText,
		Error:            entry.Error,
		TestedAt:         entry.TestedAt,
		HTTPStatus:       entry.HTTPStatus,
	}
}

type timedModelTestResult struct {
	entry storedModelTestResult
	at    time.Time
}

// retainStoredModelTestResults 丢掉无效与过期条目,同一渠道只留最新一条,再按时间截到上限。
func retainStoredModelTestResults(entries []storedModelTestResult, now time.Time) []storedModelTestResult {
	latest := make(map[string]timedModelTestResult, len(entries))
	for _, entry := range entries {
		testedAt, ok := entry.validAt(now)
		if !ok {
			continue
		}
		if current, exists := latest[entry.AdapterID]; exists && !testedAt.After(current.at) {
			continue
		}
		latest[entry.AdapterID] = timedModelTestResult{entry: entry, at: testedAt}
	}
	ordered := make([]timedModelTestResult, 0, len(latest))
	for _, item := range latest {
		ordered = append(ordered, item)
	}
	sort.Slice(ordered, func(i, j int) bool {
		if !ordered[i].at.Equal(ordered[j].at) {
			return ordered[i].at.After(ordered[j].at)
		}
		return ordered[i].entry.AdapterID < ordered[j].entry.AdapterID
	})
	if len(ordered) > modelTestStoreMaxEntries {
		ordered = ordered[:modelTestStoreMaxEntries]
	}
	retained := make([]storedModelTestResult, len(ordered))
	for index, item := range ordered {
		retained[index] = item.entry
	}
	return retained
}

// validAt 判断条目是否值得保留:有渠道 ID、是终态、测试时间可解析且未超过保留期。
func (entry storedModelTestResult) validAt(now time.Time) (time.Time, bool) {
	if strings.TrimSpace(entry.AdapterID) == "" || !isTerminalModelTestStatus(entry.Status) {
		return time.Time{}, false
	}
	testedAt, err := time.Parse(time.RFC3339Nano, entry.TestedAt)
	if err != nil || now.Sub(testedAt) > modelTestStoreMaxAge {
		return time.Time{}, false
	}
	return testedAt, true
}

func isTerminalModelTestStatus(status string) bool {
	return status == string(ModelAdapterTestStatusSuccess) || status == string(ModelAdapterTestStatusError)
}

func finiteOrZero(value float64) float64 {
	if math.IsNaN(value) || math.IsInf(value, 0) {
		return 0
	}
	return value
}
