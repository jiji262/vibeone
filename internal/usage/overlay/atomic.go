package overlay

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"cursor/internal/appdata"
)

func AtomicWrite(path string, data []byte) error {
	if relative, inside := usageRelative(path); inside {
		return atomicWriteUsage(relative, data)
	}
	return atomicWriteConfig(path, data)
}

func atomicWriteUsage(relative string, data []byte) error {
	return atomicWriteUsageVerified(relative, data, nil)
}

func atomicWriteUsageVerified(relative string, data []byte, verify func() error) error {
	directory := filepath.Dir(relative)
	temporary, temporaryRelative, err := appdata.SecureCreateTemp(directory, ".vibeone-overlay")
	if err != nil {
		return fmt.Errorf("create secure overlay temporary file: %w", err)
	}
	defer func() { _ = appdata.SecureRemove(temporaryRelative) }()
	if err := writeAndSync(temporary, data); err != nil {
		return err
	}
	if verify != nil {
		if err := verify(); err != nil {
			return err
		}
	}
	if err := appdata.FinalizeUsageAtomic(temporaryRelative, relative); err != nil {
		return fmt.Errorf("replace secure overlay file: %w", err)
	}
	return nil
}

func replaceOptionalVerified(request snapshotReplaceRequest) error {
	return replaceSnapshotAtomic(request)
}

const casClaimPrefix = ".vibeone-overlay-claim-"

func casClaimName(name string) string {
	return casClaimPrefix + casClaimDigest(name)
}

func casClaimDigest(name string) string {
	digest := sha256.Sum256([]byte(name))
	return hex.EncodeToString(digest[:8])
}

func writeAndSync(file *os.File, data []byte) error {
	if _, err := file.Write(data); err != nil {
		file.Close()
		return err
	}
	if err := file.Sync(); err != nil {
		file.Close()
		return err
	}
	return file.Close()
}

func readOptional(path string) ([]byte, bool, error) {
	return readOptionalContext(context.Background(), path, overlayTransactionReadLimit)
}

func readOptionalContext(ctx context.Context, path string, limit int64) ([]byte, bool, error) {
	if ctx == nil {
		return nil, false, fmt.Errorf("overlay read context is required")
	}
	if path == "" {
		return nil, false, fmt.Errorf("overlay path is empty")
	}
	if err := ctx.Err(); err != nil {
		return nil, false, err
	}
	file, err := openOverlayFile(path)
	if os.IsNotExist(err) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return nil, false, err
	}
	data, err := readOverlayBounded(ctx, file, overlayReadBounds{size: info.Size(), limit: limit})
	return data, err == nil, err
}

type overlayReadBounds struct {
	size  int64
	limit int64
}

func readOverlayBounded(ctx context.Context, reader io.Reader, bounds overlayReadBounds) ([]byte, error) {
	if bounds.limit < 0 || bounds.size > bounds.limit {
		return nil, fmt.Errorf("overlay file size %d exceeds limit %d", bounds.size, bounds.limit)
	}
	var buffer bytes.Buffer
	buffer.Grow(int(min(bounds.size+1, bounds.limit+1)))
	limited := io.LimitReader(contextReader{ctx: ctx, reader: reader}, bounds.limit+1)
	_, err := io.Copy(&buffer, limited)
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if int64(buffer.Len()) > bounds.limit {
		return nil, fmt.Errorf("overlay file exceeds limit %d", bounds.limit)
	}
	return buffer.Bytes(), nil
}

type contextReader struct {
	ctx    context.Context
	reader io.Reader
}

func (reader contextReader) Read(data []byte) (int, error) {
	if err := reader.ctx.Err(); err != nil {
		return 0, err
	}
	return reader.reader.Read(data)
}

func openOverlayFile(path string) (*os.File, error) {
	if relative, inside := usageRelative(path); inside {
		return appdata.SecureOpenFile(relative, os.O_RDONLY, appdata.UsageFileMode())
	}
	return openRegularNoFollow(path)
}

func removeOptional(path string) error {
	var err error
	if relative, inside := usageRelative(path); inside {
		err = appdata.SecureRemove(relative)
	} else {
		err = removeRegularNoFollow(path)
	}
	if os.IsNotExist(err) {
		return nil
	}
	return err
}

func usageRelative(path string) (string, bool) {
	root, err := filepath.Abs(appdata.UsageDataRootPath())
	if err != nil {
		return "", false
	}
	absolute, err := filepath.Abs(path)
	if err != nil {
		return "", false
	}
	relative, err := filepath.Rel(filepath.Clean(root), filepath.Clean(absolute))
	if err != nil || relative == "." || relative == ".." || filepath.IsAbs(relative) || strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
		return "", false
	}
	return relative, true
}
