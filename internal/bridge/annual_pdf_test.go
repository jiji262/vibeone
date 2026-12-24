package bridge

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"hash/crc32"
	"image"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"cursor/internal/buildinfo"
)

const pngColorRGB = 2

func savePDF(t *testing.T, images []string, links []AnnualLink) []byte {
	t.Helper()
	target := filepath.Join(t.TempDir(), "report.pdf")
	dialog := &fakeSaveDialog{path: target}
	path, err := newAnnualBridge(t, dialog).SaveUsageAnnualFile(AnnualFileRequest{Kind: "report-pdf", Year: 2025, Images: images, Links: links})
	if err != nil || path != target || !reflect.DeepEqual(dialog.filenames, []string{"vibeone-2025-report.pdf"}) {
		t.Fatalf("path=%q err=%v 建议文件名=%v", path, err, dialog.filenames)
	}
	saved, err := os.ReadFile(target)
	if err != nil {
		t.Fatal(err)
	}
	return saved
}

// pdfImages 把 PDF 里的每张图还原成 PNG:数据流本来就是 PNG 的像素数据,补上文件头就能解码。
func pdfImages(t *testing.T, document []byte) [][]byte {
	t.Helper()
	var pictures [][]byte
	header := regexp.MustCompile(`/Subtype /Image /Width (\d+) /Height (\d+) .*?/Length (\d+) >>\nstream\n`)
	for _, at := range header.FindAllSubmatchIndex(document, -1) {
		number := func(group int) int {
			value, err := strconv.Atoi(string(document[at[group]:at[group+1]]))
			if err != nil {
				t.Fatal(err)
			}
			return value
		}
		body := binary.BigEndian.AppendUint32(nil, uint32(number(2)))
		body = binary.BigEndian.AppendUint32(body, uint32(number(4)))
		body = append(body, 8, pngColorRGB, 0, 0, 0)
		picture := append([]byte("\x89PNG\r\n\x1a\n"), pngChunk("IHDR", body)...)
		picture = append(picture, pngChunk("IDAT", document[at[1]:at[1]+number(6)])...)
		pictures = append(pictures, append(picture, pngChunk("IEND", nil)...))
	}
	return pictures
}

func pngChunk(kind string, body []byte) []byte {
	chunk := binary.BigEndian.AppendUint32(nil, uint32(len(body)))
	chunk = append(append(chunk, kind...), body...)
	return binary.BigEndian.AppendUint32(chunk, crc32.ChecksumIEEE(chunk[4:]))
}

func TestSaveUsageAnnualPDFKeepsEveryPageUnchanged(t *testing.T) {
	first, second := annualPNG(t, annualPageSize, 255), annualPNG(t, annualPageSize, 255)
	document := savePDF(t, encodeAll(withPNGChunk(first, "tEXt", []byte("Author\x00someone")), second), nil)
	pictures := pdfImages(t, document)
	if len(pictures) != 2 || bytes.Count(document, []byte("/Type /Page ")) != 2 {
		t.Fatalf("PDF 里有 %d 张图, 想要 2 页各一张", len(pictures))
	}
	assertOnlyPixels(t, pictures[0], first)
	assertOnlyPixels(t, pictures[1], second)
	if !bytes.Contains(document, []byte("/MediaBox [0 0 595.28 841.89]")) {
		t.Fatal("页面不是 A4")
	}
	// 作者、软件、时间一概不写;页面数据里碰巧出现的字节不算。
	for _, key := range []string{"/Info", "/Author", "/Creator", "/Producer", "/CreationDate", "/Metadata", "/ID"} {
		if regexp.MustCompile(`<<[^>]*` + key + `\b`).Match(document) {
			t.Fatalf("PDF 带着附加信息 %s", key)
		}
	}
}

// 能点开的区域只有请求里给的那几块,点开的只会是应用自己的仓库。
func TestSaveUsageAnnualPDFLinksOnlyToRepository(t *testing.T) {
	page := annualPNG(t, annualPageSize, 255)
	document := savePDF(t, encodeAll(page, page), []AnnualLink{{Page: 1, Left: 0.5, Top: 0.9, Width: 0.25, Height: 0.05}})
	targets := regexp.MustCompile(`/URI \(([^)]*)\)`).FindAllSubmatch(document, -1)
	if len(targets) != 1 || string(targets[0][1]) != "https://github.com/"+buildinfo.ReleaseRepo {
		t.Fatalf("链接 = %q", targets)
	}
	// PDF 的原点在左下角:离顶边 0.9、高 0.05 的一块,底边在 0.05 处。
	want := fmt.Sprintf("/Rect [%.2f %.2f %.2f %.2f]", 595.28*0.5, 841.89*0.05, 595.28*0.75, 841.89*0.1)
	if !bytes.Contains(document, []byte(want)) {
		t.Fatalf("没有找到区域 %s", want)
	}
	var linked []bool
	for _, object := range bytes.Split(document, []byte("endobj")) {
		if bytes.Contains(object, []byte("/Type /Page ")) {
			linked = append(linked, bytes.Contains(object, []byte("/URI")))
		}
	}
	if !reflect.DeepEqual(linked, []bool{false, true}) {
		t.Fatalf("各页有没有链接 = %v, 想要只有第二页有", linked)
	}
}

// 交叉引用表里的位置错一个字节,严格的阅读器就打不开。
func TestSaveUsageAnnualPDFCrossReferencePointsAtObjects(t *testing.T) {
	document := savePDF(t, encodeAll(annualPNG(t, annualPageSize, 255)), nil)
	if !bytes.HasPrefix(document, []byte("%PDF-1.4\n")) || !bytes.HasSuffix(document, []byte("\n%%EOF\n")) {
		t.Fatal("文件头或文件尾不对")
	}
	tail := document[bytes.LastIndex(document, []byte("startxref\n"))+len("startxref\n"):]
	start, err := strconv.Atoi(strings.SplitN(string(tail), "\n", 2)[0])
	if err != nil || !bytes.HasPrefix(document[start:], []byte("xref\n0 ")) {
		t.Fatalf("startxref = %d, %v", start, err)
	}
	entries := regexp.MustCompile(`(\d{10}) 00000 n \n`).FindAllSubmatch(document[start:], -1)
	if count := bytes.Count(document, []byte("\nendobj\n")); len(entries) != count || count != 5 {
		t.Fatalf("交叉引用 %d 条, 对象 %d 个, 想要各 5 个", len(entries), count)
	}
	for index, entry := range entries {
		offset, _ := strconv.Atoi(string(entry[1]))
		if want := fmt.Sprintf("%d 0 obj\n", index+1); !bytes.HasPrefix(document[offset:], []byte(want)) {
			t.Fatalf("第 %d 个对象的位置不对", index+1)
		}
	}
}

func TestAnnualPageIsA4(t *testing.T) {
	ratio := float64(annualPageSize.X) / float64(annualPageSize.Y)
	if a4 := 595.28 / 841.89; ratio < a4*0.999 || ratio > a4*1.001 {
		t.Fatalf("页面比例 %.5f, A4 是 %.5f", ratio, a4)
	}
	if annualPageSize == (image.Point{}) {
		t.Fatal("页面没有大小")
	}
}
