package updater

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"cursor/internal/buildinfo"
	"cursor/internal/logger"
)

// manifestURL 是变量而非常量，测试要用本地 httptest 服务替换它。
var manifestURL = buildinfo.UpdateBaseURL + "update.json"

func (m *Manager) fetchUpdateInfo(ctx context.Context) (*UpdateInfo, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, manifestURL, nil)
	if err != nil {
		return nil, err
	}

	resp, err := m.client.Do(req)
	if err != nil {
		return nil, classify(errManifestUnreachable, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, manifestStatusError(resp)
	}

	var data manifest
	if err := json.NewDecoder(resp.Body).Decode(&data); err != nil {
		return nil, manifestDecodeError(err)
	}

	if compareVersions(data.Version, buildinfo.CurrentVersion()) <= 0 {
		return nil, nil
	}

	platformKey, err := currentPlatformKey()
	if err != nil {
		return nil, classify(errNoSupportedAsset, err)
	}

	asset, ok := data.Platforms[platformKey]
	if !ok {
		return nil, errNoSupportedAsset
	}
	// 没有校验和的自动更新等于放任中间人替换安装包，只能失败关闭。
	if assetChecksum(asset) == "" {
		return nil, errAssetChecksumMissing
	}

	return &UpdateInfo{
		Version:      strings.TrimSpace(data.Version),
		ReleaseDate:  strings.TrimSpace(data.ReleaseDate),
		ReleaseNotes: strings.TrimSpace(data.ReleaseNotes),
		Mandatory:    data.Mandatory,
		PlatformKey:  platformKey,
		Asset:        asset,
	}, nil
}

func (m *Manager) downloadUpdate(parent context.Context, info *UpdateInfo) (string, error) {
	expectedChecksum := assetChecksum(info.Asset)
	if expectedChecksum == "" {
		return "", errAssetChecksumMissing
	}
	// 下载不设总时长上限：大包配慢网本来就该允许跑很久，只有"没有字节再流动"
	// 才是真故障。停顿计时器每写入一次就重置，死掉的连接照样会被掐断。
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	guard := newStallGuard(m.downloadStallTimeout(), cancel)
	defer guard.stop()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, info.Asset.URL, nil)
	if err != nil {
		return "", downloadFailure(err)
	}
	resp, err := m.downloadHTTPClient().Do(req)
	if err != nil {
		return "", downloadFailure(guard.wrap(err))
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", downloadFailure(fmt.Errorf("download request failed: %s", resp.Status))
	}

	tempPath, actualChecksum, err := m.streamArchive(info, resp, guard)
	if err != nil {
		return "", downloadFailure(err)
	}
	if !strings.EqualFold(expectedChecksum, actualChecksum) {
		_ = os.Remove(tempPath)
		return "", classify(errChecksumMismatch, fmt.Errorf("checksum mismatch: expected %s got %s", expectedChecksum, actualChecksum))
	}

	logger.Infof("更新包下载完成：version=%s path=%s", info.Version, tempPath)
	return tempPath, nil
}

// streamArchive 落盘并同时算 sha256，返回临时文件路径与实际校验和。
func (m *Manager) streamArchive(info *UpdateInfo, resp *http.Response, guard *stallGuard) (string, string, error) {
	tempFile, err := os.CreateTemp("", "vibeone-update-*"+archiveSuffix(info.Asset.URL))
	if err != nil {
		return "", "", classify(errDiskWriteFailed, err)
	}
	defer func() {
		_ = tempFile.Close()
	}()

	hasher := sha256.New()
	total := info.Asset.Size
	if resp.ContentLength > 0 {
		total = resp.ContentLength
	}
	progress := newProgressWriter(func(downloaded int64) {
		m.emitProgress(info, downloaded, total)
	})
	progress.onActivity = guard.keepAlive
	m.emitProgress(info, 0, total)
	if _, err := io.Copy(io.MultiWriter(archiveWriter{file: tempFile}, hasher, progress), resp.Body); err != nil {
		_ = os.Remove(tempFile.Name())
		return "", "", guard.wrap(err)
	}
	m.emitProgress(info, total, total)
	return tempFile.Name(), hex.EncodeToString(hasher.Sum(nil)), nil
}

// archiveWriter 把落盘失败（磁盘满、权限）标成磁盘错误，与网络读失败分开。
type archiveWriter struct{ file *os.File }

func (w archiveWriter) Write(p []byte) (int, error) {
	n, err := w.file.Write(p)
	return n, classify(errDiskWriteFailed, err)
}

func assetChecksum(asset manifestPlatform) string {
	return strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(asset.Checksum), "sha256:"))
}

func currentPlatformKey() (string, error) {
	switch runtime.GOOS {
	case "darwin":
		switch runtime.GOARCH {
		case "arm64":
			return "macos-arm64", nil
		case "amd64":
			return "macos-amd64", nil
		}
	case "windows":
		if runtime.GOARCH == "amd64" {
			return "windows-amd64", nil
		}
	case "linux":
		if runtime.GOARCH == "amd64" {
			return "linux-amd64", nil
		}
	}
	return "", fmt.Errorf("unsupported platform for updater: %s/%s", runtime.GOOS, runtime.GOARCH)
}

func archiveSuffix(downloadURL string) string {
	if strings.HasSuffix(downloadURL, ".tar.gz") {
		return ".tar.gz"
	}
	return filepath.Ext(downloadURL)
}

type progressWriter struct {
	onProgress func(downloaded int64)
	// onActivity 每次写入都会被调用（onProgress 有 120ms 节流，不能拿它当心跳）。
	onActivity func()
	downloaded int64
	lastEmit   time.Time
}

func newProgressWriter(onProgress func(downloaded int64)) *progressWriter {
	return &progressWriter{
		onProgress: onProgress,
		lastEmit:   time.Now(),
	}
}

func (w *progressWriter) Write(p []byte) (int, error) {
	n := len(p)
	w.downloaded += int64(n)
	if w.onActivity != nil {
		w.onActivity()
	}
	if w.onProgress != nil && time.Since(w.lastEmit) >= 120*time.Millisecond {
		w.lastEmit = time.Now()
		w.onProgress(w.downloaded)
	}
	return n, nil
}
