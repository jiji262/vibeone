package sharelink

import (
	"errors"
	"time"
)

// State 是链接现在的情况,空串表示没有链接。
type State string

const (
	StateNone     State = ""
	StateStarting State = "starting"
	StateOpen     State = "open"
)

// Reach 是从这台电脑走外网能不能打开链接,空串表示还在试。
type Reach string

const (
	ReachChecking Reach = ""
	ReachOK       Reach = "ok"
	ReachFailed   Reach = "failed"
)

// Problem 是链接没开成、或者自己断掉的原因。用户自己停的没有原因,是空串。
type Problem string

const (
	ProblemNone        Problem = ""
	ProblemMissing     Problem = "missing"     // 没装 cloudflared
	ProblemLimited     Problem = "limited"     // Cloudflare 限制了这个网络开新链接的次数
	ProblemUnreachable Problem = "unreachable" // 连不上 Cloudflare
	ProblemBroken      Problem = "broken"      // 开着开着断了
	ProblemExpired     Problem = "expired"     // 到时间自动停了
)

// Status 是给界面看的全部信息。URL 等于看这份内容的权限,不要写进日志。
type Status struct {
	State     State     `json:"state"`
	URL       string    `json:"url"`
	Reach     Reach     `json:"reach"`
	ExpiresAt time.Time `json:"expiresAt"`
	Problem   Problem   `json:"problem"`
}

func problemOf(err error) Problem {
	for known, problem := range map[error]Problem{
		errMissing: ProblemMissing, errLimited: ProblemLimited, errUnreachable: ProblemUnreachable,
		errBroken: ProblemBroken, errExpired: ProblemExpired,
	} {
		if errors.Is(err, known) {
			return problem
		}
	}
	return ProblemNone
}
