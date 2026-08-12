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

func (m *Manager) fetchUpdateInfo(ctx context.Context) (*UpdateInfo, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, buildinfo.UpdateBaseURL+"update.json", nil)
	if err != nil {
		return nil, err
	}

	resp, err := m.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("update manifest request failed: %s", resp.Status)
	}

	var data manifest
	if err := json.NewDecoder(resp.Body).Decode(&data); err != nil {
		return nil, err
	}

	if compareVersions(data.Version, buildinfo.CurrentVersion()) <= 0 {
		return nil, nil
	}

	platformKey, err := currentPlatformKey()
	if err != nil {
		return nil, err
	}

	asset, ok := data.Platforms[platformKey]
	if !ok {
		return nil, errNoSupportedAsset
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

func (m *Manager) downloadUpdate(ctx context.Context, info *UpdateInfo) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, info.Asset.URL, nil)
	if err != nil {
		return "", err
	}

	resp, err := m.client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("download request failed: %s", resp.Status)
	}

	tempFile, err := os.CreateTemp("", "cursorhub-update-*"+archiveSuffix(info.Asset.URL))
	if err != nil {
		return "", err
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
	m.emitProgress(info, 0, total)
	if _, err := io.Copy(io.MultiWriter(tempFile, hasher, progress), resp.Body); err != nil {
		_ = os.Remove(tempFile.Name())
		return "", err
	}
	m.emitProgress(info, total, total)

	expectedChecksum := strings.TrimSpace(strings.TrimPrefix(info.Asset.Checksum, "sha256:"))
	actualChecksum := hex.EncodeToString(hasher.Sum(nil))
	if expectedChecksum != "" && !strings.EqualFold(expectedChecksum, actualChecksum) {
		_ = os.Remove(tempFile.Name())
		return "", fmt.Errorf("checksum mismatch: expected %s got %s", expectedChecksum, actualChecksum)
	}

	logger.Infof("更新包下载完成：version=%s path=%s", info.Version, tempFile.Name())
	return tempFile.Name(), nil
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
	if w.onProgress != nil && time.Since(w.lastEmit) >= 120*time.Millisecond {
		w.lastEmit = time.Now()
		w.onProgress(w.downloaded)
	}
	return n, nil
}
