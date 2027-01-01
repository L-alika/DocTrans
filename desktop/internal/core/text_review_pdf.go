package core

import (
	"bytes"
	"errors"
	"fmt"
	"strings"

	pdfium "github.com/klippa-app/go-pdfium"
	"github.com/klippa-app/go-pdfium/enums"
	"github.com/klippa-app/go-pdfium/references"
	"github.com/klippa-app/go-pdfium/requests"
	"github.com/pdfcpu/pdfcpu/pkg/api"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
)

type pdfTextReview struct {
	worker    pdfium.Pdfium
	doc       references.FPDF_DOCUMENT
	context   *model.Context
	count     int
	signature bool
}

func openTextReviewPDF(data []byte) (v *pdfTextReview, err error) {
	if !bytes.Contains(data[:min(len(data), 1024)], []byte("%PDF-")) {
		return nil, errors.New("无效的 PDF 文件")
	}
	if e := checkPDFEncryption(data); e != nil {
		return nil, fmt.Errorf("文字层无法安全读取：%w", e)
	}
	p, e := localPDFWorker()
	if e != nil {
		return nil, e
	}
	keep := false
	defer func() {
		if !keep {
			p.Close()
		}
	}()
	d, e := p.OpenDocument(&requests.OpenDocument{File: &data})
	if e != nil {
		return nil, errors.New("PDF 无法打开：文件可能已加密或损坏。未尝试密码")
	}
	defer func() {
		if !keep {
			p.FPDF_CloseDocument(&requests.FPDF_CloseDocument{Document: d.Document})
		}
	}()
	protection, e := p.FPDF_GetSecurityHandlerRevision(&requests.FPDF_GetSecurityHandlerRevision{Document: d.Document})
	if e != nil {
		return nil, errors.New("无法确认 PDF 是否加密")
	}
	if protection.SecurityHandlerRevision != -1 {
		return nil, errors.New("PDF 已加密，不能读取或导出文字层")
	}
	n, e := p.FPDF_GetPageCount(&requests.FPDF_GetPageCount{Document: d.Document})
	if e != nil || n.PageCount < 1 {
		return nil, errors.New("无法确认 PDF 页面数量")
	}
	if n.PageCount > reviewPageLimit {
		return nil, fmt.Errorf("文字层查看暂支持 %d 页以内的文档", reviewPageLimit)
	}
	cfg := model.NewDefaultConfiguration()
	cfg.Offline = true
	ctx, e := api.ReadContext(bytes.NewReader(data), cfg)
	if e != nil {
		return nil, errors.New("PDF 页目录无法完整读取")
	}
	if ctx.Encrypt != nil || ctx.E != nil {
		return nil, errors.New("PDF 已加密，不能读取或导出文字层")
	}
	if e = ctx.EnsurePageCount(); e != nil || ctx.PageCount != n.PageCount {
		return nil, errors.New("PDF 页数无法交叉核实")
	}
	if _, e = ctx.Catalog(); e != nil {
		return nil, errors.New("无法读取 PDF 文档目录")
	}
	// A signature is not a reason to block read-only inspection. It is not
	// validated or altered, and the TXT is not a signed derivative.
	sig, e := p.FPDF_GetSignatureCount(&requests.FPDF_GetSignatureCount{Document: d.Document})
	if e != nil {
		return nil, errors.New("无法核实 PDF 签名信息")
	}
	signature := sig.Count > 0
	if e := checkPDFRewrite(ctx); e != nil {
		if !strings.Contains(e.Error(), "签名") {
			return nil, errors.New("PDF 签名或权限结构无法核实")
		}
		signature = true
	}
	keep = true
	return &pdfTextReview{worker: p, doc: d.Document, context: ctx, count: n.PageCount, signature: signature}, nil
}
func (d *pdfTextReview) pages() int   { return d.count }
func (d *pdfTextReview) signed() bool { return d.signature }
func (d *pdfTextReview) close() {
	d.worker.FPDF_CloseDocument(&requests.FPDF_CloseDocument{Document: d.doc})
	d.worker.Close()
}
func (d *pdfTextReview) page(n int) (TextReviewPage, error) {
	// Same decoded content-stream validation as fulltext indexing, before
	// interpreting an apparently empty text layer as a genuine page state.
	remainingBudget := pageContentBudget
	if e := checkPageContentBudget(d.context, n, &remainingBudget); e != nil {
		return TextReviewPage{}, fmt.Errorf("页面内容流无法核实：%w", e)
	}
	p := d.worker
	pg, e := p.FPDF_LoadPage(&requests.FPDF_LoadPage{Document: d.doc, Index: n - 1})
	if e != nil {
		return TextReviewPage{}, errors.New("无法打开此 PDF 页")
	}
	defer p.FPDF_ClosePage(&requests.FPDF_ClosePage{Page: pg.Page})
	ref := requests.Page{ByReference: &pg.Page}
	tp, e := p.FPDFText_LoadPage(&requests.FPDFText_LoadPage{Page: ref})
	if e != nil {
		return TextReviewPage{}, errors.New("无法读取此页文字层")
	}
	defer p.FPDFText_ClosePage(&requests.FPDFText_ClosePage{TextPage: tp.TextPage})
	count, e := p.FPDFText_CountChars(&requests.FPDFText_CountChars{TextPage: tp.TextPage})
	if e != nil || count.Count < 0 || count.Count > maxPageRunes {
		return TextReviewPage{}, errors.New("此页文字数量无法核实或超过安全上限，未截断输出")
	}
	if count.Count > 0 {
		txt, e := p.FPDFText_GetText(&requests.FPDFText_GetText{TextPage: tp.TextPage, StartIndex: 0, Count: count.Count})
		if e != nil {
			return TextReviewPage{}, errors.New("此页部分文字无法读取")
		}
		normalized, e := reviewText(strings.TrimRight(txt.Text, "\x00"))
		if e != nil {
			return TextReviewPage{}, e
		}
		if strings.TrimSpace(normalized) != "" {
			return TextReviewPage{Status: "text", Text: normalized, Message: "提取原有文字层，未经文字正确性或阅读顺序校验"}, nil
		}
	}
	objects, e := p.FPDFPage_CountObjects(&requests.FPDFPage_CountObjects{Page: ref})
	if e != nil || objects.Count < 0 || objects.Count > 100000 {
		return TextReviewPage{}, errors.New("无法核实页面对象")
	}
	ann, e := p.FPDFPage_GetAnnotCount(&requests.FPDFPage_GetAnnotCount{Page: ref})
	if e != nil || ann.Count < 0 {
		return TextReviewPage{}, errors.New("无法核实页面批注")
	}
	if objects.Count == 0 && ann.Count == 0 && remainingBudget == pageContentBudget {
		return TextReviewPage{Status: "blank", Message: "该页没有发现页面对象或批注（结构空白）"}, nil
	}
	// Text-bearing objects with no mapped characters are not reported as
	// image-only. Inspect nested form objects conservatively, within limits.
	remaining := 100000
	for i := 0; i < objects.Count; i++ {
		o, e := p.FPDFPage_GetObject(&requests.FPDFPage_GetObject{Page: ref, Index: i})
		if e != nil {
			return TextReviewPage{}, errors.New("无法核实页面对象")
		}
		text, e := reviewHasText(p, o.PageObject, 0, &remaining)
		if e != nil {
			return TextReviewPage{}, e
		}
		if text {
			return TextReviewPage{}, errors.New("发现文字对象，但没有可核实的非空字符；请人工核对字体及可见页面")
		}
	}
	return TextReviewPage{Status: "no-text", Message: "未发现可提取文字（可能为图像、图形或批注；不代表视觉空白）"}, nil
}
func reviewHasText(p pdfium.Pdfium, object references.FPDF_PAGEOBJECT, depth int, remaining *int) (bool, error) {
	*remaining--
	if depth > 32 || *remaining < 0 {
		return false, errors.New("页面对象过于复杂，无法确认未提取文字的原因")
	}
	t, e := p.FPDFPageObj_GetType(&requests.FPDFPageObj_GetType{PageObject: object})
	if e != nil {
		return false, errors.New("无法核实页面对象类型")
	}
	if t.Type == enums.FPDF_PAGEOBJ_TEXT {
		return true, nil
	}
	if t.Type == enums.FPDF_PAGEOBJ_FORM {
		n, e := p.FPDFFormObj_CountObjects(&requests.FPDFFormObj_CountObjects{PageObject: object})
		if e != nil || n.Count < 0 || n.Count > *remaining {
			return false, errors.New("无法核实嵌套页面对象")
		}
		for i := 0; i < n.Count; i++ {
			o, e := p.FPDFFormObj_GetObject(&requests.FPDFFormObj_GetObject{PageObject: object, Index: uint64(i)})
			if e != nil {
				return false, errors.New("无法核实嵌套页面对象")
			}
			found, e := reviewHasText(p, o.PageObject, depth+1, remaining)
			if e != nil || found {
				return found, e
			}
		}
	}
	if t.Type == enums.FPDF_PAGEOBJ_UNKNOWN {
		return false, errors.New("存在未知页面对象，无法确认文字层为空")
	}
	return false, nil
}
