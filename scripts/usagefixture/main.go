// usagefixture freezes a local Claude/Codex corpus against vibe-usage session hashes.
package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
)

type manifest struct {
	SchemaVersion   int             `json:"schemaVersion"`
	Fixture         string          `json:"fixture"`
	SourceName      string          `json:"sourceName"`
	VibeUsageCommit string          `json:"vibeUsageCommit"`
	CursorHubCommit string          `json:"cursorhubCommit"`
	Topology        fixtureTopology `json:"topology"`
	Files           []manifestFile  `json:"files"`
}

type fixtureTopology struct {
	ClaudeRoots []string `json:"claudeRoots"`
	CodexRoots  []string `json:"codexRoots"`
}

type manifestFile struct {
	Source string `json:"source"`
	Target string `json:"target"`
	SHA256 string `json:"sha256"`
	Size   int64  `json:"size"`
}

type sessionReference struct {
	SchemaVersion int                 `json:"schemaVersion"`
	IDFormat      string              `json:"idFormat"`
	Topology      fixtureTopology     `json:"topology"`
	Sessions      map[string][]string `json:"sessions"`
}

type runOptions struct {
	source          string
	fixtureManifest string
	manifestOutput  string
	referenceOutput string
}

func main() {
	source := flag.String("source", "", "fixture directory containing claude/ and codex/")
	fixtureManifest := flag.String("fixture-manifest", "", "optional topology manifest to materialize")
	manifestPath := flag.String("manifest", "", "manifest JSON output")
	referencePath := flag.String("reference", "", "vibe session reference JSON output")
	flag.Parse()
	options := runOptions{
		source: *source, fixtureManifest: *fixtureManifest,
		manifestOutput: *manifestPath, referenceOutput: *referencePath,
	}
	if err := run(options); err != nil {
		fmt.Fprintln(os.Stderr, "usagefixture:", err)
		os.Exit(1)
	}
}

func run(options runOptions) error {
	if options.source == "" || options.manifestOutput == "" || options.referenceOutput == "" {
		return fmt.Errorf("--source, --manifest, and --reference are required")
	}
	root, err := filepath.Abs(options.source)
	if err != nil {
		return err
	}
	input, err := prepareFixtureInput(root, options.fixtureManifest)
	if err != nil {
		return err
	}
	defer input.cleanup()
	workspace, err := gitOutput("", "rev-parse", "--show-toplevel")
	if err != nil {
		return err
	}
	vibeRepo := os.Getenv("VIBE_USAGE_REPO")
	if vibeRepo == "" {
		return fmt.Errorf("VIBE_USAGE_REPO must point at a vibe-usage checkout")
	}
	vibeCommit, err := gitOutput(vibeRepo, "rev-parse", "HEAD")
	if err != nil {
		return err
	}
	cursorCommit, err := gitOutput(workspace, "rev-parse", "HEAD")
	if err != nil {
		return err
	}
	reference, err := vibeReference(vibeInput{
		script: filepath.Join(workspace, "scripts", "usagefixture", "vibe-reference.mjs"),
		repo:   vibeRepo, root: input.root, topology: input.manifest.Topology,
	})
	if err != nil {
		return err
	}
	item := input.manifest
	item.VibeUsageCommit = vibeCommit
	item.CursorHubCommit = cursorCommit
	if err := writeJSON(options.manifestOutput, item); err != nil {
		return err
	}
	if err := writeJSON(options.referenceOutput, reference); err != nil {
		return err
	}
	fmt.Printf("frozen %d files: claude=%d codex=%d\n", len(item.Files), len(reference.Sessions["claude-code"]), len(reference.Sessions["codex"]))
	return nil
}

func requireRoots(root string) error {
	for _, name := range []string{"claude", "codex"} {
		info, err := os.Stat(filepath.Join(root, name))
		if err != nil || !info.IsDir() {
			return fmt.Errorf("fixture needs a %s directory", name)
		}
	}
	return nil
}

func gitOutput(directory string, args ...string) (string, error) {
	command := exec.Command("git", args...)
	if directory != "" {
		command.Dir = directory
	}
	output, err := command.Output()
	if err != nil {
		return "", fmt.Errorf("git %s: %w", strings.Join(args, " "), err)
	}
	return strings.TrimSpace(string(output)), nil
}

type vibeInput struct {
	script   string
	repo     string
	root     string
	topology fixtureTopology
}

func vibeReference(input vibeInput) (sessionReference, error) {
	command := exec.Command("node", input.script, "--repo", input.repo, "--source", input.root)
	command.Env = fixtureEnvironment(input)
	output, err := command.Output()
	if err != nil {
		return sessionReference{}, fmt.Errorf("run vibe-usage parser: %w", err)
	}
	var reference sessionReference
	if err := json.Unmarshal(output, &reference); err != nil {
		return sessionReference{}, fmt.Errorf("decode vibe-usage reference: %w", err)
	}
	if reference.SchemaVersion != 1 || reference.IDFormat != "vibe-usage-session-hash-sha256-16" {
		return sessionReference{}, fmt.Errorf("unexpected vibe-usage reference schema")
	}
	reference.Topology = input.topology
	return reference, nil
}

func sourceFiles(root string) ([]manifestFile, error) {
	var files []manifestFile
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() || entry.Type()&fs.ModeSymlink != 0 || filepath.Ext(entry.Name()) != ".jsonl" {
			return nil
		}
		content, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		relative, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		sum := sha256.Sum256(content)
		source := filepath.ToSlash(relative)
		files = append(files, manifestFile{Source: source, Target: source, SHA256: hex.EncodeToString(sum[:]), Size: int64(len(content))})
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Slice(files, func(left, right int) bool { return files[left].Source < files[right].Source })
	return files, nil
}

func writeJSON(path string, value any) error {
	content, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	path, err = filepath.Abs(path)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	temp, err := os.CreateTemp(filepath.Dir(path), ".usagefixture-*.tmp")
	if err != nil {
		return err
	}
	name := temp.Name()
	defer os.Remove(name)
	if _, err := temp.Write(append(content, '\n')); err != nil {
		_ = temp.Close()
		return err
	}
	if err := temp.Chmod(0o600); err != nil {
		_ = temp.Close()
		return err
	}
	if err := temp.Close(); err != nil {
		return err
	}
	return os.Rename(name, path)
}
