package store

import (
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"os"
	"time"

	"cursor/internal/appdata"
)

type blobFileIdentity struct {
	info           os.FileInfo
	size           int64
	modified       time.Time
	compressedHash [sha256.Size]byte
}

type builtBlobSnapshot struct {
	file        *os.File
	relative    string
	source, raw blobFileIdentity
	size        int64
}

type blobSnapshotBuild struct {
	ctx      context.Context
	source   *os.File
	before   os.FileInfo
	expected string
	prefix   string
}

func buildVerifiedRawSnapshot(input blobSnapshotBuild) (builtBlobSnapshot, error) {
	prefix := input.prefix
	if prefix == "" {
		prefix = "cache"
	}
	file, relative, err := appdata.SecureCreateTemp(usageTempRelativeRoot, prefix)
	if err != nil {
		_ = input.source.Close()
		return builtBlobSnapshot{}, err
	}
	keep := false
	defer func() {
		_ = input.source.Close()
		if !keep {
			_ = file.Close()
			_ = removeUsageFile(relative)
		}
	}()
	sourceIdentity, err := hashCompressedSource(input.ctx, input.source, input.before)
	if err != nil {
		return builtBlobSnapshot{}, err
	}
	if err := copyVerifiedBlob(input.ctx, input.source, file, input.expected); err != nil {
		return builtBlobSnapshot{}, err
	}
	after, statErr := input.source.Stat()
	if err := verifyBlobFile(sourceIdentity, after, statErr); err != nil {
		return builtBlobSnapshot{}, fmt.Errorf("compressed usage blob changed during authentication: %w", err)
	}
	// 刻意不 fsync(macOS 上 os.File.Sync 是 F_FULLFSYNC,负载下占快照构建耗时的 97-99%)。
	// 快照是按 sha256 校验过的解压副本,只属于本进程:能找到它的只有内存里的
	// blobSnapshotCache.entries,进程一死索引就没了,崩溃或断电后不会再被打开;
	// 会话恢复与对账只按名字删它腾出磁盘,从不读内容。它也没有发布这一步——CAS 的
	// 发布路径(FinalizeUsageAtomic)只去掉了 F_FULLFSYNC,仍留一次普通 fsync 保证
	// rename 的先后,快照不需要。放弃的只有「构建时报告回写错误」,对派生缓存可以接受。
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return builtBlobSnapshot{}, fmt.Errorf("rewind verified usage snapshot: %w", err)
	}
	info, err := file.Stat()
	if err != nil {
		return builtBlobSnapshot{}, err
	}
	keep = true
	return builtBlobSnapshot{file: file, relative: relative, source: sourceIdentity,
		raw: identityFromInfo(info), size: info.Size()}, nil
}

func hashCompressedSource(ctx context.Context, source *os.File, before os.FileInfo) (blobFileIdentity, error) {
	digest := sha256.New()
	written, copyErr := io.Copy(digest, contextReader{ctx: ctx, reader: source})
	if copyErr != nil {
		return blobFileIdentity{}, fmt.Errorf("hash compressed usage blob: %w", copyErr)
	}
	if written != before.Size() {
		return blobFileIdentity{}, fmt.Errorf("compressed usage blob size changed")
	}
	if _, err := source.Seek(0, io.SeekStart); err != nil {
		return blobFileIdentity{}, fmt.Errorf("rewind compressed usage blob: %w", err)
	}
	after, statErr := source.Stat()
	if err := verifyBlobFile(identityFromInfo(before), after, statErr); err != nil {
		return blobFileIdentity{}, fmt.Errorf("compressed usage blob changed while hashing: %w", err)
	}
	identity := identityFromInfo(after)
	copy(identity.compressedHash[:], digest.Sum(nil))
	return identity, nil
}

func identityFromInfo(info os.FileInfo) blobFileIdentity {
	if info == nil {
		return blobFileIdentity{}
	}
	return blobFileIdentity{info: info, size: info.Size(), modified: info.ModTime()}
}

func sameBlobFile(identity blobFileIdentity, current os.FileInfo) bool {
	return identity.info != nil && current != nil && identity.size == current.Size() &&
		identity.modified.Equal(current.ModTime()) && os.SameFile(identity.info, current)
}

func verifyBlobFile(identity blobFileIdentity, current os.FileInfo, statErr error) error {
	if statErr != nil {
		return statErr
	}
	if !sameBlobFile(identity, current) {
		return fmt.Errorf("file identity mismatch")
	}
	return nil
}
