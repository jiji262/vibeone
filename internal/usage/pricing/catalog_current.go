package pricing

import (
	"context"
	"fmt"
	"os"
	"sync"

	"cursor/internal/logger"
)

// parsedEmbeddedCatalog 只解析一次内置表。结果在包内共享,对外一律经 cloneCatalog 返回副本。
var parsedEmbeddedCatalog = sync.OnceValues(LoadEmbedded)

// installedCatalogWarning 记住上一次写进 app.log 的已安装表问题。CurrentCatalog 每批摄入、
// 每次查询都会调用,同一原因只记一次,换了原因再记。
type installedCatalogWarning struct {
	mu   sync.Mutex
	last string
}

func (warning *installedCatalogWarning) report(err error) bool {
	message := err.Error()
	warning.mu.Lock()
	defer warning.mu.Unlock()
	if message == warning.last {
		return false
	}
	warning.last = message
	logger.Errorf("已安装的用量价格表不可用,改用应用内置价格表: %v", err)
	return true
}

// currentCatalogKey 是 CurrentCatalog 缓存的指纹:内置表版本,加上已安装文件是否存在、大小与修改时间。
type currentCatalogKey struct {
	embeddedVersion string
	installed       bool
	size            int64
	modTimeNanos    int64
}

// currentCatalogCache 记住上一次选出的价格表。指纹不变就不重读、不重解析;安装新表时作废(代数加一)。
type currentCatalogCache struct {
	mu         sync.Mutex
	generation uint64
	valid      bool
	key        currentCatalogKey
	catalog    Catalog
}

// lookup 命中时返回副本;同时返回当前代数,供 store 判断期间有没有被作废。
func (cache *currentCatalogCache) lookup(key currentCatalogKey) (Catalog, uint64, bool) {
	cache.mu.Lock()
	defer cache.mu.Unlock()
	if !cache.valid || cache.key != key {
		return Catalog{}, cache.generation, false
	}
	return cloneCatalog(cache.catalog), cache.generation, true
}

// store 只在 lookup 之后没有被作废时写入:读到一半被作废的旧内容不能再进缓存。
func (cache *currentCatalogCache) store(key currentCatalogKey, catalog Catalog, generation uint64) {
	cache.mu.Lock()
	defer cache.mu.Unlock()
	if generation != cache.generation {
		return
	}
	cache.valid, cache.key, cache.catalog = true, key, cloneCatalog(catalog)
}

func (cache *currentCatalogCache) invalidate() {
	cache.mu.Lock()
	defer cache.mu.Unlock()
	cache.generation++
	cache.valid, cache.catalog = false, Catalog{}
}

// CurrentCatalog 在已安装表与应用内置表之间取版本较新者(版本号是 YYYY-MM-DD,按字符串比较即按日期比较)。
// 版本相同取内置表。已安装表读不出、超出上限或解析失败时回退内置表并记 app.log,不让全部定价失败。
// 按 (内置表版本, 已安装文件大小, 修改时间) 缓存,指纹不变不重读;每次返回独立副本。
func (updater *Updater) CurrentCatalog(ctx context.Context) (Catalog, error) {
	if err := ctx.Err(); err != nil {
		return Catalog{}, err
	}
	embedded, err := parsedEmbeddedCatalog()
	if err != nil {
		return Catalog{}, fmt.Errorf("parse embedded price catalog: %w", err)
	}
	file, key := updater.openInstalledCatalog(embedded.Version)
	cached, generation, hit := updater.catalogCache.lookup(key)
	if hit {
		closeInstalledCatalog(file)
		return cached, nil
	}
	chosen := embedded
	if installed, ok := updater.readInstalledCatalog(file); ok && installed.Version > embedded.Version {
		chosen = installed
	}
	if err := ctx.Err(); err != nil {
		return Catalog{}, err
	}
	updater.catalogCache.store(key, chosen, generation)
	return cloneCatalog(chosen), nil
}

// openInstalledCatalog 打开已安装表并用句柄 fstat 取指纹;没有可用文件时 file 为 nil,
// 指纹的 installed 为 false。
func (updater *Updater) openInstalledCatalog(embeddedVersion string) (*os.File, currentCatalogKey) {
	key := currentCatalogKey{embeddedVersion: embeddedVersion}
	file, exists, err := updater.storage.open()
	if err != nil {
		updater.installedWarning.report(err)
		return nil, key
	}
	if !exists {
		return nil, key
	}
	info, err := file.Stat()
	if err != nil {
		closeInstalledCatalog(file)
		updater.installedWarning.report(fmt.Errorf("stat installed price catalog: %w", err))
		return nil, key
	}
	key.installed, key.size, key.modTimeNanos = true, info.Size(), info.ModTime().UnixNano()
	return file, key
}

// readInstalledCatalog 读完即关闭 file;file 为 nil 表示没有可用的已安装表。
func (updater *Updater) readInstalledCatalog(file *os.File) (Catalog, bool) {
	if file == nil {
		return Catalog{}, false
	}
	payload, err := readLimitedFile(file, maxCatalogBytes)
	if err != nil {
		updater.installedWarning.report(err)
		return Catalog{}, false
	}
	catalog, err := ParseCatalog(payload)
	if err != nil {
		updater.installedWarning.report(fmt.Errorf("parse installed price catalog: %w", err))
		return Catalog{}, false
	}
	return catalog, true
}

func closeInstalledCatalog(file *os.File) {
	if file != nil {
		_ = file.Close()
	}
}

// cloneCatalog 深拷贝条目,调用方改返回值不会影响缓存。
func cloneCatalog(catalog Catalog) Catalog {
	entries := make([]Entry, len(catalog.Entries))
	for index, entry := range catalog.Entries {
		entries[index] = cloneEntry(entry)
	}
	return Catalog{Version: catalog.Version, Entries: entries}
}
