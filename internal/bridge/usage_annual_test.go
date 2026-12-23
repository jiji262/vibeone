package bridge

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"cursor/internal/usage"
)

const (
	pngSignatureBytes = 8
	pngChunkOverhead  = 12 // 长度 4 + 类型 4 + 校验 4
	annualReportHTML  = `<!doctype html><html lang="zh-CN"><head><meta charset="utf-8">` +
		`<meta http-equiv="Content-Security-Policy" content="default-src 'none'; img-src data:; style-src 'unsafe-inline'">` +
		`</head><body>回顾</body></html>`
)

func annualPosterPNG(t *testing.T, width, height int) []byte {
	t.Helper()
	picture := image.NewNRGBA(image.Rect(0, 0, width, height))
	for x := 0; x < width; x++ {
		picture.SetNRGBA(x, height/2, color.NRGBA{R: uint8(x), G: 90, B: 200, A: 255})
	}
	var output bytes.Buffer
	if err := png.Encode(&output, picture); err != nil {
		t.Fatal(err)
	}
	return output.Bytes()
}

// withPNGChunk 在 IHDR 之后插一块附加信息,模拟浏览器或编辑器写进图里的元数据。
func withPNGChunk(source []byte, kind string, body []byte) []byte {
	headerEnd := pngSignatureBytes + pngChunkOverhead + int(binary.BigEndian.Uint32(source[pngSignatureBytes:]))
	chunk := binary.BigEndian.AppendUint32(nil, uint32(len(body)))
	chunk = append(append(chunk, kind...), body...)
	chunk = binary.BigEndian.AppendUint32(chunk, crc32.ChecksumIEEE(chunk[4:]))
	return append(append(bytes.Clone(source[:headerEnd]), chunk...), source[headerEnd:]...)
}

func pngChunkKinds(source []byte) map[string]bool {
	kinds := make(map[string]bool)
	for offset := pngSignatureBytes; offset+pngChunkOverhead <= len(source); {
		kinds[string(source[offset+4:offset+8])] = true
		offset += pngChunkOverhead + int(binary.BigEndian.Uint32(source[offset:]))
	}
	return kinds
}

func newAnnualBridge(t *testing.T, dialog *fakeSaveDialog) *UsageService {
	t.Helper()
	return newExportBridge(t, &bridgeClientStub{}, dialog, UsageServiceConfig{})
}

func TestGetUsageAnnualSummaryForwardsQuery(t *testing.T) {
	summary, err := newAnnualBridge(t, &fakeSaveDialog{}).GetUsageAnnualSummary(usage.AnnualSummaryQuery{Year: 2026, Timezone: "UTC"})
	if err != nil || summary.Year != 2026 || summary.Timezone != "UTC" {
		t.Fatalf("summary = %#v, %v", summary, err)
	}
}

// 路径只能来自 Go 侧的保存框:请求里没有任何能放路径或文件名的字段。
func TestAnnualFileRequestHasNoPathField(t *testing.T) {
	kind, names := reflect.TypeOf(AnnualFileRequest{}), []string{}
	for index := 0; index < kind.NumField(); index++ {
		names = append(names, kind.Field(index).Name)
	}
	if want := []string{"Kind", "Year", "Content"}; !reflect.DeepEqual(names, want) {
		t.Fatalf("字段 = %v, 想要 %v", names, want)
	}
}

func TestSaveUsageAnnualFileRejectsBadRequestsBeforeDialog(t *testing.T) {
	picture := annualPosterPNG(t, annualPosterWidth, annualPosterHeight)
	poster := base64.StdEncoding.EncodeToString(picture)
	// 尺寸和格式都对,只是塞了一大块附加信息:只有大小上限拦得住它。
	oversized := withPNGChunk(picture, "tEXt", make([]byte, maxAnnualPosterBytes))
	cases := map[string]AnnualFileRequest{
		"未知类型":      {Kind: "../rings", Year: 2026, Content: poster},
		"年份越界":      {Kind: "rings", Year: 1999, Content: poster},
		"不是 base64": {Kind: "rings", Year: 2026, Content: "data:image/png;base64," + poster},
		"不是图片":      {Kind: "rings", Year: 2026, Content: base64.StdEncoding.EncodeToString([]byte(annualReportHTML))},
		"尺寸不对":      {Kind: "feather", Year: 2026, Content: base64.StdEncoding.EncodeToString(annualPosterPNG(t, 10, 10))},
		"图片过大":      {Kind: "rings", Year: 2026, Content: base64.StdEncoding.EncodeToString(oversized)},
		"不是网页":      {Kind: "report", Year: 2026, Content: "回顾"},
		"网页带脚本":     {Kind: "report", Year: 2026, Content: annualReportHTML + "<SCRIPT>alert(1)</SCRIPT>"},
		"网页没有安全策略":  {Kind: "report", Year: 2026, Content: `<!doctype html><html lang="zh-CN"><head><meta charset="utf-8"></head><body>回顾</body></html>`},
		"安全策略放宽了":   {Kind: "report", Year: 2026, Content: strings.Replace(annualReportHTML, "default-src 'none'", "default-src *", 1)},
		"安全策略之前有内容": {Kind: "report", Year: 2026, Content: strings.Replace(annualReportHTML, "<head>", "<head><img src=x onerror=alert(1)>", 1)},
		"网页编码不对":    {Kind: "report", Year: 2026, Content: annualReportHTML + "\xff"},
		"网页过大":      {Kind: "report", Year: 2026, Content: annualReportHTML + strings.Repeat(" ", maxAnnualReportBytes)},
	}
	// 安全策略管不到跳转、表单和链接,只能靠标签拦;大小写、换行、自闭合都是浏览器认的写法。
	for _, tag := range []string{
		`<meta HTTP-EQUIV="refresh" content="0;url=https://example.com">`, `<a href="https://example.com">`, "<A\nhref=//example.com>",
		`<area href="https://example.com">`, `<base href="https://example.com">`, `<form action="https://example.com">`, `<iframe/src="https://example.com">`,
	} {
		cases["网页会把人带走: "+tag] = AnnualFileRequest{Kind: "report", Year: 2026, Content: strings.Replace(annualReportHTML, "回顾", tag, 1)}
	}
	for name, request := range cases {
		dir := t.TempDir()
		dialog := &fakeSaveDialog{path: filepath.Join(dir, "out")}
		path, err := newAnnualBridge(t, dialog).SaveUsageAnnualFile(request)
		if err == nil || path != "" || len(dialog.filenames) != 0 {
			t.Errorf("%s: path=%q err=%v 弹框 %d 次, 想要弹框前就拒绝", name, path, err, len(dialog.filenames))
		}
		if names := dirEntries(t, dir); len(names) != 0 {
			t.Errorf("%s: 被拒后写出了文件 %v", name, names)
		}
	}
}

// 存下的分享图只有像素:来源里的文字说明、EXIF 一概不带;画面不变,权限 0600,不留临时文件。
func TestSaveUsageAnnualPosterKeepsPixelsAndDropsMetadata(t *testing.T) {
	source := annualPosterPNG(t, annualPosterWidth, annualPosterHeight)
	tagged := withPNGChunk(withPNGChunk(source, "tEXt", []byte("Author\x00someone")), "eXIf", []byte("MM\x00*secret"))
	if kinds := pngChunkKinds(tagged); !kinds["tEXt"] || !kinds["eXIf"] {
		t.Fatalf("夹具没带上附加信息: %v", kinds)
	}
	for _, kind := range []string{"rings", "feather"} {
		dir := t.TempDir()
		target := filepath.Join(dir, "poster.png")
		if err := os.WriteFile(target, []byte("old"), 0o644); err != nil {
			t.Fatal(err)
		}
		dialog := &fakeSaveDialog{path: target}
		path, err := newAnnualBridge(t, dialog).SaveUsageAnnualFile(AnnualFileRequest{
			Kind: kind, Year: 2026, Content: base64.StdEncoding.EncodeToString(tagged)})
		if err != nil || path != target {
			t.Fatalf("%s: SaveUsageAnnualFile = %q, %v", kind, path, err)
		}
		if want := []string{"vibeone-2026-" + kind + ".png"}; !reflect.DeepEqual(dialog.filenames, want) {
			t.Fatalf("建议文件名 = %v, 想要 %v", dialog.filenames, want)
		}
		assertSamePoster(t, target, source)
		if names := dirEntries(t, dir); !reflect.DeepEqual(names, []string{"poster.png"}) {
			t.Fatalf("残留临时文件: %v", names)
		}
	}
}

func assertSamePoster(t *testing.T, target string, source []byte) {
	t.Helper()
	saved, err := os.ReadFile(target)
	if err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(target); err != nil || info.Mode().Perm() != usageExportFileMode {
		t.Fatalf("权限 = %v, %v", info.Mode().Perm(), err)
	}
	for kind := range pngChunkKinds(saved) {
		if kind != "IHDR" && kind != "IDAT" && kind != "IEND" {
			t.Fatalf("存下的图带着附加信息 %s", kind)
		}
	}
	got, err := png.Decode(bytes.NewReader(saved))
	if err != nil {
		t.Fatal(err)
	}
	want, _ := png.Decode(bytes.NewReader(source))
	for x := 0; x < annualPosterWidth; x += 7 {
		if color.NRGBAModel.Convert(got.At(x, annualPosterHeight/2)) != color.NRGBAModel.Convert(want.At(x, annualPosterHeight/2)) {
			t.Fatalf("第 %d 列像素变了", x)
		}
	}
}

func TestSaveUsageAnnualReportWritesHTMLUnchanged(t *testing.T) {
	target := filepath.Join(t.TempDir(), "report.html")
	dialog := &fakeSaveDialog{path: target}
	path, err := newAnnualBridge(t, dialog).SaveUsageAnnualFile(AnnualFileRequest{Kind: "report", Year: 2025, Content: annualReportHTML})
	if err != nil || path != target || !reflect.DeepEqual(dialog.filenames, []string{"vibeone-2025-report.html"}) {
		t.Fatalf("path=%q err=%v 建议文件名=%v", path, err, dialog.filenames)
	}
	if saved, _ := os.ReadFile(target); string(saved) != annualReportHTML {
		t.Fatalf("报告内容变了: %q", saved)
	}
}

func TestSaveUsageAnnualFileCancelAndFailures(t *testing.T) {
	request := AnnualFileRequest{Kind: "report", Year: 2026, Content: annualReportHTML}
	if path, err := newAnnualBridge(t, &fakeSaveDialog{}).SaveUsageAnnualFile(request); err != nil || path != "" {
		t.Fatalf("取消后 = %q, %v; 想要空串且无错误", path, err)
	}
	broken := errors.New("dialog broken")
	if path, err := newAnnualBridge(t, &fakeSaveDialog{err: broken}).SaveUsageAnnualFile(request); !errors.Is(err, broken) || path != "" {
		t.Fatalf("保存框失败时 = %q, %v", path, err)
	}
	dir := t.TempDir()
	occupied := filepath.Join(dir, "taken")
	if err := os.MkdirAll(filepath.Join(occupied, "child"), 0o755); err != nil {
		t.Fatal(err)
	}
	if path, err := newAnnualBridge(t, &fakeSaveDialog{path: occupied}).SaveUsageAnnualFile(request); err == nil || path != "" {
		t.Fatalf("写不进去时 = %q, %v; 想要报错", path, err)
	}
	if names := dirEntries(t, dir); !reflect.DeepEqual(names, []string{"taken"}) {
		t.Fatalf("失败后残留临时文件: %v", names)
	}
}
