package core

import (
	"bytes"
	"errors"
	"fmt"
	"strings"

	pdfium "github.com/klippa-app/go-pdfium"
	"github.com/klippa-app/go-pdfium/references"
	"github.com/klippa-app/go-pdfium/requests"
	"github.com/pdfcpu/pdfcpu/pkg/api"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
)

// Resolve real page positions rather than guessing from stream order: one
// entry for every page, even when none of its objects contain searchable text.
func extractPdfText(data []byte) ([]string, error) {
	if !bytes.Contains(data[:min(len(data), 1024)], []byte("%PDF-")) {
		return nil, errors.New("不是有效的 PDF")
	}
	p, err := localPDFWorker()
	if err != nil {
		return nil, err
	}
	defer p.Close()
	d, err := p.OpenDocument(&requests.OpenDocument{File: &data})
	if err != nil {
		return nil, fmt.Errorf("PDF 无法打开（可能已加密或损坏）：%w", err)
	}
	defer p.FPDF_CloseDocument(&requests.FPDF_CloseDocument{Document: d.Document})
	protection, err := p.FPDF_GetSecurityHandlerRevision(&requests.FPDF_GetSecurityHandlerRevision{Document: d.Document})
	if err != nil {
		return nil, err
	}
	if protection.SecurityHandlerRevision != -1 {
		return nil, errors.New("PDF 已加密，无法索引文字层")
	}
	count, err := p.FPDF_GetPageCount(&requests.FPDF_GetPageCount{Document: d.Document})
	if err != nil {
		return nil, err
	}
	if count.PageCount < 1 {
		return nil, errors.New("PDF 没有页面")
	}
	// Viewers may draw the rest of a document even when an individual contents
	// stream cannot be decoded. A partial text snapshot must not look complete.
	cfg := model.NewDefaultConfiguration()
	cfg.Offline = true
	ctx, err := api.ReadContext(bytes.NewReader(data), cfg)
	if err != nil {
		return nil, fmt.Errorf("PDF 页目录无法核实：%w", err)
	}
	if err = ctx.EnsurePageCount(); err != nil {
		return nil, err
	}
	if ctx.PageCount != count.PageCount {
		return nil, errors.New("PDF 页数无法核实")
	}
	var pages []string
	for i := 0; i < count.PageCount; i++ {
		if e := checkIndexPageContent(ctx, i+1); e != nil {
			return nil, fmt.Errorf("PDF 第 %d 页内容无法核实：%w", i+1, e)
		}
		txt, e := indexPDFPage(p, d.Document, i)
		if e != nil {
			return nil, fmt.Errorf("PDF 第 %d 页文字无法读取：%w", i+1, e)
		}
		pages = append(pages, txt)
	}
	return pages, nil
}

func indexPDFPage(p pdfium.Pdfium, d references.FPDF_DOCUMENT, index int) (string, error) {
	page, err := p.FPDF_LoadPage(&requests.FPDF_LoadPage{Document: d, Index: index})
	if err != nil {
		return "", err
	}
	defer p.FPDF_ClosePage(&requests.FPDF_ClosePage{Page: page.Page})
	text, err := p.FPDFText_LoadPage(&requests.FPDFText_LoadPage{Page: requests.Page{ByReference: &page.Page}})
	if err != nil {
		return "", err
	}
	defer p.FPDFText_ClosePage(&requests.FPDFText_ClosePage{TextPage: text.TextPage})
	n, err := p.FPDFText_CountChars(&requests.FPDFText_CountChars{TextPage: text.TextPage})
	if err != nil {
		return "", err
	}
	if n.Count < 0 {
		return "", errors.New("无法读取文字数量")
	}
	if n.Count == 0 {
		return "", nil
	}
	r, err := p.FPDFText_GetText(&requests.FPDFText_GetText{TextPage: text.TextPage, StartIndex: 0, Count: min(n.Count, maxPageRunes)})
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(strings.TrimRight(r.Text, "\x00")), nil
}
