package bridge

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"cursor/internal/usage"
)

// SaveDialogFunc 弹系统保存框并阻塞到用户关闭,返回选中路径;取消时返回空串。
type SaveDialogFunc func(filename string) (string, error)

const (
	usageExportFileMode        = os.FileMode(0o600)
	usageExportTempPattern     = ".vibeone-usage-export-*.tmp"
	usageExportFallbackName    = "vibeone-usage-export"
	usageArtifactDigestPrefix  = "sha256:"
	usageArtifactIDPatternText = `^sha256:[0-9a-f]{64}$`
)

var (
	usageArtifactIDPattern    = regexp.MustCompile(usageArtifactIDPatternText)
	errUsageExportInvalidID   = errors.New("导出文件标识无效")
	errUsageExportPageOrder   = errors.New("导出内容分页不连续")
	errUsageExportNoProgress  = errors.New("导出内容读取没有进展")
	errUsageExportMismatching = errors.New("导出内容与文件标识不符")
)

// SaveUsageExport 把 ExportUsage 生成的导出文件另存到用户在系统保存框里选的位置。
//
// 路径只来自 Go 侧的保存框,永远不从 webview 传入;用户取消时返回空串且不写任何文件。
// 保存框阻塞到用户关闭,不计入 bridge 预算;拿到路径后才在写入预算内逐页读取并落盘。
func (service *UsageService) SaveUsageExport(artifactID string) (string, error) {
	if !usageArtifactIDPattern.MatchString(artifactID) {
		return "", errUsageExportInvalidID
	}
	first, err := bridgeCall(service, service.queryTimeout, func(ctx context.Context) (usage.ArtifactContent, error) {
		return service.client.GetArtifact(ctx, usage.ArtifactQuery{ID: artifactID})
	})
	if err != nil {
		return "", fmt.Errorf("读取导出文件失败: %w", err)
	}
	path, err := service.saveDialog(usageExportFilename(first.Artifact))
	if err != nil {
		return "", fmt.Errorf("打开保存对话框失败: %w", err)
	}
	if strings.TrimSpace(path) == "" {
		return "", nil
	}
	_, err = bridgeCall(service, service.mutationTimeout, func(ctx context.Context) (struct{}, error) {
		return struct{}{}, service.writeUsageExport(ctx, artifactID, first, path)
	})
	if err != nil {
		return "", fmt.Errorf("写入导出文件失败: %w", err)
	}
	return path, nil
}

func usageExportFilename(artifact usage.Artifact) string {
	name := filepath.Base(strings.TrimSpace(artifact.Filename))
	if name == "." || name == string(filepath.Separator) || name == "" {
		return usageExportFallbackName
	}
	return name
}

// writeUsageExport 先写进目标目录下的临时文件(0600),内容校验通过才 rename 到目标路径;
// 任何失败都删掉临时文件,已有的同名文件保持原样。
func (service *UsageService) writeUsageExport(ctx context.Context, artifactID string, first usage.ArtifactContent, target string) error {
	temp, err := os.CreateTemp(filepath.Dir(target), usageExportTempPattern)
	if err != nil {
		return err
	}
	committed := false
	defer func() {
		if !committed {
			_ = temp.Close()
			_ = os.Remove(temp.Name())
		}
	}()
	if err := temp.Chmod(usageExportFileMode); err != nil {
		return err
	}
	if err := service.copyUsageExportPages(ctx, artifactID, first, temp); err != nil {
		return err
	}
	if err := temp.Sync(); err != nil {
		return err
	}
	if err := temp.Close(); err != nil {
		return err
	}
	if err := os.Rename(temp.Name(), target); err != nil {
		return err
	}
	committed = true
	return nil
}

// copyUsageExportPages 从首页开始按偏移逐页写出,最后核对总字节数与内容 sha256(即文件标识)。
func (service *UsageService) copyUsageExportPages(ctx context.Context, artifactID string, page usage.ArtifactContent, output io.Writer) error {
	digest := sha256.New()
	writer := io.MultiWriter(output, digest)
	var written int64
	for {
		if page.Offset != written {
			return errUsageExportPageOrder
		}
		if _, err := writer.Write(page.Content); err != nil {
			return err
		}
		written += int64(len(page.Content))
		if !page.Truncated {
			break
		}
		if len(page.Content) == 0 {
			return errUsageExportNoProgress
		}
		next, err := service.client.GetArtifact(ctx, usage.ArtifactQuery{ID: artifactID, Offset: written})
		if err != nil {
			return err
		}
		page = next
	}
	if written != page.TotalBytes || usageArtifactDigestPrefix+hex.EncodeToString(digest.Sum(nil)) != artifactID {
		return errUsageExportMismatching
	}
	return nil
}
