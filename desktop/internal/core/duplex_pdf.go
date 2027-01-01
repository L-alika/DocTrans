package core

import (
	"bytes"
	"compress/zlib"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"math"
	"sort"
	"strings"

	"github.com/pdfcpu/pdfcpu/pkg/api"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/types"
)

const duplexLimit = 1000

// This tool is for ordinary scan PDFs. Page-only merging cannot promise that
// document-level archive standards, signatures, forms or interactive features
// survive. Refuse them rather than creating a misleading derivative.
func duplexContext(data []byte) (*model.Context, error) {
	if err := checkDuplexEncryption(data); err != nil {
		return nil, err
	}
	conf := model.NewDefaultConfiguration()
	conf.Cmd = model.MERGECREATE
	conf.Offline = true
	conf.CreateBookmarks = false
	ctx, err := api.ReadContext(bytes.NewReader(data), conf)
	if err != nil {
		return nil, errors.New("无法打开 PDF，请使用可正常打开的未加密文件")
	}
	if ctx.Encrypt != nil || ctx.E != nil {
		return nil, errors.New("该 PDF 已加密，不能交错合并")
	}
	if _, err = ctx.Catalog(); err != nil {
		return nil, err
	}
	if err = checkPDFRewrite(ctx); err != nil {
		return nil, err
	}
	if ctx.XRefTable.Version() == model.V20 {
		return nil, errors.New("正反面合并暂支持 PDF 1.x")
	}
	for _, k := range []string{"AcroForm", "XFA", "Collection", "OCProperties", "OpenAction", "AA", "Names", "Outlines", "StructTreeRoot", "MarkInfo", "PageLabels", "AF", "OutputIntents", "Perms"} {
		if _, ok := ctx.RootDict.Find(k); ok {
			return nil, fmt.Errorf("文档含 %s 等文档级特性；正反面合并只处理普通扫描页，以免改变文档功能", k)
		}
	}
	if raw, ok := ctx.RootDict.Find("Metadata"); ok {
		sd, _, e := ctx.DereferenceStreamDict(raw)
		if e != nil || sd == nil {
			return nil, errors.New("无法核实 PDF 元数据")
		}
		var r io.Reader = bytes.NewReader(sd.Raw)
		if len(sd.FilterPipeline) > 0 {
			if len(sd.FilterPipeline) != 1 || sd.FilterPipeline[0].Name != "FlateDecode" {
				return nil, errors.New("无法核实 PDF 元数据编码")
			}
			z, e := zlib.NewReader(r)
			if e != nil {
				return nil, e
			}
			defer z.Close()
			r = z
		}
		b, e := io.ReadAll(io.LimitReader(r, 4<<20+1))
		if e != nil || len(b) > 4<<20 {
			return nil, errors.New("PDF 元数据无法完整核实")
		}
		x := strings.ToLower(strings.ReplaceAll(string(b), "\x00", ""))
		for _, k := range []string{"pdfa/ns/id", "pdfua/ns/id", "pdfx/ns/id", "pdfaid:", "pdfuaid:", "pdfxid:"} {
			if strings.Contains(x, k) {
				return nil, errors.New("文档声明 PDF/A、PDF/UA 或 PDF/X；本工具不改写这些规范文档")
			}
		}
	}
	if ctx.Info != nil {
		d, e := ctx.DereferenceDict(*ctx.Info)
		if e != nil {
			return nil, e
		}
		if _, ok := d.Find("GTS_PDFXVersion"); ok {
			return nil, errors.New("PDF/X 文件暂不支持")
		}
	}
	if err = api.ValidateContext(ctx); err != nil {
		return nil, errors.New("PDF 结构校验失败，请检查文件是否损坏")
	}
	if ctx.PageCount < 1 || ctx.PageCount > duplexLimit {
		return nil, errors.New("每份 PDF 仅支持 1～1000 页")
	}
	return ctx, nil
}

// Indirect object numbers change during merge. The content proof hashes the
// referenced semantic objects, including encoded image/font/form streams,
// independently of reference numbering. Cyclic or unsupported graphs fail
// closed. Memoization avoids repeatedly hashing shared fonts/images.
type duplexProof struct {
	ctx    *model.Context
	memo   map[types.IndirectRef]string
	active map[types.IndirectRef]bool
	nodes  int
}

func newDuplexProof(c *model.Context) *duplexProof {
	return &duplexProof{ctx: c, memo: map[types.IndirectRef]string{}, active: map[types.IndirectRef]bool{}}
}
func proofBytes(h hash.Hash, tag string, b []byte) { fmt.Fprintf(h, "%s:%d:", tag, len(b)); h.Write(b) }
func (p *duplexProof) object(o types.Object, depth int) (string, error) {
	p.nodes++
	if depth > 96 || p.nodes > 1000000 {
		return "", errors.New("PDF 资源结构超出核验范围")
	}
	if ref, ok := o.(types.IndirectRef); ok {
		if key, ok := p.memo[ref]; ok {
			return key, nil
		}
		if p.active[ref] {
			return "", errors.New("PDF 页面资源含循环引用")
		}
		p.active[ref] = true
		defer delete(p.active, ref)
		v, e := p.ctx.Dereference(ref)
		if e != nil || v == nil {
			return "", errors.New("PDF 页面资源引用无效")
		}
		key, e := p.object(v, depth+1)
		if e == nil {
			p.memo[ref] = key
		}
		return key, e
	}
	h := sha256.New()
	dictionary := func(d types.Dict, stream bool) error {
		keys := make([]string, 0, len(d))
		for k := range d {
			if !(stream && k == "Length") {
				keys = append(keys, k)
			}
		}
		sort.Strings(keys)
		for _, k := range keys {
			key, e := p.object(d[k], depth+1)
			if e != nil {
				return e
			}
			proofBytes(h, "key", []byte(k))
			proofBytes(h, "val", []byte(key))
		}
		return nil
	}
	switch v := o.(type) {
	case nil:
		proofBytes(h, "null", nil)
	case types.Dict:
		proofBytes(h, "dict", nil)
		if e := dictionary(v, false); e != nil {
			return "", e
		}
	case types.Array:
		proofBytes(h, "array", nil)
		for _, item := range v {
			key, e := p.object(item, depth+1)
			if e != nil {
				return "", e
			}
			proofBytes(h, "item", []byte(key))
		}
	case types.StreamDict:
		proofBytes(h, "stream", nil)
		if v.StreamLength != nil && *v.StreamLength > 0 && len(v.Raw) == 0 {
			return "", errors.New("PDF 页面资源流缺失")
		}
		if e := dictionary(v.Dict, true); e != nil {
			return "", e
		}
		proofBytes(h, "raw", v.Raw)
	case types.Name, types.Integer, types.Float, types.Boolean, types.StringLiteral, types.HexLiteral:
		proofBytes(h, fmt.Sprintf("%T", v), []byte(v.PDFString()))
	default:
		return "", fmt.Errorf("无法核实 PDF 页面资源类型 %T", o)
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
func validDuplexBox(box *types.Rectangle) bool {
	if box == nil {
		return false
	}
	for _, v := range []float64{box.LL.X, box.LL.Y, box.UR.X, box.UR.Y} {
		if math.IsNaN(v) || math.IsInf(v, 0) || math.Abs(v) > 1000000 {
			return false
		}
	}
	return box.Width() > 0 && box.Height() > 0
}

// Materialize exactly the four inheritable page attributes before detaching
// from the old page tree. In particular, moving a scan under a different parent
// must not pick up the other scan's font/image resources or crop box.
func duplexPage(c *model.Context, n int) (types.Dict, *types.IndirectRef, error) {
	if e := checkIndexPageContent(c, n); e != nil {
		return nil, nil, e
	}
	d, ref, a, e := c.PageDict(n, false)
	if e != nil || d == nil || ref == nil || a == nil || !validDuplexBox(a.MediaBox) {
		return nil, nil, errors.New("无法核实页面结构或纸张边界")
	}
	for _, key := range []string{"Annots", "AA", "StructParents", "AF", "PresSteps", "B"} {
		if _, ok := d.Find(key); ok {
			return nil, nil, errors.New("正反面合并暂不处理交互批注、附加动作和结构化页面")
		}
	}
	crop := a.CropBox
	if crop == nil {
		crop = a.MediaBox
	}
	if !validDuplexBox(crop) || a.Rotate%90 != 0 {
		return nil, nil, errors.New("无法核实裁剪边界或旋转")
	}
	page := types.Dict{}
	for key, value := range d {
		if key != "Parent" {
			page[key] = value
		}
	}
	res := a.Resources
	if res == nil {
		res = types.NewDict()
	}
	page["Resources"] = res
	page["MediaBox"] = a.MediaBox.Array()
	page["CropBox"] = crop.Array()
	page["Rotate"] = types.Integer((a.Rotate%360 + 360) % 360)
	return page, ref, nil
}
func duplexProofs(c *model.Context) ([]string, error) {
	proof := newDuplexProof(c)
	result := make([]string, c.PageCount)
	for i := range result {
		page, _, e := duplexPage(c, i+1)
		if e != nil {
			return nil, fmt.Errorf("第 %d 页：%w", i+1, e)
		}
		result[i], e = proof.object(page, 0)
		if e != nil {
			return nil, fmt.Errorf("第 %d 页：%w", i+1, e)
		}
	}
	return result, nil
}

type duplexPageRef struct {
	page types.Dict
	ref  types.IndirectRef
}

func reorderDuplex(c *model.Context, order []int) error {
	root, e := c.Pages()
	if e != nil {
		return e
	}
	d, e := c.DereferenceDict(*root)
	if e != nil {
		return e
	}
	// Collect all pages while their original parent tree is intact.
	pages := make([]duplexPageRef, len(order))
	seen := map[types.IndirectRef]bool{}
	for i, n := range order {
		page, ref, e := duplexPage(c, n)
		if e != nil {
			return e
		}
		if seen[*ref] {
			return errors.New("PDF 页树含重复页引用")
		}
		seen[*ref] = true
		pages[i] = duplexPageRef{page, *ref}
	}
	children := types.Array{}
	for _, p := range pages {
		actual, e := c.DereferenceDict(p.ref)
		if e != nil {
			return e
		}
		for k, v := range p.page {
			actual[k] = v
		}
		actual["Parent"] = *root
		children = append(children, p.ref)
	}
	d["Kids"] = children
	d["Count"] = types.Integer(len(order))
	c.PageCount = len(order)
	return nil
}

// Merge both page trees first using pdfcpu's regular append. Then flatten and
// explicitly interleave the page references, retaining each page's effective
// attributes, instead of relying on zip merge to reparent inherited resources.
func writeDuplex(front, back *model.Context, order []int, w io.Writer) error {
	front.EnsureVersionForWriting()
	if e := pdfcpu.MergeXRefTables("", back, front, false, false); e != nil {
		return e
	}
	if front.PageCount != len(order) {
		return errors.New("合并页数不一致")
	}
	if e := reorderDuplex(front, order); e != nil {
		return e
	}
	return api.WriteContext(front, w)
}
