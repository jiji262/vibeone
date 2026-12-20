package store

import (
	"context"
	"errors"
	"fmt"
	"math"
	"os"

	"cursor/internal/usage"
)

func storageHealthFrom(ctx context.Context, db sqlQueryer, path string) (usage.StorageHealth, error) {
	databaseBytes, err := databasePhysicalBytes(ctx, path)
	if err != nil {
		return usage.StorageHealth{}, err
	}
	blobBytes, err := logicalBytes(ctx, db, "SELECT COALESCE(SUM(size_bytes),0) FROM artifacts", "blob")
	if err != nil {
		return usage.StorageHealth{}, err
	}
	ftsBytes, err := logicalBytes(ctx, db, "SELECT COALESCE(SUM(length(CAST(content AS BLOB))),0) FROM search_documents", "FTS")
	if err != nil {
		return usage.StorageHealth{}, err
	}
	legacyBytes, legacyChanged, err := legacyDatabaseState(ctx, db, path)
	if err != nil {
		return usage.StorageHealth{}, err
	}
	return usage.StorageHealth{DatabaseBytes: databaseBytes, BlobBytes: blobBytes, FTSBytes: ftsBytes,
		LegacyDatabaseBytes: legacyBytes, LegacyDatabaseChanged: legacyChanged,
		Location: usage.StorageLocation, Approximate: true}, nil
}

func logicalBytes(ctx context.Context, db sqlQueryer, query, label string) (int64, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	var size int64
	if err := db.QueryRowContext(ctx, query).Scan(&size); err != nil {
		return 0, fmt.Errorf("query usage %s storage bytes: %w", label, err)
	}
	if size < 0 {
		return 0, fmt.Errorf("query usage %s storage bytes: negative result", label)
	}
	return size, nil
}

func databasePhysicalBytes(ctx context.Context, path string) (int64, error) {
	var total int64
	for _, suffix := range []string{"", "-wal", "-shm"} {
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		info, err := os.Lstat(path + suffix)
		if errors.Is(err, os.ErrNotExist) && suffix != "" {
			continue
		}
		if err != nil {
			return 0, fmt.Errorf("stat usage database storage: %w", storageFileError(err))
		}
		if !info.Mode().IsRegular() || info.Size() < 0 {
			return 0, fmt.Errorf("stat usage database storage: invalid file")
		}
		if info.Size() > math.MaxInt64-total {
			return 0, fmt.Errorf("stat usage database storage: size overflow")
		}
		total += info.Size()
	}
	return total, nil
}

func storageFileError(err error) error {
	var pathError *os.PathError
	if errors.As(err, &pathError) {
		return pathError.Err
	}
	return err
}
