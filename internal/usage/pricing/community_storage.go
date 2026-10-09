package pricing

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"

	"cursor/internal/appdata"
	"cursor/internal/filelock"
)

const communityTempPattern = "community-prices"

// communityStorage 经 appdata 安全原语读写 usage 根下的社区价格表、元数据与锁。
type communityStorage struct{}

// readPayload 的上限与下载上限、解析上限是同一个常量 MaxCommunityTableBytes。
func (communityStorage) readPayload() ([]byte, bool, error) {
	return readCommunityFile(appdata.UsageCommunityPricePath(), MaxCommunityTableBytes)
}

// readMeta 在元数据缺失时返回零值;内容非法时返回错误,调用方按「没有好副本」处理。
func (communityStorage) readMeta() (communityMeta, error) {
	payload, exists, err := readCommunityFile(appdata.UsageCommunityPriceMetaPath(), maxCommunityMetaBytes)
	if err != nil || !exists {
		return communityMeta{}, err
	}
	return decodeCommunityMeta(payload)
}

func (communityStorage) writePayload(payload []byte) error {
	return publishCommunityFile(appdata.UsageCommunityPricePath(), payload)
}

func (communityStorage) writeMeta(meta communityMeta) error {
	payload, err := json.Marshal(meta)
	if err != nil {
		return fmt.Errorf("encode community price meta: %w", err)
	}
	return publishCommunityFile(appdata.UsageCommunityPriceMetaPath(), payload)
}

func (communityStorage) payloadExists() bool {
	relative, err := catalogUsageRelative(appdata.UsageCommunityPricePath())
	if err != nil {
		return false
	}
	file, err := appdata.SecureOpenFile(relative, os.O_RDONLY, appdata.UsageFileMode())
	if err != nil {
		return false
	}
	return file.Close() == nil
}

func (communityStorage) lock(ctx context.Context) (*filelock.Lock, error) {
	relative, err := catalogUsageRelative(appdata.UsageCommunityPriceLockPath())
	if err != nil {
		return nil, err
	}
	file, err := openSecureCatalogLock(ctx, relative)
	if err != nil {
		return nil, fmt.Errorf("securely open community price lock: %w", err)
	}
	return acquireCatalogFileLock(ctx, file)
}

func readCommunityFile(path string, limit int64) ([]byte, bool, error) {
	relative, err := catalogUsageRelative(path)
	if err != nil {
		return nil, false, err
	}
	file, err := appdata.SecureOpenFile(relative, os.O_RDONLY, appdata.UsageFileMode())
	if errors.Is(err, os.ErrNotExist) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("securely open %s: %w", relative, err)
	}
	payload, err := readLimitedFile(file, limit)
	return payload, true, err
}

// publishCommunityFile 先写 usage/tmp 下的临时文件并落盘,再原子替换目标。
func publishCommunityFile(path string, payload []byte) error {
	relative, err := catalogUsageRelative(path)
	if err != nil {
		return err
	}
	if err := appdata.EnsureUsageSubdir(secureCatalogTempDir); err != nil {
		return fmt.Errorf("prepare community price temp: %w", err)
	}
	file, temporary, err := appdata.SecureCreateTemp(secureCatalogTempDir, communityTempPattern)
	if err != nil {
		return fmt.Errorf("securely create community price temp: %w", err)
	}
	defer appdata.SecureRemove(temporary)
	if err := writeAndSync(file, payload); err != nil {
		return err
	}
	if err := appdata.FinalizeUsageAtomic(temporary, relative); err != nil {
		return fmt.Errorf("securely install %s: %w", relative, err)
	}
	return nil
}
