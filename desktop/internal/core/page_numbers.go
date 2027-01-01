package core

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/pdfcpu/pdfcpu/pkg/api"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/types"
)

const pageNumberMargin = 24 // points, roughly 8.5 mm.
const numberPageLimit = 2000

// PageNumberOptions applies to physical page positions (one-based), not a
// document's optional custom page labels.
type PageNumberOptions struct {
	First, Last, Start, FontSize int
	Position                     string // left, center, right
}
type PageNumberInfo struct {
	Version string
	Pages   int
	Margin  int
}
type NumberedPDFResult struct {
	Result
	Numbered int
	FileName string
}

func numberInput(q *Queue, id int) ([]byte, string, error) {
	items, e := q.Inputs(id)
	if e != nil || len(items) != 1 || !strings.EqualFold(filepath.Ext(items[0].Path), ".pdf") {
		return nil, "", errors.New("请单独选择一份已扫描的 PDF")
	}
	const limit = 128 << 20
	f := items[0]
	if f.Size < 1 || f.Size > limit {
		return nil, "", errors.New("添加页码暂支持 128 MB 以内的 PDF")
	}
	h, _, e := openWatchFile(f.Path)
	if e != nil {
		return nil, "", errors.New("源文件不可读取，请重新选择 PDF")
	}
	defer h.Close()
	st, e := h.Stat()
	if e != nil || st.Size() != f.Size {
		return nil, "", errors.New("文件已变化，请重新扫描")
	}
	b, e := io.ReadAll(io.LimitReader(h, limit+1))
	if e != nil || int64(len(b)) != f.Size {
		return nil, "", errors.New("无法完整读取 PDF，请重新扫描")
	}
	st2, e := h.Stat()
	current, e2 := os.Lstat(f.Path)
	if e != nil || e2 != nil || !st2.ModTime().Equal(st.ModTime()) || !os.SameFile(st, current) || st2.Size() != st.Size() {
		return nil, "", errors.New("读取时源文件已变化，请重新选择")
	}
	return b, fmt.Sprintf("%x", sha256.Sum256(b)), nil
}
func numberContext(data []byte) (*model.Context, error) {
	// pdfcpu may omit direct or historical trailer encryption markers. Use
	// the same fail-closed trailer protection used by reviewed duplex merge,
	// before opening any page content.
	if err := checkDuplexEncryption(data); err != nil {
		return nil, err
	}
	conf := model.NewDefaultConfiguration()
	conf.Cmd = model.ADDWATERMARKS
	conf.Offline = true
	ctx, e := api.ReadContext(bytes.NewReader(data), conf)
	if e != nil {
		return nil, errors.New("无法打开 PDF；如已设置密码或有损坏，请使用未加密且可正常打开的副本")
	}
	if ctx.Encrypt != nil || ctx.E != nil {
		return nil, errors.New("该 PDF 已加密，不能添加页码；未尝试密码或解除保护")
	}
	if _, e = ctx.Catalog(); e != nil {
		return nil, errors.New("无法读取 PDF 文档目录")
	}
	if e = checkPDFRewrite(ctx); e != nil {
		return nil, e
	}

	for _, key := range []string{"AcroForm", "XFA", "Collection", "OCProperties", "OpenAction", "AA"} {
		if _, present := ctx.RootDict.Find(key); present {
			return nil, errors.New("该 PDF 含表单、交互动作、文件组合或可选图层；为避免文档功能变化，暂不支持添加页码")
		}
	}
	if raw, ok := ctx.RootDict.Find("Names"); ok {
		d, e := ctx.DereferenceDict(raw)
		if e != nil {
			return nil, e
		}
		for _, k := range []string{"EmbeddedFiles", "JavaScript"} {
			if _, exists := d.Find(k); exists {
				return nil, errors.New("含嵌入附件或脚本的 PDF 暂不支持")
			}
		}
	}
	if raw, ok := ctx.RootDict.Find("Metadata"); ok {
		md, _, e := ctx.DereferenceStreamDict(raw)
		if e != nil || md == nil {
			return nil, errors.New("无法确认 PDF 元数据")
		}
		if e = md.Decode(); e != nil {
			return nil, errors.New("无法确认 PDF 元数据")
		}
		x := strings.ToLower(strings.ReplaceAll(string(md.Content), "\x00", ""))
		for _, marker := range []string{"pdfa/ns/id", "pdfua/ns/id", "pdfx/ns/id", "pdfaid:", "pdfuaid:", "pdfxid:"} {
			if strings.Contains(x, marker) {
				return nil, errors.New("该文档声明 PDF/A、PDF/UA 或 PDF/X 规范；本工具不改写这类标准文档")
			}
		}
	}
	if raw, ok := ctx.RootDict.Find("OutputIntents"); ok {
		list, e := ctx.DereferenceArray(raw)
		if e != nil {
			return nil, e
		}
		for _, v := range list {
			d, e := ctx.DereferenceDict(v)
			if e != nil {
				return nil, e
			}
			if raw, ok := d.Find("S"); ok {
				kind, e := ctx.Dereference(raw)
				if e != nil {
					return nil, e
				}
				if n, ok := kind.(types.Name); ok && (n == "GTS_PDFA1" || n == "GTS_PDFX") {
					return nil, errors.New("该文件包含 PDF/A 或 PDF/X 输出规范，暂不支持")
				}
			}
		}
	}
	if ctx.Info != nil {
		info, e := ctx.DereferenceDict(*ctx.Info)
		if e != nil {
			return nil, e
		}
		if _, ok := info.Find("GTS_PDFXVersion"); ok {
			return nil, errors.New("PDF/X 标准文件暂不支持")
		}
	}
	if e = api.ValidateContext(ctx); e != nil {
		return nil, errors.New("PDF 结构校验失败；请检查原文档")
	}
	if ctx.PageCount < 1 || ctx.PageCount > numberPageLimit {
		return nil, errors.New("添加页码暂支持 1 至 2000 页")
	}
	for i := 1; i <= ctx.PageCount; i++ {
		if e := checkIndexPageContent(ctx, i); e != nil {
			return nil, fmt.Errorf("PDF 第 %d 页内容无法核实，不能添加页码：%w", i, e)
		}
		d, _, a, e := ctx.PageDict(i, false)
		if e != nil {
			return nil, e
		}
		if _, _, _, e = numberGeometry(d, a, ctx); e != nil {
			return nil, fmt.Errorf("第 %d 页：%w", i, e)
		}
		if _, ok := d.Find("AA"); ok {
			return nil, errors.New("含页面附加动作的 PDF 暂不支持")
		}
		if annots, ok := d.Find("Annots"); ok {
			list, e := ctx.DereferenceArray(annots)
			if e != nil {
				return nil, e
			}
			for _, annot := range list {
				v, e := ctx.DereferenceDict(annot)
				if e != nil {
					return nil, e
				}
				if t := v.Subtype(); t == nil || *t != "Link" {
					return nil, errors.New("含复杂批注、小组件或交互表单的 PDF 暂不支持")
				}
				if _, exists := v.Find("AA"); exists {
					return nil, errors.New("含交互批注动作的 PDF 暂不支持")
				}
				if raw, exists := v.Find("A"); exists {
					action, e := ctx.DereferenceDict(raw)
					if e != nil {
						return nil, e
					}
					kind, e := ctx.Dereference(action["S"])
					if e != nil {
						return nil, e
					}
					n, ok := kind.(types.Name)
					if !ok || (n != "GoTo" && n != "URI") {
						return nil, errors.New("含复杂链接动作的 PDF 暂不支持")
					}
					if _, next := action.Find("Next"); next {
						return nil, errors.New("含连续链接动作的 PDF 暂不支持")
					}
				}
			}
		}
	}
	return ctx, nil
}
func numberGeometry(d types.Dict, p *model.InheritedPageAttrs, ctx *model.Context) (float64, float64, string, error) {
	bad := func() (float64, float64, string, error) {
		return 0, 0, "", errors.New("页面尺寸、边界或旋转方式暂不支持")
	}
	if p == nil || p.MediaBox == nil {
		return bad()
	}
	if o, ok := d.Find("UserUnit"); ok {
		v, e := ctx.DereferenceNumber(o)
		if e != nil || v != 1 {
			return bad()
		}
	}
	m := p.MediaBox
	b := m
	if p.CropBox != nil {
		b = p.CropBox
	}
	x0, y0 := math.Max(m.LL.X, b.LL.X), math.Max(m.LL.Y, b.LL.Y)
	x1, y1 := math.Min(m.UR.X, b.UR.X), math.Min(m.UR.Y, b.UR.Y)
	w, h := x1-x0, y1-y0
	for _, v := range []float64{x0, y0, x1, y1, w, h} {
		if math.IsNaN(v) || math.IsInf(v, 0) || math.Abs(v) > 1e6 {
			return bad()
		}
	}
	if w < 1 || h < 1 || w > 14400 || h > 14400 {
		return bad()
	}
	// Inverse visual rotation: numbered text reads left to right with the
	// page displayed normally, including negative/nonzero crop origins.
	switch ((p.Rotate % 360) + 360) % 360 {
	case 0:
		return w, h, fmt.Sprintf("1 0 0 1 %.6f %.6f", x0, y0), nil
	case 90:
		return h, w, fmt.Sprintf("0 1 -1 0 %.6f %.6f", x1, y0), nil
	case 180:
		return w, h, fmt.Sprintf("-1 0 0 -1 %.6f %.6f", x1, y1), nil
	case 270:
		return h, w, fmt.Sprintf("0 -1 1 0 %.6f %.6f", x0, y1), nil
	default:
		return bad()
	}
}

func (q *Queue) PageNumberInfo(id int) (v PageNumberInfo, err error) {
	defer func() {
		if recover() != nil {
			v = PageNumberInfo{}
			err = errors.New("无法检查 PDF，未修改原件")
		}
	}()
	data, version, e := numberInput(q, id)
	if e != nil {
		return v, e
	}
	ctx, e := numberContext(data)
	if e != nil {
		return v, e
	}
	return PageNumberInfo{Version: version, Pages: ctx.PageCount, Margin: pageNumberMargin}, nil
}
func (o PageNumberOptions) check(count int) error {
	if o.First < 1 || o.Last < o.First || o.Last > count || o.Start < 1 || o.Start > 999999 || o.Start+o.Last-o.First > 999999 {
		return errors.New("页码范围或起始编号无效（编号不超过 999999）")
	}
	if o.FontSize < 8 || o.FontSize > 18 {
		return errors.New("字号需为 8 至 18 磅")
	}
	if o.Position != "left" && o.Position != "center" && o.Position != "right" {
		return errors.New("页脚位置无效")
	}
	return nil
}
func addNumberStream(ctx *model.Context, s string) (types.IndirectRef, error) {
	sd, e := ctx.NewStreamDictForBuf([]byte(s))
	if e != nil {
		return types.IndirectRef{}, e
	}
	if e = sd.Encode(); e != nil {
		return types.IndirectRef{}, e
	}
	ref, e := ctx.IndRefForNewObject(*sd)
	if e != nil {
		return types.IndirectRef{}, e
	}
	return *ref, nil
}
func insertNumber(ctx *model.Context, page int, o PageNumberOptions, font, wrapper types.IndirectRef) error {
	d, _, a, e := ctx.PageDict(page, false)
	if e != nil {
		return e
	}
	w, h, transform, e := numberGeometry(d, a, ctx)
	if e != nil {
		return e
	}
	s := strconv.Itoa(o.Start + page - o.First)
	textWidth := float64(o.FontSize*len(s)) * 0.556 // Helvetica decimal digits, standard 556 glyph widths.
	if w < float64(2*pageNumberMargin)+textWidth || h < float64(pageNumberMargin+o.FontSize+8) {
		return fmt.Errorf("第 %d 页太小，无法在页脚完整显示页码", page)
	}
	x := float64(pageNumberMargin)
	switch o.Position {
	case "center":
		x = (w - textWidth) / 2
	case "right":
		x = w - float64(pageNumberMargin) - textWidth
	}
	resources := types.NewDict()
	if a.Resources != nil {
		resources = a.Resources.Clone().(types.Dict)
	}
	fonts := types.NewDict()
	if obj, ok := resources.Find("Font"); ok {
		f, e := ctx.DereferenceDict(obj)
		if e != nil {
			return e
		}
		if f != nil {
			fonts = f.Clone().(types.Dict)
		}
	}
	name := "DTPageNumber"
	for i := 1; ; i++ {
		if _, exists := fonts.Find(name); !exists {
			break
		}
		name = "DTPageNumber" + strconv.Itoa(i)
	}
	fonts.Update(name, font)
	resources.Update("Font", fonts)
	d.Update("Resources", resources)
	// Leave original content-stream bytes, links, annotations, page boxes,
	// rotation and bookmarks alone. Save/restore the existing graphics state
	// so a page's earlier transforms or clip do not set our text location.
	content := types.Array{wrapper}
	if obj, present := d.Find("Contents"); present {
		old, e := ctx.Dereference(obj)
		if e != nil {
			return e
		}
		switch v := old.(type) {
		case types.Array:
			for _, part := range v {
				content = append(content, part)
			}
		case types.StreamDict:
			if _, ok := obj.(types.IndirectRef); !ok {
				return errors.New("无法保留此页原有内容流")
			}
			content = append(content, obj)
		case nil:
		default:
			return errors.New("无法保留此页原有内容流")
		}
	}
	commands := fmt.Sprintf("\nQ\nq\n%s cm\n/Artifact BMC\n0 g\nBT /%s %d Tf 1 0 0 1 %.6f %d Tm (%s) Tj ET\nEMC\nQ\n", transform, name, o.FontSize, x, pageNumberMargin, s)
	last, e := addNumberStream(ctx, commands)
	if e != nil {
		return e
	}
	d.Update("Contents", append(content, last))
	return nil
}

func (q *Queue) NumberPages(id int, version string, opts PageNumberOptions, parent string) (out NumberedPDFResult, err error) {
	defer func() {
		if recover() != nil {
			out = NumberedPDFResult{}
			err = errors.New("无法处理此 PDF；未发布任何文件")
		}
	}()
	if len(version) != 64 {
		return out, errors.New("请先检查当前 PDF")
	}
	data, key, e := numberInput(q, id)
	if e != nil {
		return out, e
	}
	if key != version {
		return out, errors.New("预览后源文件内容已改变，请重新打开并检查")
	}
	ctx, e := numberContext(data)
	if e != nil {
		return out, e
	}
	if e = opts.check(ctx.PageCount); e != nil {
		return out, e
	}
	font, e := ctx.IndRefForNewObject(types.Dict{"Type": types.Name("Font"), "Subtype": types.Name("Type1"), "BaseFont": types.Name("Helvetica"), "Encoding": types.Name("WinAnsiEncoding")})
	if e != nil {
		return out, e
	}
	wrapper, e := addNumberStream(ctx, "q\n")
	if e != nil {
		return out, e
	}
	for i := opts.First; i <= opts.Last; i++ {
		if e = insertNumber(ctx, i, opts, *font, wrapper); e != nil {
			return out, e
		}
	}
	// Validate the complete temporary PDF, sync it, then publish a new
	// file using the existing exclusive publication helper. Never touch
	// an original or retry with an overwritable destination.
	f, e := os.CreateTemp(parent, ".doctrans-numbered-*")
	if e != nil {
		return out, e
	}
	tmp := f.Name()
	defer os.Remove(tmp)
	defer f.Close()
	if e = api.Write(ctx, f, ctx.Conf); e != nil {
		return out, e
	}
	if e = f.Sync(); e != nil {
		return out, e
	}
	if e = f.Close(); e != nil {
		return out, e
	}
	result, e := api.ReadContextFile(tmp)
	if e != nil || result.PageCount != ctx.PageCount {
		return out, errors.New("新 PDF 页数或结构校验失败，未发布")
	}
	dir, e := os.MkdirTemp(parent, "DocTrans-")
	if e != nil {
		return out, e
	}
	defer func() {
		if out.Dir == "" {
			os.Remove(dir)
		}
	}()
	const filename = "numbered.pdf"
	st, e := os.Stat(tmp)
	if e != nil {
		return out, e
	}
	if e = publishNew(tmp, filepath.Join(dir, filename)); e != nil {
		return out, e
	}
	return NumberedPDFResult{Result: Result{Dir: dir, Message: "新 PDF 已生成，原件保持不变", Pages: ctx.PageCount, Bytes: st.Size(), Done: 1}, Numbered: opts.Last - opts.First + 1, FileName: filename}, nil
}
