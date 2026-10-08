package updater

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
)

// 更新失败原因的闭集：随事件以 errorCode 发给前端，前端据此显示可读原因；
// 原始错误串照旧放在 error 字段作详情。认不出的失败不带 errorCode。
const (
	codeManifestUnreachable   = "manifest_unreachable"
	codeManifestNotFound      = "manifest_not_found"
	codeManifestInvalid       = "manifest_invalid"
	codeNoPlatformAsset       = "no_platform_asset"
	codeChecksumMissing       = "checksum_missing"
	codeChecksumMismatch      = "checksum_mismatch"
	codeDownloadStalled       = "download_stalled"
	codeDownloadFailed        = "download_failed"
	codeDiskWriteFailed       = "disk_write_failed"
	codeInstallSpawnFailed    = "install_spawn_failed"
	codePreviousInstallFailed = "previous_install_failed"
)

// 分类哨兵；errNoSupportedAsset 与 errAssetChecksumMissing 见 manager.go。
var (
	errManifestUnreachable = errors.New("update manifest unreachable")
	errManifestNotFound    = errors.New("update manifest not found")
	errManifestInvalid     = errors.New("update manifest invalid")
	errChecksumMismatch    = errors.New("update archive checksum mismatch")
	errDownloadStalled     = errors.New("update download stalled")
	errDownloadFailed      = errors.New("update download failed")
	errDiskWriteFailed     = errors.New("update archive write failed")
	errInstallSpawnFailed  = errors.New("update installer spawn failed")
)

// errorCodes 按顺序匹配，先命中先得：停滞的读失败可能同时包着磁盘错误。
var errorCodes = []struct {
	kind error
	code string
}{
	{errManifestNotFound, codeManifestNotFound},
	{errManifestUnreachable, codeManifestUnreachable},
	{errManifestInvalid, codeManifestInvalid},
	{errNoSupportedAsset, codeNoPlatformAsset},
	{errAssetChecksumMissing, codeChecksumMissing},
	{errChecksumMismatch, codeChecksumMismatch},
	{errDownloadStalled, codeDownloadStalled},
	{errDiskWriteFailed, codeDiskWriteFailed},
	{errDownloadFailed, codeDownloadFailed},
	{errInstallSpawnFailed, codeInstallSpawnFailed},
}

// classifiedError 给原始错误挂上分类哨兵；Error() 原样返回原始串，日志与界面详情逐字不变。
type classifiedError struct {
	kind  error
	cause error
}

func (e *classifiedError) Error() string   { return e.cause.Error() }
func (e *classifiedError) Unwrap() []error { return []error{e.kind, e.cause} }

func classify(kind, cause error) error {
	if cause == nil {
		return nil
	}
	return &classifiedError{kind: kind, cause: cause}
}

func errorCode(err error) string {
	if err == nil {
		return ""
	}
	for _, entry := range errorCodes {
		if errors.Is(err, entry.kind) {
			return entry.code
		}
	}
	return ""
}

// manifestStatusError 把 404（仓库未公开或还没有发布）与其他取不到清单的情况分开。
func manifestStatusError(resp *http.Response) error {
	err := fmt.Errorf("update manifest request failed: %s", resp.Status)
	if resp.StatusCode == http.StatusNotFound {
		return classify(errManifestNotFound, err)
	}
	return classify(errManifestUnreachable, err)
}

// manifestDecodeError 区分「读 body 时网络断了/超时」与「内容本身不是合法清单」。
func manifestDecodeError(err error) error {
	var netErr net.Error
	if errors.As(err, &netErr) || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		return classify(errManifestUnreachable, err)
	}
	return classify(errManifestInvalid, err)
}

// downloadFailure 给下载阶段没有更具体分类的失败兜底成 download_failed。
func downloadFailure(err error) error {
	if errorCode(err) != "" {
		return err
	}
	return classify(errDownloadFailed, err)
}
