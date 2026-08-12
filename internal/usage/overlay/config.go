package overlay

import (
	"fmt"
	"net/url"
	"path/filepath"
	"strings"

	"cursor/internal/appdata"
)

type Source string

const (
	Claude          Source = "claude"
	Codex           Source = "codex"
	defaultEndpoint        = "http://127.0.0.1:18082"
)

type Paths struct {
	ClaudeSettings string
	ClaudeManifest string
	ClaudeLock     string
	CodexConfig    string
	CodexManifest  string
	CodexLock      string
}

type AtomicWriteFunc func(path string, data []byte) error
type Mutation func(current []byte) ([]byte, error)

type Options struct {
	Endpoint       string
	SourceTokens   map[Source]string
	RawBodyRoot    string
	AtomicWrite    AtomicWriteFunc
	allowTestPaths bool
}

type Manager struct {
	paths     Paths
	options   Options
	write     AtomicWriteFunc
	beforeCAS func(string)
	afterCAS  func(string)
	casError  func(string) error
}

func NewManager(paths Paths, options Options) (*Manager, error) {
	if err := validatePaths(paths); err != nil {
		return nil, err
	}
	options.SourceTokens = cloneSourceTokens(options.SourceTokens)
	options.Endpoint = strings.TrimRight(strings.TrimSpace(options.Endpoint), "/")
	if options.Endpoint == "" {
		options.Endpoint = defaultEndpoint
	}
	if err := validateOptions(paths, options); err != nil {
		return nil, err
	}
	writer := options.AtomicWrite
	if writer == nil {
		writer = AtomicWrite
	}
	return &Manager{paths: paths, options: options, write: writer}, nil
}

func validatePaths(paths Paths) error {
	if paths.ClaudeSettings == "" || paths.CodexConfig == "" {
		return fmt.Errorf("overlay paths are incomplete")
	}
	if paths.ClaudeManifest == "" || paths.CodexManifest == "" || paths.ClaudeLock == "" || paths.CodexLock == "" {
		return fmt.Errorf("overlay state paths are incomplete")
	}
	return nil
}

func validateOptions(paths Paths, options Options) error {
	if !validSourceTokens(options.SourceTokens) {
		return fmt.Errorf("distinct Claude and Codex OTLP tokens are required")
	}
	if options.Endpoint != defaultEndpoint && (!options.allowTestPaths || !testLoopbackEndpoint(options.Endpoint)) {
		return fmt.Errorf("OTLP endpoint must be %s", defaultEndpoint)
	}
	if !filepath.IsAbs(options.RawBodyRoot) {
		return fmt.Errorf("Claude raw body root must be absolute")
	}
	if options.allowTestPaths {
		return nil
	}
	return validateProductionPaths(paths, options)
}

func cloneSourceTokens(tokens map[Source]string) map[Source]string {
	return map[Source]string{Claude: tokens[Claude], Codex: tokens[Codex]}
}

func validSourceTokens(tokens map[Source]string) bool {
	return tokens[Claude] != "" && tokens[Codex] != "" && tokens[Claude] != tokens[Codex]
}

func (options Options) sourceToken(source Source) string {
	return options.SourceTokens[source]
}

func validateProductionPaths(paths Paths, options Options) error {
	if options.AtomicWrite != nil {
		return fmt.Errorf("custom overlay writer is test-only")
	}
	if filepath.Clean(options.RawBodyRoot) != filepath.Clean(appdata.UsageRawRootPath()) {
		return fmt.Errorf("Claude raw body root must use CursorHub usage storage")
	}
	wantClaudeManifest, _ := appdata.UsageOverlayStatePath(string(Claude))
	wantCodexManifest, _ := appdata.UsageOverlayStatePath(string(Codex))
	wantClaudeLock, _ := appdata.UsageOverlayLockPath(string(Claude))
	wantCodexLock, _ := appdata.UsageOverlayLockPath(string(Codex))
	want := Paths{ClaudeManifest: wantClaudeManifest, CodexManifest: wantCodexManifest,
		ClaudeLock: wantClaudeLock, CodexLock: wantCodexLock}
	if !samePath(paths.ClaudeManifest, want.ClaudeManifest) || !samePath(paths.CodexManifest, want.CodexManifest) ||
		!samePath(paths.ClaudeLock, want.ClaudeLock) || !samePath(paths.CodexLock, want.CodexLock) {
		return fmt.Errorf("overlay state paths must use per-tool CursorHub usage storage")
	}
	return nil
}

func samePath(left, right string) bool {
	leftAbsolute, leftErr := filepath.Abs(left)
	rightAbsolute, rightErr := filepath.Abs(right)
	return leftErr == nil && rightErr == nil && filepath.Clean(leftAbsolute) == filepath.Clean(rightAbsolute)
}

func testLoopbackEndpoint(endpoint string) bool {
	parsed, err := url.Parse(endpoint)
	return err == nil && parsed.Scheme == "http" && parsed.Hostname() == "127.0.0.1" && parsed.User == nil && parsed.RawQuery == "" && parsed.Fragment == ""
}

func (m *Manager) configPath(source Source) string {
	if source == Claude {
		return m.paths.ClaudeSettings
	}
	if source == Codex {
		return m.paths.CodexConfig
	}
	return ""
}

func (m *Manager) manifestPath(source Source) string {
	if source == Claude {
		return m.paths.ClaudeManifest
	}
	if source == Codex {
		return m.paths.CodexManifest
	}
	return ""
}

func (m *Manager) lockPath(source Source) string {
	if source == Claude {
		return m.paths.ClaudeLock
	}
	if source == Codex {
		return m.paths.CodexLock
	}
	return ""
}
