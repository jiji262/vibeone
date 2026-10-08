package netproxy

import (
	"net/url"
	"testing"
)

// proxyEnvNames 是 envProxyConfig 会读的全部环境变量;测试先清空,免得开发机的代理设置混进断言。
var proxyEnvNames = []string{
	"ALL_PROXY", "all_proxy", "HTTP_PROXY", "http_proxy", "HTTPS_PROXY", "https_proxy",
	"NO_PROXY", "no_proxy", "REQUEST_METHOD",
}

func clearProxyEnv(t *testing.T) {
	t.Helper()
	for _, name := range proxyEnvNames {
		t.Setenv(name, "")
	}
}

// stubSystemProxy 把系统代理读取换成固定值:真实实现在 macOS 上执行 scutil,结果随开发机而变。
func stubSystemProxy(t *testing.T, cfg systemProxyConfig) {
	t.Helper()
	previous := systemProxyLoader
	systemProxyLoader = func() systemProxyConfig { return cfg }
	t.Cleanup(func() { systemProxyLoader = previous })
}

// snapshotView 是 proxySnapshot 去掉函数与过期时间后的可比较视图。
type snapshotView struct {
	source         string
	active         bool
	description    string
	key            string
	httpProxy      string
	httpsProxy     string
	hasProxyFunc   bool
	systemBypass   string
	excludeSimple  bool
	pacIgnored     bool
	loadErrMessage string
}

func viewOf(snapshot proxySnapshot) snapshotView {
	bypass := ""
	for index, rule := range snapshot.systemBypass {
		if index > 0 {
			bypass += ","
		}
		bypass += rule
	}
	return snapshotView{
		source:         snapshot.source,
		active:         snapshot.active,
		description:    snapshot.description,
		key:            snapshot.key,
		httpProxy:      snapshot.httpProxy,
		httpsProxy:     snapshot.httpsProxy,
		hasProxyFunc:   snapshot.proxyFunc != nil,
		systemBypass:   bypass,
		excludeSimple:  snapshot.excludeSimple,
		pacIgnored:     snapshot.pacIgnored,
		loadErrMessage: snapshot.loadErrMessage,
	}
}

// proxyFor 返回 resolver 对某个目标地址选中的代理,直连时为空串。
func proxyFor(t *testing.T, resolver *proxyResolver, target string) string {
	t.Helper()
	parsed, err := url.Parse(target)
	if err != nil {
		t.Fatalf("parse %q: %v", target, err)
	}
	proxyURL, err := resolver.proxyForURL(parsed)
	if err != nil {
		t.Fatalf("proxyForURL(%q): %v", target, err)
	}
	if proxyURL == nil {
		return ""
	}
	return proxyURL.String()
}
