package client

import (
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"slices"
	"strings"
	"time"

	serverconfig "cursor/internal/backend/server/config"
	"cursor/internal/logger"
)

// 导出包格式独立于 config.yaml 演进:只放渠道与模型,不含任何凭据,
// 也不含监听地址、客户端绑定、lastAgentModelHash、日志开关这类本机设置。
const (
	configExportKind          = "vibeone-config"
	configExportSchemaVersion = 1
	// configExportFileMode 与 config.yaml 一致:导出包虽不含凭据,渠道地址与名称仍属个人信息。
	configExportFileMode   = os.FileMode(0o600)
	configExportDateLayout = "20060102"
)

type configExportBundle struct {
	Kind          string                        `json:"kind"`
	SchemaVersion int                           `json:"schemaVersion"`
	Providers     []serverconfig.ProviderConfig `json:"providers"`
}

// ExportConfig 弹系统保存框,把当前渠道与模型导出成不含凭据的 JSON(0600)。
// 返回写入的路径;用户取消时返回空串且不写任何文件。
func (s *ProxyService) ExportConfig() (string, error) {
	cfg, err := s.LoadUserConfig()
	if err != nil {
		return "", err
	}
	data, err := marshalConfigExport(cfg)
	if err != nil {
		return "", err
	}
	filename := fmt.Sprintf("%s-%s.json", configExportKind, time.Now().Format(configExportDateLayout))
	path, err := promptSavePath(saveDialogRequest{Filename: filename})
	if err != nil {
		return "", fmt.Errorf("打开保存对话框失败: %w", err)
	}
	if strings.TrimSpace(path) == "" {
		return "", nil
	}
	if err := writeOwnerOnlyFile(path, data); err != nil {
		return "", fmt.Errorf("写入导出文件失败: %w", err)
	}
	logger.Infof("配置已导出 providers=%d", len(cfg.Providers))
	return path, nil
}

func marshalConfigExport(cfg serverconfig.Config) ([]byte, error) {
	providers := make([]serverconfig.ProviderConfig, 0, len(cfg.Providers))
	for _, provider := range cfg.Providers {
		providers = append(providers, portableProvider(provider))
	}
	data, err := json.MarshalIndent(configExportBundle{
		Kind:          configExportKind,
		SchemaVersion: configExportSchemaVersion,
		Providers:     providers,
	}, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("序列化导出配置失败: %w", err)
	}
	return append(data, '\n'), nil
}

// portableProvider 剥掉渠道里所有可能是凭据的部分:API Key、请求头取值、URL 里的账号密码、查询参数与片段。
// 渠道 ID 保留,日后导入时客户端绑定才对得上。
func portableProvider(provider serverconfig.ProviderConfig) serverconfig.ProviderConfig {
	next := provider
	next.APIKey = ""
	next.BaseURL = stripURLCredentials(provider.BaseURL)
	next.ModelsURL = stripURLCredentials(provider.ModelsURL)
	next.CustomHeadersJSON = blankHeaderValues(provider.CustomHeadersJSON)
	next.Models = slices.Clone(provider.Models)
	return next
}

// stripURLCredentials 去掉 URL 的账号密码、查询参数与片段;解析不了时整段清空。
func stripURLCredentials(raw string) string {
	if strings.TrimSpace(raw) == "" {
		return ""
	}
	parsed, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	parsed.User = nil
	parsed.RawQuery = ""
	parsed.ForceQuery = false
	parsed.Fragment = ""
	parsed.RawFragment = ""
	return strings.TrimRight(parsed.String(), "/")
}

// blankHeaderValues 保留请求头名称、清空取值;不是 {名称: 字符串} 形态时整段清空。
func blankHeaderValues(raw string) string {
	text := strings.TrimSpace(raw)
	if text == "" {
		return ""
	}
	var headers map[string]string
	if err := json.Unmarshal([]byte(text), &headers); err != nil {
		return ""
	}
	for name := range headers {
		headers[name] = ""
	}
	data, err := json.Marshal(headers)
	if err != nil {
		return ""
	}
	return string(data)
}

// writeOwnerOnlyFile 写文件并确保权限为 0600:覆盖已有文件时 OpenFile 不会改动原权限,要显式收紧。
func writeOwnerOnlyFile(path string, data []byte) error {
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, configExportFileMode)
	if err != nil {
		return err
	}
	if err := file.Chmod(configExportFileMode); err != nil {
		_ = file.Close()
		return err
	}
	if _, err := file.Write(data); err != nil {
		_ = file.Close()
		return err
	}
	return file.Close()
}
