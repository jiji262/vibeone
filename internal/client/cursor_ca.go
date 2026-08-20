package client

// CursorCAStatus 是 Cursor MITM 根证书在本机的可观测状态。
//
// 只有 Cursor 需要这张 CA：Claude Code / Codex / Claude Desktop 走 18081 明文中继，
// 未安装证书不影响它们。
type CursorCAStatus struct {
	Platform     string   `json:"platform"`     // darwin | windows | other
	Supported    bool     `json:"supported"`    // 该平台能否自动安装
	Trusted      bool     `json:"trusted"`      // 当前 CA 的指纹在信任库中
	ProbeFailed  bool     `json:"probeFailed"`  // 探测本身失败，区别于「未信任」
	Fingerprint  string   `json:"fingerprint"`  // 当前 CA 的 SHA-256，大写无分隔
	NotAfter     string   `json:"notAfter"`     // RFC3339，展示用
	Orphans      []string `json:"orphans"`      // 同 CN 但指纹不等于当前值的残留（SHA-1）
	LegacyShared []string `json:"legacyShared"` // 两张私钥已泄露的旧共享 CA 中仍在库的
	LastError    string   `json:"lastError"`
	// State 是 DeriveCursorCAState 的结果，随结构体一起序列化给前端。
	//
	// 它存在的唯一理由是消除双写：不带它，前端就得用 JS 抄一份派生逻辑。
	// 派生是对已在服务端采集好的结构体做的纯计算，没有理由算两遍。
	State CursorCAState `json:"state"`
}

// CursorCAState 是给界面用的粗粒度派生态。
type CursorCAState string

const (
	CursorCAStateUnsupported    CursorCAState = "unsupported"
	CursorCAStateError          CursorCAState = "error"
	CursorCAStateUntrusted      CursorCAState = "untrusted"
	CursorCAStateNeedsAttention CursorCAState = "needs_attention"
	CursorCAStateOK             CursorCAState = "ok"
)

// DeriveCursorCAState 是纯函数：入参是已采集的结构体，内部不执行任何外部命令。
func DeriveCursorCAState(status CursorCAStatus) CursorCAState {
	switch {
	case !status.Supported:
		return CursorCAStateUnsupported
	case status.ProbeFailed:
		return CursorCAStateError
	case !status.Trusted:
		return CursorCAStateUntrusted
	case len(status.Orphans) > 0 || len(status.LegacyShared) > 0:
		return CursorCAStateNeedsAttention
	default:
		return CursorCAStateOK
	}
}

// withDerivedState 回填 State 字段。
//
// 所有对外返回 CursorCAStatus 的路径都必须经过它，否则前端会拿到空 state
// 而静默显示成 unsupported。
func (status CursorCAStatus) withDerivedState() CursorCAStatus {
	status.State = DeriveCursorCAState(status)
	return status
}

// shouldApplyProxySettings 是启动时「要不要写 Cursor 代理设置」的门禁。
//
// 三支缺一不可：
//   - 不支持的平台放行 —— 否则 Linux 会从「写了代理设置」退化成「不写」，是行为回归
//   - 探测失败不放行 —— 既不写也不清，维持现状。fail-closed 会让 Cursor 静默直连，
//     fail-open 会写了代理设置却没信任导致全部 TLS 失败，两边都坏
//   - 未信任不放行 —— Cursor 保持直连官方，Claude/Codex 不受影响
func shouldApplyProxySettings(status CursorCAStatus) bool {
	if !status.Supported {
		return true
	}
	if status.ProbeFailed {
		return false
	}
	return status.Trusted
}
