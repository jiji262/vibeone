package store

import (
	"compress/gzip"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"cursor/internal/appdata"
	"cursor/internal/usage"
)

const usageBlobRelativeRoot, usageTempRelativeRoot = "blobs", "tmp"

// BlobStore persists byte-exact raw evidence in the local compressed CAS.
type BlobStore interface {
	Put(context.Context, io.Reader) (usage.Artifact, error)
	Open(context.Context, string) (io.ReadCloser, error)
	OpenRange(context.Context, string, int64, int64) (io.ReadCloser, error)
	Reconcile(context.Context, *sql.DB) (ReconcileReport, error)
}
type localBlobStore struct {
	now     func() time.Time
	inspect func(context.Context, map[string]string) ([]string, error)
	cache   *blobSnapshotCache
}

// NewBlobStore returns the application-scoped usage content store.
func NewBlobStore() BlobStore {
	return &localBlobStore{now: time.Now, inspect: inspectBlobIntegrity, cache: sharedBlobSnapshots}
}

func (store *localBlobStore) Put(ctx context.Context, source io.Reader) (usage.Artifact, error) {
	tempRelative, id, size, err := prepareBlobPut(ctx, source)
	if err != nil {
		return usage.Artifact{}, err
	}
	if err := usageMutationMu.LockContext(ctx); err != nil {
		_ = removeUsageFile(tempRelative)
		return usage.Artifact{}, err
	}
	defer usageMutationMu.Unlock()
	return store.publishPreparedBlob(tempRelative, id, size)
}

func (store *localBlobStore) putWhileMutationLocked(ctx context.Context, source io.Reader) (usage.Artifact, error) {
	tempRelative, id, size, err := prepareBlobPut(ctx, source)
	if err != nil {
		return usage.Artifact{}, err
	}
	return store.publishPreparedBlob(tempRelative, id, size)
}

func prepareBlobPut(ctx context.Context, source io.Reader) (relative, id string, size int64, err error) {
	if source == nil {
		return "", "", 0, fmt.Errorf("usage blob source is nil")
	}
	if err := appdata.EnsureAssistantHome(); err != nil {
		return "", "", 0, err
	}
	return writeBlobTemp(ctx, source)
}

func writeBlobTemp(ctx context.Context, source io.Reader) (relative, id string, size int64, err error) {
	file, relative, err := appdata.SecureCreateTemp(usageTempRelativeRoot, "blob")
	if err != nil {
		return "", "", 0, fmt.Errorf("create usage blob temp: %w", err)
	}
	cleanupRelative := relative
	keep := false
	defer func() {
		if !keep {
			_ = file.Close()
			_ = removeUsageFile(cleanupRelative)
		}
	}()
	digest := sha256.New()
	// BestSpeed:原始证据压缩在扫描关键路径上(每个候选的 raw body 都要过这里),
	// 默认级别(6)的 deflate 在 150s 剖析里吃 2.6s CPU;降到 1 快 3-5 倍,体积多
	// ~10%,对派生缓存是正确的取舍。
	zipper, _ := gzip.NewWriterLevel(file, gzip.BestSpeed)
	size, copyErr := io.Copy(io.MultiWriter(zipper, digest), contextReader{ctx: ctx, reader: source})
	if err := errors.Join(copyErr, zipper.Close()); err != nil {
		return "", "", 0, fmt.Errorf("compress usage blob: %w", err)
	}
	// 刻意不 fsync。墙钟采样(每 10ms 抓栈,120s 真机扫描)显示 syncAndClose 里的
	// Fsync 是最大单一阻塞点: 2820 个样本 ≈ 28s,占整个扫描墙钟的 23%——Go 的
	// os.File.Sync 在 macOS 上发 F_FULLFSYNC,每次强制磁盘缓存落盘 10-30ms。
	// 去掉它不减少任何顺序保障: publishBlobTemp → FinalizeUsageAtomic 在 rename 前
	// 仍做一次普通 unix.Fsync(文件)、rename 后 fsync 双方父目录 —— 被删掉的只是
	// 这次重复且最贵的全量落盘。blob 本就是派生缓存: 内容寻址(sha256)+ gzip CRC,
	// 断电截断可在读取与启动对账时检测,损坏按既定原则整体重扫重建;usage.db 本体
	// 也只是 synchronous(NORMAL)。
	if err := file.Close(); err != nil {
		return "", "", 0, fmt.Errorf("close usage blob temp: %w", err)
	}
	keep = true
	return relative, "sha256:" + hex.EncodeToString(digest.Sum(nil)), size, nil
}

func publishBlobTemp(tempRelative, id string) error {
	finalRelative, _, err := safeBlobRelativePath(id)
	if err != nil {
		return err
	}
	if err := appdata.EnsureUsageSubdir(filepath.Dir(finalRelative)); err != nil {
		return err
	}
	exists, err := secureBlobExists(finalRelative)
	if err != nil {
		return err
	}
	if exists {
		return removeUsageFile(tempRelative)
	}
	if err := appdata.FinalizeUsageAtomic(tempRelative, finalRelative); err != nil {
		if exists, inspectErr := secureBlobExists(finalRelative); inspectErr == nil && exists {
			return removeUsageFile(tempRelative)
		}
		return fmt.Errorf("publish usage blob: %w", err)
	}
	return nil
}

func secureBlobExists(relative string) (bool, error) {
	file, err := appdata.SecureOpenFile(relative, os.O_RDONLY, 0)
	if os.IsNotExist(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if err := file.Close(); err != nil {
		return false, err
	}
	return true, nil
}
func removeUsageFile(relative string) error {
	err := appdata.SecureRemove(relative)
	if os.IsNotExist(err) {
		return nil
	}
	return err
}
func (store *localBlobStore) Open(ctx context.Context, id string) (io.ReadCloser, error) {
	relative, _, err := safeBlobRelativePath(id)
	if err != nil {
		return nil, err
	}
	return store.cache.open(ctx, id, func() (*os.File, error) {
		source, err := appdata.SecureOpenFile(relative, os.O_RDONLY, 0)
		if err != nil {
			_ = store.cache.invalidate(id)
			return nil, fmt.Errorf("open usage blob: %w", err)
		}
		return source, nil
	})
}
func (store *localBlobStore) OpenRange(ctx context.Context, id string, offset, limit int64) (io.ReadCloser, error) {
	if offset < 0 || offset > maxBlobRangeOffset {
		return nil, fmt.Errorf("usage blob range offset is invalid")
	}
	if limit < 0 {
		return nil, fmt.Errorf("usage blob range limit is invalid")
	}
	if limit == 0 || limit > maxBlobRangeBytes {
		limit = maxBlobRangeBytes
	}
	reader, err := store.Open(ctx, id)
	if err != nil {
		return nil, err
	}
	seeker, ok := reader.(io.Seeker)
	if !ok {
		_ = reader.Close()
		return nil, fmt.Errorf("usage blob reader does not support ranges")
	}
	end, err := seeker.Seek(0, io.SeekEnd)
	if err != nil || offset > end {
		_ = reader.Close()
		return nil, fmt.Errorf("usage blob range offset exceeds content")
	}
	if _, err := seeker.Seek(offset, io.SeekStart); err != nil {
		_ = reader.Close()
		return nil, err
	}
	return &blobRangeReader{limited: &io.LimitedReader{R: reader, N: limit}, closer: reader}, nil
}

func (store *Store) garbageCollectArtifactIDs(ctx context.Context, ids []string) error {
	blobs, ok := store.publisher.(*localBlobStore)
	if !ok {
		blobs = NewBlobStore().(*localBlobStore)
	}
	if err := usageMutationMu.LockContext(ctx); err != nil {
		return err
	}
	defer usageMutationMu.Unlock()
	for _, id := range uniqueStrings(ids) {
		if isPendingArtifact(id) {
			continue
		}
		relative, _, err := safeBlobRelativePath(id)
		if err != nil {
			return err
		}
		exists, err := secureBlobExists(relative)
		if err != nil {
			return err
		}
		if exists {
			_, err = collectUnreferencedBlob(ctx, store.db, relative, id)
		}
		if err != nil {
			return err
		}
		if err := blobs.cache.invalidate(id); err != nil {
			return err
		}
	}
	return nil
}

func currentArtifactRefCount(ctx context.Context, db *sql.DB, id string) (int64, error) {
	var count int64
	err := db.QueryRowContext(ctx, `SELECT
		(SELECT COUNT(*) FROM artifact_refs WHERE artifact_id=?) +
		(SELECT COUNT(*) FROM raw_chunks WHERE chunk_id=?)`, id, id).Scan(&count)
	if err != nil {
		return 0, fmt.Errorf("recheck usage artifact references for %s: %w", id, err)
	}
	return count, nil
}

type blobRangeReader struct {
	limited *io.LimitedReader
	closer  io.Closer
}

func (reader *blobRangeReader) Read(buffer []byte) (int, error) { return reader.limited.Read(buffer) }
func (reader *blobRangeReader) Close() error                    { return reader.closer.Close() }

func copyVerifiedBlob(ctx context.Context, compressed io.Reader, output io.Writer, expected string) error {
	zipper, err := gzip.NewReader(compressed)
	if err != nil {
		return fmt.Errorf("open compressed usage blob: %w", err)
	}
	digest := sha256.New()
	_, copyErr := io.Copy(io.MultiWriter(output, digest), contextReader{ctx: ctx, reader: zipper})
	if err := errors.Join(copyErr, zipper.Close()); err != nil {
		return fmt.Errorf("read compressed usage blob: %w", err)
	}
	actual := "sha256:" + hex.EncodeToString(digest.Sum(nil))
	if actual != expected {
		return fmt.Errorf("usage blob checksum mismatch: got %s", actual)
	}
	return nil
}

func safeBlobRelativePath(id string) (relative, expected string, err error) {
	absolute, err := appdata.UsageBlobPath(id)
	if err != nil {
		return "", "", fmt.Errorf("validate usage blob ID: %w", err)
	}
	relative, err = filepath.Rel(appdata.UsageDataRootPath(), absolute)
	if err != nil || filepath.IsAbs(relative) || strings.HasPrefix(relative, "..") {
		return "", "", fmt.Errorf("usage blob path escapes root: %s", absolute)
	}
	hash := strings.TrimPrefix(id, "sha256:")
	return relative, "sha256:" + hash, nil
}

type contextReader struct {
	ctx    context.Context
	reader io.Reader
}

func (reader contextReader) Read(buffer []byte) (int, error) {
	if err := reader.ctx.Err(); err != nil {
		return 0, err
	}
	return reader.reader.Read(buffer)
}
