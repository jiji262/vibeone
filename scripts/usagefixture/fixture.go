package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const maxFixtureManifestBytes = 1 << 20

type fixtureInput struct {
	root     string
	manifest manifest
	cleanup  func()
}

func prepareFixtureInput(sourceRoot, manifestPath string) (fixtureInput, error) {
	if manifestPath == "" {
		return prepareDirectoryInput(sourceRoot)
	}
	item, err := readFixtureManifest(manifestPath)
	if err != nil {
		return fixtureInput{}, err
	}
	if err := validateFixtureManifest(item); err != nil {
		return fixtureInput{}, err
	}
	root, err := os.MkdirTemp("", "cursorhub-usagefixture-*")
	if err != nil {
		return fixtureInput{}, err
	}
	input := fixtureInput{root: root, manifest: item, cleanup: func() { _ = os.RemoveAll(root) }}
	if err := materializeFixture(sourceRoot, root, item); err != nil {
		input.cleanup()
		return fixtureInput{}, err
	}
	return input, nil
}

func prepareDirectoryInput(root string) (fixtureInput, error) {
	if err := requireRoots(root); err != nil {
		return fixtureInput{}, err
	}
	files, err := sourceFiles(root)
	if err != nil {
		return fixtureInput{}, err
	}
	item := manifest{
		SchemaVersion: 1, Fixture: "vibe-usage-session-parity", SourceName: filepath.Base(root),
		Topology: fixtureTopology{ClaudeRoots: []string{"claude"}, CodexRoots: []string{"codex"}},
		Files:    files,
	}
	return fixtureInput{root: root, manifest: item, cleanup: func() {}}, nil
}

func readFixtureManifest(path string) (manifest, error) {
	file, err := os.Open(path)
	if err != nil {
		return manifest{}, err
	}
	defer file.Close()
	decoder := json.NewDecoder(&boundedReader{reader: file, remaining: maxFixtureManifestBytes})
	decoder.DisallowUnknownFields()
	var item manifest
	if err := decoder.Decode(&item); err != nil {
		return manifest{}, fmt.Errorf("decode fixture manifest: %w", err)
	}
	return item, nil
}

type boundedReader struct {
	reader    *os.File
	remaining int64
}

func (reader *boundedReader) Read(buffer []byte) (int, error) {
	if reader.remaining <= 0 {
		return 0, fmt.Errorf("fixture manifest exceeds %d bytes", maxFixtureManifestBytes)
	}
	if int64(len(buffer)) > reader.remaining {
		buffer = buffer[:reader.remaining]
	}
	count, err := reader.reader.Read(buffer)
	reader.remaining -= int64(count)
	return count, err
}

func validateFixtureManifest(item manifest) error {
	if item.SchemaVersion != 1 || item.Fixture == "" || len(item.Files) == 0 {
		return fmt.Errorf("invalid fixture manifest header")
	}
	if len(item.Topology.ClaudeRoots) == 0 || len(item.Topology.CodexRoots) == 0 {
		return fmt.Errorf("fixture topology requires Claude and Codex roots")
	}
	if len(item.Topology.CodexRoots) > 2 {
		return fmt.Errorf("vibe-usage fixture supports at most two Codex roots")
	}
	for _, value := range append(append([]string{}, item.Topology.ClaudeRoots...), item.Topology.CodexRoots...) {
		if _, err := safeFixtureRelative(value); err != nil {
			return fmt.Errorf("invalid fixture root %q: %w", value, err)
		}
	}
	targets := make(map[string]struct{}, len(item.Files))
	for _, file := range item.Files {
		if err := validateFixtureFile(file); err != nil {
			return err
		}
		target, _ := safeFixtureRelative(file.Target)
		if _, exists := targets[target]; exists {
			return fmt.Errorf("duplicate fixture target %q", file.Target)
		}
		targets[target] = struct{}{}
	}
	return nil
}

func validateFixtureFile(file manifestFile) error {
	if _, err := safeFixtureRelative(file.Source); err != nil {
		return fmt.Errorf("invalid fixture source %q: %w", file.Source, err)
	}
	if _, err := safeFixtureRelative(file.Target); err != nil {
		return fmt.Errorf("invalid fixture target %q: %w", file.Target, err)
	}
	if len(file.SHA256) != sha256.Size*2 || strings.ToLower(file.SHA256) != file.SHA256 {
		return fmt.Errorf("invalid fixture SHA-256 for %q", file.Source)
	}
	if _, err := hex.DecodeString(file.SHA256); err != nil {
		return fmt.Errorf("invalid fixture SHA-256 for %q", file.Source)
	}
	return nil
}

func materializeFixture(sourceRoot, targetRoot string, item manifest) error {
	for _, root := range append(append([]string{}, item.Topology.ClaudeRoots...), item.Topology.CodexRoots...) {
		relative, _ := safeFixtureRelative(root)
		if err := os.MkdirAll(filepath.Join(targetRoot, relative), 0o700); err != nil {
			return err
		}
	}
	for _, file := range item.Files {
		if err := materializeFixtureFile(sourceRoot, targetRoot, file); err != nil {
			return err
		}
	}
	return nil
}

func materializeFixtureFile(sourceRoot, targetRoot string, file manifestFile) error {
	sourceRelative, _ := safeFixtureRelative(file.Source)
	targetRelative, _ := safeFixtureRelative(file.Target)
	content, err := os.ReadFile(filepath.Join(sourceRoot, sourceRelative))
	if err != nil {
		return err
	}
	sum := sha256.Sum256(content)
	if hex.EncodeToString(sum[:]) != file.SHA256 {
		return fmt.Errorf("fixture hash mismatch for %s", file.Source)
	}
	target := filepath.Join(targetRoot, targetRelative)
	if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
		return err
	}
	return os.WriteFile(target, content, 0o600)
}

func safeFixtureRelative(value string) (string, error) {
	clean := filepath.Clean(filepath.FromSlash(value))
	if value == "" || clean == "." || filepath.IsAbs(clean) || clean == ".." {
		return "", fmt.Errorf("path must be a non-empty relative path")
	}
	if strings.HasPrefix(clean, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("path escapes fixture root")
	}
	return clean, nil
}

func fixtureEnvironment(input vibeInput) []string {
	claude := topologyPaths(input.root, input.topology.ClaudeRoots)
	codex := topologyPaths(input.root, input.topology.CodexRoots)
	environment := append(os.Environ(),
		"VIBE_USAGE_CODEX_CACHE=0",
		"VIBE_USAGE_CLAUDE_DIRS="+strings.Join(claude, string(os.PathListSeparator)),
		"CODEX_HOME="+codex[0],
	)
	if len(codex) == 2 {
		environment = append(environment, "VIBE_USAGE_CODEX_EXTRA_HOME="+codex[1])
	}
	return environment
}

func topologyPaths(root string, values []string) []string {
	paths := make([]string, 0, len(values))
	for _, value := range values {
		paths = append(paths, filepath.Join(root, filepath.FromSlash(value)))
	}
	return paths
}
