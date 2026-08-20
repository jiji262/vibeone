package cursor

import "errors"

// InstalledCACert 是信任库里一张属于我们的 CA。
//
// 三平台的 ListOurCACerts 返回同一个类型，所以它必须放在无 build tag 的文件里；
// 在 darwin/windows/stub 各写一份会是三份必须手工保持同步的重复声明。
type InstalledCACert struct {
	FingerprintSHA1 string // 大写、无分隔符；系统命令只认 SHA-1 口径
	Keychain        string // macOS 是钥匙串路径，Windows 是存储名
}

// ErrTrustAuthorizationDeclined 表示用户在系统授权框里取消了操作。
//
// 它与「操作失败」语义不同：取消是用户的选择，界面上应显示为「未完成，可重试」。
// 注意 macOS 侧无法可靠区分（错误文本走 SecCopyErrorMessageString 会被本地化，
// 英文子串匹配在非英文系统上必然失效），只有 Windows 能靠退出码 1223 判定。
var ErrTrustAuthorizationDeclined = errors.New("用户取消了系统授权")
