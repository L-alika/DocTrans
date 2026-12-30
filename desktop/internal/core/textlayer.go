package core

import (
	"bytes"
	"compress/zlib"
	"fmt"
	"math"
	"sort"
	"strings"
)

// Double-layer PDF writer: the scanned image plus an invisible text
// layer (rendering mode 3) positioned over each recognized line, so
// the result is searchable, selectable and copyable.
//
// The font is a Type0/CIDFontType2 with Identity-H encoding and a
// ToUnicode CMap mapping every used CID back to its Unicode code
// point; that mapping is what search/copy rely on. No font program is
// embedded: the text is invisible by design, and embedding a full CJK
// font in every file would add megabytes. Readers that need glyphs
// only for visible text are unaffected.

type pdfBuilder struct {
	objects [][]byte
}

func (b *pdfBuilder) add(body []byte) int {
	b.objects = append(b.objects, body)
	return len(b.objects)
}

func (b *pdfBuilder) set(num int, body []byte) { b.objects[num-1] = body }

func streamObject(dict string, data []byte) []byte {
	var buf bytes.Buffer
	fmt.Fprintf(&buf, "<< %s /Length %d >>\nstream\n", dict, len(data))
	buf.Write(data)
	buf.WriteString("\nendstream")
	return buf.Bytes()
}

func flate(data []byte) []byte {
	var buf bytes.Buffer
	w := zlib.NewWriter(&buf)
	w.Write(data)
	w.Close()
	return buf.Bytes()
}

// textPlacement converts an OCR box (image pixels, origin top-left)
// into PDF text space (points, origin bottom-left).
func textPlacement(box [][2]float64, imgW, imgH int, pageW, pageH float64, runes int) (x, y, fontSize, hScale float64, ok bool) {
	if len(box) < 4 || imgW <= 0 || imgH <= 0 || runes == 0 {
		return 0, 0, 0, 0, false
	}
	minX, minY := math.Inf(1), math.Inf(1)
	maxX, maxY := math.Inf(-1), math.Inf(-1)
	for _, p := range box {
		minX, maxX = math.Min(minX, p[0]), math.Max(maxX, p[0])
		minY, maxY = math.Min(minY, p[1]), math.Max(maxY, p[1])
	}
	sx, sy := pageW/float64(imgW), pageH/float64(imgH)
	boxW, boxH := (maxX-minX)*sx, (maxY-minY)*sy
	if boxW <= 0 || boxH <= 0 {
		return 0, 0, 0, 0, false
	}
	fontSize = boxH * 0.9
	// Every glyph is declared 1000 units wide, so the natural text
	// width is runes*fontSize; Tz stretches it to the box width so
	// selection highlights line up with the scanned glyphs.
	hScale = boxW / (float64(runes) * fontSize) * 100
	hScale = math.Min(1000, math.Max(10, hScale))
	x = minX * sx
	// Baseline sits near the box bottom, lifted by a typical descent.
	y = pageH - maxY*sy + fontSize*0.12
	return x, y, fontSize, hScale, true
}

func buildDoubleLayerPDF(pages []ocrPage) ([]byte, error) {
	if len(pages) == 0 {
		return nil, fmt.Errorf("没有页面")
	}
	// Assign CIDs to every rune used in the document.
	cids := map[rune]int{}
	var runes []rune
	for _, page := range pages {
		for _, item := range page.items {
			for _, r := range item.Text {
				if _, ok := cids[r]; !ok {
					cids[r] = len(runes) + 1
					runes = append(runes, r)
				}
			}
		}
	}
	b := &pdfBuilder{}
	catalog := b.add(nil)
	pagesObj := b.add(nil)
	fontObj := b.add(nil)

	pageObjs := make([]int, len(pages))
	for i, page := range pages {
		imgObj := b.add(streamObject(fmt.Sprintf(
			"/Type /XObject /Subtype /Image /Width %d /Height %d /ColorSpace /DeviceRGB /BitsPerComponent 8 /Filter /DCTDecode",
			page.imgW, page.imgH), page.jpegData))

		var content bytes.Buffer
		fmt.Fprintf(&content, "q %.2f 0 0 %.2f 0 0 cm /Im0 Do Q\n", page.pageW, page.pageH)
		content.WriteString("BT 3 Tr\n")
		for _, item := range page.items {
			text := []rune(item.Text)
			x, y, size, hScale, ok := textPlacement(item.Box, page.imgW, page.imgH, page.pageW, page.pageH, len(text))
			if !ok {
				continue
			}
			var hex strings.Builder
			for _, r := range text {
				fmt.Fprintf(&hex, "%04X", cids[r])
			}
			fmt.Fprintf(&content, "/F1 %.2f Tf %.1f Tz 1 0 0 1 %.2f %.2f Tm <%s> Tj\n",
				size, hScale, x, y, hex.String())
		}
		content.WriteString("ET\n")
		contentObj := b.add(streamObject("/Filter /FlateDecode", flate(content.Bytes())))
		pageObjs[i] = b.add([]byte(fmt.Sprintf(
			"<< /Type /Page /Parent %d 0 R /MediaBox [0 0 %.2f %.2f] "+
				"/Resources << /XObject << /Im0 %d 0 R >> /Font << /F1 %d 0 R >> >> /Contents %d 0 R >>",
			pagesObj, page.pageW, page.pageH, imgObj, fontObj, contentObj)))
	}

	kids := make([]string, len(pageObjs))
	for i, n := range pageObjs {
		kids[i] = fmt.Sprintf("%d 0 R", n)
	}
	b.set(pagesObj, []byte(fmt.Sprintf("<< /Type /Pages /Kids [%s] /Count %d >>",
		strings.Join(kids, " "), len(pageObjs))))
	b.set(catalog, []byte(fmt.Sprintf("<< /Type /Catalog /Pages %d 0 R >>", pagesObj)))

	// ToUnicode CMap.
	var cmap bytes.Buffer
	cmap.WriteString("/CIDInit /ProcSet findresource begin\n12 dict begin\nbegincmap\n" +
		"/CIDSystemInfo << /Registry (Adobe) /Ordering (UCS) /Supplement 0 >> def\n" +
		"/CMapName /Adobe-Identity-UCS def\n/CMapType 2 def\n" +
		"1 begincodespacerange\n<0000> <FFFF>\nendcodespacerange\n")
	sorted := append([]rune(nil), runes...)
	sort.Slice(sorted, func(i, j int) bool { return cids[sorted[i]] < cids[sorted[j]] })
	for start := 0; start < len(sorted); start += 100 {
		end := min(start+100, len(sorted))
		fmt.Fprintf(&cmap, "%d beginbfchar\n", end-start)
		for _, r := range sorted[start:end] {
			fmt.Fprintf(&cmap, "<%04X> <%04X>\n", cids[r], r)
		}
		cmap.WriteString("endbfchar\n")
	}
	cmap.WriteString("endcmap\nCMapName currentdict /CMap defineresource pop\nend\nend\n")
	toUnicode := b.add(streamObject("/Filter /FlateDecode", flate(cmap.Bytes())))

	widths := make([]string, len(runes))
	for i := range widths {
		widths[i] = "1000"
	}
	descendant := b.add([]byte(fmt.Sprintf(
		"<< /Type /Font /Subtype /CIDFontType2 /BaseFont /DocTransOCR "+
			"/CIDSystemInfo << /Registry (Adobe) /Ordering (Identity) /Supplement 0 >> "+
			"/FontDescriptor << /Type /FontDescriptor /FontName /DocTransOCR /Flags 4 "+
			"/FontBBox [0 -200 1000 900] /ItalicAngle 0 /Ascent 880 /Descent -120 /CapHeight 700 /StemV 80 /XHeight 500 /AvgWidth 1000 /MaxWidth 1000 /MissingWidth 1000 >> "+
			"/DW 1000 /W [1 [%s]] >>", strings.Join(widths, " "))))
	b.set(fontObj, []byte(fmt.Sprintf(
		"<< /Type /Font /Subtype /Type0 /BaseFont /DocTransOCR /Encoding /Identity-H "+
			"/DescendantFonts [%d 0 R] /ToUnicode %d 0 R >>", descendant, toUnicode)))

	var out bytes.Buffer
	out.WriteString("%PDF-1.7\n%\xE2\xE3\xCF\xD3\n")
	offsets := make([]int, len(b.objects)+1)
	for i, body := range b.objects {
		offsets[i+1] = out.Len()
		fmt.Fprintf(&out, "%d 0 obj\n", i+1)
		out.Write(body)
		out.WriteString("\nendobj\n")
	}
	xref := out.Len()
	fmt.Fprintf(&out, "xref\n0 %d\n0000000000 65535 f \n", len(b.objects)+1)
	for i := 1; i <= len(b.objects); i++ {
		fmt.Fprintf(&out, "%010d 00000 n \n", offsets[i])
	}
	fmt.Fprintf(&out, "trailer\n<< /Size %d /Root %d 0 R >>\nstartxref\n%d\n%%%%EOF\n",
		len(b.objects)+1, catalog, xref)
	return out.Bytes(), nil
}
