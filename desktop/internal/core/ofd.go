package core

import (
	"archive/zip"
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"fmt"
	"image"
	"io"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode"
)

// OFD output follows GB/T 33190 with the same container layout the old
// Java version produced through OFDRW: OFD.xml, Doc_0/Document.xml,
// PublicRes.xml (SimSun font declaration, no embedded font file),
// DocumentRes.xml (page images + draw params) and one
// Pages/Page_N/Content.xml per page. Single-layer OFD is a full-page
// image; double-layer adds transparent (Alpha=0) TextObjects aligned
// to the OCR boxes so readers can search, select and copy the text.

type OfdOptions struct {
	Mode   string // "single" | "double"
	DPI    int    // assumed scan density for image pages, default 300
	Deskew bool   // double-layer only, same conservative rule as OCR PDF
}

func (o OfdOptions) valid() error {
	if o.Mode != "single" && o.Mode != "double" {
		return errors.New("OFD 模式需为单层或双层")
	}
	return OcrOptions{DPI: o.DPI}.valid()
}

type ofdPage struct {
	imgData    []byte
	imgFormat  string // "JPEG" | "PNG"
	imgW, imgH int
	pageWmm    float64
	pageHmm    float64
	items      []OcrItem // pixel coordinates, double-layer only
}

func fnum(v float64) string {
	s := fmt.Sprintf("%.3f", v)
	s = strings.TrimRight(s, "0")
	return strings.TrimRight(s, ".")
}

func xmlEscape(s string) string {
	var b strings.Builder
	xml.EscapeText(&b, []byte(s))
	return b.String()
}

// ofdTextLayout converts one OCR box (image pixels) into OFD text
// geometry in millimetres. Font size derives from the box height with
// the SimSun metric the old version used (ascent 1360, descent 280 per
// 1000 em); DeltaX values are scaled so the line spans the box width.
func ofdTextLayout(item OcrItem, imgW, imgH int, pageWmm, pageHmm float64) (x, y, w, h, size float64, deltas []float64, ok bool) {
	if len(item.Box) < 4 || imgW <= 0 || imgH <= 0 {
		return
	}
	minX, minY := math.Inf(1), math.Inf(1)
	maxX, maxY := math.Inf(-1), math.Inf(-1)
	for _, p := range item.Box {
		minX, maxX = math.Min(minX, p[0]), math.Max(maxX, p[0])
		minY, maxY = math.Min(minY, p[1]), math.Max(maxY, p[1])
	}
	sx, sy := pageWmm/float64(imgW), pageHmm/float64(imgH)
	x, y = minX*sx, minY*sy
	w, h = (maxX-minX)*sx, (maxY-minY)*sy
	if w <= 0 || h <= 0 {
		return
	}
	size = math.Min(h/1.08, h*1.5)
	runes := []rune(item.Text)
	if len(runes) == 0 {
		return
	}
	est := make([]float64, len(runes))
	sum := 0.0
	for i, r := range runes {
		switch {
		case r == ' ':
			est[i] = 0.3
		case unicode.Is(unicode.Han, r) || r > 0x2E7F:
			est[i] = 1
		default:
			est[i] = 0.5
		}
		sum += est[i]
	}
	if sum <= 0 {
		return
	}
	// DeltaX[i] is the advance from glyph i to glyph i+1; scale the
	// estimated advances so the whole line fills the OCR box width.
	scale := w / (sum * size)
	deltas = make([]float64, 0, len(runes)-1)
	for i := 0; i < len(runes)-1; i++ {
		deltas = append(deltas, est[i]*size*scale)
	}
	ok = true
	return
}

func isVerticalBox(w, h float64, text string) bool {
	return h > 2*w && len([]rune(text)) > 1
}

// buildOFD allocates document-wide IDs from one sequence: page entries,
// shared resources, and all page objects. MaxUnitID is the highest allocated ID.
func buildOFD(pages []ofdPage) ([]byte, error) {
	if len(pages) == 0 {
		return nil, errors.New("没有可生成 OFD 的页面")
	}
	nextID := 1
	alloc := func() int { id := nextID; nextID++; return id }
	pageIDs := make([]int, len(pages))
	for i := range pageIDs {
		pageIDs[i] = alloc()
	}
	fontID, drawOpaqueID, drawClearID := alloc(), alloc(), alloc()

	type pageXML struct {
		id      int
		content string
	}
	var docRes strings.Builder
	var pageXMLs []pageXML
	for i, pg := range pages {
		mediaID := alloc()
		ext := "jpg"
		if pg.imgFormat == "PNG" {
			ext = "png"
		}
		fmt.Fprintf(&docRes, `<ofd:MultiMedia Type="Image" Format="%s" ID="%d"><ofd:MediaFile>page_%d.%s</ofd:MediaFile></ofd:MultiMedia>`,
			pg.imgFormat, mediaID, i, ext)
		var content strings.Builder
		layerID, blockID, imageID := alloc(), alloc(), alloc()
		fmt.Fprintf(&content, `<ofd:Content><ofd:Layer Type="Body" ID="%d"><ofd:PageBlock ID="%d">`, layerID, blockID)
		fmt.Fprintf(&content, `<ofd:ImageObject ID="%d" ResourceID="%d" Boundary="0 0 %s %s" CTM="%s 0 0 %s 0 0" DrawParam="%d"/>`,
			imageID, mediaID, fnum(pg.pageWmm), fnum(pg.pageHmm), fnum(pg.pageWmm), fnum(pg.pageHmm), drawOpaqueID)
		for _, item := range pg.items {
			x, y, w, h, size, deltas, ok := ofdTextLayout(item, pg.imgW, pg.imgH, pg.pageWmm, pg.pageHmm)
			if !ok {
				continue
			}
			if isVerticalBox(w, h, item.Text) {
				runes := []rune(item.Text)
				charH := h / float64(len(runes))
				charSize := math.Min(charH/1.08, math.Min(charH*1.5, w*1.5))
				for ci, r := range runes {
					if r == ' ' {
						continue
					}
					fmt.Fprintf(&content, `<ofd:TextObject ID="%d" Boundary="%s %s %s %s" Font="%d" Size="%s" Fill="true" DrawParam="%d"><ofd:TextCode X="0" Y="%s">%s</ofd:TextCode></ofd:TextObject>`,
						alloc(), fnum(x), fnum(y+float64(ci)*charH), fnum(w), fnum(charH),
						fontID, fnum(charSize), drawClearID, fnum(charSize*0.88), xmlEscape(string(r)))
				}
				continue
			}
			var deltaStr strings.Builder
			for j, d := range deltas {
				if j > 0 {
					deltaStr.WriteByte(' ')
				}
				deltaStr.WriteString(fnum(d))
			}
			deltaAttr := ""
			if len(deltas) > 0 {
				deltaAttr = fmt.Sprintf(` DeltaX="%s"`, deltaStr.String())
			}
			fmt.Fprintf(&content, `<ofd:TextObject ID="%d" Boundary="%s %s %s %s" Font="%d" Size="%s" Fill="true" DrawParam="%d"><ofd:TextCode X="0" Y="%s"%s>%s</ofd:TextCode></ofd:TextObject>`,
				alloc(), fnum(x), fnum(y), fnum(w), fnum(h),
				fontID, fnum(size), drawClearID, fnum(size*0.88), deltaAttr, xmlEscape(item.Text))
		}
		content.WriteString(`</ofd:PageBlock></ofd:Layer></ofd:Content>`)
		area := fmt.Sprintf(`<ofd:Area><ofd:PhysicalBox>0 0 %s %s</ofd:PhysicalBox><ofd:ApplicationBox>0 0 %s %s</ofd:ApplicationBox></ofd:Area>`,
			fnum(pg.pageWmm), fnum(pg.pageHmm), fnum(pg.pageWmm), fnum(pg.pageHmm))
		pageXMLs = append(pageXMLs, pageXML{id: pageIDs[i], content: area + content.String()})
	}
	maxID := nextID - 1

	docID := make([]byte, 16)
	rand.Read(docID)
	ofdXML := `<?xml version="1.0" encoding="UTF-8"?>` +
		`<ofd:OFD xmlns:ofd="http://www.ofdspec.org/2016" Version="1.0" DocType="OFD"><ofd:DocBody><ofd:DocInfo>` +
		`<ofd:DocID>` + hex.EncodeToString(docID) + `</ofd:DocID>` +
		`<ofd:CreationDate>` + time.Now().Format("2006-01-02") + `</ofd:CreationDate>` +
		`<ofd:Creator>DocTrans</ofd:Creator></ofd:DocInfo>` +
		`<ofd:DocRoot>Doc_0/Document.xml</ofd:DocRoot></ofd:DocBody></ofd:OFD>`

	first := pages[0]
	var docXML strings.Builder
	docXML.WriteString(`<?xml version="1.0" encoding="UTF-8"?>`)
	docXML.WriteString(`<ofd:Document xmlns:ofd="http://www.ofdspec.org/2016"><ofd:CommonData>`)
	fmt.Fprintf(&docXML, `<ofd:MaxUnitID>%d</ofd:MaxUnitID>`, maxID)
	fmt.Fprintf(&docXML, `<ofd:PageArea><ofd:PhysicalBox>0 0 %s %s</ofd:PhysicalBox><ofd:ApplicationBox>0 0 %s %s</ofd:ApplicationBox></ofd:PageArea>`,
		fnum(first.pageWmm), fnum(first.pageHmm), fnum(first.pageWmm), fnum(first.pageHmm))
	docXML.WriteString(`<ofd:PublicRes>PublicRes.xml</ofd:PublicRes><ofd:DocumentRes>DocumentRes.xml</ofd:DocumentRes>`)
	docXML.WriteString(`</ofd:CommonData><ofd:Pages>`)
	for i, pg := range pageXMLs {
		fmt.Fprintf(&docXML, `<ofd:Page ID="%d" BaseLoc="Pages/Page_%d/Content.xml"/>`, pg.id, i)
	}
	docXML.WriteString(`</ofd:Pages></ofd:Document>`)

	publicRes := `<?xml version="1.0" encoding="UTF-8"?>` +
		fmt.Sprintf(`<ofd:Res xmlns:ofd="http://www.ofdspec.org/2016" BaseLoc="Res"><ofd:Fonts><ofd:Font FontName="SimSun" FamilyName="宋体" ID="%d"/></ofd:Fonts></ofd:Res>`, fontID)
	documentRes := `<?xml version="1.0" encoding="UTF-8"?>` +
		`<ofd:Res xmlns:ofd="http://www.ofdspec.org/2016" BaseLoc="Res"><ofd:MultiMedias>` + docRes.String() + `</ofd:MultiMedias>` +
		fmt.Sprintf(`<ofd:DrawParams><ofd:DrawParam ID="%d"><ofd:FillColor Value="0 0 0"/><ofd:StrokeColor Value="0 0 0"/></ofd:DrawParam>`, drawOpaqueID) +
		fmt.Sprintf(`<ofd:DrawParam ID="%d"><ofd:FillColor Value="0 0 0" Alpha="0"/><ofd:StrokeColor Value="0 0 0" Alpha="0"/></ofd:DrawParam></ofd:DrawParams></ofd:Res>`, drawClearID)

	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	write := func(name string, data []byte) error {
		w, err := zw.Create(name)
		if err != nil {
			return err
		}
		_, err = w.Write(data)
		return err
	}
	if err := write("OFD.xml", []byte(ofdXML)); err != nil {
		return nil, err
	}
	if err := write("Doc_0/Document.xml", []byte(docXML.String())); err != nil {
		return nil, err
	}
	if err := write("Doc_0/PublicRes.xml", []byte(publicRes)); err != nil {
		return nil, err
	}
	if err := write("Doc_0/DocumentRes.xml", []byte(documentRes)); err != nil {
		return nil, err
	}
	for i, pg := range pages {
		ext := "jpg"
		if pg.imgFormat == "PNG" {
			ext = "png"
		}
		if err := write(fmt.Sprintf("Doc_0/Res/page_%d.%s", i, ext), pg.imgData); err != nil {
			return nil, err
		}
		content := `<?xml version="1.0" encoding="UTF-8"?>` +
			`<ofd:Page xmlns:ofd="http://www.ofdspec.org/2016">` + pageXMLs[i].content + `</ofd:Page>`
		if err := write(fmt.Sprintf("Doc_0/Pages/Page_%d/Content.xml", i), []byte(content)); err != nil {
			return nil, err
		}
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// validateOFD checks the container the way the old OfdValidator did,
// plus resource references: ZIP entries unique and readable, OFD.xml /
// Document.xml / every Content.xml well-formed, page count matches,
// every MultiMedia file present, global IDs and typed references valid,
// exact MaxUnitID, and the generated GB/T 33190-2016 declaration/ordering.
func validateOFD(data []byte, expectedPages int) error {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return fmt.Errorf("OFD 容器不可读：%w", err)
	}
	entries := map[string]*zip.File{}
	for _, f := range zr.File {
		if strings.HasSuffix(f.Name, "/") {
			continue
		}
		if entries[f.Name] != nil {
			return fmt.Errorf("OFD 存在重复条目：%s", f.Name)
		}
		entries[f.Name] = f
		rc, err := f.Open()
		if err != nil {
			return fmt.Errorf("OFD 条目损坏（%s）：%w", f.Name, err)
		}
		_, readErr := io.Copy(io.Discard, rc)
		closeErr := rc.Close()
		if readErr != nil || closeErr != nil {
			return fmt.Errorf("OFD ZIP 条目读取失败：%s：%w", f.Name, errors.Join(readErr, closeErr))
		}
	}
	readXML := func(name string) ([]byte, error) {
		f := entries[name]
		if f == nil {
			return nil, fmt.Errorf("OFD 缺少关键条目：%s", name)
		}
		rc, err := f.Open()
		if err != nil {
			return nil, err
		}
		defer rc.Close()
		var buf bytes.Buffer
		if _, err := buf.ReadFrom(rc); err != nil {
			return nil, err
		}
		dec := xml.NewDecoder(bytes.NewReader(buf.Bytes()))
		for {
			_, err := dec.Token()
			if err != nil {
				if err == io.EOF {
					break
				}
				return nil, fmt.Errorf("OFD XML 不合法（%s）：%w", name, err)
			}
		}
		return buf.Bytes(), nil
	}
	ofdData, err := readXML("OFD.xml")
	if err != nil {
		return err
	}
	docData, err := readXML("Doc_0/Document.xml")
	if err != nil {
		return err
	}
	declared, err := ofdGeneratedDeclaration(ofdData, docData)
	if err != nil {
		return err
	}
	identities := ofdGeneratedIDs{ids: make(map[uint64]ofdGeneratedIdentity)}
	if err := identities.collect(docData, "Doc_0/Document.xml"); err != nil {
		return err
	}
	pageLocs := xmlAttrs(docData, "Page", "BaseLoc")
	if len(pageLocs) == 0 {
		return errors.New("OFD Document.xml 中没有页面")
	}
	if expectedPages > 0 && len(pageLocs) != expectedPages {
		return fmt.Errorf("OFD 页数与源文件不一致：产物 %d 页，源文件 %d 页", len(pageLocs), expectedPages)
	}
	resData, err := readXML("Doc_0/DocumentRes.xml")
	if err != nil {
		return err
	}
	if err := identities.collect(resData, "Doc_0/DocumentRes.xml"); err != nil {
		return err
	}
	mediaFiles := xmlElemTexts(resData, "MediaFile")
	if len(mediaFiles) != len(xmlAttrs(resData, "MultiMedia", "ID")) {
		return errors.New("OFD 图片资源缺少文件入口")
	}
	for _, name := range mediaFiles {
		if entries["Doc_0/Res/"+name] == nil {
			return fmt.Errorf("OFD 资源文件缺失：Doc_0/Res/%s", name)
		}
	}
	pubData, err := readXML("Doc_0/PublicRes.xml")
	if err != nil {
		return err
	}
	if err := identities.collect(pubData, "Doc_0/PublicRes.xml"); err != nil {
		return err
	}
	for _, loc := range pageLocs {
		content, err := readXML("Doc_0/" + loc)
		if err != nil {
			return err
		}
		if err := identities.collect(content, "Doc_0/"+loc); err != nil {
			return err
		}
	}
	return identities.validate(declared)
}

// ID checking is intentionally limited to the single-document export profile
// produced by buildOFD, not a general-purpose OFD reader or an XSD validator.
// GB/T 33190-2016 tables 2/6 and appendices A.1/A.2 require the document-wide
// positive ST_ID space, MaxUnitID and CommonData order, and version 1.0.
type ofdGeneratedIdentity struct {
	kind, part string
}
type ofdGeneratedReference struct {
	id                    uint64
	kind, part, attribute string
}
type ofdGeneratedIDs struct {
	ids  map[uint64]ofdGeneratedIdentity
	refs []ofdGeneratedReference
	max  uint64
}

func parseOFDUnitID(s string) (uint64, error) {
	n, err := strconv.ParseUint(strings.TrimSpace(s), 10, 32)
	if err != nil || n == 0 {
		return 0, fmt.Errorf("OFD 标识必须为非零无符号 32 位整数：%q", s)
	}
	return n, nil
}

func (v *ofdGeneratedIDs) collect(data []byte, part string) error {
	dec := xml.NewDecoder(bytes.NewReader(data))
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		elem, ok := tok.(xml.StartElement)
		if !ok {
			continue
		}
		kind := elem.Name.Local
		attrs := map[string]string{}
		for _, a := range elem.Attr {
			if a.Name.Space == "" {
				if _, exists := attrs[a.Name.Local]; exists {
					return fmt.Errorf("OFD 重复 XML 属性：%s %s", part, a.Name.Local)
				}
				attrs[a.Name.Local] = a.Value
			}
		}
		// In this profile the Page element in Document.xml defines the page
		// ID; the root in each Content.xml describes that same page, not a
		// second object. Resources and graphics each define their own ID.
		required := kind == "Page" && part == "Doc_0/Document.xml"
		if required && strings.TrimSpace(attrs["BaseLoc"]) == "" {
			return fmt.Errorf("OFD 页面缺少 BaseLoc：%s", part)
		}
		switch kind {
		case "Font", "DrawParam", "MultiMedia", "Layer", "PageBlock", "ImageObject", "TextObject", "PathObject", "CompositeObject":
			required = true
		}
		raw, hasID := attrs["ID"]
		if required || hasID {
			id, err := parseOFDUnitID(raw)
			if err != nil {
				return fmt.Errorf("%s %s: %w", part, kind, err)
			}
			if previous, exists := v.ids[id]; exists {
				return fmt.Errorf("OFD 重复标识 %d：%s/%s，%s/%s", id, previous.part, previous.kind, part, kind)
			}
			v.ids[id] = ofdGeneratedIdentity{kind, part}
			if id > v.max {
				v.max = id
			}
		}
		addRef := func(attr, target, resourcePart string, must bool) error {
			raw, present := attrs[attr]
			if !must && !present {
				return nil
			}
			id, err := parseOFDUnitID(raw)
			if err != nil {
				return fmt.Errorf("%s %s.%s: %w", part, kind, attr, err)
			}
			v.refs = append(v.refs, ofdGeneratedReference{id, target, resourcePart, part + " " + kind + "." + attr})
			return nil
		}
		if kind == "ImageObject" {
			if err := addRef("ResourceID", "MultiMedia", "Doc_0/DocumentRes.xml", true); err != nil {
				return err
			}
		}
		if kind == "TextObject" {
			if err := addRef("Font", "Font", "Doc_0/PublicRes.xml", true); err != nil {
				return err
			}
		}
		// This exporter uses an explicit draw parameter for each image and
		// transparent text object, although it is optional in generic OFD.
		if err := addRef("DrawParam", "DrawParam", "Doc_0/DocumentRes.xml", kind == "ImageObject" || kind == "TextObject"); err != nil {
			return err
		}
	}
}

func (v *ofdGeneratedIDs) validate(declared uint64) error {
	if declared != v.max {
		return fmt.Errorf("OFD MaxUnitID=%d，与实际最大标识 %d 不一致", declared, v.max)
	}
	for _, ref := range v.refs {
		id, exists := v.ids[ref.id]
		if !exists || id.kind != ref.kind || id.part != ref.part {
			return fmt.Errorf("OFD 引用未定义或类型错误：%s=%d（应为 %s）", ref.attribute, ref.id, ref.kind)
		}
	}
	return nil
}

func ofdGeneratedDeclaration(ofdData, docData []byte) (uint64, error) {
	const ns = "http://www.ofdspec.org/2016"
	var root struct {
		XMLName xml.Name
		Version string `xml:"Version,attr"`
		DocType string `xml:"DocType,attr"`
		Body    []struct {
			Root string `xml:"DocRoot"`
		} `xml:"DocBody"`
	}
	if err := xml.Unmarshal(ofdData, &root); err != nil {
		return 0, err
	}
	if root.XMLName != (xml.Name{Space: ns, Local: "OFD"}) || root.Version != "1.0" || root.DocType != "OFD" || len(root.Body) != 1 || strings.TrimSpace(root.Body[0].Root) != "Doc_0/Document.xml" {
		return 0, errors.New("OFD 版本声明或文档入口不符合 GB/T 33190-2016 输出格式")
	}
	var doc struct {
		XMLName xml.Name
		Common  []struct {
			Children []struct {
				XMLName xml.Name
				Text    string `xml:",chardata"`
			} `xml:",any"`
		} `xml:"CommonData"`
	}
	if err := xml.Unmarshal(docData, &doc); err != nil {
		return 0, err
	}
	// buildOFD emits exactly one PageArea and resource file of each kind.
	// The mandatory MaxUnitID must be the first CommonData child (A.2).
	want := []string{"MaxUnitID", "PageArea", "PublicRes", "DocumentRes"}
	if doc.XMLName != (xml.Name{Space: ns, Local: "Document"}) || len(doc.Common) != 1 || len(doc.Common[0].Children) != len(want) {
		return 0, errors.New("OFD CommonData 结构不完整")
	}
	children := doc.Common[0].Children
	for i, name := range want {
		if children[i].XMLName != (xml.Name{Space: ns, Local: name}) {
			return 0, fmt.Errorf("OFD CommonData 第 %d 个节点应为 %s", i+1, name)
		}
	}
	if strings.TrimSpace(children[2].Text) != "PublicRes.xml" || strings.TrimSpace(children[3].Text) != "DocumentRes.xml" {
		return 0, errors.New("OFD CommonData 资源入口不匹配")
	}
	return parseOFDUnitID(children[0].Text)
}

func xmlAttrs(data []byte, elem, attr string) []string {
	var out []string
	dec := xml.NewDecoder(bytes.NewReader(data))
	for {
		tok, err := dec.Token()
		if err != nil {
			return out
		}
		if se, ok := tok.(xml.StartElement); ok && se.Name.Local == elem {
			for _, a := range se.Attr {
				if a.Name.Local == attr {
					out = append(out, a.Value)
				}
			}
		}
	}
}

func xmlElemTexts(data []byte, elem string) []string {
	var out []string
	dec := xml.NewDecoder(bytes.NewReader(data))
	in := false
	for {
		tok, err := dec.Token()
		if err != nil {
			return out
		}
		switch t := tok.(type) {
		case xml.StartElement:
			in = t.Name.Local == elem
		case xml.CharData:
			if in {
				out = append(out, strings.TrimSpace(string(t)))
				in = false
			}
		}
	}
}

// ---- page preparation ----

func dpiOrDefault(dpi int) int {
	if dpi == 0 {
		return 300
	}
	return dpi
}

// ofdImagePages decodes one image file into a single OFD page,
// OCRing it first in double-layer mode.
func ofdImagePages(engine OcrEngine, file File, opts OfdOptions, tmpDir string) ([]ofdPage, error) {
	data, err := readChecked(file)
	if err != nil {
		return nil, err
	}
	var pages []ofdPage
	_, err = visitFrames(data, func(img image.Image) error {
		one, e := ofdRasterFrame(engine, img, opts, tmpDir)
		if e == nil {
			pages = append(pages, one...)
		}
		return e
	})
	if err != nil {
		return nil, err
	}
	return pages, nil
}

func ofdRasterFrame(engine OcrEngine, img image.Image, opts OfdOptions, tmpDir string) ([]ofdPage, error) {
	var err error
	b := img.Bounds()
	if b.Dx() <= 0 || b.Dy() <= 0 || int64(b.Dx())*int64(b.Dy()) > 80000000 {
		return nil, errors.New("单张图片超过 8000 万像素或尺寸无效")
	}
	final := toNRGBA(img)
	var items []OcrItem
	if opts.Mode == "double" {
		final, items, err = recognizePage(engine, final, tmpDir, opts.Deskew)
		if err != nil {
			return nil, err
		}
	}
	jpegData, err := encodeJPEG(final)
	if err != nil {
		return nil, err
	}
	w, h := final.Bounds().Dx(), final.Bounds().Dy()
	dpi := float64(dpiOrDefault(opts.DPI))
	return []ofdPage{{imgData: jpegData, imgFormat: "JPEG", imgW: w, imgH: h,
		pageWmm: float64(w) * 25.4 / dpi, pageHmm: float64(h) * 25.4 / dpi,
		items: items}}, nil
}

// Rebuild searchable output only when an existing text layer is not at risk.
func ofdPdfPages(engine OcrEngine, file File, opts OfdOptions, tmpDir string, step func(string), cancelled func() bool) ([]ofdPage, error) {
	if opts.Mode == "double" {
		p, e := ocrPdfFile(engine, file, OcrOptions{DPI: opts.DPI, Deskew: opts.Deskew}, tmpDir, step, cancelled)
		if e != nil {
			return nil, e
		}
		return ocrPagesToOfd(p), nil
	}
	return singleLayerPDF(file, opts.DPI, step, cancelled)
}

func ocrPagesToOfd(pages []ocrPage) []ofdPage {
	out := make([]ofdPage, len(pages))
	for i, p := range pages {
		out[i] = ofdPage{imgData: p.jpegData, imgFormat: "JPEG", imgW: p.imgW, imgH: p.imgH,
			pageWmm: p.pageW * 25.4 / 72, pageHmm: p.pageH * 25.4 / 72, items: p.items}
	}
	return out
}

// RunOfd converts a batch of images/PDFs to single- or double-layer
// OFD in a fresh folder under parent. Originals are never modified;
// one bad file does not stop the batch; cancelling removes the whole
// result folder; every product passes structural validation before
// it is kept.
func RunOfd(files []File, opts OfdOptions, parent string, engine OcrEngine,
	step func(string), cancelled func() bool) (Result, error) {
	if len(files) == 0 {
		return Result{}, errors.New("请添加图片或 PDF")
	}
	if err := opts.valid(); err != nil {
		return Result{}, err
	}
	if opts.Mode == "double" && engine == nil {
		return Result{}, errors.New(CheckOcr().Message)
	}
	dir, err := os.MkdirTemp(parent, "DocTrans-")
	if err != nil {
		return Result{}, err
	}
	keep := false
	defer func() {
		if !keep {
			os.RemoveAll(dir)
		}
	}()
	used := map[string]bool{}
	var failures []string
	var result Result
	for i, file := range files {
		if cancelled != nil && cancelled() {
			return Result{}, errors.New("已取消，未保留本批次结果")
		}
		step(fmt.Sprintf("OFD %d / %d：%s", i+1, len(files), filepath.Base(file.Path)))
		var pages []ofdPage
		var err error
		ext := strings.ToLower(filepath.Ext(file.Path))
		switch ext {
		case ".pdf":
			pages, err = ofdPdfPages(engine, file, opts, dir, step, cancelled)
		case ".jpg", ".jpeg", ".png", ".bmp", ".tif", ".tiff":
			pages, err = ofdImagePages(engine, file, opts, dir)
		default:
			err = fmt.Errorf("OFD 输出不支持 %s 文件（Office 文档请用「Office 转换」）", ext)
		}
		if err == nil {
			var data []byte
			data, err = buildOFD(pages)
			if err == nil {
				err = validateOFD(data, len(pages))
			}
			if err == nil {
				name := uniqueName(used, file.Path, ".ofd", "ofd")
				err = os.WriteFile(filepath.Join(dir, name), data, 0600)
				if err == nil {
					result.Done++
					result.Pages += len(pages)
					result.Bytes += int64(len(data))
					continue
				}
			}
		}
		if cancelled != nil && cancelled() {
			return Result{}, errors.New("已取消，未保留本批次结果")
		}
		result.Failed++
		if len(failures) < 5 {
			failures = append(failures, fmt.Sprintf("%s（%s）", filepath.Base(file.Path), err))
		}
	}
	if result.Done == 0 {
		return Result{}, fmt.Errorf("没有文件转换成功：%s", strings.Join(failures, "；"))
	}
	result.Dir = dir
	layer := "单层"
	if opts.Mode == "double" {
		layer = "双层"
	}
	result.Message = fmt.Sprintf("成功 %d 个%s OFD、%d 页", result.Done, layer, result.Pages)
	if result.Failed > 0 {
		result.Message += fmt.Sprintf("，失败 %d 个：%s", result.Failed, strings.Join(failures, "；"))
	}
	keep = true
	return result, nil
}

func uniqueName(used map[string]bool, srcPath, ext, fallback string) string {
	base := strings.TrimSuffix(filepath.Base(srcPath), filepath.Ext(srcPath))
	if base == "" {
		base = fallback
	}
	name := base + ext
	for n := 2; used[strings.ToLower(name)]; n++ {
		name = fmt.Sprintf("%s-%d%s", base, n, ext)
	}
	used[strings.ToLower(name)] = true
	return name
}
