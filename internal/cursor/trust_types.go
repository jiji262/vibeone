package cursor

import (
	"errors"
	"strings"

	"cursor/internal/certs"
)

// caSubjectCommonNames 同时查询新名称与当前 CA 的实际名称，不维护历史品牌名表。
func caSubjectCommonNames(currentCommonNames []string) []string {
	names := []string{certs.CASubjectCommonName}
	for _, name := range currentCommonNames {
		if name == "" {
			continue
		}
		duplicate := false
		for _, existing := range names {
			if strings.EqualFold(name, existing) {
				duplicate = true
				break
			}
		}
		if !duplicate {
			names = append(names, name)
		}
	}
	return names
}

// InstalledCACert 是信任库里一张属于我们的 CA。
//
// 三平台的 ListOurCACerts 返回同一个类型，所以它必须放在无 build tag 的文件里；
// 在 darwin/windows/stub 各写一份会是三份必须手工保持同步的重复声明。
type InstalledCACert struct {
	FingerprintSHA1 string // 大写、无分隔符；系统命令只认 SHA-1 口径
	Keychain        string // macOS 是钥匙串路径，Windows 是存储名
}

// TrustChangeSet 是一次「持久信任」变更的全部内容，交给平台层一并执行。
//
// 存在的理由是 UAC 次数：Windows 上每个 certutil 调用各弹一次授权框，编排层
// 逐个调用会让「2 张 legacy + 1 张孤儿 + 装新证书」弹 4 次。更糟的是中途取消——
// 前几张已删、新证书没装上，而返回的 ErrTrustAuthorizationDeclined 让 UI 只说
// 「用户取消」，掩盖了已经发生的破坏。打包成集合后，能不能合并成一次授权
// 由平台层自己决定，编排层不必知道。
type TrustChangeSet struct {
	RemoveFingerprints []string // 待删除的 SHA-1（大写、无分隔符）
	InstallCertPEM     []byte   // 待安装证书的 PEM
	InstallCertPath    string   // 待安装证书的落盘路径；为空表示本次只清理不安装
}

// ErrTrustAuthorizationDeclined 表示用户在系统授权框里取消了操作。
//
// 它与「操作失败」语义不同：取消是用户的选择，界面上应显示为「未完成，可重试」。
// 注意 macOS 侧无法可靠区分（错误文本走 SecCopyErrorMessageString 会被本地化，
// 英文子串匹配在非英文系统上必然失效），只有 Windows 能靠退出码 1223 判定。
var ErrTrustAuthorizationDeclined = errors.New("用户取消了系统授权")
