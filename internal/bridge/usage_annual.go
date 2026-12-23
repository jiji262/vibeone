package bridge

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"image/png"
	"io"
	"regexp"
	"strings"
	"unicode/utf8"

	"cursor/internal/usage"
)

const (
	annualPosterWidth    = 1080
	annualPosterHeight   = 1440
	maxAnnualPosterBytes = 8 << 20
	maxAnnualReportBytes = 16 << 20
)

var (
	errAnnualFileKind = errors.New("年度回顾文件类型无效")
	errAnnualFileYear = errors.New("年度回顾年份无效")
	errAnnualPoster   = errors.New("分享图内容无效")
	errAnnualReport   = errors.New("报告内容无效")
	// 报告开头固定是 frontend/src/utils/annualReportFile.js 写的这一段。脚本、事件属性和联网都由里面的策略禁止,
	// 而策略只管它后面的内容,所以必须排在最前。
	annualReportHead = regexp.MustCompile(`^<!doctype html><html lang="[A-Za-z-]+"><head><meta charset="utf-8">` +
		`<meta http-equiv="Content-Security-Policy" content="default-src 'none'; img-src data:; style-src 'unsafe-inline'">`)
	// 跳转、表单和链接不归这份策略管,只能认标签;报告里本来就没有这些。
	annualReportForbidden = regexp.MustCompile(`(?i)<(?:script|iframe|form|area|base|a)[\s/>]|http-equiv`)
)

// AnnualFileRequest 是年度回顾要存成文件的内容。
type AnnualFileRequest struct {
	Kind    string `json:"kind"` // rings、feather 是分享图,report 是报告
	Year    int    `json:"year"`
	Content string `json:"content"` // 分享图是 PNG 的 base64,报告是 HTML 原文
}

type annualFileKind struct {
	suffix string
	encode func(content string) ([]byte, error)
}

var annualFileKinds = map[string]annualFileKind{
	"rings":   {suffix: "rings.png", encode: encodeAnnualPoster},
	"feather": {suffix: "feather.png", encode: encodeAnnualPoster},
	"report":  {suffix: "report.html", encode: encodeAnnualReport},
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
	content, err := kind.encode(request.Content)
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

// encodeAnnualPoster 解码后重新编码:存下的图只有像素,浏览器写进 PNG 的附加信息一概不带出去。
func encodeAnnualPoster(content string) ([]byte, error) {
	if base64.StdEncoding.DecodedLen(len(content)) > maxAnnualPosterBytes {
		return nil, errAnnualPoster
	}
	raw, err := base64.StdEncoding.DecodeString(content)
	if err != nil {
		return nil, errAnnualPoster
	}
	config, err := png.DecodeConfig(bytes.NewReader(raw))
	if err != nil || config.Width != annualPosterWidth || config.Height != annualPosterHeight {
		return nil, errAnnualPoster
	}
	picture, err := png.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil, errAnnualPoster
	}
	var output bytes.Buffer
	if err := png.Encode(&output, picture); err != nil {
		return nil, err
	}
	return output.Bytes(), nil
}

// encodeAnnualReport 只收开头带着安全策略、没有脚本也不会把人带走的网页:报告会被转发给别人打开。
func encodeAnnualReport(content string) ([]byte, error) {
	if len(content) > maxAnnualReportBytes || !utf8.ValidString(content) {
		return nil, errAnnualReport
	}
	head := annualReportHead.FindString(content)
	if head == "" || annualReportForbidden.MatchString(content[len(head):]) {
		return nil, errAnnualReport
	}
	return []byte(content), nil
}
