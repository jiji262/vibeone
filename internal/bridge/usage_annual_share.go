package bridge

import (
	"bytes"
	"errors"
	"image/jpeg"
	"strings"
	"unicode/utf8"

	"cursor/internal/sharelink"
)

const (
	maxAnnualShareTitle = 80
	// 链接里放 JPEG:年轮的纹理很密,PNG 有 3 MB 左右,线路慢时对方要等半分钟以上;
	// 按这个质量存只有三成大,看不出差别。
	annualShareQuality = 85
)

var errAnnualShareTitle = errors.New("年度回顾标题无效")

// AnnualSharer 把一张图放到临时链接里,同一时间只有一条。
type AnnualSharer interface {
	Publish(sharelink.Page) (sharelink.Status, error)
	Status() sharelink.Status
	Stop() sharelink.Status
}

// AnnualShareRequest 是要放到临时链接里的报告长图。链接的地址和网页长什么样都由 Go 侧决定。
type AnnualShareRequest struct {
	Image string `json:"image"` // PNG 的 base64,要求与保存长图时相同
	Title string `json:"title"` // 网页标题
}

// ShareUsageAnnualReport 把报告长图放到网上,拿到链接的人都能看。已经有链接时换掉内容,地址不变。
// 立刻返回,链接要过大半分钟才好,进展用 GetUsageAnnualShare 看。
func (service *UsageService) ShareUsageAnnualReport(request AnnualShareRequest) (sharelink.Status, error) {
	title := strings.TrimSpace(request.Title)
	if title == "" || utf8.RuneCountInString(title) > maxAnnualShareTitle {
		return sharelink.Status{}, errAnnualShareTitle
	}
	picture, err := decodeAnnualPNG(request.Image, fitsAnnualReport)
	if err != nil {
		return sharelink.Status{}, err
	}
	var content bytes.Buffer
	if err := jpeg.Encode(&content, picture, &jpeg.Options{Quality: annualShareQuality}); err != nil {
		return sharelink.Status{}, err
	}
	area := picture.Bounds()
	return service.share.Publish(sharelink.Page{
		Title: title, Picture: content.Bytes(), Width: area.Dx(), Height: area.Dy(),
		Paper: picture.At(area.Min.X, area.Min.Y), // 图的左上角就是报告的底色,网页四周用同一个颜色
	})
}

func (service *UsageService) GetUsageAnnualShare() sharelink.Status { return service.share.Status() }

func (service *UsageService) StopUsageAnnualShare() sharelink.Status { return service.share.Stop() }
