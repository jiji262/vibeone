// Package quicktally 是首扫的快速通道:vibe-usage 式轻解析,只抽 token 计数行,
// 按 30 分钟桶聚合。它不写证据、不建索引、不逐行建 discovery 记录——完整管线要
// 数小时,这条通道让 KPI/趋势/分布几分钟内先出数;完整管线每消化一个文件,
// 该文件的快速行即在查询侧让位(见 store.quickTallyRows 的 checkpoint 排除)。
package quicktally

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"cursor/internal/usage"
)

const (
	maxLineBytes    = 8 << 20
	readBufferBytes = 256 << 10
)

// Collect 轻扫本地历史,产出快速桶行。exclude 是已被完整管线消化(有 checkpoint)
// 的文件集合:这些文件的精确数据在事实表里,查询侧也会排除其快速行,重读纯属
// 浪费——收敛后快速通道应只剩零星新文件,不再是每次扫描重读整个语料库。
// 单个文件的解析错误只跳过该文件,不打断整体。sources 里没开启的来源(用户在设置页
// 关掉了对应的历史扫描)一个文件都不读。
func Collect(ctx context.Context, home string, exclude map[string]struct{}, sources map[string]bool) []usage.QuickTallyRow {
	var claudeRows, codexRows []usage.QuickTallyRow
	var wait sync.WaitGroup
	if sources[usage.SourceClaude] {
		wait.Add(1)
		go func() {
			defer wait.Done()
			claudeRows = collectRoot(ctx, filepath.Join(home, ".claude", "projects"), parseClaudeFile, exclude)
		}()
	}
	if sources[usage.SourceCodex] {
		wait.Add(1)
		go func() {
			defer wait.Done()
			codexRows = collectRoot(ctx, codexRoot(home), parseCodexFile, exclude)
		}()
	}
	wait.Wait()
	return append(claudeRows, codexRows...)
}

func codexRoot(home string) string {
	if configured := strings.TrimSpace(os.Getenv("CODEX_HOME")); configured != "" {
		return filepath.Join(configured, "sessions")
	}
	return filepath.Join(home, ".codex", "sessions")
}

type fileParser func(path string, reader io.Reader) []usage.QuickTallyRow

func collectRoot(ctx context.Context, root string, parse fileParser, exclude map[string]struct{}) []usage.QuickTallyRow {
	paths := make([]string, 0)
	_ = filepath.WalkDir(root, func(path string, entry os.DirEntry, err error) error {
		if err != nil || ctx.Err() != nil {
			return err
		}
		if entry.IsDir() || filepath.Ext(path) != ".jsonl" {
			return nil
		}
		if _, done := exclude[path]; !done {
			paths = append(paths, path)
		}
		return nil
	})
	workers := min(8, max(2, runtime.GOMAXPROCS(0)))
	indexes := make(chan int)
	results := make([][]usage.QuickTallyRow, len(paths))
	var wait sync.WaitGroup
	for range workers {
		wait.Add(1)
		go func() {
			defer wait.Done()
			for index := range indexes {
				results[index] = parseFile(paths[index], parse)
			}
		}()
	}
	for index := range paths {
		if ctx.Err() != nil {
			break
		}
		indexes <- index
	}
	close(indexes)
	wait.Wait()
	rows := make([]usage.QuickTallyRow, 0)
	for _, item := range results {
		rows = append(rows, item...)
	}
	return rows
}

func parseFile(path string, parse fileParser) []usage.QuickTallyRow {
	file, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer file.Close()
	return parse(path, file)
}

func bucketStart(at time.Time) time.Time {
	return at.UTC().Truncate(30 * time.Minute)
}

type tallyKey struct {
	model  string
	bucket int64
}

type tallyBuilder struct {
	path, source, project string
	rows                  map[tallyKey]*usage.QuickTallyRow
}

func newTallyBuilder(path, source string) *tallyBuilder {
	return &tallyBuilder{path: path, source: source, rows: make(map[tallyKey]*usage.QuickTallyRow)}
}

func (builder *tallyBuilder) add(model string, at time.Time, input, cacheRead, cacheWrite, output, reasoning int64) {
	if model == "" {
		model = "unknown"
	}
	start := bucketStart(at)
	key := tallyKey{model: model, bucket: start.UnixMicro()}
	row := builder.rows[key]
	if row == nil {
		row = &usage.QuickTallyRow{Path: builder.path, SourceTool: builder.source,
			Model: model, BucketStart: start}
		builder.rows[key] = row
	}
	row.InputTokens += input
	row.CacheReadTokens += cacheRead
	row.CacheWriteTokens += cacheWrite
	row.OutputTokens += output
	row.ReasoningTokens += reasoning
}

func (builder *tallyBuilder) finish() []usage.QuickTallyRow {
	rows := make([]usage.QuickTallyRow, 0, len(builder.rows))
	project := builder.project
	if project == "" {
		project = "unknown"
	}
	for _, row := range builder.rows {
		row.Project = project
		rows = append(rows, *row)
	}
	return rows
}

func projectFromCwd(cwd string) string {
	normalized := strings.ReplaceAll(strings.TrimRight(strings.TrimSpace(cwd), "/\\"), "\\", "/")
	if idx := strings.LastIndexByte(normalized, '/'); idx >= 0 {
		normalized = normalized[idx+1:]
	}
	if normalized == "" || normalized == "." || isWindowsDrive(normalized) {
		return ""
	}
	return normalized
}

func projectFromRepoOrCwd(repositoryURL, cwd string) string {
	trimmed := strings.TrimSuffix(strings.TrimSpace(repositoryURL), ".git")
	if trimmed != "" {
		parts := strings.Split(strings.TrimRight(trimmed, "/"), "/")
		if len(parts) >= 2 {
			return parts[len(parts)-2] + "/" + parts[len(parts)-1]
		}
	}
	return projectFromCwd(cwd)
}

func isWindowsDrive(segment string) bool {
	if len(segment) != 2 || segment[1] != ':' {
		return false
	}
	drive := segment[0]
	return (drive >= 'a' && drive <= 'z') || (drive >= 'A' && drive <= 'Z')
}

func scanLines(reader io.Reader, handle func(line []byte)) {
	scanner := bufio.NewScanner(reader)
	scanner.Buffer(make([]byte, readBufferBytes), maxLineBytes)
	for scanner.Scan() {
		handle(scanner.Bytes())
	}
}

// ---- Claude Code ---------------------------------------------------------

type claudeLine struct {
	Type      string `json:"type"`
	Timestamp string `json:"timestamp"`
	Cwd       string `json:"cwd"`
	UUID      string `json:"uuid"`
	RequestID string `json:"requestId"`
	Message   struct {
		ID    string `json:"id"`
		Model string `json:"model"`
		Usage struct {
			InputTokens        int64 `json:"input_tokens"`
			CacheCreationInput int64 `json:"cache_creation_input_tokens"`
			CacheReadInput     int64 `json:"cache_read_input_tokens"`
			OutputTokens       int64 `json:"output_tokens"`
			CacheCreation      struct {
				FiveMinutes int64 `json:"ephemeral_5m_input_tokens"`
				OneHour     int64 `json:"ephemeral_1h_input_tokens"`
				Unknown     int64 `json:"ephemeral_unknown_input_tokens"`
			} `json:"cache_creation"`
		} `json:"usage"`
	} `json:"message"`
}

type claudeCallSample struct {
	model      string
	at         time.Time
	input      int64
	cacheRead  int64
	cacheWrite int64
	output     int64
	total      int64
}

func parseClaudeFile(path string, reader io.Reader) []usage.QuickTallyRow {
	builder := newTallyBuilder(path, "claude-code")
	calls := make(map[string]claudeCallSample)
	scanLines(reader, func(line []byte) {
		var item claudeLine
		if json.Unmarshal(line, &item) != nil {
			return
		}
		if builder.project == "" && item.Cwd != "" {
			builder.project = projectFromCwd(item.Cwd)
		}
		if item.Type != "assistant" {
			return
		}
		at, err := time.Parse(time.RFC3339Nano, item.Timestamp)
		if err != nil {
			return
		}
		u := item.Message.Usage
		input := max(int64(0), u.InputTokens)
		cacheRead := max(int64(0), u.CacheReadInput)
		ttlSplit := max(int64(0), u.CacheCreation.FiveMinutes) +
			max(int64(0), u.CacheCreation.OneHour) +
			max(int64(0), u.CacheCreation.Unknown)
		cacheWrite := max(max(int64(0), u.CacheCreationInput), ttlSplit)
		output := max(int64(0), u.OutputTokens)
		total := input + cacheRead + cacheWrite + output
		if total == 0 {
			return
		}
		sample := claudeCallSample{
			model: item.Message.Model, at: at,
			input: input, cacheRead: cacheRead, cacheWrite: cacheWrite, output: output, total: total,
		}
		key := claudeCallKey(item)
		if key == "" {
			builder.add(sample.model, sample.at, sample.input, sample.cacheRead, sample.cacheWrite, sample.output, 0)
			return
		}
		if existing, found := calls[key]; !found || sample.total >= existing.total {
			calls[key] = sample
		}
	})
	for _, sample := range calls {
		builder.add(sample.model, sample.at, sample.input, sample.cacheRead, sample.cacheWrite, sample.output, 0)
	}
	return builder.finish()
}

func claudeCallKey(item claudeLine) string {
	messageID := strings.TrimSpace(item.Message.ID)
	requestID := strings.TrimSpace(item.RequestID)
	if messageID == "" && requestID == "" {
		return strings.TrimSpace(item.UUID)
	}
	return "call:" + messageID + "\x00" + requestID
}

// ---- Codex ---------------------------------------------------------------

type codexTokenCounts struct {
	InputTokens          int64 `json:"input_tokens"`
	CachedInputTokens    int64 `json:"cached_input_tokens"`
	CacheReadInputTokens int64 `json:"cache_read_input_tokens"`
	OutputTokens         int64 `json:"output_tokens"`
	ReasoningTokens      int64 `json:"reasoning_output_tokens"`
	TotalTokens          int64 `json:"total_tokens"`
}

type codexEnvelope struct {
	Timestamp string          `json:"timestamp"`
	Type      string          `json:"type"`
	Payload   json.RawMessage `json:"payload"`
}

type codexPayload struct {
	Type  string `json:"type"`
	Cwd   string `json:"cwd"`
	Model string `json:"model"`
	Git   struct {
		RepositoryURL string `json:"repository_url"`
	} `json:"git"`
	ThreadSettings struct {
		Model string `json:"model"`
	} `json:"thread_settings"`
	Info *struct {
		Model string            `json:"model"`
		Last  *codexTokenCounts `json:"last_token_usage"`
		Total *codexTokenCounts `json:"total_token_usage"`
	} `json:"info"`
}

type codexTallyState struct {
	model              string
	prevTotal          *codexTokenCounts
	prevUITotal        *codexTokenCounts
	prevRecordTotal    *codexTokenCounts
	pendingUsageMirror *codexTokenCounts
}

func parseCodexFile(path string, reader io.Reader) []usage.QuickTallyRow {
	builder := newTallyBuilder(path, "codex")
	var state codexTallyState
	scanLines(reader, func(line []byte) {
		var env codexEnvelope
		if json.Unmarshal(line, &env) != nil || len(env.Payload) == 0 {
			return
		}
		if env.Type == "session_meta" || env.Type == "turn_context" || env.Type == "token_usage_record" {
			state.pendingUsageMirror = nil
		}
		if env.Type == "token_usage_record" {
			last, total, ok := decodeDurableUsageRecord(env.Payload)
			if ok {
				state.recordTokenUsage(builder, env.Timestamp, "", last, total, true)
			}
			return
		}
		var payload codexPayload
		if json.Unmarshal(env.Payload, &payload) != nil {
			return
		}
		recordType := env.Type
		if recordType == "" {
			recordType = payload.Type
		}
		switch recordType {
		case "session_meta":
			state.pendingUsageMirror = nil
			if builder.project == "" {
				builder.project = projectFromRepoOrCwd(payload.Git.RepositoryURL, payload.Cwd)
			}
		case "turn_context":
			state.pendingUsageMirror = nil
			if payload.Model != "" {
				state.model = payload.Model
			}
		case "event_msg", "token_count":
			switch payload.Type {
			case "task_started", "turn_started":
				state.pendingUsageMirror = nil
			case "thread_settings_applied":
				if payload.ThreadSettings.Model != "" {
					state.model = payload.ThreadSettings.Model
				}
			case "token_count":
				if payload.Info == nil {
					return
				}
				overrideModel := payload.Info.Model
				if overrideModel == "" {
					overrideModel = payload.Model
				}
				state.recordTokenUsage(builder, env.Timestamp, overrideModel, payload.Info.Last, payload.Info.Total, false)
			}
		}
	})
	return builder.finish()
}

func (state *codexTallyState) recordTokenUsage(
	builder *tallyBuilder, timestamp, modelOverride string,
	last, total *codexTokenCounts, isUsageRecord bool,
) {
	isMirror := !isUsageRecord && state.pendingUsageMirror != nil && sameCodexUsage(state.pendingUsageMirror, last)
	if isUsageRecord {
		state.pendingUsageMirror = copyCodexCounts(last)
	} else {
		state.pendingUsageMirror = nil
	}

	var seriesDuplicate bool
	if isUsageRecord {
		seriesDuplicate = sameCodexPositiveTotal(total, state.prevRecordTotal)
		if total != nil {
			state.prevRecordTotal = copyCodexCounts(total)
		}
	} else {
		seriesDuplicate = sameCodexPositiveTotal(total, state.prevUITotal)
		if total != nil {
			state.prevUITotal = copyCodexCounts(total)
		}
	}

	var counts *codexTokenCounts
	var deltaDuplicate bool
	if last != nil {
		counts = copyCodexCounts(last)
	} else if total != nil {
		if state.prevTotal == nil {
			counts = copyCodexCounts(total)
		} else {
			delta := subtractCodexCounts(total, state.prevTotal)
			if delta.InputTokens == 0 && delta.CachedInputTokens == 0 && delta.CacheReadInputTokens == 0 &&
				delta.OutputTokens == 0 && delta.ReasoningTokens == 0 {
				deltaDuplicate = true
			} else {
				counts = delta
			}
		}
	}
	if total != nil {
		state.prevTotal = copyCodexCounts(total)
	}
	if counts == nil || isMirror || seriesDuplicate || deltaDuplicate {
		return
	}
	at, err := time.Parse(time.RFC3339Nano, timestamp)
	if err != nil {
		return
	}
	inputNonCached, cacheRead, outputNonReasoning, reasoning := normalizeCodexCounts(counts)
	if inputNonCached+cacheRead+outputNonReasoning+reasoning == 0 {
		return
	}
	resolvedModel := modelOverride
	if resolvedModel == "" {
		resolvedModel = state.model
	}
	builder.add(resolvedModel, at, inputNonCached, cacheRead, 0, outputNonReasoning, reasoning)
}

func decodeDurableUsageRecord(raw json.RawMessage) (*codexTokenCounts, *codexTokenCounts, bool) {
	decoder := json.NewDecoder(strings.NewReader(string(raw)))
	decoder.UseNumber()
	var payload map[string]any
	if decoder.Decode(&payload) != nil {
		return nil, nil, false
	}
	usageMap, ok1 := payload["usage"].(map[string]any)
	totalMap, ok2 := payload["thread_token_usage"].(map[string]any)
	if !ok1 || !ok2 {
		return nil, nil, false
	}
	last, hasIn, hasOut, ok1 := parseDurableCountsMap(usageMap)
	total, _, _, ok2 := parseDurableCountsMap(totalMap)
	if !ok1 || !ok2 || !hasIn || !hasOut || total.TotalTokens <= 0 {
		return nil, nil, false
	}
	return last, total, true
}

func parseDurableCountsMap(src map[string]any) (*codexTokenCounts, bool, bool, bool) {
	var counts codexTokenCounts
	readOpt := func(key string, target *int64) (bool, bool) {
		raw, exists := src[key]
		if !exists || raw == nil {
			return false, true
		}
		num, ok := raw.(json.Number)
		if !ok {
			return false, false
		}
		val, err := num.Int64()
		if err != nil || val < 0 {
			return false, false
		}
		*target = val
		return true, true
	}
	hasIn, ok := readOpt("input_tokens", &counts.InputTokens)
	if !ok {
		return nil, false, false, false
	}
	hasOut, ok := readOpt("output_tokens", &counts.OutputTokens)
	if !ok {
		return nil, false, false, false
	}
	for _, field := range []struct {
		key    string
		target *int64
	}{
		{"cached_input_tokens", &counts.CachedInputTokens},
		{"cache_read_input_tokens", &counts.CacheReadInputTokens},
		{"reasoning_output_tokens", &counts.ReasoningTokens},
		{"total_tokens", &counts.TotalTokens},
		{"cache_write_input_tokens", new(int64)},
	} {
		if _, valid := readOpt(field.key, field.target); !valid {
			return nil, false, false, false
		}
	}
	return &counts, hasIn, hasOut, true
}

func normalizeCodexCounts(counts *codexTokenCounts) (int64, int64, int64, int64) {
	input := max(int64(0), counts.InputTokens)
	cached := max(int64(0), counts.CachedInputTokens)
	if cached == 0 {
		cached = max(int64(0), counts.CacheReadInputTokens)
	}
	cached = min(cached, input)
	output := max(int64(0), counts.OutputTokens)
	reasoning := min(max(int64(0), counts.ReasoningTokens), output)
	return input - cached, cached, output - reasoning, reasoning
}

func sameCodexUsage(left, right *codexTokenCounts) bool {
	if left == nil || right == nil {
		return false
	}
	li, lc, lo, lr := normalizeCodexCounts(left)
	ri, rc, ro, rr := normalizeCodexCounts(right)
	return li == ri && lc == rc && lo == ro && lr == rr
}

func sameCodexPositiveTotal(current, previous *codexTokenCounts) bool {
	if current == nil || previous == nil {
		return false
	}
	if current.InputTokens <= 0 && current.CachedInputTokens <= 0 && current.CacheReadInputTokens <= 0 &&
		current.OutputTokens <= 0 && current.ReasoningTokens <= 0 && current.TotalTokens <= 0 {
		return false
	}
	return *current == *previous
}

func subtractCodexCounts(current, previous *codexTokenCounts) *codexTokenCounts {
	delta := func(cur, prev int64) int64 {
		cur, prev = max(int64(0), cur), max(int64(0), prev)
		if cur <= prev {
			return 0
		}
		return cur - prev
	}
	return &codexTokenCounts{
		InputTokens:          delta(current.InputTokens, previous.InputTokens),
		CachedInputTokens:    delta(current.CachedInputTokens, previous.CachedInputTokens),
		CacheReadInputTokens: delta(current.CacheReadInputTokens, previous.CacheReadInputTokens),
		OutputTokens:         delta(current.OutputTokens, previous.OutputTokens),
		ReasoningTokens:      delta(current.ReasoningTokens, previous.ReasoningTokens),
		TotalTokens:          delta(current.TotalTokens, previous.TotalTokens),
	}
}

func copyCodexCounts(value *codexTokenCounts) *codexTokenCounts {
	if value == nil {
		return nil
	}
	copied := *value
	return &copied
}
