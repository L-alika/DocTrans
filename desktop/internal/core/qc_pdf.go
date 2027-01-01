package core

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"strings"

	pdfium "github.com/klippa-app/go-pdfium"
	"github.com/klippa-app/go-pdfium/enums"
	"github.com/klippa-app/go-pdfium/references"
	"github.com/klippa-app/go-pdfium/requests"
	"github.com/pdfcpu/pdfcpu/pkg/api"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
)

// Keep QC input and rendered-sample allocation bounded. PDFium still
// has to parse each page's internal content; the sample limits are not
// a total-memory or worst-case-time sandbox for malformed PDFs.
const qcMaxInputBytes = 128 << 20
const qcRenderEdge = 1200
const qcRenderPixelBudget = 320000000
const qcMinSampleDPI = 50
const qcMaxPageObjects = 2048

var errQcInputLimit = errors.New("文件超过质检单次 128 MiB 读取上限；未检测，请按需拆分副本后重试")

// Open only once. Windows' read-only source handle prevents conflicting
// edits during the read. Both PDF engines inspect the same bytes, including
// when another program replaces the path after this snapshot is captured.
func readQcSnapshot(file File) ([]byte, error) {
	f, _, err := openWatchFile(file.Path)
	if err != nil {
		return nil, errors.New("文件无法完整读取或仍在被编辑，请重新扫描")
	}
	defer f.Close()
	before, err := f.Stat()
	if err != nil || !before.Mode().IsRegular() || before.Size() != file.Size {
		return nil, errors.New("文件已变动或无法读取，请重新扫描")
	}
	if before.Size() > qcMaxInputBytes {
		return nil, errQcInputLimit
	}
	data, err := io.ReadAll(io.LimitReader(f, qcMaxInputBytes+1))
	if err != nil {
		return nil, err
	}
	after, err := f.Stat()
	pathInfo, pathErr := os.Lstat(file.Path)
	if err != nil || pathErr != nil || !pathInfo.Mode().IsRegular() || !os.SameFile(before, pathInfo) || !before.ModTime().Equal(after.ModTime()) || !before.ModTime().Equal(pathInfo.ModTime()) || int64(len(data)) != before.Size() || after.Size() != before.Size() || pathInfo.Size() != before.Size() {
		return nil, errors.New("读取过程中源文件变化，请重新扫描")
	}
	return data, nil
}

func inspectQcPdf(data []byte, r *QcFileResult, opts QcOptions, step func(string), cancelled func() bool) {
	// Keep structural checks and detect password failures. Open the rendered
	// representation from the same snapshot, not a second lookup of the path.
	cfg := model.NewDefaultConfiguration()
	cfg.Offline = true
	ctx, err := api.ReadAndValidate(bytes.NewReader(data), cfg)
	if err != nil {
		name, msg := "完整性", "PDF 无法打开："+err.Error()
		if strings.Contains(strings.ToLower(err.Error()), "password") {
			name, msg = "加密", "PDF 已加密且无口令，无法转换"
		}
		r.Checks = append(r.Checks, QcCheck{name, "FAIL", "-", msg})
		return
	}
	r.Pages = ctx.PageCount
	if r.Pages < 1 {
		r.Checks = append(r.Checks, QcCheck{"页数", "FAIL", "0 页", "PDF 无页面"})
		return
	}
	pageStatus, pageNote := "PASS", ""
	if r.Pages > 1000 {
		pageStatus, pageNote = "WARN", "页数异常多，确认是否为合并件"
	}
	r.Checks = append(r.Checks, QcCheck{"页数", pageStatus, fmt.Sprintf("%d 页", r.Pages), pageNote})
	complete := 0
	coverageNote := ""
	defer func() {
		status := "PASS"
		if complete != r.Pages {
			status = "WARN"
			if coverageNote == "" {
				coverageNote = "部分页面未成功采样；请查看对应页的说明"
			}
		}
		r.Checks = append(r.Checks, QcCheck{"整页检测范围", status, fmt.Sprintf("%d/%d 页完成整页空白采样", complete, r.Pages), coverageNote})
	}()
	if cancelled != nil && cancelled() {
		return
	}
	instance, err := localPDFWorker()
	if err != nil {
		coverageNote = "整页渲染暂不可用：" + err.Error()
		return
	}
	defer instance.Close()
	d, err := instance.OpenDocument(&requests.OpenDocument{File: &data})
	if err != nil {
		r.Checks = append(r.Checks, QcCheck{"完整性", "FAIL", "-", "无法完整打开 PDF：" + err.Error()})
		return
	}
	defer instance.FPDF_CloseDocument(&requests.FPDF_CloseDocument{Document: d.Document})
	count, err := instance.FPDF_GetPageCount(&requests.FPDF_GetPageCount{Document: d.Document})
	if err != nil || count.PageCount != r.Pages {
		r.Checks = append(r.Checks, QcCheck{"完整性", "FAIL", "-", "PDF 页数读取异常或两种解析器结果不一致"})
		return
	}
	// No validation of signatures, attachment content, or interactive form
	// values is implied by the visual preflight. No modification APIs invoked.
	form, formErr := instance.FPDF_GetFormType(&requests.FPDF_GetFormType{Document: d.Document})
	sig, sigErr := instance.FPDF_GetSignatureCount(&requests.FPDF_GetSignatureCount{Document: d.Document})
	att, attErr := instance.FPDFDoc_GetAttachmentCount(&requests.FPDFDoc_GetAttachmentCount{Document: d.Document})
	interactive := formErr != nil || form.FormType != 0
	if interactive || sigErr != nil || sig.Count != 0 || attErr != nil || att.AttachmentCount != 0 {
		r.Checks = append(r.Checks, QcCheck{"特殊内容", "WARN", "需要人工核对", "交互表单、签名或附件存在或无法确认；仅检测静态页面，不验证签名有效性及附件内容"})
	}
	limit := min(r.Pages, opts.MaxPages)
	totalPixels := 0
	for i := 0; i < limit; i++ {
		if cancelled != nil && cancelled() {
			return
		}
		label := fmt.Sprintf("第%d页", i+1)
		if step != nil {
			step(fmt.Sprintf("整页质检 %d/%d", i+1, r.Pages))
		}
		// A renderer may display a white page for a broken stream. Keep that
		// case separate from a truly blank page, just as full-text indexing does.
		if err := checkIndexPageContent(ctx, i+1); err != nil {
			r.Checks = append(r.Checks, QcCheck{label + " 整页检测", "FAIL", "未检测", "页面内容流无法核实（不代表空白或正文缺失）：" + err.Error()})
			continue
		}
		page := requests.Page{ByIndex: &requests.PageByIndex{Document: d.Document, Index: i}}
		size, err := instance.GetPageSize(&requests.GetPageSize{Page: page})
		if err != nil {
			r.Checks = append(r.Checks, QcCheck{label + " 整页检测", "FAIL", "未检测", "无法读取页面尺寸：" + err.Error()})
			continue
		}
		w, h := size.Width, size.Height
		longest, shortest := math.Max(w, h), math.Min(w, h)
		if !(longest > 0 && shortest > 0 && shortest/longest*qcRenderEdge >= 32 && qcRenderEdge*72/longest >= qcMinSampleDPI) {
			r.Checks = append(r.Checks, QcCheck{label + " 整页检测", "WARN", "未检测", "页面尺寸或长宽比例超出可信抽样范围，需人工核对"})
			continue
		}
		estimate := qcRenderEdge * int(math.Ceil(shortest/longest*qcRenderEdge))
		if totalPixels+estimate > qcRenderPixelBudget {
			coverageNote = fmt.Sprintf("达到单份 PDF 整页抽样像素上限，第 %d–%d 页未检；可拆分副本继续质检", i+1, r.Pages)
			break
		}
		totalPixels += estimate
		ann, annErr := instance.FPDFPage_GetAnnotCount(&requests.FPDFPage_GetAnnotCount{Page: page})
		uncertainVisual := interactive || annErr != nil || ann.Count != 0
		rendered, err := instance.RenderPageInPixels(&requests.RenderPageInPixels{Page: page, Width: qcRenderEdge, Height: qcRenderEdge, RenderFlags: enums.FPDF_RENDER_FLAG_ANNOT})
		if err != nil {
			r.Checks = append(r.Checks, QcCheck{label + " 整页检测", "FAIL", "未检测", "整页渲染失败：" + err.Error()})
			continue
		}
		// Copy onto white paper while the shared WASM bitmap is valid, then
		// release it before any more PDFium calls. Alpha-hidden ink isn't content.
		var gray []uint8
		var sw, sh int
		func() {
			defer rendered.Cleanup()
			if rendered.Result.Image == nil {
				return
			}
			b := rendered.Result.Image.Bounds()
			if b.Dx() < 32 || b.Dy() < 32 || b.Dx() > qcRenderEdge || b.Dy() > qcRenderEdge {
				return
			}
			gray, sw, sh = graySample(onWhite(toNRGBA(rendered.Result.Image)), 800)
		}()
		if len(gray) == 0 {
			r.Checks = append(r.Checks, QcCheck{label + " 整页检测", "WARN", "未检测", "未获得有效整页采样，需人工核对"})
			continue
		}
		complete++
		nonWhite := 0
		for _, v := range gray {
			if v < 200 {
				nonWhite++
			}
		}
		ratio := float64(nonWhite) * 100 / float64(len(gray))
		blankStatus, blankNote := "PASS", "整页可见版面采样（非内容完整性证明）"
		if ratio < opts.BlankPercent {
			blankStatus, blankNote = "FAIL", "疑似空白页，确认是否漏扫或有遮挡"
		}
		if ratio >= opts.BlankPercent && ratio < opts.NearBlankPercent {
			blankStatus, blankNote = "WARN", "近空白，人工核对内容是否完整"
		}
		if uncertainVisual {
			blankStatus = "WARN"
			blankNote += "；注释或交互外观未完全核对，请人工确认"
		}
		r.Checks = append(r.Checks, QcCheck{label + " 空白页", blankStatus, fmt.Sprintf("非白占比 %.3f%%（整页抽样）", ratio), blankNote})
		dpi, why, noRaster := qcMainScanDPI(instance, ctx, page, i+1, uncertainVisual)
		if dpi == 0 {
			measured := "无法自动判定"
			if noRaster {
				measured = "不适用扫描图阈值"
			}
			r.Checks = append(r.Checks, QcCheck{label + " 扫描质量", "WARN", measured, why + "；未按扫描图 DPI/模糊阈值判定"})
			continue
		}
		item := dpiCheck(dpi, "主扫描图版面有效DPI", opts)
		item.Name = label + " " + item.Name
		item.Message = strings.TrimSpace(item.Message + "（按图片像素与 PDF 放置尺寸计算，不代表原始扫描仪分辨率）")
		r.Checks = append(r.Checks, item)
		if ratio < opts.BlankPercent {
			continue
		} // No blur judgment of a blank page.
		variance := laplacianVariance(gray, sw, sh)
		status, note := "PASS", "整页采样清晰度，仅为提示"
		if variance < opts.BlurFail {
			status, note = "FAIL", "整页扫描清晰度偏低，请人工核对后决定是否重扫"
		} else if variance < opts.BlurWarn {
			status, note = "WARN", "整页扫描清晰度偏低，请人工核对"
		}
		r.Checks = append(r.Checks, QcCheck{label + " 模糊", status, fmt.Sprintf("拉普拉斯方差 %.1f（整页抽样）", variance), note})
	}
	if coverageNote == "" && limit < r.Pages {
		coverageNote = fmt.Sprintf("设置的逐页上限仅检查前 %d 页；第 %d–%d 页未检。未成功采样的页另有说明", limit, limit+1, r.Pages)
	}
}

// Restrict scan-only tests to one dominant, directly painted raster
// object. Invisible OCR text is okay; logos, composite images, form
// XObjects, vector/mixed layouts, clipping and unusual page units are
// not inferred to be full-page scans.
func qcMainScanDPI(instance pdfium.Pdfium, ctx *model.Context, page requests.Page, pageNr int, uncertainVisual bool) (float64, string, bool) {
	unknown := func(why string) (float64, string, bool) { return 0, why, false }
	if uncertainVisual {
		return unknown("含注释或交互外观，无法确认主扫描图")
	}
	dict, _, _, err := ctx.PageDict(pageNr, false)
	if err != nil {
		return unknown("页面物理尺寸无法确认")
	}
	if unit, ok := dict.Find("UserUnit"); ok {
		n, e := ctx.DereferenceNumber(unit)
		if e != nil || n != 1 {
			return unknown("非标准 PDF 页面单位，放置 DPI 无法可靠核对")
		}
	}
	count, err := instance.FPDFPage_CountObjects(&requests.FPDFPage_CountObjects{Page: page})
	if err != nil || count.Count < 0 || count.Count > qcMaxPageObjects {
		return unknown("页面对象无法完整核对")
	}
	var scan references.FPDF_PAGEOBJECT
	hasOther := false
	for j := 0; j < count.Count; j++ {
		obj, e := instance.FPDFPage_GetObject(&requests.FPDFPage_GetObject{Page: page, Index: j})
		if e != nil {
			return unknown("页面对象无法完整核对")
		}
		kind, e := instance.FPDFPageObj_GetType(&requests.FPDFPageObj_GetType{PageObject: obj.PageObject})
		if e != nil {
			return unknown("页面对象类型无法确认")
		}
		switch kind.Type {
		case enums.FPDF_PAGEOBJ_IMAGE:
			if scan != "" {
				return unknown("存在多幅图片，不能把任一图当作整页扫描")
			}
			scan = obj.PageObject
		case enums.FPDF_PAGEOBJ_TEXT:
			mode, e := instance.FPDFTextObj_GetTextRenderMode(&requests.FPDFTextObj_GetTextRenderMode{PageObject: obj.PageObject})
			if e != nil || mode.TextRenderMode != enums.FPDF_TEXTRENDERMODE_INVISIBLE {
				hasOther = true
			}
		case enums.FPDF_PAGEOBJ_FORM, enums.FPDF_PAGEOBJ_UNKNOWN:
			return unknown("存在嵌套或未知对象，不能确认扫描布局")
		default:
			hasOther = true
		}
	}
	if scan == "" {
		return 0, "未见直接绘制的扫描图，可能为原生电子页面", true
	}
	if hasOther {
		return unknown("图文或多对象混排（可能含标志、遮挡或覆盖），不是可确认的单张主扫描图")
	}
	active, err := instance.FPDFPageObj_GetIsActive(&requests.FPDFPageObj_GetIsActive{PageObject: scan})
	if err != nil || !active.Active {
		return unknown("图像可见状态无法确认")
	}
	transparency, err := instance.FPDFPageObj_HasTransparency(&requests.FPDFPageObj_HasTransparency{PageObject: scan})
	if err != nil || transparency.HasTransparency {
		return unknown("图像透明状态无法确认")
	}
	clip, err := instance.FPDFPageObj_GetClipPath(&requests.FPDFPageObj_GetClipPath{PageObject: scan})
	if err != nil {
		return unknown("图像裁剪状态无法确认")
	}
	paths, err := instance.FPDFClipPath_CountPaths(&requests.FPDFClipPath_CountPaths{ClipPath: clip.ClipPath})
	// In the pinned PDFium binding an empty/no clip path reports -1,
	// converted to this exact API error (as verified on ordinary scans).
	// A real clip path or unrelated API failure is not a simple scan.
	if (err != nil && err.Error() != "could not get clip path path count") || (paths != nil && paths.Count > 0) {
		return unknown("图像含裁剪路径或裁剪状态无法确认")
	}
	img, err := instance.FPDFImageObj_GetImagePixelSize(&requests.FPDFImageObj_GetImagePixelSize{ImageObject: scan})
	if err != nil || img.Width == 0 || img.Height == 0 {
		return unknown("图像原始像素尺寸无法确认")
	}
	tr, err := instance.FPDFPageObj_GetMatrix(&requests.FPDFPageObj_GetMatrix{PageObject: scan})
	if err != nil {
		return unknown("图像放置矩阵无法确认")
	}
	a, b, c, d := float64(tr.Matrix.A), float64(tr.Matrix.B), float64(tr.Matrix.C), float64(tr.Matrix.D)
	dx, dy := math.Hypot(a, b), math.Hypot(c, d)
	if !(dx > 0 && dy > 0 && math.Abs(a*c+b*d)/(dx*dy) < 0.00001 && ((math.Abs(b)/dx < 0.00001 && math.Abs(c)/dy < 0.00001) || (math.Abs(a)/dx < 0.00001 && math.Abs(d)/dy < 0.00001))) {
		return unknown("图像倾斜或变形，不能可靠测定单张扫描图")
	}
	bounds, err := instance.FPDFPageObj_GetBounds(&requests.FPDFPageObj_GetBounds{PageObject: scan})
	if err != nil {
		return unknown("图像放置范围无法确认")
	}
	box, err := instance.FPDF_GetPageBoundingBox(&requests.FPDF_GetPageBoundingBox{Page: page})
	if err != nil {
		return unknown("页面裁切边界无法确认")
	}
	pw, ph := float64(box.Rect.Right-box.Rect.Left), float64(box.Rect.Top-box.Rect.Bottom)
	overlapW := float64(min(box.Rect.Right, bounds.Right) - max(box.Rect.Left, bounds.Left))
	overlapH := float64(min(box.Rect.Top, bounds.Top) - max(box.Rect.Bottom, bounds.Bottom))
	if !(pw > 0 && ph > 0 && overlapW >= .9*pw && overlapH >= .9*ph) {
		return unknown("图片未覆盖可见页的大部分，不以整页扫描阈值评价小图")
	}
	// Page /Rotate and crop change the viewport, not the lengths of the
	// two image axes. Calculate density from the actual affine placement.
	dpi := math.Min(float64(img.Width)*72/dx, float64(img.Height)*72/dy)
	if !(dpi > 0 && !math.IsInf(dpi, 0)) {
		return unknown("图像放置分辨率无法确认")
	}
	return dpi, "", false
}
