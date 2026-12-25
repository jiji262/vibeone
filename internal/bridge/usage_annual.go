package bridge

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"image"
	"image/png"
	"io"
	"strings"

	"cursor/internal/usage"
)

const (
	maxAnnualPNGBytes     = 16 << 20
	maxAnnualReportHeight = 16000
	maxAnnualPages        = 12
)

var (
	annualPosterSize = image.Pt(1080, 1440)
	annualPageSize   = image.Pt(1985, 2808) // A4,约 240 dpi

	errAnnualFileKind = errors.New("年度回顾文件类型无效")
	errAnnualFileYear = errors.New("年度回顾年份无效")
	errAnnualImage    = errors.New("年度回顾图片内容无效")
	errAnnualLink     = errors.New("年度回顾链接区域无效")
)

// AnnualFileRequest 是年度回顾要存成文件的内容。
type AnnualFileRequest struct {
	Kind   string       `json:"kind"` // rings、feather 是分享图,report-image、report-pdf 是报告
	Year   int          `json:"year"`
	Images []string     `json:"images"` // PNG 的 base64:图片只有一张,PDF 一页一张
	Links  []AnnualLink `json:"links"`  // 只有 PDF 用
}

// AnnualLink 是 PDF 某一页上点了会打开项目仓库的区域,位置和大小都是占整页的比例。
// 打开的地址由 Go 侧写死,前端给不了。
type AnnualLink struct {
	Page   int     `json:"page"` // 从 0 起
	Left   float64 `json:"left"`
	Top    float64 `json:"top"`
	Width  float64 `json:"width"`
	Height float64 `json:"height"`
}

type annualFileKind struct {
	suffix string
	encode func(request AnnualFileRequest) ([]byte, error)
}

var annualFileKinds = map[string]annualFileKind{
	"rings":        {suffix: "rings.png", encode: encodeAnnualPoster},
	"feather":      {suffix: "feather.png", encode: encodeAnnualPoster},
	"report-image": {suffix: "report.png", encode: encodeAnnualReportImage},
	"report-pdf":   {suffix: "report.pdf", encode: encodeAnnualPDF},
}

func (service *UsageService) GetUsageAnnualSummary(query usage.AnnualSummaryQuery) (usage.AnnualSummary, error) {
	return bridgeCall(service, service.queryTimeout, func(ctx context.Context) (usage.AnnualSummary, error) {
		return service.client.GetAnnualSummary(ctx, query)
	})
}

// SaveUsageAnnualFile 把年度回顾的分享图或报告存到用户在系统保存框里选的位置。
//
// 内容先校验再弹框;路径只来自 Go 侧的保存框,用户取消时返回空串且不写任何文件。
func (service *UsageService) SaveUsageAnnualFile(request AnnualFileRequest) (string, error) {
	kind, known := annualFileKinds[request.Kind]
	if !known {
		return "", errAnnualFileKind
	}
	if request.Year < usage.MinAnnualYear || request.Year > usage.MaxAnnualYear {
		return "", errAnnualFileYear
	}
	content, err := kind.encode(request)
	if err != nil {
		return "", err
	}
	path, err := service.saveDialog(fmt.Sprintf("vibeone-%d-%s", request.Year, kind.suffix))
	if err != nil {
		return "", fmt.Errorf("打开保存对话框失败: %w", err)
	}
	if strings.TrimSpace(path) == "" {
		return "", nil
	}
	err = replaceFile(path, func(output io.Writer) error {
		_, err := output.Write(content)
		return err
	})
	if err != nil {
		return "", fmt.Errorf("写入文件失败: %w", err)
	}
	return path, nil
}

func encodeAnnualPoster(request AnnualFileRequest) ([]byte, error) {
	return encodeSingleImage(request.Images, func(size image.Point) bool { return size == annualPosterSize })
}

func encodeAnnualReportImage(request AnnualFileRequest) ([]byte, error) {
	return encodeSingleImage(request.Images, fitsAnnualReport)
}

// fitsAnnualReport 是报告长图的尺寸:与分享图同宽,高度随内容。
func fitsAnnualReport(size image.Point) bool {
	return size.X == annualPosterSize.X && size.Y <= maxAnnualReportHeight
}

func encodeSingleImage(images []string, fits func(size image.Point) bool) ([]byte, error) {
	if len(images) != 1 {
		return nil, errAnnualImage
	}
	return cleanAnnualPNG(images[0], fits)
}

// cleanAnnualPNG 解码后重新编码:存下的图只有像素,浏览器写进 PNG 的附加信息一概不带出去。
func cleanAnnualPNG(content string, fits func(size image.Point) bool) ([]byte, error) {
	picture, err := decodeAnnualPNG(content, fits)
	if err != nil {
		return nil, err
	}
	return encodeAnnualPNG(picture)
}

// decodeAnnualPNG 先看大小再解码,不合要求的图不占内存。
func decodeAnnualPNG(content string, fits func(size image.Point) bool) (image.Image, error) {
	if base64.StdEncoding.DecodedLen(len(content)) > maxAnnualPNGBytes {
		return nil, errAnnualImage
	}
	raw, err := base64.StdEncoding.DecodeString(content)
	if err != nil {
		return nil, errAnnualImage
	}
	config, err := png.DecodeConfig(bytes.NewReader(raw))
	if err != nil || !fits(image.Pt(config.Width, config.Height)) {
		return nil, errAnnualImage
	}
	picture, err := png.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil, errAnnualImage
	}
	return picture, nil
}

func encodeAnnualPNG(picture image.Image) ([]byte, error) {
	var output bytes.Buffer
	if err := png.Encode(&output, picture); err != nil {
		return nil, err
	}
	return output.Bytes(), nil
}
