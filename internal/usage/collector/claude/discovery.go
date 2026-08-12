package claude

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	usagecollector "cursor/internal/usage/collector"
)

func (collector *Collector) findFiles(ctx context.Context, roots []string, state *discoveryState) ([]sourceFile, error) {
	var files []sourceFile
	for _, root := range roots {
		rootDir, err := openRoot(root)
		if err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			continue
		}
		for _, directory := range []string{"projects", "transcripts"} {
			base, err := openDirectoryAt(rootDir, directory)
			if err != nil {
				continue
			}
			spec := walkSpec{project: directory == "projects", base: base.Name(), state: state}
			found, err := walkJSONL(ctx, base, spec)
			_ = base.Close()
			if err != nil {
				_ = rootDir.Close()
				return nil, err
			}
			files = append(files, found...)
		}
		_ = rootDir.Close()
	}
	return files, nil
}

type walkSpec struct {
	project bool
	base    string
	state   *discoveryState
}

func walkJSONL(ctx context.Context, directory *os.File, spec walkSpec) ([]sourceFile, error) {
	var files []sourceFile
	entries, err := directory.ReadDir(-1)
	if err != nil {
		spec.state.recordFailure(directory.Name(), err)
		return nil, nil
	}
	for _, entry := range entries {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if entry.IsDir() {
			child, err := openDirectoryAt(directory, entry.Name())
			if err != nil {
				spec.state.recordFailure(filepath.Join(directory.Name(), entry.Name()), err)
				continue
			}
			found, err := walkJSONL(ctx, child, spec)
			_ = child.Close()
			if err != nil {
				return nil, err
			}
			files = append(files, found...)
			continue
		}
		if !strings.EqualFold(filepath.Ext(entry.Name()), ".jsonl") {
			continue
		}
		opened, err := openRegularAt(directory, entry.Name())
		if err != nil {
			spec.state.recordFailure(filepath.Join(directory.Name(), entry.Name()), err)
			continue
		}
		file, usable, err := metadataSourceFile(opened, spec)
		_ = opened.Close()
		if err != nil {
			spec.state.recordFailure(filepath.Join(directory.Name(), entry.Name()), err)
			continue
		}
		if usable {
			files = append(files, file)
		}
	}
	return files, nil
}

func metadataSourceFile(file *os.File, spec walkSpec) (sourceFile, bool, error) {
	path := filepath.Clean(file.Name())
	info, err := file.Stat()
	if err != nil {
		return sourceFile{}, false, err
	}
	if info.Size() == 0 {
		return sourceFile{}, false, nil
	}
	identity, err := openedFileIdentity(file)
	if err != nil || identity == "" {
		return sourceFile{}, false, fmt.Errorf("Claude JSONL identity metadata unavailable")
	}
	stamp := openedFileStamp(file)
	changeToken := stamp
	if changeToken == "" {
		changeToken = fallbackChangeToken(identity, info)
	}
	if spec.state.observe != nil {
		spec.state.observe(path, false)
	}
	nativeID := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
	if strings.TrimSpace(nativeID) == "" {
		return sourceFile{}, false, fmt.Errorf("Claude JSONL native ID is empty")
	}
	return sourceFile{
		path:     path,
		nativeID: nativeID, project: spec.project, fallback: fallbackProject(path, spec.base),
		fingerprint: usagecollector.FileFingerprint{
			Path: path, Size: info.Size(), ModifiedAt: info.ModTime().UTC(), ParserVersion: parserVersion,
		},
		fileID: identity, fileStamp: stamp, changeToken: changeToken,
	}, true, nil
}

func fallbackChangeToken(identity string, info os.FileInfo) string {
	return fmt.Sprintf("fallback:%s:%d:%d", identity, info.Size(), info.ModTime().UTC().UnixNano())
}

func selectFiles(files []sourceFile) []sourceFile {
	groups := map[string][]sourceFile{}
	for _, file := range files {
		groups[file.nativeID] = append(groups[file.nativeID], file)
	}
	selected := make([]sourceFile, 0, len(groups))
	for _, group := range groups {
		selected = append(selected, preferredFile(group))
	}
	return selected
}

func preferredFile(files []sourceFile) sourceFile {
	sort.Slice(files, func(i, j int) bool { return betterFile(files[i], files[j]) })
	return files[0]
}

func betterFile(left, right sourceFile) bool {
	if left.fingerprint.Size != right.fingerprint.Size {
		return left.fingerprint.Size > right.fingerprint.Size
	}
	if !left.fingerprint.ModifiedAt.Equal(right.fingerprint.ModifiedAt) {
		return left.fingerprint.ModifiedAt.After(right.fingerprint.ModifiedAt)
	}
	return left.path < right.path
}

func fallbackProject(path, base string) string {
	relative, err := filepath.Rel(base, path)
	if err != nil || relative == "." {
		return "unknown"
	}
	segment := strings.Split(relative, string(filepath.Separator))[0]
	parts := strings.FieldsFunc(segment, func(value rune) bool { return value == '-' })
	if len(parts) == 0 {
		return "unknown"
	}
	return parts[len(parts)-1]
}
