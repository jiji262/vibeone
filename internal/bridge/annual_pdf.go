package bridge

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"image"
	"strings"

	"cursor/internal/buildinfo"
)

// 报告 PDF:一页一张整页大小的图,外加能点开仓库的区域。只写这几样东西,不写作者、软件和时间。

const (
	pdfPageWidth  = 595.28 // A4,单位是磅
	pdfPageHeight = 841.89

	pdfPagesObject     = 2
	pdfFirstPageObject = 3
	pdfObjectsPerPage  = 3 // 页面、内容、图

	pngHeaderBytes    = 8
	pngColorTypeAt    = 25 // 文件头 8 + 长度 4 + 类型 4 + 宽高 8 + 位深 1
	pngTrueColor      = 2
	pngChunkSizeBytes = 4
	pngChunkKindBytes = 4
	pngChunkSumBytes  = 4
)

type pdfPage struct {
	pixels []byte // PNG 的像素数据,PDF 能原样解开
	links  []AnnualLink
}

func encodeAnnualPDF(request AnnualFileRequest) ([]byte, error) {
	if len(request.Images) == 0 || len(request.Images) > maxAnnualPages {
		return nil, errAnnualImage
	}
	pages := make([]pdfPage, len(request.Images))
	for index, content := range request.Images {
		picture, err := cleanAnnualPNG(content, func(size image.Point) bool { return size == annualPageSize })
		if err != nil {
			return nil, err
		}
		// 带透明的图编码出来不是三个通道,放进 PDF 会花掉。
		if picture[pngColorTypeAt] != pngTrueColor {
			return nil, errAnnualImage
		}
		pages[index].pixels = pngPixels(picture)
	}
	for _, link := range request.Links {
		if link.Page < 0 || link.Page >= len(pages) || !link.insidePage() {
			return nil, errAnnualLink
		}
		pages[link.Page].links = append(pages[link.Page].links, link)
	}
	return writePDF(pages), nil
}

// insidePage 全部写成「满足才算」,这样 NaN 也通不过。
func (link AnnualLink) insidePage() bool {
	return link.Left >= 0 && link.Top >= 0 && link.Width > 0 && link.Height > 0 &&
		link.Left+link.Width <= 1 && link.Top+link.Height <= 1
}

// pngPixels 取出 PNG 里全部 IDAT 的内容。传进来的都是刚由 image/png 编码的,结构一定完整。
func pngPixels(picture []byte) []byte {
	var pixels []byte
	for at := pngHeaderBytes; at < len(picture); {
		size := int(binary.BigEndian.Uint32(picture[at:]))
		kind := at + pngChunkSizeBytes
		body := kind + pngChunkKindBytes
		if string(picture[kind:body]) == "IDAT" {
			pixels = append(pixels, picture[body:body+size]...)
		}
		at = body + size + pngChunkSumBytes
	}
	return pixels
}

type pdfWriter struct {
	bytes.Buffer
	offsets []int
}

// object 按调用顺序从 1 起编号写一个对象;stream 为 nil 时只有字典。
func (writer *pdfWriter) object(dictionary string, stream []byte) {
	writer.offsets = append(writer.offsets, writer.Len())
	fmt.Fprintf(writer, "%d 0 obj\n", len(writer.offsets))
	if stream == nil {
		fmt.Fprintf(writer, "<< %s >>", dictionary)
	} else {
		fmt.Fprintf(writer, "<< %s /Length %d >>\nstream\n", dictionary, len(stream))
		writer.Write(stream)
		writer.WriteString("\nendstream")
	}
	writer.WriteString("\nendobj\n")
}

func (writer *pdfWriter) finish() []byte {
	start, count := writer.Len(), len(writer.offsets)+1
	fmt.Fprintf(writer, "xref\n0 %d\n0000000000 65535 f \n", count)
	for _, offset := range writer.offsets {
		fmt.Fprintf(writer, "%010d 00000 n \n", offset)
	}
	fmt.Fprintf(writer, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", count, start)
	return writer.Bytes()
}

func writePDF(pages []pdfPage) []byte {
	writer := &pdfWriter{}
	writer.WriteString("%PDF-1.4\n%\xe2\xe3\xcf\xd3\n") // 第二行的高位字节告诉传输工具这是二进制文件
	kids := make([]string, len(pages))
	for index := range pages {
		kids[index] = fmt.Sprintf("%d 0 R", pdfFirstPageObject+index*pdfObjectsPerPage)
	}
	writer.object(fmt.Sprintf("/Type /Catalog /Pages %d 0 R", pdfPagesObject), nil)
	writer.object(fmt.Sprintf("/Type /Pages /Kids [%s] /Count %d", strings.Join(kids, " "), len(pages)), nil)
	for index, page := range pages {
		writePDFPage(writer, pdfFirstPageObject+index*pdfObjectsPerPage, page)
	}
	return writer.finish()
}

func writePDFPage(writer *pdfWriter, number int, page pdfPage) {
	writer.object(fmt.Sprintf("/Type /Page /Parent %d 0 R /MediaBox [0 0 %.2f %.2f] /Contents %d 0 R /Resources << /XObject << /Page %d 0 R >> >> /Annots [%s]",
		pdfPagesObject, pdfPageWidth, pdfPageHeight, number+1, number+2, pdfAnnotations(page.links)), nil)
	writer.object("", fmt.Appendf(nil, "q %.2f 0 0 %.2f 0 0 cm /Page Do Q", pdfPageWidth, pdfPageHeight))
	writer.object(fmt.Sprintf("/Type /XObject /Subtype /Image /Width %d /Height %d /ColorSpace /DeviceRGB /BitsPerComponent 8 "+
		"/Filter /FlateDecode /DecodeParms << /Predictor 15 /Colors 3 /BitsPerComponent 8 /Columns %d >>",
		annualPageSize.X, annualPageSize.Y, annualPageSize.X), page.pixels)
}

// pdfAnnotations 写出能点开仓库的区域;PDF 的原点在左下角。
func pdfAnnotations(links []AnnualLink) string {
	var output strings.Builder
	for _, link := range links {
		fmt.Fprintf(&output, "<< /Type /Annot /Subtype /Link /Border [0 0 0] /Rect [%.2f %.2f %.2f %.2f] /A << /S /URI /URI (https://github.com/%s) >> >>",
			link.Left*pdfPageWidth, (1-link.Top-link.Height)*pdfPageHeight,
			(link.Left+link.Width)*pdfPageWidth, (1-link.Top)*pdfPageHeight, buildinfo.ReleaseRepo)
	}
	return output.String()
}
