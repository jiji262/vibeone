package client

import (
	"context"
	"errors"
	"strings"
	"time"

	"cursor/internal/license"
	"cursor/internal/logger"

	"github.com/pkg/browser"
)

// licenseRPCTimeout 是单次激活相关请求的超时。
const licenseRPCTimeout = 20 * time.Second

// LicenseStatus 是暴露给界面的授权状态。
type LicenseStatus = license.Status

// LicenseDeviceInfo 描述一台已绑定设备。
type LicenseDeviceInfo = license.DeviceInfo

// LicenseActivateRequest 是激活请求。
type LicenseActivateRequest struct {
	// Code 是用户输入的激活码，允许带连字符、大小写不敏感。
	Code string `json:"code"`
}

// LicenseReleaseRequest 是设备解绑请求，用于设备数超限时腾出名额。
type LicenseReleaseRequest struct {
	// Code 是激活码，服务端以它作为解绑鉴权。
	Code string `json:"code"`
	// DeviceID 是待解绑的设备标识。
	DeviceID string `json:"deviceId"`
}

// LicenseActivateResult 是激活结果；设备数超限时 Devices 非空。
type LicenseActivateResult struct {
	// Status 是激活后的授权状态。
	Status LicenseStatus `json:"status"`
	// Devices 是已绑定设备列表，仅在设备数超限时返回。
	Devices []LicenseDeviceInfo `json:"devices"`
	// Error 是失败原因，成功时为空。
	Error string `json:"error"`
	// DeviceLimitReached 表示需要用户先解绑设备再重试。
	DeviceLimitReached bool `json:"deviceLimitReached"`
}

// OpenLicenseRenewalPage 在系统浏览器中打开续期引导页。
func (s *ProxyService) OpenLicenseRenewalPage() error {
	url := license.RenewalURL()
	if strings.TrimSpace(url) == "" {
		return errors.New("续期页地址未配置")
	}
	if err := browser.OpenURL(url); err != nil {
		logger.Errorf("open renewal page failed: %v", err)
		return err
	}
	return nil
}

// GetLicenseStatus 返回当前授权状态。
func (s *ProxyService) GetLicenseStatus() (LicenseStatus, error) {
	if s.license == nil {
		return LicenseStatus{}, errors.New("授权模块未初始化")
	}
	return s.license.Status(), nil
}

// ActivateLicense 用激活码激活本机。
func (s *ProxyService) ActivateLicense(req LicenseActivateRequest) (LicenseActivateResult, error) {
	if s.license == nil {
		return LicenseActivateResult{Devices: []LicenseDeviceInfo{}}, errors.New("授权模块未初始化")
	}
	ctx, cancel := context.WithTimeout(context.Background(), licenseRPCTimeout)
	defer cancel()

	result, err := s.license.Activate(ctx, req.Code)
	output := LicenseActivateResult{Status: result.Status, Devices: result.Devices}
	if output.Devices == nil {
		output.Devices = []LicenseDeviceInfo{}
	}
	if err != nil {
		output.Error = err.Error()
		var apiErr *license.APIError
		if errors.As(err, &apiErr) && apiErr.Code == "device_limit_reached" {
			output.DeviceLimitReached = true
		}
		// 激活失败属于可预期的用户态结果，通过 Error 字段回传而不是抛错，
		// 这样前端能一次拿到设备列表并直接渲染解绑界面。
		return output, nil
	}
	s.emitState()
	return output, nil
}

// RefreshLicense 主动发起一次联网校验，用于短 token 过期后的恢复。
func (s *ProxyService) RefreshLicense() (LicenseStatus, error) {
	if s.license == nil {
		return LicenseStatus{}, errors.New("授权模块未初始化")
	}
	ctx, cancel := context.WithTimeout(context.Background(), licenseRPCTimeout)
	defer cancel()

	status, err := s.license.Heartbeat(ctx)
	if err != nil {
		return status, err
	}
	s.emitState()
	return status, nil
}

// DeactivateLicense 解绑本机并清空本地凭据。
func (s *ProxyService) DeactivateLicense() (LicenseStatus, error) {
	if s.license == nil {
		return LicenseStatus{}, errors.New("授权模块未初始化")
	}
	ctx, cancel := context.WithTimeout(context.Background(), licenseRPCTimeout)
	defer cancel()

	// Deactivate 无论服务端是否成功都会清空本地凭据（用户意图就是释放本机），
	// 因此这里不把服务端错误当成失败往上抛——否则界面会显示「解绑失败」
	// 却停在主控台，而本地其实已经解绑，状态与提示相反。
	status, err := s.license.Deactivate(ctx)
	if err != nil {
		logger.Errorf("deactivate remote call failed (local credentials cleared anyway): %v", err)
	}
	if _, stopErr := s.StopProxy(); stopErr != nil {
		logger.Errorf("stop proxy after deactivate failed: %v", stopErr)
	}
	return status, nil
}

// ReleaseLicenseDevice 解绑指定设备，用于设备数超限时腾出名额。
func (s *ProxyService) ReleaseLicenseDevice(req LicenseReleaseRequest) (LicenseStatus, error) {
	if s.license == nil {
		return LicenseStatus{}, errors.New("授权模块未初始化")
	}
	ctx, cancel := context.WithTimeout(context.Background(), licenseRPCTimeout)
	defer cancel()

	if err := s.license.ReleaseDevice(ctx, req.Code, req.DeviceID); err != nil {
		return s.license.Status(), err
	}
	return s.license.Status(), nil
}
