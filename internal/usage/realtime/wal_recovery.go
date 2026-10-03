package realtime

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

func (wal *segmentWAL) fileInfo(path string) (os.FileInfo, error) {
	file, err := wal.fsOpen(path, os.O_RDONLY, 0)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	return file.Stat()
}

func (wal *segmentWAL) computeDiskUsage() (int64, error) {
	var total int64
	err := filepath.WalkDir(wal.root, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			if entry.Name() == quarantineDirName && path != wal.root {
				return filepath.SkipDir
			}
			return nil
		}
		info, statErr := entry.Info()
		if statErr != nil {
			return statErr
		}
		total += info.Size()
		return nil
	})
	return total, err
}

func locationKey(location walLocation) string {
	return fmt.Sprintf("%s:%d:%d", location.Segment, location.Offset, location.Length)
}

func (wal *segmentWAL) cleanupCompactionTempsLocked() error {
	entries, err := wal.fsReadDir()
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasPrefix(entry.Name(), ".state-compact") {
			continue
		}
		path := filepath.Join(wal.root, entry.Name())
		if err := wal.fsRemove(path); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	return wal.fsSyncRoot()
}

func (wal *segmentWAL) recomputeStaleBytesLocked() error {
	paths, err := wal.segmentPaths()
	if err != nil {
		return err
	}
	var dataBytes int64
	for _, path := range paths {
		info, statErr := wal.fileInfo(path)
		if statErr != nil {
			return statErr
		}
		dataBytes += info.Size()
	}
	var activeBytes int64
	for _, location := range wal.index {
		activeBytes += location.Length
	}
	wal.staleBytes = max(0, dataBytes-activeBytes)
	return nil
}

func (wal *segmentWAL) removeSizedFileLocked(path string) error {
	info, err := wal.fileInfo(path)
	if err != nil {
		return err
	}
	if err := wal.fsRemove(path); err != nil {
		return err
	}
	wal.diskUsed -= info.Size()
	return nil
}
