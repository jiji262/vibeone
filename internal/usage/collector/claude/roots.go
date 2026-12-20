// Package claude imports Claude Code and Claude Desktop/Cowork JSONL history.
package claude

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"cursor/internal/usage"
	usagecollector "cursor/internal/usage/collector"
)

const (
	parserVersion         = "claude-jsonl-v2"
	discoveryIndexVersion = "claude-discovery-v3"
	maxDesktopSearchDepth = 8
)

// Options supplies deterministic process roots for tests and embedding.
type Options struct {
	// 仅保存会话计数和时长，跳过逐条消息时间线。
	SummaryOnly      bool
	HomeDir          string
	Env              map[string]string
	DesktopDataDirs  []string
	DiscoveryIndex   usagecollector.DiscoveryIndexRepository
	DiscoveryRecords usagecollector.DiscoveryRecordRepository
	RawAppendPlanner RawAppendPlannerFunc
	Now              func() time.Time
}

// Collector implements the shared incremental collector contract.
type Collector struct {
	options           Options
	mu                sync.RWMutex
	planMu            sync.Mutex
	meta              map[string]fileMeta
	cache             map[string]fileInspection
	discovered        map[string]sourceFile
	prepared          map[string]usagecollector.Candidate
	diagnostics       []usagecollector.DiscoveryDiagnostic
	observeInspection func(string, bool)
	appendPlanner     rawAppendPlanner
	records           usagecollector.DiscoveryRecordRepository

	// skipDigests 是本轮扫描的全量 winner 指纹快照(PrepareScanRun 时一条
	// GROUP BY 算出),只供 stateFromMetadata 的跳过判定消费——该路径保证
	// offset==size(全文件语义)且文件未变(winners 自快照后不会被改写)。
	// 摄入后回写 checkpoint 等需要新鲜值的调用点仍走逐文件查询。
	digestMu      sync.RWMutex
	skipDigests   map[string]string
	skipDigestsOK bool
}

type fileMeta struct {
	project    bool
	fallback   string
	snapshotID string
	fileID     string
	fileStamp  string
	partial    bool
}

type sourceFile struct {
	path        string
	nativeID    string
	project     bool
	fallback    string
	fingerprint usagecollector.FileFingerprint
	snapshotID  string
	fileID      string
	fileStamp   string
	changeToken string
	partial     bool
}

// New creates a Claude collector. Zero Options use the current process roots.
func New(options Options) *Collector {
	if options.Now == nil {
		options.Now = time.Now
	}
	collector := &Collector{
		options: options, meta: map[string]fileMeta{},
		cache: map[string]fileInspection{}, discovered: map[string]sourceFile{},
		prepared: map[string]usagecollector.Candidate{},
	}
	collector.records = resolveDiscoveryRecords(options)
	if options.RawAppendPlanner != nil {
		collector.appendPlanner = options.RawAppendPlanner
	}
	return collector
}

// ID returns the stable source identity.
func (collector *Collector) ID() string { return usage.SourceClaude }

// Discover finds and deterministically deduplicates Claude JSONL files.
func (collector *Collector) Discover(ctx context.Context, settings usage.Settings) ([]usagecollector.Candidate, error) {
	collector.planMu.Lock()
	defer collector.planMu.Unlock()
	state := collector.beginDiscovery()
	files, err := collector.findFiles(ctx, collector.roots(settings), state)
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	selected := selectFiles(files)
	candidates := metadataCandidates(selected)
	if err := collector.prunePersistentIndex(ctx, candidates); err != nil {
		return nil, err
	}
	collector.finishMetadataDiscovery(selected, state)
	return candidates, nil
}

func (collector *Collector) roots(settings usage.Settings) []string {
	home := collector.homeDir()
	roots := []string{filepath.Join(home, ".claude")}
	if configured := strings.TrimSpace(collector.env("CLAUDE_CONFIG_DIR")); configured != "" {
		roots = append(roots, expandHome(configured, home))
	}
	roots = append(roots, profileRoots(home)...)
	for _, dataDir := range collector.desktopDataDirs(home) {
		roots = append(roots, desktopRoots(dataDir)...)
	}
	for _, custom := range settings.Sources.ClaudeCode.Roots {
		if strings.TrimSpace(custom) != "" {
			roots = append(roots, expandHome(custom, home))
		}
	}
	return uniqueRoots(roots)
}

func (collector *Collector) homeDir() string {
	if collector.options.HomeDir != "" {
		return filepath.Clean(collector.options.HomeDir)
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "."
	}
	return home
}

func (collector *Collector) env(key string) string {
	if collector.options.Env != nil {
		return collector.options.Env[key]
	}
	return os.Getenv(key)
}

func (collector *Collector) desktopDataDirs(home string) []string {
	if collector.options.DesktopDataDirs != nil {
		return collector.options.DesktopDataDirs
	}
	switch runtime.GOOS {
	case "darwin":
		return []string{filepath.Join(home, "Library", "Application Support", "Claude")}
	case "windows":
		base := collector.env("APPDATA")
		if base == "" {
			base = filepath.Join(home, "AppData", "Roaming")
		}
		return []string{filepath.Join(base, "Claude")}
	default:
		base := collector.env("XDG_CONFIG_HOME")
		if base == "" {
			base = filepath.Join(home, ".config")
		}
		return []string{filepath.Join(base, "Claude")}
	}
}

func profileRoots(home string) []string {
	directory, err := openRoot(home)
	if err != nil {
		return nil
	}
	defer directory.Close()
	entries, err := directory.ReadDir(-1)
	if err != nil {
		return nil
	}
	var roots []string
	for _, entry := range entries {
		if !strings.HasPrefix(entry.Name(), ".claude-") {
			continue
		}
		root := filepath.Join(home, entry.Name())
		if hasClaudeData(root) {
			roots = append(roots, root)
		}
	}
	return roots
}

func hasClaudeData(root string) bool {
	directory, err := openRoot(root)
	if err != nil {
		return false
	}
	defer directory.Close()
	for _, name := range []string{"projects", "transcripts"} {
		child, err := openDirectoryAt(directory, name)
		if err == nil {
			_ = child.Close()
			return true
		}
	}
	return false
}

func desktopRoots(dataDir string) []string {
	start := filepath.Join(dataDir, "local-agent-mode-sessions")
	directory, err := openRoot(start)
	if err != nil {
		return nil
	}
	defer directory.Close()
	return walkDesktopRoots(directory, 0)
}

func walkDesktopRoots(directory *os.File, depth int) []string {
	entries, err := directory.ReadDir(-1)
	if err != nil {
		return nil
	}
	if roots, found := findDesktopClaudeRoot(directory, entries); found {
		return roots
	}
	if depth >= maxDesktopSearchDepth {
		return nil
	}
	return walkDesktopChildren(directory, entries, depth)
}

func findDesktopClaudeRoot(directory *os.File, entries []os.DirEntry) ([]string, bool) {
	for _, entry := range entries {
		if entry.Name() != ".claude" || !entry.IsDir() {
			continue
		}
		child, err := openDirectoryAt(directory, entry.Name())
		if err != nil {
			return nil, true
		}
		path := child.Name()
		_ = child.Close()
		return []string{path}, true
	}
	return nil, false
}

func walkDesktopChildren(directory *os.File, entries []os.DirEntry, depth int) []string {
	var roots []string
	for _, entry := range entries {
		if !entry.IsDir() || entry.Name() == "rpm" || entry.Name() == "skills" {
			continue
		}
		child, err := openDirectoryAt(directory, entry.Name())
		if err != nil {
			continue
		}
		roots = append(roots, walkDesktopRoots(child, depth+1)...)
		_ = child.Close()
	}
	return roots
}

func uniqueRoots(roots []string) []string {
	seen := map[string]bool{}
	unique := make([]string, 0, len(roots))
	for _, root := range roots {
		root = filepath.Clean(root)
		canonical, _ := filepath.Abs(root)
		if seen[canonical] {
			continue
		}
		seen[canonical] = true
		unique = append(unique, root)
	}
	sort.Strings(unique)
	return unique
}

func expandHome(value, home string) string {
	value = strings.TrimRight(strings.TrimSpace(value), `/\`)
	if value == "~" {
		return home
	}
	if strings.HasPrefix(value, "~/") || strings.HasPrefix(value, `~\`) {
		return filepath.Join(home, value[2:])
	}
	return filepath.Clean(value)
}

var _ usagecollector.Collector = (*Collector)(nil)
