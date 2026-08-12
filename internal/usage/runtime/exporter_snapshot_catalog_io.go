package runtime

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"

	"cursor/internal/appdata"
	"cursor/internal/usage/otel"
)

func (catalog *ExporterSnapshotCatalog) findReusableSnapshotLocked(
	ctx context.Context,
	snapshot otel.OriginalExporterSnapshot,
) (otel.ExporterSnapshotID, bool, error) {
	want, err := otel.MarshalOriginalExporterSnapshot(snapshot)
	if err != nil {
		return "", false, exporterSnapshotCatalogFailure(ErrExporterSnapshotCorrupt, "")
	}
	entries, err := appdata.SecureReadDir(exporterSnapshotCatalogDir)
	if err != nil {
		return "", false, exporterSnapshotCatalogFailure(ErrExporterSnapshotPermission, "")
	}
	for _, entry := range entries {
		if filepath.Ext(entry.Name()) != ".json" {
			continue
		}
		id, err := exporterSnapshotIDFromEntryName(entry.Name())
		if err != nil {
			return "", false, exporterSnapshotCatalogFailure(ErrExporterSnapshotCorrupt, "")
		}
		stored, err := catalog.loadLocked(ctx, id)
		if err != nil {
			if errors.Is(err, ErrExporterSnapshotCorrupt) {
				continue
			}
			return "", false, err
		}
		got, err := otel.MarshalOriginalExporterSnapshot(stored)
		if err != nil {
			return "", false, exporterSnapshotCatalogFailure(ErrExporterSnapshotCorrupt, string(id))
		}
		if bytes.Equal(got, want) {
			return id, true, nil
		}
	}
	return "", false, nil
}

func (catalog *ExporterSnapshotCatalog) publishLocked(
	ctx context.Context,
	id otel.ExporterSnapshotID,
	payload []byte,
) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	file, temporary, err := appdata.SecureCreateTemp(exporterSnapshotCatalogDir, "snapshot.tmp")
	if err != nil {
		return exporterSnapshotCatalogFailure(ErrExporterSnapshotPermission, string(id))
	}
	published := false
	defer func() {
		if !published {
			_ = appdata.SecureRemove(temporary)
		}
	}()
	if err := appdata.ValidateUsageFileOwnerOnly(file); err != nil {
		_ = file.Close()
		return exporterSnapshotCatalogFailure(ErrExporterSnapshotPermission, string(id))
	}
	if _, err := io.Copy(file, bytesReader(payload)); err != nil {
		_ = file.Close()
		return exporterSnapshotCatalogFailure(ErrExporterSnapshotUnavailable, string(id))
	}
	if err := file.Sync(); err != nil {
		_ = file.Close()
		return exporterSnapshotCatalogFailure(ErrExporterSnapshotUnavailable, string(id))
	}
	if err := file.Close(); err != nil {
		return exporterSnapshotCatalogFailure(ErrExporterSnapshotUnavailable, string(id))
	}
	final := exporterSnapshotRelativePath(id)
	if err := catalog.config.Publish(temporary, final); err != nil {
		return err
	}
	published = true
	if err := appdata.SyncUsageDirectory(exporterSnapshotCatalogDir); err != nil {
		return exporterSnapshotCatalogFailure(ErrExporterSnapshotUnavailable, string(id))
	}
	return nil
}

func (catalog *ExporterSnapshotCatalog) loadLocked(
	ctx context.Context,
	id otel.ExporterSnapshotID,
) (otel.OriginalExporterSnapshot, error) {
	parsed, err := otel.ParseExporterSnapshotID(string(id))
	if err != nil || parsed != id {
		return otel.OriginalExporterSnapshot{}, exporterSnapshotCatalogFailure(ErrExporterSnapshotCorrupt, string(id))
	}
	file, err := appdata.OpenUsageFileOwnerOnly(exporterSnapshotRelativePath(id))
	if err != nil {
		kind := ErrExporterSnapshotPermission
		if errors.Is(err, os.ErrNotExist) {
			kind = ErrExporterSnapshotMissing
		}
		return otel.OriginalExporterSnapshot{}, exporterSnapshotCatalogFailure(kind, string(id))
	}
	defer file.Close()
	if err := ctx.Err(); err != nil {
		return otel.OriginalExporterSnapshot{}, err
	}
	payload, err := io.ReadAll(io.LimitReader(file, catalog.config.MaxEntryBytes+1))
	if err != nil || int64(len(payload)) > catalog.config.MaxEntryBytes {
		return otel.OriginalExporterSnapshot{}, exporterSnapshotCatalogFailure(ErrExporterSnapshotCorrupt, string(id))
	}
	snapshot, _, err := decodeExporterSnapshotCatalogEntry(payload, id)
	if err != nil {
		return otel.OriginalExporterSnapshot{}, exporterSnapshotCatalogFailure(ErrExporterSnapshotCorrupt, string(id))
	}
	return snapshot, nil
}

func (catalog *ExporterSnapshotCatalog) checkCreatePressureLocked(nextBytes int64) error {
	entries, total, err := catalog.catalogStatsLocked()
	if err != nil {
		return err
	}
	if entries >= catalog.config.MaxEntries || total+nextBytes > catalog.config.MaxBytes {
		return ErrExporterSnapshotCatalogPressure
	}
	return nil
}

func (catalog *ExporterSnapshotCatalog) catalogStatsLocked() (int, int64, error) {
	if err := appdata.ValidateUsageDirectoryOwnerOnly(exporterSnapshotCatalogDir); err != nil {
		return 0, 0, exporterSnapshotCatalogFailure(ErrExporterSnapshotPermission, "")
	}
	entries, err := appdata.SecureReadDir(exporterSnapshotCatalogDir)
	if err != nil {
		return 0, 0, exporterSnapshotCatalogFailure(ErrExporterSnapshotPermission, "")
	}
	var count int
	var total int64
	for _, entry := range entries {
		if filepath.Ext(entry.Name()) != ".json" {
			continue
		}
		id, err := exporterSnapshotIDFromEntryName(entry.Name())
		if err != nil {
			return 0, 0, exporterSnapshotCatalogFailure(ErrExporterSnapshotCorrupt, "")
		}
		file, err := appdata.OpenUsageFileOwnerOnly(exporterSnapshotRelativePath(id))
		if err != nil {
			return 0, 0, exporterSnapshotCatalogFailure(ErrExporterSnapshotPermission, string(id))
		}
		info, statErr := file.Stat()
		closeErr := file.Close()
		if statErr != nil || closeErr != nil || !info.Mode().IsRegular() || info.Size() > catalog.config.MaxEntryBytes {
			return 0, 0, exporterSnapshotCatalogFailure(ErrExporterSnapshotCorrupt, string(id))
		}
		count++
		total += info.Size()
	}
	return count, total, nil
}

type sliceReader struct {
	data []byte
}

func bytesReader(data []byte) *sliceReader { return &sliceReader{data: data} }

func (reader *sliceReader) Read(target []byte) (int, error) {
	if len(reader.data) == 0 {
		return 0, io.EOF
	}
	count := copy(target, reader.data)
	reader.data = reader.data[count:]
	return count, nil
}
