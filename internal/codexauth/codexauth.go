// Package codexauth 是本机 Codex 账号凭据的唯一权威持有者(只读)。
// 读取顺序:live ~/.codex/auth.json(未被接管时)→ 接管快照
// ~/.vibeone/data/usage/clients/original/codex-auth.json(接管后 live 只剩占位 key,
// 真实 OAuth 材料被接管引擎整份保留在快照里,见 Global Constraints 甲/乙)。
// 本包是该快照的唯一权威读取方;接管引擎(internal/clients)只写不读、
// 不解析 JWT、不用 token 发任何请求。
// V1 只读不刷新(Global Constraints 丙):不轮换 refresh token(会与 Codex CLI
// 互相踢下线)、不做「JWT 未过期即有效」的预判(实测存在未过期但服务端已作废),
// 仅在上游 401 token_invalidated 时经 MarkInvalid 置位。
package codexauth

import (
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"cursor/internal/appdata"
	serverconfig "cursor/internal/backend/server/config"
)

// 本机 Codex 账号状态机取值。用无类型字符串常量而非具名类型:
// Go 不允许包级类型与函数同名(会与下方 func Status 冲突),JSON 形态不受影响。
const (
	StatusNotLoggedIn = "not-logged-in" // 本机无 OAuth 登录材料
	StatusOK          = "ok"            // 有材料且 JWT 未过期(不保证服务端未作废,见约束丙)
	StatusExpired     = "expired"       // access_token 的 JWT exp 已过
	StatusInvalidated = "invalidated"   // 收到 401 token_invalidated 后置位
)

// AccountState 不含任何 token 原文,可安全经 bridge 过桥到前端。
type AccountState struct {
	Status        string `json:"status"`
	PlanType      string `json:"planType"`      // JWT claim chatgpt_plan_type;解析失败为空
	AccountID     string `json:"accountId"`     // tokens.account_id
	ExpiresAtUnix int64  `json:"expiresAtUnix"` // access_token 的 JWT exp(Unix 秒);0 = 未知
	Source        string `json:"source"`        // "live" | "snapshot" | ""
}

// manager 是包级单例:缓存最近一次 Load 的凭据与状态。
type manager struct {
	mu          sync.RWMutex
	loaded      bool
	token       string
	state       AccountState
	invalidated string // MarkInvalid 记住的被作废 token,Load 读到不同值时自动清除
}

var defaultManager manager

// livePath / snapshotPath 每次调用重新解析 HOME(appdata.RootDir 同样如此),
// 保证测试可用 t.Setenv("HOME") 重定向。快照路径直接复用 internal/clients/paths.go
// 的 originalDirPath 所用的同一个 appdata 常量,不 import internal/clients,避免依赖环。
func livePath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".codex", "auth.json"), nil
}

func snapshotPath() string {
	return filepath.Join(appdata.UsageClientOriginalRootPath(), "codex-auth.json")
}

// Load 重新读盘并刷新缓存。只读不刷新;任何失败降级 not-logged-in,绝不报错中断。
func Load() AccountState {
	defaultManager.mu.Lock()
	defer defaultManager.mu.Unlock()
	return defaultManager.loadLocked()
}

func (m *manager) loadLocked() AccountState {
	token, accountID, source := readCredentials()
	m.loaded = true
	m.token = token
	if token != "" && m.invalidated != "" && token != m.invalidated {
		m.invalidated = "" // 用户重跑 codex login 换了新 token,自动回到正常状态机
	}
	m.state = buildState(token, accountID, source, m.invalidated)
	return m.state
}

// readCredentials 决定凭据来源:live 的 OPENAI_API_KEY 非占位 key 且含 tokens 段
// → 用 live;否则读接管快照(本包是该快照的唯一权威读取方)。
func readCredentials() (token string, accountID string, source string) {
	if path, err := livePath(); err == nil {
		if liveToken, liveAccount, ok := credentialsFrom(path); ok {
			return liveToken, liveAccount, "live"
		}
	}
	if snapToken, snapAccount, ok := credentialsFrom(snapshotPath()); ok {
		return snapToken, snapAccount, "snapshot"
	}
	return "", "", ""
}

// credentialsFrom 宽松读取一份 auth.json:占位 key 或 tokens 段缺失都视为无凭据。
func credentialsFrom(path string) (string, string, bool) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", "", false
	}
	var value map[string]any
	if json.Unmarshal(data, &value) != nil {
		return "", "", false
	}
	if key, _ := value["OPENAI_API_KEY"].(string); key == serverconfig.RelayPlaceholderKey {
		return "", "", false
	}
	tokens, ok := value["tokens"].(map[string]any)
	if !ok {
		return "", "", false
	}
	accessToken, _ := tokens["access_token"].(string)
	if strings.TrimSpace(accessToken) == "" {
		return "", "", false
	}
	accountID, _ := tokens["account_id"].(string)
	return accessToken, accountID, true
}

// buildState 由凭据推导状态机:无材料→not-logged-in;被作废且 token 未变→invalidated;
// exp 已过→expired;其余→ok。invalidated 优先于 expired:服务端作废与 exp 无关。
func buildState(token, accountID, source, invalidated string) AccountState {
	if token == "" {
		return AccountState{Status: StatusNotLoggedIn}
	}
	exp, planType := parseJWTClaims(token)
	state := AccountState{
		Status:        StatusOK,
		PlanType:      planType,
		AccountID:     accountID,
		ExpiresAtUnix: exp,
		Source:        source,
	}
	if invalidated != "" && token == invalidated {
		state.Status = StatusInvalidated
		return state
	}
	if exp > 0 && exp < time.Now().Unix() {
		state.Status = StatusExpired
	}
	return state
}

// parseJWTClaims 解码 JWT 第二段(base64.RawURLEncoding,不做签名校验,只读元数据):
// exp 与 chatgpt_plan_type(顶层缺失时取嵌套 "https://api.openai.com/auth" 下同名键)。
func parseJWTClaims(token string) (exp int64, planType string) {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return 0, ""
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return 0, ""
	}
	var claims map[string]any
	if json.Unmarshal(payload, &claims) != nil {
		return 0, ""
	}
	if value, ok := claims["exp"].(float64); ok {
		exp = int64(value)
	}
	planType, _ = claims["chatgpt_plan_type"].(string)
	if planType == "" {
		if nested, ok := claims["https://api.openai.com/auth"].(map[string]any); ok {
			planType, _ = nested["chatgpt_plan_type"].(string)
		}
	}
	return exp, planType
}

// Token 返回缓存的 access_token;无凭据返回 ""(永不返回占位 key——
// 占位 key 在 credentialsFrom 就被拒之门外)。从未 Load 过时内部先 Load 一次。
func Token() string {
	defaultManager.mu.Lock()
	defer defaultManager.mu.Unlock()
	if !defaultManager.loaded {
		defaultManager.loadLocked()
	}
	return defaultManager.token
}

// Status 返回缓存状态(不读盘);从未 Load 过时内部先 Load 一次。
func Status() AccountState {
	defaultManager.mu.Lock()
	defer defaultManager.mu.Unlock()
	if !defaultManager.loaded {
		defaultManager.loadLocked()
	}
	return defaultManager.state
}

// MarkInvalid 收到上游 401 token_invalidated 时调用:记住被作废的 token 值,
// 后续 Load 读到不同 token(用户重跑 codex login)时自动回到正常状态机。
func MarkInvalid() {
	defaultManager.mu.Lock()
	defer defaultManager.mu.Unlock()
	if defaultManager.token == "" {
		return
	}
	defaultManager.invalidated = defaultManager.token
	defaultManager.state.Status = StatusInvalidated
}
