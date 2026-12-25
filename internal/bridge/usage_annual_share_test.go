package bridge

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"reflect"
	"strings"
	"testing"

	"cursor/internal/sharelink"
)

type fakeSharer struct {
	pages  []sharelink.Page
	status sharelink.Status
	stops  int
}

func (sharer *fakeSharer) Publish(page sharelink.Page) (sharelink.Status, error) {
	sharer.pages = append(sharer.pages, page)
	sharer.status.State = sharelink.StateStarting
	return sharer.status, nil
}
func (sharer *fakeSharer) Status() sharelink.Status { return sharer.status }
func (sharer *fakeSharer) Stop() sharelink.Status {
	sharer.stops++
	sharer.status = sharelink.Status{}
	return sharer.status
}

func newShareBridge(t *testing.T) (*UsageService, *fakeSharer) {
	t.Helper()
	sharer := &fakeSharer{}
	return newExportBridge(t, &bridgeClientStub{}, &fakeSaveDialog{}, UsageServiceConfig{Share: sharer}), sharer
}

func TestShareUsageAnnualReportPublishesOnlyThePixels(t *testing.T) {
	service, sharer := newShareBridge(t)
	size := image.Pt(annualPosterSize.X, testReportHeight)
	source := annualPNG(t, size, 255)
	status, err := service.ShareUsageAnnualReport(AnnualShareRequest{
		Image: encodeAll(withPNGChunk(source, "tEXt", []byte("Author\x00/Users/someone")))[0], Title: "  2026 年度回顾 ",
	})
	if err != nil || status.State != sharelink.StateStarting || len(sharer.pages) != 1 {
		t.Fatalf("分享 = %+v, %v, 收到 %d 份", status, err, len(sharer.pages))
	}
	page := sharer.pages[0]
	if page.Title != "2026 年度回顾" || page.Width != size.X || page.Height != size.Y {
		t.Fatalf("网页 = %q %dx%d", page.Title, page.Width, page.Height)
	}
	if bytes.Contains(page.Picture, []byte("someone")) {
		t.Fatal("图里的附加信息跟着上网了")
	}
	got, err := jpeg.Decode(bytes.NewReader(page.Picture))
	if err != nil || got.Bounds().Size() != size {
		t.Fatalf("链接里的图 = %v, %v", got, err)
	}
	if red, green, blue, _ := got.At(5, 5).RGBA(); red>>8 < 250 || green>>8 < 250 || blue>>8 < 250 {
		t.Fatalf("白底变成了 %v", got.At(5, 5))
	}
	if red, green, blue, _ := page.Paper.RGBA(); red>>8 != 255 || green>>8 != 255 || blue>>8 != 255 {
		t.Fatalf("网页底色 = %v, 要和图的底色一样", page.Paper)
	}
}

func TestShareUsageAnnualReportRejectsBadRequestsBeforeGoingOnline(t *testing.T) {
	service, sharer := newShareBridge(t)
	report := encodeAll(annualPNG(t, image.Pt(annualPosterSize.X, testReportHeight), 255))[0]
	cases := map[string]struct {
		request AnnualShareRequest
		want    error
	}{
		"没有标题":    {AnnualShareRequest{Image: report, Title: " "}, errAnnualShareTitle},
		"标题太长":    {AnnualShareRequest{Image: report, Title: strings.Repeat("年", maxAnnualShareTitle+1)}, errAnnualShareTitle},
		"没有图":     {AnnualShareRequest{Title: "回顾"}, errAnnualImage},
		"不是图":     {AnnualShareRequest{Image: encodeAll([]byte("<html>"))[0], Title: "回顾"}, errAnnualImage},
		"不是报告的尺寸": {AnnualShareRequest{Image: encodeAll(annualPNG(t, annualPageSize, 255))[0], Title: "回顾"}, errAnnualImage},
		"太高":      {AnnualShareRequest{Image: encodeAll(annualPNG(t, image.Pt(annualPosterSize.X, maxAnnualReportHeight+1), 255))[0], Title: "回顾"}, errAnnualImage},
	}
	for name, item := range cases {
		if _, err := service.ShareUsageAnnualReport(item.request); !errors.Is(err, item.want) {
			t.Errorf("%s: %v, 想要 %v", name, err, item.want)
		}
	}
	if len(sharer.pages) != 0 {
		t.Fatalf("不合要求的内容上了网: %d 份", len(sharer.pages))
	}
}

// 请求里没有地方放网址、端口或路径:链接指向哪里只由 Go 侧决定。
func TestAnnualShareRequestHasNoAddressField(t *testing.T) {
	if names, want := fieldNames(AnnualShareRequest{}), []string{"Image", "Title"}; !reflect.DeepEqual(names, want) {
		t.Fatalf("字段 = %v, 想要 %v", names, want)
	}
}

func TestAnnualShareStatusAndStopPassThrough(t *testing.T) {
	service, sharer := newShareBridge(t)
	sharer.status = sharelink.Status{State: sharelink.StateOpen, URL: "https://a-b.trycloudflare.com/x"}
	if got := service.GetUsageAnnualShare(); got != sharer.status {
		t.Fatalf("状态 = %+v", got)
	}
	if got := service.StopUsageAnnualShare(); got != (sharelink.Status{}) || sharer.stops != 1 {
		t.Fatalf("停止后 = %+v, 停了 %d 次", got, sharer.stops)
	}
}

// 报告的底色是整张图的背景,取左上角一个点就够;半透明的点也要给得出颜色。
func TestAnnualSharePaperFollowsTheReport(t *testing.T) {
	service, sharer := newShareBridge(t)
	picture := image.NewNRGBA(image.Rect(0, 0, annualPosterSize.X, 10))
	for x := range annualPosterSize.X {
		for y := range 10 {
			picture.Set(x, y, color.NRGBA{R: 0x0b, G: 0x10, B: 0x1b, A: 0xff})
		}
	}
	var encoded bytes.Buffer
	if err := png.Encode(&encoded, picture); err != nil {
		t.Fatal(err)
	}
	if _, err := service.ShareUsageAnnualReport(AnnualShareRequest{Image: encodeAll(encoded.Bytes())[0], Title: "回顾"}); err != nil {
		t.Fatal(err)
	}
	if red, green, blue, _ := sharer.pages[0].Paper.RGBA(); red>>8 != 0x0b || green>>8 != 0x10 || blue>>8 != 0x1b {
		t.Fatalf("底色 = %v", sharer.pages[0].Paper)
	}
}
