package sharelink

import (
	"image/color"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
)

func testPage(title string) Page {
	return Page{Title: title, Picture: []byte("\xff\xd8 图"), Width: 1080, Height: 5000, Paper: color.RGBA{R: 0x0b, G: 0x10, B: 0x1b, A: 0xff}}
}

func ask(site *site, method, path string) *httptest.ResponseRecorder {
	recorder := httptest.NewRecorder()
	site.ServeHTTP(recorder, httptest.NewRequest(method, path, nil))
	return recorder
}

func TestSiteServesOnlyThePageAndItsPicture(t *testing.T) {
	site := newSite(testPage("2026 年度回顾"))
	if !regexp.MustCompile(`^/[a-z2-7]{26}$`).MatchString(site.path) {
		t.Fatalf("地址 = %q, 要有 128 位以上的随机数,而且只用小写字母和数字", site.path)
	}
	page := ask(site, http.MethodGet, site.path)
	for _, want := range []string{"<title>2026 年度回顾</title>", `alt="2026 年度回顾"`, `src="` + site.path + `.jpg"`, "background:#0b101b", "max-width:540px"} {
		if !strings.Contains(page.Body.String(), want) {
			t.Errorf("网页里没有 %q:\n%s", want, page.Body)
		}
	}
	if page.Code != http.StatusOK || page.Header().Get(readyHeader) == "" {
		t.Fatalf("网页 = %d %v", page.Code, page.Header())
	}
	picture := ask(site, http.MethodGet, site.path+".jpg")
	if picture.Code != http.StatusOK || picture.Body.String() != "\xff\xd8 图" || picture.Header().Get("Content-Type") != "image/jpeg" {
		t.Fatalf("图片 = %d %q %v", picture.Code, picture.Body, picture.Header())
	}
	for _, path := range []string{"/", "/favicon.ico", site.path + "/", site.path + ".png", site.path + "/../..", "/" + strings.ToUpper(site.path[1:]), site.path[:20]} {
		if other := ask(site, http.MethodGet, path); other.Code != http.StatusNotFound || other.Header().Get(readyHeader) != "" || strings.Contains(other.Body.String(), "年度回顾") {
			t.Errorf("%s = %d %q, 想要 404", path, other.Code, other.Body)
		}
	}
}

func TestSiteAnswersAreNeverCachedIndexedOrFramed(t *testing.T) {
	site := newSite(testPage("回顾"))
	for _, path := range []string{site.path, site.path + ".jpg", "/"} {
		header := ask(site, http.MethodGet, path).Header()
		if header.Get("Cache-Control") != "no-store" || !strings.Contains(header.Get("X-Robots-Tag"), "noindex") ||
			header.Get("Referrer-Policy") != "no-referrer" || !strings.Contains(header.Get("Content-Security-Policy"), "default-src 'none'") {
			t.Errorf("%s 的响应头 = %v", path, header)
		}
	}
}

func TestSiteRejectsWrites(t *testing.T) {
	site := newSite(testPage("回顾"))
	for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodDelete, http.MethodOptions} {
		if answer := ask(site, method, site.path); answer.Code != http.StatusMethodNotAllowed || answer.Header().Get("Allow") != "GET, HEAD" {
			t.Errorf("%s = %d %v", method, answer.Code, answer.Header())
		}
	}
	if answer := ask(site, http.MethodHead, site.path); answer.Code != http.StatusOK || answer.Header().Get(readyHeader) == "" {
		t.Errorf("HEAD = %d %v", answer.Code, answer.Header())
	}
}

// 标题来自界面文案,照样当成不可信的文字转义。
func TestSiteEscapesTheTitle(t *testing.T) {
	site := newSite(testPage(`"><script>alert(1)</script>`))
	if body := ask(site, http.MethodGet, site.path).Body.String(); strings.Contains(body, "<script>") {
		t.Fatalf("标题没有转义:\n%s", body)
	}
}

func TestSiteSwapsTheContentUnderTheSameAddress(t *testing.T) {
	site := newSite(testPage("旧的"))
	path := site.path
	next := testPage("新的")
	next.Picture = []byte("新图")
	site.page.Store(&next)
	if site.path != path || !strings.Contains(ask(site, http.MethodGet, path).Body.String(), "新的") || ask(site, http.MethodGet, path+".jpg").Body.String() != "新图" {
		t.Fatal("换了内容以后,原来的地址应该给出新的网页和图")
	}
}
