package relay

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
)

func TestGuardLogsEachCombinationOnce(t *testing.T) {
	harness := newGuardHarness(t, guardOptions{})
	harness.serve(cliRequest(http.MethodPost, "/claude/v1/messages"))
	harness.serve(cliRequest(http.MethodPost, "/claude/v1/messages"))
	for _, origin := range []string{"https://evil.example", "https://other.example"} {
		request := cliRequest(http.MethodPost, "/claude/v1/messages")
		request.Header.Set("Origin", origin)
		harness.serve(request)
	}
	lines := harness.logs.snapshot()
	if len(lines) != 2 {
		t.Fatalf("每种组合只记一行(Origin 按 scheme 归类): %#v", lines)
	}
	wantCLI := "method=POST route=claude origin=absent sec_fetch_site=absent content_type=json host=loopback websocket=false rule=none action=pass"
	wantBrowser := "method=POST route=claude origin=https sec_fetch_site=absent content_type=json host=loopback websocket=false rule=c_origin action=pass"
	if !strings.Contains(lines[0], wantCLI) || !strings.Contains(lines[1], wantBrowser) {
		t.Fatalf("观察日志字段不对:\n%s\n%s", lines[0], lines[1])
	}
	if strings.Contains(strings.Join(lines, "\n"), "evil.example") {
		t.Fatal("观察日志只记 scheme,不记 Origin 的主机名")
	}
}

func TestGuardLogMarksBlockedAction(t *testing.T) {
	harness := newGuardHarness(t, guardOptions{block: true})
	request := webSocketRequest("/codex/v1/responses")
	request.Header.Set("Sec-Fetch-Site", "cross-site")
	harness.serve(request)
	lines := harness.logs.snapshot()
	want := "method=GET route=codex origin=absent sec_fetch_site=cross-site content_type=absent host=loopback websocket=true rule=b_sec_fetch_site action=block"
	if len(lines) != 1 || !strings.Contains(lines[0], want) {
		t.Fatalf("拦截开启时日志应标 action=block: %#v", lines)
	}
}

func TestGuardLogIsBounded(t *testing.T) {
	harness := newGuardHarness(t, guardOptions{})
	for index := 0; index < maxGuardObservations+10; index++ {
		request := cliRequest(http.MethodPost, "/claude/v1/messages")
		request.Header.Set("Origin", fmt.Sprintf("s%d://x", index))
		harness.serve(request)
	}
	lines := harness.logs.snapshot()
	if len(lines) != maxGuardObservations+1 || !strings.Contains(lines[len(lines)-1], "上限") {
		t.Fatalf("组合数到上限后只再记一行提示: got %d lines, last=%q", len(lines), lines[len(lines)-1])
	}
}

func TestGuardOriginSchemeLabels(t *testing.T) {
	cases := map[string]string{
		"":                               originAbsent,
		"null":                           originNull,
		"https://a.example":              "https",
		"HTTP://a.example":               "http",
		"app://claude":                   "other:app",
		"vscode-webview://abc":           "other:vscode-webview",
		"1abc://x":                       originInvalid,
		"a b://x":                        originInvalid,
		"evil\nscheme://x":               originInvalid,
		"no-colon":                       originInvalid,
		strings.Repeat("a", 40) + "://x": originInvalid,
	}
	for value, want := range cases {
		header := http.Header{}
		if value != "" {
			header.Set("Origin", value)
		}
		if got, _ := originCategory(header); got != want {
			t.Fatalf("originCategory(%q) = %q, want %q", value, got, want)
		}
	}
}
