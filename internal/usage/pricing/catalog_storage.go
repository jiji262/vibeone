package pricing

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"cursor/internal/appdata"
)

const secureCatalogRelative = "price-catalog.json"
const secureCatalogTempDir = "tmp"

type catalogStorage interface {
	Read(limit int64) ([]byte, bool, error)
	Install(ctx context.Context, candidate catalogCandidate) (bool, error)
	// open 打开已安装表供 fstat 与读取;不存在时返回 (nil, false, nil)。调用方负责关闭。
	open() (*os.File, bool, error)
}

type secureCatalogStorage struct{}
type plainCatalogStorage struct{ path string }

func newCatalogStorage(path string, allowPlain bool) (catalogStorage, error) {
	if filepath.Clean(path) == filepath.Clean(appdata.UsagePriceCatalogPath()) {
		return secureCatalogStorage{}, nil
	}
	if allowPlain {
		return plainCatalogStorage{path: path}, nil
	}
	return nil, fmt.Errorf("catalog path must use appdata UsagePriceCatalogPath")
}

func (secureCatalogStorage) open() (*os.File, bool, error) {
	file, err := appdata.SecureOpenFile(secureCatalogRelative, os.O_RDONLY, appdata.UsageFileMode())
	if os.IsNotExist(err) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("securely open installed price catalog: %w", err)
	}
	return file, true, nil
}

func (storage secureCatalogStorage) Read(limit int64) ([]byte, bool, error) {
	file, exists, err := storage.open()
	if err != nil || !exists {
		return nil, exists, err
	}
	payload, err := readLimitedFile(file, limit)
	return payload, true, err
}

// ReadInstalledCatalog 读已安装的精选表(appdata.UsagePriceCatalogPath),文件不存在时 exists 为 false。
// 与 CurrentCatalog 不同,它不回退、不比版本:旧版本构建只要这个文件存在就拿它校验设置里的别名,
// 兼容判定要的正是这个文件本身。
func ReadInstalledCatalog() (catalog Catalog, exists bool, err error) {
	payload, exists, err := secureCatalogStorage{}.Read(maxCatalogBytes)
	if err != nil || !exists {
		return Catalog{}, exists, err
	}
	catalog, err = ParseCatalog(payload)
	return catalog, true, err
}

func (secureCatalogStorage) publish(payload []byte, replace bool) error {
	file, temporary, err := appdata.SecureCreateTemp(secureCatalogTempDir, "price-catalog")
	if err != nil {
		return fmt.Errorf("securely create price catalog temp: %w", err)
	}
	defer appdata.SecureRemove(temporary)
	if err := writeAndSync(file, payload); err != nil {
		return err
	}
	publish := appdata.PublishUsageAtomicNoReplace
	if replace {
		publish = appdata.FinalizeUsageAtomic
	}
	if err := publish(temporary, secureCatalogRelative); err != nil {
		return fmt.Errorf("securely install price catalog: %w", err)
	}
	return nil
}

func (storage plainCatalogStorage) open() (*os.File, bool, error) {
	file, err := os.Open(storage.path)
	if os.IsNotExist(err) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("open installed price catalog: %w", err)
	}
	return file, true, nil
}

func (storage plainCatalogStorage) Read(limit int64) ([]byte, bool, error) {
	file, exists, err := storage.open()
	if err != nil || !exists {
		return nil, exists, err
	}
	payload, err := readLimitedFile(file, limit)
	return payload, true, err
}

func (storage plainCatalogStorage) publish(payload []byte, replace bool) error {
	if replace {
		return writeCatalogAtomic(storage.path, payload)
	}
	return writeCatalogAtomicNoReplace(storage.path, payload)
}

func readLimitedFile(file *os.File, limit int64) ([]byte, error) {
	defer file.Close()
	payload, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err != nil {
		return nil, fmt.Errorf("read installed price catalog: %w", err)
	}
	if int64(len(payload)) > limit {
		return nil, fmt.Errorf("installed price catalog exceeds %d bytes", limit)
	}
	return payload, nil
}
