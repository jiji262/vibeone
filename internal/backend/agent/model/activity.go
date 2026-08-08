// activity.go 记录渠道级活跃度,供「模型接入」页展示「已启用」态的最近调用时间。
//
// 键选型说明:relay 转发路径(claude.go/codex.go)与 Cursor 私有协议路径(router.go)
// 分属两套独立的请求栈,relay 侧能拿到真实 ProviderConfig.ID,但 Cursor 侧只经过
// ModelAdapter 投影(EffectiveModelAdapters 不保留源 Provider.ID,详见 config/types.go),
// 两侧唯一共同存活的身份字段是 CredentialSource。当前只有「本机 Codex 账号」这一种
// 带 CredentialSource 的渠道(且天然单例),故以 CredentialSource 作为登记键;
// 普通渠道 CredentialSource 为空,MarkProviderActivity 直接跳过,不占用锁。
package modeladapter

import (
	"strings"
	"sync"
	"time"
)

var (
	providerActivityMu   sync.RWMutex
	providerActivityUnix = map[string]int64{}
)

// MarkProviderActivity 记录 credentialSource 对应渠道刚发生一次实际转发;
// 空 key 直接跳过(绝大多数渠道无 CredentialSource,避免无意义加锁)。
func MarkProviderActivity(credentialSource string) {
	key := strings.TrimSpace(credentialSource)
	if key == "" {
		return
	}
	providerActivityMu.Lock()
	providerActivityUnix[key] = time.Now().Unix()
	providerActivityMu.Unlock()
}

// ProviderActivityUnix 返回 credentialSource 对应渠道最近一次活跃时间的 Unix 秒;
// 0 表示尚无记录。
func ProviderActivityUnix(credentialSource string) int64 {
	key := strings.TrimSpace(credentialSource)
	if key == "" {
		return 0
	}
	providerActivityMu.RLock()
	defer providerActivityMu.RUnlock()
	return providerActivityUnix[key]
}
