package sharelink

import (
	"bytes"
	"crypto/rand"
	"fmt"
	"html/template"
	"image/color"
	"net/http"
	"strings"
	"sync/atomic"
	"time"
)

// readyHeader 只在分享页上出现,从外网打开时据此认出真的打到了这里,而不是别的什么页面。
const readyHeader = "X-Vibeone-Share"

// Page 是放到链接里的全部内容:一个标题和一张图。
type Page struct {
	Title         string // 网页标题,也是图片的替代文字
	Picture       []byte // JPEG
	Width, Height int    // 图片的像素大小
	Paper         color.Color
}

// site 是只给隧道访问的网站:一个猜不到的地址,和它名下的那张图。别的一律 404;page 清空以后全都是 404。
type site struct {
	path string
	page atomic.Pointer[Page]
}

func newSite(page Page) *site {
	built := &site{path: "/" + strings.ToLower(rand.Text())}
	built.page.Store(&page)
	return built
}

func (site *site) picturePath() string { return site.path + ".jpg" }

func (site *site) ServeHTTP(writer http.ResponseWriter, request *http.Request) {
	header := writer.Header()
	// 不许任何一处留副本:停止分享之后,链接里的内容就该没了。
	header.Set("Cache-Control", "no-store")
	header.Set("X-Robots-Tag", "noindex, nofollow")
	header.Set("Referrer-Policy", "no-referrer")
	header.Set("X-Content-Type-Options", "nosniff")
	header.Set("Content-Security-Policy", "default-src 'none'; img-src 'self'; style-src 'unsafe-inline'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'")
	if request.Method != http.MethodGet && request.Method != http.MethodHead {
		header.Set("Allow", "GET, HEAD")
		http.Error(writer, http.StatusText(http.StatusMethodNotAllowed), http.StatusMethodNotAllowed)
		return
	}
	page := site.page.Load()
	switch {
	case page == nil:
		http.NotFound(writer, request)
	case request.URL.Path == site.path:
		site.writePage(writer, page)
	case request.URL.Path == site.picturePath():
		header.Set("Content-Type", "image/jpeg")
		http.ServeContent(writer, request, "", time.Time{}, bytes.NewReader(page.Picture))
	default:
		http.NotFound(writer, request)
	}
}

// 图按报告排版时的大小显示(两倍像素),手机上占满屏宽。
var pageTemplate = template.Must(template.New("page").Parse(`<!doctype html>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>{{.Title}}</title>
<style>body{margin:0;background:{{.Paper}}}img{display:block;width:100%;max-width:{{.Shown}}px;height:auto;margin:0 auto}</style>
<img src="{{.Source}}" alt="{{.Title}}" width="{{.Width}}" height="{{.Height}}">
`))

const picturePixelRatio = 2

func (site *site) writePage(writer http.ResponseWriter, page *Page) {
	red, green, blue, _ := page.Paper.RGBA()
	var body bytes.Buffer
	err := pageTemplate.Execute(&body, map[string]any{
		"Title": page.Title, "Source": site.picturePath(), "Width": page.Width, "Height": page.Height,
		"Shown": page.Width / picturePixelRatio, "Paper": fmt.Sprintf("#%02x%02x%02x", red>>8, green>>8, blue>>8),
	})
	if err != nil {
		http.Error(writer, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
		return
	}
	writer.Header().Set("Content-Type", "text/html; charset=utf-8")
	writer.Header().Set(readyHeader, "1")
	_, _ = writer.Write(body.Bytes())
}
