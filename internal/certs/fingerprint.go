package certs

import (
	"crypto/sha1"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"strings"
	"time"
)

// CASubjectCommonName 是新生成本机 CA 的 Subject CN。
// 存量 CA 可能保留旧名称，探测时还必须读取实际证书的 SubjectCommonName。
const CASubjectCommonName = "VibeOne Local Relay CA"

// SubjectCommonName 返回当前证书的实际 CN，不随产品名称变化而改写存量 CA。
func SubjectCommonName(certPEM []byte) (string, error) {
	block, _ := pem.Decode(certPEM)
	if block == nil {
		return "", errors.New("无法解析证书 PEM")
	}
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		return "", fmt.Errorf("解析证书失败: %w", err)
	}
	if cert.Subject.CommonName == "" {
		return "", errors.New("证书 Subject CN 为空")
	}
	return cert.Subject.CommonName, nil
}

// FingerprintSHA256 返回证书 DER（cert.Raw）的 SHA-256，大写、无分隔符。
//
// 注意与 internal/cursor/settings.go 里对 PEM 文本做的哈希区分：那个哈希的是文件内容，
// 换行/空白变化就会变，不能当证书身份。系统命令（security / certutil）另有 SHA-1 口径。
func FingerprintSHA256(certPEM []byte) (string, error) {
	block, _ := pem.Decode(certPEM)
	if block == nil {
		return "", errors.New("无法解析证书 PEM")
	}
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		return "", fmt.Errorf("解析证书失败: %w", err)
	}
	sum := sha256.Sum256(cert.Raw)
	return strings.ToUpper(hex.EncodeToString(sum[:])), nil
}

// FingerprintSHA1 返回证书 DER 的 SHA-1，大写无分隔。
// 系统命令（security / certutil）只认这个口径，展示一律用 FingerprintSHA256。
func FingerprintSHA1(certPEM []byte) (string, error) {
	block, _ := pem.Decode(certPEM)
	if block == nil {
		return "", errors.New("无法解析证书 PEM")
	}
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		return "", fmt.Errorf("解析证书失败: %w", err)
	}
	sum := sha1.Sum(cert.Raw)
	return strings.ToUpper(hex.EncodeToString(sum[:])), nil
}

// NotAfterRFC3339 返回证书有效期终点，解析失败时返回空串（展示用，不参与判定）。
func NotAfterRFC3339(certPEM []byte) string {
	block, _ := pem.Decode(certPEM)
	if block == nil {
		return ""
	}
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		return ""
	}
	return cert.NotAfter.Format(time.RFC3339)
}
