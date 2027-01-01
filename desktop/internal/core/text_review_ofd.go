package core

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"path"
	"strings"
)

type ofdTextReview struct {
	files     map[string]*zip.File
	locations []string
	signature bool
}

func (d *ofdTextReview) pages() int   { return len(d.locations) }
func (d *ofdTextReview) signed() bool { return d.signature }
func (d *ofdTextReview) close()       {}
func reviewOfdLocation(parent, loc string) (string, error) {
	loc = strings.TrimSpace(loc)
	if loc == "" || strings.ContainsAny(loc, "\\:\x00") {
		return "", errors.New("OFD 内部位置无效")
	}
	for _, part := range strings.Split(loc, "/") {
		if part == ".." {
			return "", errors.New("OFD 内部位置超出文档目录")
		}
	}
	if strings.HasPrefix(loc, "/") {
		parent = ""
		loc = strings.TrimLeft(loc, "/")
	}
	full := path.Join(parent, loc)
	if full == "." || strings.HasPrefix(full, "../") || strings.HasPrefix(full, "/") {
		return "", errors.New("OFD 内部位置无效")
	}
	return full, nil
}
func (d *ofdTextReview) read(name string) ([]byte, error) {
	f := d.files[name]
	const limit = 64 << 20
	if f == nil || f.UncompressedSize64 > limit {
		return nil, errors.New("OFD 缺少关键 XML 或 XML 过大")
	}
	rc, e := f.Open()
	if e != nil {
		return nil, errors.New("OFD 条目无法读取（可能已加密或损坏）")
	}
	defer rc.Close()
	b, e := io.ReadAll(io.LimitReader(rc, int64(f.UncompressedSize64)+1))
	if e != nil || uint64(len(b)) != f.UncompressedSize64 || len(b) > limit {
		return nil, errors.New("OFD 条目未完整读取或校验失败")
	}
	return b, nil
}
func reviewOFDXML(data []byte, root string, visitor func(xml.Token) error) error {
	dec := xml.NewDecoder(bytes.NewReader(data))
	depth := 0
	seen := false
	for {
		t, e := dec.Token()
		if e == io.EOF {
			break
		}
		if e != nil {
			return errors.New("OFD XML 无法完整解析")
		}
		switch v := t.(type) {
		case xml.StartElement:
			if depth == 0 {
				if seen || v.Name.Local != root {
					return errors.New("OFD XML 根节点无效")
				}
				seen = true
			}
			depth++
			if depth > 128 {
				return errors.New("OFD XML 结构层次过深")
			}
			n := strings.ToLower(v.Name.Local)
			if strings.Contains(n, "encrypt") || strings.Contains(n, "cipher") || strings.Contains(n, "password") || n == "permissions" || n == "permission" {
				return errors.New("发现 OFD 加密或声明的文档权限限制；不读取文字层")
			}
			switch n {
			case "template", "templatepage", "annotations", "actions", "compositeobject":
				return errors.New("OFD 含模板、批注、交互或复合对象，暂不能完整核实文字层")
			}
		case xml.EndElement:
			depth--
		case xml.CharData:
			if depth == 0 && strings.TrimSpace(string(v)) != "" {
				return errors.New("OFD XML 存在额外根外内容")
			}
		case xml.Directive:
			return errors.New("OFD XML 含不受支持的声明")
		case xml.ProcInst:
			if v.Target != "xml" || seen {
				return errors.New("OFD XML 含不受支持的处理指令")
			}
		}
		if visitor != nil {
			if e = visitor(t); e != nil {
				return e
			}
		}
	}
	if !seen || depth != 0 {
		return errors.New("OFD XML 不完整")
	}
	return nil
}
func openTextReviewOFD(data []byte) (*ofdTextReview, error) {
	z, e := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if e != nil {
		return nil, errors.New("OFD 容器损坏或无法读取")
	}
	if len(z.File) > 10000 {
		return nil, errors.New("OFD 容器条目过多")
	}
	d := &ofdTextReview{files: map[string]*zip.File{}}
	seen := map[string]bool{}
	for _, f := range z.File {
		n := strings.ToLower(f.Name)
		if f.Flags&(1|0x40) != 0 || strings.Contains(n, "encrypt") || strings.Contains(n, "cipher") || strings.Contains(n, "password") {
			return nil, errors.New("OFD 含加密条目或加密信息；不读取文字层")
		}
		if strings.Contains(n, "signature") || strings.Contains(n, "/signs/") {
			d.signature = true
		}
		if strings.HasSuffix(f.Name, "/") {
			continue
		}
		clean, e := reviewOfdLocation("", f.Name)
		if e != nil || clean != f.Name || seen[n] {
			return nil, errors.New("OFD 内部条目重复或位置不规范")
		}
		seen[n] = true
		d.files[f.Name] = f
	}
	root, e := d.read("OFD.xml")
	if e != nil {
		return nil, e
	}
	if e = reviewOFDXML(root, "OFD", nil); e != nil {
		return nil, e
	}
	var ofd struct {
		Bodies []struct {
			Root       string `xml:"DocRoot"`
			Signatures string `xml:"Signatures"`
		} `xml:"DocBody"`
	}
	if e = xml.Unmarshal(root, &ofd); e != nil || len(ofd.Bodies) != 1 {
		return nil, errors.New("只支持可确认单份文档页目录的普通 OFD")
	}
	if ofd.Bodies[0].Signatures != "" {
		d.signature = true
	}
	docName, e := reviewOfdLocation("", ofd.Bodies[0].Root)
	if e != nil {
		return nil, e
	}
	doc, e := d.read(docName)
	if e != nil {
		return nil, e
	}
	if e = reviewOFDXML(doc, "Document", nil); e != nil {
		return nil, e
	}
	var tree struct {
		Pages []struct {
			Loc string `xml:"BaseLoc,attr"`
			ID  string `xml:"ID,attr"`
		} `xml:"Pages>Page"`
	}
	if e = xml.Unmarshal(doc, &tree); e != nil || len(tree.Pages) < 1 || len(tree.Pages) > reviewPageLimit {
		return nil, errors.New("无法确认 OFD 页目录，或页数超过 1000")
	}
	used, ids := map[string]bool{}, map[string]bool{}
	dir := path.Dir(docName)
	xmlTotal := uint64(len(root) + len(doc))
	for i, p := range tree.Pages {
		loc, e := reviewOfdLocation(dir, p.Loc)
		if e != nil || used[loc] || p.ID == "" || ids[p.ID] || d.files[loc] == nil {
			return nil, fmt.Errorf("OFD 第 %d 页的位置或页标识不完整", i+1)
		}
		size := d.files[loc].UncompressedSize64
		if size > 64<<20 || xmlTotal > 128<<20 || size > (128<<20)-xmlTotal {
			return nil, errors.New("OFD 页面 XML 总量超过 128 MiB 安全上限")
		}
		xmlTotal += size
		used[loc] = true
		ids[p.ID] = true
		d.locations = append(d.locations, loc)
	}
	return d, nil
}
func (d *ofdTextReview) page(n int) (TextReviewPage, error) {
	content, e := d.read(d.locations[n-1])
	if e != nil {
		return TextReviewPage{}, e
	}
	objects := 0
	textObjects := 0
	inText := false
	hasCode := false
	inContent := 0
	e = reviewOFDXML(content, "Page", func(token xml.Token) error {
		switch v := token.(type) {
		case xml.StartElement:
			n := v.Name.Local
			if n == "Content" {
				inContent++
			}
			switch n {
			case "TextObject":
				if inText {
					return errors.New("OFD 文字对象嵌套，无法完整提取")
				}
				objects++
				textObjects++
				inText = true
				hasCode = false
			case "TextCode":
				if !inText {
					return errors.New("OFD 文字运行位置无效")
				}
				hasCode = true
			case "ImageObject", "PathObject":
				objects++
			default:
				if inContent > 0 && !inText {
					switch n {
					case "Content", "Layer", "PageBlock", "AbbreviatedData", "StrokeColor", "FillColor", "Clips", "Clip", "Area", "Path", "Color", "Segment", "AxialShd", "RadialShd":
					default:
						return errors.New("OFD 页面含无法核实的内容结构")
					}
				}
			}
		case xml.EndElement:
			switch v.Name.Local {
			case "Content":
				inContent--
			case "TextObject":
				if !inText || !hasCode {
					return errors.New("OFD 文字对象缺少 TextCode；不导出部分文字")
				}
				inText = false
			}
		}
		return nil
	})
	if e != nil {
		return TextReviewPage{}, e
	}
	// Same page-object extraction and line order as offline fulltext index.
	// No OCR, no rasterization and no persistent index writes.
	raw, e := ofdPageText(content)
	if e != nil {
		return TextReviewPage{}, e
	}
	text, e := reviewText(raw)
	if e != nil {
		return TextReviewPage{}, e
	}
	if strings.TrimSpace(text) != "" {
		return TextReviewPage{Status: "text", Text: text, Message: "按文字对象在页内的存储顺序提取，不能保证视觉阅读顺序"}, nil
	}
	if textObjects > 0 {
		return TextReviewPage{}, errors.New("发现 OFD 文字对象，但没有可核实的非空字符")
	}
	if objects == 0 {
		return TextReviewPage{Status: "blank", Message: "未发现页面绘制对象（结构空白）"}, nil
	}
	return TextReviewPage{Status: "no-text", Message: "本页仅发现非文字绘制对象；不表示视觉空白"}, nil
}
