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
	"math"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"cursor/internal/usage"
)

const (
	pngSignatureBytes = 8
	pngChunkOverhead  = 12 // 长度 4 + 类型 4 + 校验 4
	testReportHeight  = 3000
)

// annualPNG 画一张指定大小、中间有一条横线的图;alpha 小于 255 时那条线是半透明的。
func annualPNG(t *testing.T, size image.Point, alpha uint8) []byte {
	t.Helper()
	picture := image.NewNRGBA(image.Rectangle{Max: size})
	for index := range picture.Pix {
		picture.Pix[index] = 255
	}
	for x := 0; x < size.X; x++ {
		picture.SetNRGBA(x, size.Y/2, color.NRGBA{R: uint8(x), G: 90, B: 200, A: alpha})
	}
	var output bytes.Buffer
	if err := png.Encode(&output, picture); err != nil {
		t.Fatal(err)
	}
	return output.Bytes()
}

func annualPosterPNG(t *testing.T) []byte { return annualPNG(t, annualPosterSize, 255) }

func encodeAll(pictures ...[]byte) []string {
	encoded := make([]string, len(pictures))
	for index, picture := range pictures {
		encoded[index] = base64.StdEncoding.EncodeToString(picture)
	}
	return encoded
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

func fieldNames(value any) []string {
	kind, names := reflect.TypeOf(value), []string{}
	for index := 0; index < kind.NumField(); index++ {
		names = append(names, kind.Field(index).Name)
	}
	return names
}

// 路径只能来自 Go 侧的保存框,PDF 里的链接地址也由 Go 侧写死:请求里没有任何能放路径、文件名或网址的字段。
func TestAnnualFileRequestHasNoPathOrAddressField(t *testing.T) {
	if names, want := fieldNames(AnnualFileRequest{}), []string{"Kind", "Year", "Images", "Links"}; !reflect.DeepEqual(names, want) {
		t.Fatalf("字段 = %v, 想要 %v", names, want)
	}
	if names, want := fieldNames(AnnualLink{}), []string{"Page", "Left", "Top", "Width", "Height"}; !reflect.DeepEqual(names, want) {
		t.Fatalf("字段 = %v, 想要 %v", names, want)
	}
}

func rejectedAnnualRequests(t *testing.T) map[string]AnnualFileRequest {
	picture := annualPosterPNG(t)
	poster, page := encodeAll(picture), encodeAll(annualPNG(t, annualPageSize, 255))
	// 尺寸和格式都对,只是塞了一大块附加信息:只有大小上限拦得住它。
	oversized := encodeAll(withPNGChunk(picture, "tEXt", make([]byte, maxAnnualPNGBytes)))
	tall := encodeAll(annualPNG(t, image.Pt(annualPosterSize.X, maxAnnualReportHeight+1), 255))
	tooMany := make([]string, maxAnnualPages+1)
	for index := range tooMany {
		tooMany[index] = page[0]
	}
	cases := map[string]AnnualFileRequest{
		"未知类型":      {Kind: "../rings", Year: 2026, Images: poster},
		"不再存网页":     {Kind: "report", Year: 2026, Images: poster},
		"年份越界":      {Kind: "rings", Year: 1999, Images: poster},
		"没有图片":      {Kind: "rings", Year: 2026},
		"分享图多给了一张":  {Kind: "rings", Year: 2026, Images: append(poster, poster...)},
		"不是 base64": {Kind: "rings", Year: 2026, Images: []string{"data:image/png;base64," + poster[0]}},
		"不是图片":      {Kind: "rings", Year: 2026, Images: encodeAll([]byte("<!doctype html>"))},
		"分享图尺寸不对":   {Kind: "feather", Year: 2026, Images: page},
		"图片过大":      {Kind: "rings", Year: 2026, Images: oversized},
		"长图宽度不对":    {Kind: "report-image", Year: 2026, Images: page},
		"长图太长":      {Kind: "report-image", Year: 2026, Images: tall},
		"长图多给了一张":   {Kind: "report-image", Year: 2026, Images: append(poster, poster...)},
		"PDF 没有页":   {Kind: "report-pdf", Year: 2026},
		"PDF 页尺寸不对": {Kind: "report-pdf", Year: 2026, Images: append(encodeAll(annualPNG(t, annualPageSize, 255)), poster...)},
		"PDF 页太多":   {Kind: "report-pdf", Year: 2026, Images: tooMany},
		"PDF 页带透明":  {Kind: "report-pdf", Year: 2026, Images: encodeAll(annualPNG(t, annualPageSize, 128))},
	}
	for name, link := range map[string]AnnualLink{
		"页码越界": {Page: 1, Width: 0.1, Height: 0.1}, "页码是负数": {Page: -1, Width: 0.1, Height: 0.1},
		"伸出右边": {Left: 0.95, Width: 0.1, Height: 0.1}, "伸出下边": {Top: 0.95, Width: 0.1, Height: 0.1},
		"没有大小": {Left: 0.1, Top: 0.1}, "不是数字": {Left: math.NaN(), Width: 0.1, Height: 0.1},
	} {
		cases["链接区域"+name] = AnnualFileRequest{Kind: "report-pdf", Year: 2026, Images: page, Links: []AnnualLink{link}}
	}
	return cases
}

func TestSaveUsageAnnualFileRejectsBadRequestsBeforeDialog(t *testing.T) {
	for name, request := range rejectedAnnualRequests(t) {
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

// 存下的图只有像素:来源里的文字说明、EXIF 一概不带;画面不变,权限 0600,不留临时文件。
func TestSaveUsageAnnualImagesKeepPixelsAndDropMetadata(t *testing.T) {
	for kind, test := range map[string]struct {
		size image.Point
		name string
	}{
		"rings": {annualPosterSize, "vibeone-2026-rings.png"}, "feather": {annualPosterSize, "vibeone-2026-feather.png"},
		"report-image": {image.Pt(annualPosterSize.X, testReportHeight), "vibeone-2026-report.png"},
	} {
		source := annualPNG(t, test.size, 255)
		tagged := withPNGChunk(withPNGChunk(source, "tEXt", []byte("Author\x00someone")), "eXIf", []byte("MM\x00*secret"))
		if kinds := pngChunkKinds(tagged); !kinds["tEXt"] || !kinds["eXIf"] {
			t.Fatalf("夹具没带上附加信息: %v", kinds)
		}
		dir := t.TempDir()
		target := filepath.Join(dir, "saved.png")
		if err := os.WriteFile(target, []byte("old"), 0o644); err != nil {
			t.Fatal(err)
		}
		dialog := &fakeSaveDialog{path: target}
		path, err := newAnnualBridge(t, dialog).SaveUsageAnnualFile(AnnualFileRequest{Kind: kind, Year: 2026, Images: encodeAll(tagged)})
		if err != nil || path != target || !reflect.DeepEqual(dialog.filenames, []string{test.name}) {
			t.Fatalf("%s: SaveUsageAnnualFile = %q, %v 建议文件名 = %v", kind, path, err, dialog.filenames)
		}
		saved, err := os.ReadFile(target)
		if err != nil {
			t.Fatal(err)
		}
		if info, err := os.Stat(target); err != nil || info.Mode().Perm() != usageExportFileMode {
			t.Fatalf("权限 = %v, %v", info.Mode().Perm(), err)
		}
		assertOnlyPixels(t, saved, source)
		if names := dirEntries(t, dir); !reflect.DeepEqual(names, []string{"saved.png"}) {
			t.Fatalf("残留临时文件: %v", names)
		}
	}
}

func assertOnlyPixels(t *testing.T, saved, source []byte) {
	t.Helper()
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
	if got.Bounds() != want.Bounds() {
		t.Fatalf("大小 = %v, 想要 %v", got.Bounds(), want.Bounds())
	}
	middle := want.Bounds().Max.Y / 2
	for x := 0; x < want.Bounds().Max.X; x += 7 {
		if color.NRGBAModel.Convert(got.At(x, middle)) != color.NRGBAModel.Convert(want.At(x, middle)) {
			t.Fatalf("第 %d 列像素变了", x)
		}
	}
}

func TestSaveUsageAnnualFileCancelAndFailures(t *testing.T) {
	request := AnnualFileRequest{Kind: "report-image", Year: 2026, Images: encodeAll(annualPosterPNG(t))}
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
