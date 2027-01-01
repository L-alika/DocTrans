package core

// Offline static-appearance comparison. This is deliberately not a PDF
// integrity/equality, OCR, signature or text comparison. Results describe
// the same ordered page positions and bounded rendered RGB samples only.
import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"math"
	"os"
	"path/filepath"
	"strings"

	pdfium "github.com/klippa-app/go-pdfium"
	"github.com/klippa-app/go-pdfium/enums"
	"github.com/klippa-app/go-pdfium/references"
	"github.com/klippa-app/go-pdfium/requests"
	"github.com/pdfcpu/pdfcpu/pkg/api"
	drawx "golang.org/x/image/draw"
)

const (
	compareInputLimit          int64  = 128 << 20 // total of the two read-only snapshots
	compareMaxPositions               = 100
	comparePixelBudget         int64  = 320000000 // sum of planned rendered pixel areas per segment
	compareMaxEdge                    = 1400
	compareMaxDPI                     = 144
	compareMinDPI                     = 36
	compareMinSide                    = 16
	comparePreviewEdge                = 900
	comparePreviewPayload             = 10 << 20 // combined base64 characters, all previews
	compareDeclaredImageBudget uint64 = 80000000 // visible top-level + Form XObject source raster pixels/page
	compareObjectBudget               = 10000
	compareFormDepth                  = 16
)

var ErrPDFCompareCancelled = errors.New("已取消视觉对比，未保留本段结果")

type PDFCompareGeometry struct {
	WidthPt, HeightPt float64 // standard PDF points, rotated visible area
	Rotation          int
	VisibleBox        [4]float64 // left, bottom, right, top in PDF user coordinates
}
type PDFCompareRow struct {
	Position                      int
	Status                        string // same, different, geometry, base-only, candidate-only, limited, error
	Base, Candidate               *PDFCompareGeometry
	DPI                           int   // sampling DPI, not scanner or source image DPI
	Compared                      bool  // both actual visible bitmaps were independently sampled
	ChangedPixels, ComparedPixels int64 // union of painted-sheet sample areas; no double counting
	GeometryChanged               bool
	Limited                       bool // special content / unknown visual semantics
	Note                          string
}
type PDFCompareReport struct {
	Version, BaseName, CandidateName          string // no absolute paths
	BasePages, CandidatePages, TotalPositions int
	Start, End, NextStart                     int // NextStart=0 only when final position has been reached
	StopReason                                string
	Warnings                                  []string
	Rows                                      []PDFCompareRow
}
type PDFComparePreview struct {
	Version                              string
	Row                                  PDFCompareRow
	BasePNG, CandidatePNG, DifferencePNG string // bounded base64 PNG; no files/URLs
	PreviewLongEdge                      int    // preview may be reduced; metrics retain full-sample values
}

type compareDoc struct {
	ref   references.FPDF_DOCUMENT
	count int
	// Only requested positions have a record. PDFium's apparent physical
	// dimensions aren't trusted when UserUnit is nonstandard or unavailable.
	standardUnit map[int]bool
	contentOK    map[int]bool
	interactive  bool
}
type comparePair struct {
	w        pdfium.Pdfium
	docs     [2]compareDoc
	names    [2]string
	version  string
	warnings []string
}

var compareRoles = [2]string{"基准 PDF", "待核对 PDF"}

func compareCancelled(cancelled func() bool) bool { return cancelled != nil && cancelled() }

func readCompareSnapshot(f File) ([]byte, error) {
	source, _, err := openWatchFile(f.Path)
	if err != nil {
		return nil, errors.New("文件不可读或正在编辑，请重新选择")
	}
	defer source.Close()
	before, err := source.Stat()
	if err != nil || !before.Mode().IsRegular() || before.Size() != f.Size || before.Size() <= 0 || before.Size() > compareInputLimit {
		return nil, errors.New("文件大小或状态已变动，请重新扫描")
	}
	data, err := io.ReadAll(io.LimitReader(source, before.Size()+1))
	if err != nil {
		return nil, errors.New("无法完整读取文件")
	}
	after, err := source.Stat()
	pathInfo, pathErr := os.Lstat(f.Path)
	if err != nil || pathErr != nil || !pathInfo.Mode().IsRegular() || !os.SameFile(before, pathInfo) || !before.ModTime().Equal(after.ModTime()) || !before.ModTime().Equal(pathInfo.ModTime()) || int64(len(data)) != before.Size() || after.Size() != before.Size() || pathInfo.Size() != before.Size() {
		return nil, errors.New("读取时源文件变化，请重新扫描")
	}
	if !bytes.Contains(data[:min(len(data), 1024)], []byte("%PDF-")) {
		return nil, errors.New("不是可识别的 PDF 文件")
	}
	return data, nil
}
func compareVersion(files []File, data [2][]byte) string {
	h := sha256.New()
	h.Write([]byte("DocTrans-static-visible-rgb-v1\x00"))
	for i := range data {
		bytesHash := sha256.Sum256(data[i])
		pathHash := sha256.Sum256([]byte(files[i].Path))
		// Include the selected pair/order even if both snapshots have identical bytes.
		h.Write(pathHash[:])
		h.Write(bytesHash[:])
	}
	return hex.EncodeToString(h.Sum(nil))
}
func prepareComparePair(files []File, start, positions int, expected string, cancelled func() bool) (*comparePair, error) {
	if start < 1 || positions < 1 || positions > compareMaxPositions || start > 100000 {
		return nil, errors.New("逐页起点无效")
	}
	if len(files) != 2 {
		return nil, errors.New("请选择两份 PDF，文件清单第 1 份为基准、第 2 份为待核对")
	}
	if files[0].Size <= 0 || files[1].Size <= 0 || files[0].Path == files[1].Path {
		return nil, errors.New("请选择两个有效 PDF 文件")
	}
	if files[0].Size > compareInputLimit || files[1].Size > compareInputLimit-files[0].Size {
		return nil, errors.New("两份 PDF 总大小超过 128 MiB 安全读取上限，请拆分副本后对比")
	}
	var data [2][]byte
	p := &comparePair{}
	for i, f := range files {
		if !strings.EqualFold(filepath.Ext(f.Path), ".pdf") {
			return nil, errors.New("仅支持 PDF 文件")
		}
		if compareCancelled(cancelled) {
			return nil, ErrPDFCompareCancelled
		}
		b, e := readCompareSnapshot(f)
		if e != nil {
			return nil, fmt.Errorf("%s：%s", compareRoles[i], e)
		}
		data[i] = b
		p.names[i] = filepath.Base(f.Path)
	}
	p.version = compareVersion(files, data)
	if expected != "" && expected != p.version {
		return nil, errors.New("对比来源或顺序已改变，请从第 1 页重新对比，不能把不同版本的页面混为同次结果")
	}
	// The structural reader checks password/format and count independently
	// of the renderer. Only requested units are carried forward.
	for i, b := range data {
		if compareCancelled(cancelled) {
			return nil, ErrPDFCompareCancelled
		}
		ctx, e := api.ReadAndValidate(bytes.NewReader(b), nil)
		if e != nil || ctx.PageCount < 1 || ctx.PageCount > 100000 {
			return nil, fmt.Errorf("%s 无法完整解析（可能已加密、损坏或页数异常），未开始比对", compareRoles[i])
		}
		p.docs[i].count = ctx.PageCount
		p.docs[i].standardUnit = map[int]bool{}
		p.docs[i].contentOK = map[int]bool{}
		for page := start; page <= min(ctx.PageCount, start+positions-1); page++ {
			if compareCancelled(cancelled) {
				return nil, ErrPDFCompareCancelled
			}
			// A damaged/unsupported content stream can be silently treated
			// as blank by a renderer. Share the existing QC/index guard.
			if checkIndexPageContent(ctx, page) != nil {
				continue
			}
			p.docs[i].contentOK[page] = true
			dict, _, _, e := ctx.PageDict(page, false)
			if e != nil || dict == nil {
				continue
			}
			unit, found := dict.Find("UserUnit")
			if !found {
				p.docs[i].standardUnit[page] = true
				continue
			}
			n, e := ctx.DereferenceNumber(unit)
			p.docs[i].standardUnit[page] = e == nil && n == 1
		}
	}
	if start > max(p.docs[0].count, p.docs[1].count) {
		return nil, errors.New("起始页超过两份 PDF 的页数")
	}
	if compareCancelled(cancelled) {
		return nil, ErrPDFCompareCancelled
	}
	w, err := localPDFWorker()
	if err != nil {
		return nil, errors.New("本地 PDF 渲染组件不可用或暂忙，请重试")
	}
	p.w = w
	ok := false
	defer func() {
		if !ok {
			p.close()
		}
	}()
	for i := range data {
		if compareCancelled(cancelled) {
			return nil, ErrPDFCompareCancelled
		}
		d, e := w.OpenDocument(&requests.OpenDocument{File: &data[i]})
		if e != nil {
			return nil, fmt.Errorf("%s 无法完整渲染打开（可能有密码或损坏）", compareRoles[i])
		}
		p.docs[i].ref = d.Document
		count, e := w.FPDF_GetPageCount(&requests.FPDF_GetPageCount{Document: d.Document})
		if e != nil || count.PageCount != p.docs[i].count {
			return nil, fmt.Errorf("%s 的页数无法可靠确认，未比对", compareRoles[i])
		}
		sig, es := w.FPDF_GetSignatureCount(&requests.FPDF_GetSignatureCount{Document: d.Document})
		form, ef := w.FPDF_GetFormType(&requests.FPDF_GetFormType{Document: d.Document})
		att, ea := w.FPDFDoc_GetAttachmentCount(&requests.FPDFDoc_GetAttachmentCount{Document: d.Document})
		p.docs[i].interactive = ef != nil || form.FormType != 0
		if es != nil || sig.Count != 0 || ea != nil || att.AttachmentCount != 0 || p.docs[i].interactive {
			p.warnings = append(p.warnings, compareRoles[i]+" 含签名、附件或交互表单（或其状态无法确认），只比较静态页面，不验证签名、附件及交互内容。")
		}
	}
	ok = true
	return p, nil
}
func (p *comparePair) close() {
	if p == nil || p.w == nil {
		return
	}
	for _, d := range p.docs {
		if d.ref != "" {
			_, _ = p.w.FPDF_CloseDocument(&requests.FPDF_CloseDocument{Document: d.ref})
		}
	}
	_ = p.w.Close()
}

type comparePlan struct {
	row   PDFCompareRow
	pages [2]requests.Page
	dims  [2]image.Point
	cost  int64
	ready bool // known physical geometry and safe sample size
}

func finitePositive(v float64) bool { return v > 0 && !math.IsNaN(v) && !math.IsInf(v, 0) }

func (p *comparePair) plan(position int, cancelled func() bool) comparePlan {
	a := comparePlan{row: PDFCompareRow{Position: position}}
	exists := [2]bool{position <= p.docs[0].count, position <= p.docs[1].count}
	if !exists[0] {
		a.row.Status = "candidate-only"
		a.row.Note = "此位置仅待核对 PDF 有页面，未进行像素比对"
	}
	if !exists[1] {
		a.row.Status = "base-only"
		a.row.Note = "此位置仅基准 PDF 有页面，未进行像素比对"
	}
	single := !exists[0] || !exists[1]
	issue := func(status, note string) comparePlan {
		a.row.Limited = true
		if !single {
			a.row.Status = status
			a.row.Note = note
		} else {
			a.row.Note += "；" + note
		}
		return a
	}
	var geometry [2]*PDFCompareGeometry
	var longest float64
	for i, d := range p.docs {
		if !exists[i] {
			continue
		}
		page := requests.Page{ByIndex: &requests.PageByIndex{Document: d.ref, Index: position - 1}}
		a.pages[i] = page
		if !d.contentOK[position] {
			return issue("error", compareRoles[i]+" 页面内容流损坏或编码无法核实，未比对")
		}
		if !d.standardUnit[position] {
			return issue("limited", compareRoles[i]+" 页面单位非标准或无法确认，未进行同尺度像素比对")
		}
		s, e := p.w.GetPageSize(&requests.GetPageSize{Page: page})
		if e != nil || !finitePositive(s.Width) || !finitePositive(s.Height) {
			return issue("error", compareRoles[i]+" 的页面尺寸无法读取")
		}
		box, e := p.w.FPDF_GetPageBoundingBox(&requests.FPDF_GetPageBoundingBox{Page: page})
		if e != nil {
			return issue("error", compareRoles[i]+" 可见页框无法读取")
		}
		rot, e := p.w.FPDFPage_GetRotation(&requests.FPDFPage_GetRotation{Page: page})
		if e != nil || rot.PageRotation < 0 || rot.PageRotation > 3 {
			return issue("error", compareRoles[i]+" 旋转状态无法读取")
		}
		v := [4]float64{float64(box.Rect.Left), float64(box.Rect.Bottom), float64(box.Rect.Right), float64(box.Rect.Top)}
		if !(finitePositive(v[2]-v[0]) && finitePositive(v[3]-v[1])) {
			return issue("error", compareRoles[i]+" 可见页框无效")
		}
		g := &PDFCompareGeometry{WidthPt: s.Width, HeightPt: s.Height, Rotation: int(rot.PageRotation) * 90, VisibleBox: v}
		geometry[i] = g
		if i == 0 {
			a.row.Base = g
		} else {
			a.row.Candidate = g
		}
		ann, e := p.w.FPDFPage_GetAnnotCount(&requests.FPDFPage_GetAnnotCount{Page: page})
		if d.interactive || e != nil || ann.Count != 0 {
			a.row.Limited = true
		}
		longest = max(longest, s.Width, s.Height)
	}
	dpi := int(math.Min(compareMaxDPI, math.Floor(compareMaxEdge*72/longest)))
	if dpi < compareMinDPI {
		return issue("limited", "纸幅过大，安全同尺度抽样分辨率不足，未比对；请人工核对")
	}
	for i, g := range geometry {
		if g == nil {
			continue
		}
		w, h := int(math.Ceil(g.WidthPt*float64(dpi)/72)), int(math.Ceil(g.HeightPt*float64(dpi)/72))
		if w < compareMinSide || h < compareMinSide || w > compareMaxEdge || h > compareMaxEdge {
			return issue("limited", "页面比例或尺寸超出可信抽样范围，未比对")
		}
		a.dims[i] = image.Pt(w, h)
		a.cost += int64(w) * int64(h)
	}
	if !single {
		l, r := geometry[0], geometry[1]
		neq := func(x, y float64) bool { return math.Abs(x-y) > .01 }
		a.row.GeometryChanged = neq(l.WidthPt, r.WidthPt) || neq(l.HeightPt, r.HeightPt) || l.Rotation != r.Rotation
		for i := range l.VisibleBox {
			a.row.GeometryChanged = a.row.GeometryChanged || neq(l.VisibleBox[i], r.VisibleBox[i])
		}
	}
	// Bounding output pixels does not bound a decoder of a huge source
	// image. Check declared dimensions of drawn image objects and nested
	// forms before asking PDFium to rasterize. Other complex PDF internals
	// (e.g. annotation appearance resources) are not a process-wide sandbox.
	for i := range a.dims {
		if a.dims[i].X == 0 {
			continue
		}
		if err := p.checkRasterBudget(a.pages[i], cancelled); err != nil {
			return issue("limited", compareRoles[i]+" "+err.Error()+"，未比对")
		}
	}
	a.row.DPI = dpi
	a.ready = true
	return a
}
func (p *comparePair) checkRasterBudget(page requests.Page, cancelled func() bool) error {
	count, e := p.w.FPDFPage_CountObjects(&requests.FPDFPage_CountObjects{Page: page})
	if e != nil || count.Count < 0 || count.Count > compareObjectBudget {
		return errors.New("页面对象数量无法核对或超上限")
	}
	remainingObjects := compareObjectBudget
	remainingPixels := compareDeclaredImageBudget
	var walk func(references.FPDF_PAGEOBJECT, int) error
	walk = func(obj references.FPDF_PAGEOBJECT, depth int) error {
		if compareCancelled(cancelled) {
			return ErrPDFCompareCancelled
		}
		remainingObjects--
		if remainingObjects < 0 || depth > compareFormDepth {
			return errors.New("页面嵌套对象超安全上限")
		}
		kind, e := p.w.FPDFPageObj_GetType(&requests.FPDFPageObj_GetType{PageObject: obj})
		if e != nil {
			return errors.New("页面对象类型无法核实")
		}
		switch kind.Type {
		case enums.FPDF_PAGEOBJ_IMAGE:
			size, e := p.w.FPDFImageObj_GetImagePixelSize(&requests.FPDFImageObj_GetImagePixelSize{ImageObject: obj})
			if e != nil || size.Width == 0 || size.Height == 0 {
				return errors.New("内嵌图像尺寸无法核实")
			}
			w, h := uint64(size.Width), uint64(size.Height)
			if w > remainingPixels/h {
				return errors.New("页面已绘制图像声明像素超过 8000 万安全上限")
			}
			remainingPixels -= w * h
		case enums.FPDF_PAGEOBJ_FORM:
			sub, e := p.w.FPDFFormObj_CountObjects(&requests.FPDFFormObj_CountObjects{PageObject: obj})
			if e != nil || sub.Count < 0 || sub.Count > remainingObjects {
				return errors.New("页面嵌套对象无法核实或超上限")
			}
			for j := 0; j < sub.Count; j++ {
				child, e := p.w.FPDFFormObj_GetObject(&requests.FPDFFormObj_GetObject{PageObject: obj, Index: uint64(j)})
				if e != nil {
					return errors.New("无法读取嵌套对象")
				}
				if e := walk(child.PageObject, depth+1); e != nil {
					return e
				}
			}
		case enums.FPDF_PAGEOBJ_UNKNOWN:
			return errors.New("存在无法核实的页面对象")
		}
		return nil
	}
	for j := 0; j < count.Count; j++ {
		obj, e := p.w.FPDFPage_GetObject(&requests.FPDFPage_GetObject{Page: page, Index: j})
		if e != nil {
			return errors.New("页面对象无法读取")
		}
		if e := walk(obj.PageObject, 0); e != nil {
			return e
		}
	}
	return nil
}

func (p *comparePair) renderSample(page requests.Page, dpi int, dim image.Point) (*image.NRGBA, error) {
	response, err := p.w.RenderPageInDPI(&requests.RenderPageInDPI{Page: page, DPI: dpi, RenderFlags: enums.FPDF_RENDER_FLAG_ANNOT})
	if err != nil {
		return nil, errors.New("整页渲染失败")
	}
	defer response.Cleanup()
	if response.Result.Image == nil || response.Result.Image.Bounds().Size() != dim {
		return nil, errors.New("抽样尺寸与预检不一致")
	}
	// Copy before the next WASM call can invalidate the bitmap.
	// Compare what is visible on white paper, not hidden RGB under alpha.
	return onWhite(toNRGBA(response.Result.Image)), nil
}
func appendCompareNote(row *PDFCompareRow, s string) {
	if row.Note != "" {
		row.Note += "；"
	}
	row.Note += s
}
func (p *comparePair) sample(a comparePlan, preview bool, cancelled func() bool) (PDFCompareRow, [2]*image.NRGBA, error) {
	row := a.row
	var pic [2]*image.NRGBA
	if !a.ready {
		return row, pic, nil
	}
	if row.Status == "base-only" || row.Status == "candidate-only" {
		if !preview {
			return row, pic, nil
		} // Missing-page position is known from independent counts.
	}
	for i, dim := range a.dims {
		if dim.X == 0 {
			continue
		}
		if compareCancelled(cancelled) {
			return PDFCompareRow{}, pic, ErrPDFCompareCancelled
		}
		sample, err := p.renderSample(a.pages[i], row.DPI, dim)
		if err != nil {
			row.Limited = true
			if row.Status != "base-only" && row.Status != "candidate-only" {
				row.Status = "error"
			}
			appendCompareNote(&row, compareRoles[i]+" "+err.Error()+"，未比对")
			return row, pic, nil
		}
		pic[i] = sample
	}
	if compareCancelled(cancelled) {
		return PDFCompareRow{}, pic, ErrPDFCompareCancelled
	}
	if pic[0] == nil || pic[1] == nil {
		return row, pic, nil
	}
	var err error
	row.ChangedPixels, row.ComparedPixels, err = compareRGB(pic[0], pic[1], cancelled)
	if err != nil {
		return PDFCompareRow{}, pic, err
	}
	row.Compared = true
	switch {
	case row.GeometryChanged:
		row.Status = "geometry"
		appendCompareNote(&row, "可见纸幅、裁切范围或旋转不同（同尺度、左上对齐，不拉伸）")
	case row.ChangedPixels != 0:
		row.Status = "different"
	case row.Limited:
		row.Status = "limited"
	default:
		row.Status = "same"
	}
	if row.Limited {
		appendCompareNote(&row, "存在批注/交互外观或状态无法确认；仅静态抽样，需人工复核")
	}
	return row, pic, nil
}

// Exact sample RGB comparison, on a common physical grid. Areas present
// in only one sheet are different; areas present in neither aren't counted.
func comparePixel(a, b *image.NRGBA, x, y int) (present, changed bool) {
	pa, pb := x < a.Rect.Dx() && y < a.Rect.Dy(), x < b.Rect.Dx() && y < b.Rect.Dy()
	if !pa && !pb {
		return false, false
	}
	if pa != pb {
		return true, true
	}
	ai, bi := y*a.Stride+x*4, y*b.Stride+x*4
	return true, a.Pix[ai] != b.Pix[bi] || a.Pix[ai+1] != b.Pix[bi+1] || a.Pix[ai+2] != b.Pix[bi+2]
}
func compareRGB(a, b *image.NRGBA, cancelled func() bool) (int64, int64, error) {
	w, h := max(a.Rect.Dx(), b.Rect.Dx()), max(a.Rect.Dy(), b.Rect.Dy())
	var changed, count int64
	for y := 0; y < h; y++ {
		if y%32 == 0 && compareCancelled(cancelled) {
			return 0, 0, ErrPDFCompareCancelled
		}
		for x := 0; x < w; x++ {
			present, diff := comparePixel(a, b, x, y)
			if present {
				count++
				if diff {
					changed++
				}
			}
		}
	}
	return changed, count, nil
}

// ComparePDF reports only the current bounded segment. Caller may start
// at NextStart without modifying either PDF. No disk output or history.
func ComparePDF(files []File, start int, step func(position, total int), cancelled func() bool) (PDFCompareReport, error) {
	return ComparePDFSegment(files, start, "", step, cancelled)
}

// ComparePDFSegment binds a continuation to its original ordered pair.
// Empty expected means a fresh, explicitly requested comparison.
func ComparePDFSegment(files []File, start int, expected string, step func(position, total int), cancelled func() bool) (PDFCompareReport, error) {
	if expected != "" && len(expected) != 64 {
		return PDFCompareReport{}, errors.New("未确认上段对比版本，请重新对比")
	}
	p, err := prepareComparePair(files, start, compareMaxPositions, expected, cancelled)
	if err != nil {
		return PDFCompareReport{}, err
	}
	defer p.close()
	total := max(p.docs[0].count, p.docs[1].count)
	r := PDFCompareReport{Version: p.version, BaseName: p.names[0], CandidateName: p.names[1], BasePages: p.docs[0].count, CandidatePages: p.docs[1].count, TotalPositions: total, Start: start, End: start - 1, Warnings: p.warnings, Rows: []PDFCompareRow{}}
	var used int64
	for page := start; page <= min(total, start+compareMaxPositions-1); page++ {
		if compareCancelled(cancelled) {
			return PDFCompareReport{}, ErrPDFCompareCancelled
		}
		plan := p.plan(page, cancelled)
		if compareCancelled(cancelled) {
			return PDFCompareReport{}, ErrPDFCompareCancelled
		}
		cost := plan.cost
		if plan.row.Status == "base-only" || plan.row.Status == "candidate-only" {
			cost = 0
		}
		if used+cost > comparePixelBudget {
			r.StopReason = "本段已达到整页抽样像素预算，后续位置未比对；可继续下一段"
			break
		}
		used += cost
		if step != nil {
			step(page, total)
		}
		row, _, e := p.sample(plan, false, cancelled)
		if e != nil {
			return PDFCompareReport{}, e
		}
		r.Rows = append(r.Rows, row)
		r.End = page
	}
	if compareCancelled(cancelled) {
		return PDFCompareReport{}, ErrPDFCompareCancelled
	}
	if r.End < total {
		r.NextStart = r.End + 1
		if r.StopReason == "" {
			r.StopReason = "每段最多 100 个位置，后续位置未比对；可继续下一段"
		}
	}
	return r, nil
}

func scaledComparisonPreview(src *image.NRGBA, scale float64) *image.NRGBA {
	if src == nil {
		return nil
	}
	if scale >= 1 {
		return src
	}
	dst := image.NewNRGBA(image.Rect(0, 0, max(1, int(math.Ceil(float64(src.Rect.Dx())*scale))), max(1, int(math.Ceil(float64(src.Rect.Dy())*scale)))))
	drawx.ApproxBiLinear.Scale(dst, dst.Rect, src, src.Rect, drawx.Src, nil)
	return dst
}

// A max-pooled change mask retains a one-pixel difference even when the
// preview is smaller than the measured sample. The pale backdrop is the
// candidate appearance, with exact differing sample regions marked red.
func contrastPreview(a, b *image.NRGBA, scale float64, cancelled func() bool) (*image.NRGBA, error) {
	w, h := max(a.Rect.Dx(), b.Rect.Dx()), max(a.Rect.Dy(), b.Rect.Dy())
	pw, ph := max(1, int(math.Ceil(float64(w)*scale))), max(1, int(math.Ceil(float64(h)*scale)))
	im := image.NewNRGBA(image.Rect(0, 0, pw, ph))
	for y := 0; y < ph; y++ {
		if y%32 == 0 && compareCancelled(cancelled) {
			return nil, ErrPDFCompareCancelled
		}
		y0, y1 := y*h/ph, max(y*h/ph+1, (y+1)*h/ph)
		for x := 0; x < pw; x++ {
			x0, x1 := x*w/pw, max(x*w/pw+1, (x+1)*w/pw)
			changed := false
			for sy := y0; sy < y1 && !changed; sy++ {
				for sx := x0; sx < x1; sx++ {
					_, changed = comparePixel(a, b, sx, sy)
					if changed {
						break
					}
				}
			}
			c := color.NRGBA{R: 224, G: 226, B: 230, A: 255}
			if x0 < b.Rect.Dx() && y0 < b.Rect.Dy() {
				v := b.NRGBAAt(x0, y0)
				gray := (299*int(v.R) + 587*int(v.G) + 114*int(v.B)) / 1000
				pale := uint8(174 + gray*81/255)
				c = color.NRGBA{pale, pale, pale, 255}
			}
			if changed {
				c = color.NRGBA{220, 25, 68, 255}
			}
			im.SetNRGBA(x, y, c)
		}
	}
	return im, nil
}
func previewPNG(img *image.NRGBA) (string, error) {
	if img == nil {
		return "", nil
	}
	var b bytes.Buffer
	enc := png.Encoder{CompressionLevel: png.BestSpeed}
	if err := enc.Encode(&b, img); err != nil {
		return "", errors.New("无法编码本地预览图")
	}
	return base64.StdEncoding.EncodeToString(b.Bytes()), nil
}

// PDFComparisonPage reopens snapshots only if their ordered source
// identities and byte content still match the reported version. Only
// one position and at most three small images are returned via local IPC.
func PDFComparisonPage(files []File, version string, position int, cancelled func() bool) (PDFComparePreview, error) {
	if len(version) != 64 {
		return PDFComparePreview{}, errors.New("未确认对比版本，请重新对比")
	}
	p, err := prepareComparePair(files, position, 1, version, cancelled)
	if err != nil {
		return PDFComparePreview{}, err
	}
	defer p.close()
	plan := p.plan(position, cancelled)
	if compareCancelled(cancelled) {
		return PDFComparePreview{}, ErrPDFCompareCancelled
	}
	row, pictures, err := p.sample(plan, true, cancelled)
	if err != nil {
		return PDFComparePreview{}, err
	}
	out := PDFComparePreview{Version: p.version, Row: row}
	longest := 0
	for _, im := range pictures {
		if im != nil {
			longest = max(longest, im.Rect.Dx(), im.Rect.Dy())
		}
	}
	if longest == 0 {
		return out, nil
	}
	for _, limit := range []int{comparePreviewEdge, 640} {
		if compareCancelled(cancelled) {
			return PDFComparePreview{}, ErrPDFCompareCancelled
		}
		scale := math.Min(1, float64(limit)/float64(longest))
		var sizes int
		base, e := previewPNG(scaledComparisonPreview(pictures[0], scale))
		if e != nil {
			return PDFComparePreview{}, e
		}
		candidate, e := previewPNG(scaledComparisonPreview(pictures[1], scale))
		if e != nil {
			return PDFComparePreview{}, e
		}
		diff := ""
		if row.Compared {
			mapImg, e := contrastPreview(pictures[0], pictures[1], scale, cancelled)
			if e != nil {
				return PDFComparePreview{}, e
			}
			diff, e = previewPNG(mapImg)
			if e != nil {
				return PDFComparePreview{}, e
			}
		}
		sizes = len(base) + len(candidate) + len(diff)
		if sizes <= comparePreviewPayload {
			if compareCancelled(cancelled) {
				return PDFComparePreview{}, ErrPDFCompareCancelled
			}
			out.BasePNG, out.CandidatePNG, out.DifferencePNG = base, candidate, diff
			out.PreviewLongEdge = min(longest, limit)
			return out, nil
		}
	}
	return PDFComparePreview{}, errors.New("预览超出安全传输上限，已保留本段摘要")
}
