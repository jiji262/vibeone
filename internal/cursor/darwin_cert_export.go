//go:build darwin

package cursor

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const (
	pemCertBegin = "-----BEGIN CERTIFICATE-----"
	pemCertEnd   = "-----END CERTIFICATE-----"
)

// errCertNotInKeychain 是可判定的 sentinel：证书本来就不在登录钥匙串里。
//
// 这不是故障。证书不在，自然也没有信任设置可删，调用方跳过第一步即可。
var errCertNotInKeychain = errors.New("证书不在 macOS 登录钥匙串中")

// exportCertPEMByFingerprint 按 SHA-1 指纹把登录钥匙串里的证书导出成 PEM。
//
// 存在的理由：remove-trusted-cert 不支持 -Z（只有 delete-certificate 支持），
// 它要的是证书文件路径，所以删信任设置前必须先把证书捞出来落成文件。
//
// 刻意不用 -c <CN> 限定：legacy whistle CA 的 CN 与我们的不同，按 CN 导出会漏掉
// 它，而它正是必须清掉的那张。按指纹匹配与 CN 无关。
func exportCertPEMByFingerprint(ctx context.Context, sha1Fingerprint string) ([]byte, error) {
	out, err := runCommand(ctx, darwinSecurityExe,
		"find-certificate", "-a", "-Z", "-p", darwinLoginKeychainName)
	if err != nil {
		// 与 ListOurCACerts 同一口径：44（errSecItemNotFound）是空集不是故障，
		// 其余非零码（权限不足、钥匙串被锁）必须冒泡，不能当成「证书不在」。
		var exitErr interface{ ExitCode() int }
		if errors.As(err, &exitErr) && exitErr.ExitCode() == darwinSecurityItemNotFound {
			return nil, errCertNotInKeychain
		}
		return nil, fmt.Errorf("导出 macOS 登录钥匙串证书失败: %w: %s", err, strings.TrimSpace(string(out)))
	}
	if block := findPEMByFingerprint(string(out), sha1Fingerprint); block != nil {
		return block, nil
	}
	return nil, errCertNotInKeychain
}

// findPEMByFingerprint 在 `find-certificate -a -Z -p` 的输出里按 SHA-1 指纹取 PEM 块。
//
// 加了 -p 之后输出没有 keychain: 行，PEM 块紧跟在该证书的 SHA-1 hash: 行之后，
// 所以是「记住最近一个指纹，遇到 END 时判断要不要交出这一块」。
func findPEMByFingerprint(output, sha1Fingerprint string) []byte {
	want := strings.ToUpper(strings.TrimSpace(sha1Fingerprint))
	var pending string
	var block []string
	inBlock := false
	scanner := bufio.NewScanner(strings.NewReader(output))
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		switch {
		case strings.HasPrefix(line, "SHA-1 hash:"):
			pending = strings.ToUpper(strings.TrimSpace(strings.TrimPrefix(line, "SHA-1 hash:")))
		case line == pemCertBegin:
			inBlock = true
			block = []string{line}
		case inBlock:
			block = append(block, line)
			if line != pemCertEnd {
				continue
			}
			inBlock = false
			if pending == want {
				return []byte(strings.Join(block, "\n") + "\n")
			}
		}
	}
	return nil
}

// writeTempCert 把 PEM 写进独占临时目录，返回文件路径与清理函数。
//
// 用 MkdirTemp 而不是 CreateTemp：清理时整目录删掉，不用担心 security 是否
// 在旁边留下衍生文件。
func writeTempCert(certPEM []byte) (string, func(), error) {
	dir, err := os.MkdirTemp("", "cursorhub-trust-")
	if err != nil {
		return "", nil, fmt.Errorf("创建临时证书目录失败: %w", err)
	}
	cleanup := func() { _ = os.RemoveAll(dir) }
	path := filepath.Join(dir, "cert.pem")
	if err := os.WriteFile(path, certPEM, 0o600); err != nil {
		cleanup()
		return "", nil, fmt.Errorf("写入临时证书失败: %w", err)
	}
	return path, cleanup, nil
}
