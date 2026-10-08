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
	trimmed := strings.TrimRight(strings.TrimSpace(cwd), "/\\")
	if trimmed == "" {
		return ""
	}
	return filepath.Base(trimmed)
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
	Message   struct {
		Model string `json:"model"`
		Usage struct {
			InputTokens        int64 `json:"input_tokens"`
			CacheCreationInput int64 `json:"cache_creation_input_tokens"`
			CacheReadInput     int64 `json:"cache_read_input_tokens"`
			OutputTokens       int64 `json:"output_tokens"`
		} `json:"usage"`
	} `json:"message"`
}

func parseClaudeFile(path string, reader io.Reader) []usage.QuickTallyRow {
	builder := newTallyBuilder(path, "claude-code")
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
		usage := item.Message.Usage
		if usage.InputTokens+usage.CacheCreationInput+usage.CacheReadInput+usage.OutputTokens == 0 {
			return
		}
		builder.add(item.Message.Model, at, usage.InputTokens, usage.CacheReadInput,
			usage.CacheCreationInput, usage.OutputTokens, 0)
	})
	return builder.finish()
}

// ---- Codex ---------------------------------------------------------------

type codexLine struct {
	Timestamp string `json:"timestamp"`
	Payload   struct {
		Type  string `json:"type"`
		Cwd   string `json:"cwd"`
		Model string `json:"model"`
		Info  *struct {
			Last *struct {
				InputTokens     int64 `json:"input_tokens"`
				CachedInput     int64 `json:"cached_input_tokens"`
				OutputTokens    int64 `json:"output_tokens"`
				ReasoningOutput int64 `json:"reasoning_output_tokens"`
			} `json:"last_token_usage"`
		} `json:"info"`
	} `json:"payload"`
}

func parseCodexFile(path string, reader io.Reader) []usage.QuickTallyRow {
	builder := newTallyBuilder(path, "codex")
	model := ""
	scanLines(reader, func(line []byte) {
		var item codexLine
		if json.Unmarshal(line, &item) != nil {
			return
		}
		switch item.Payload.Type {
		case "session_meta":
			if builder.project == "" {
				builder.project = projectFromCwd(item.Payload.Cwd)
			}
		case "turn_context":
			if item.Payload.Model != "" {
				model = item.Payload.Model
			}
		case "token_count":
			info := item.Payload.Info
			if info == nil || info.Last == nil {
				return
			}
			at, err := time.Parse(time.RFC3339Nano, item.Timestamp)
			if err != nil {
				return
			}
			last := info.Last
			input := max(0, last.InputTokens-last.CachedInput)
			builder.add(model, at, input, last.CachedInput, 0,
				max(0, last.OutputTokens-last.ReasoningOutput), last.ReasoningOutput)
		}
	})
	return builder.finish()
}
