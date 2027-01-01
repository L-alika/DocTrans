package core

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/pdfcpu/pdfcpu/pkg/api"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
)

type pdfReadHandle interface {
	io.ReadSeeker
	io.ReaderAt
}

type pdfDerivativeMode int

const (
	pdfRewrite pdfDerivativeMode = iota
	pdfVisibleImages
	pdfRebuild
)

// Every derivative works from the exact source bytes already selected or
// the conversion's private copy. Never rely on the parsed Encrypt pointer
// alone, because older pdfcpu misses certain direct dictionary references.
func readPDFForDerivation(r pdfReadHandle, size int64, conf *model.Configuration, mode pdfDerivativeMode) (ctx *model.Context, err error) {
	defer func() {
		if recover() != nil {
			ctx = nil
			err = errors.New("无法可靠核实 PDF 结构或页面内容；已停止导出，保留原件")
		}
	}()
	if err = checkPDFEncryptionAt(r, size); err != nil {
		return nil, err
	}
	if _, err = r.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	conf.Offline = true
	ctx, err = api.ReadContext(r, conf)
	if err != nil {
		return nil, errors.New("PDF 无法完整读取，请检查文件是否损坏")
	}
	if ctx.Encrypt != nil || ctx.E != nil {
		return nil, pdfEncrypted
	}
	if _, err = ctx.Catalog(); err != nil {
		return nil, errors.New("无法核实 PDF 文档目录")
	}
	if mode != pdfVisibleImages {
		if err = checkPDFRewrite(ctx); err != nil {
			return nil, err
		}
	}
	// Single/double-layer OFD and OCR lose interactive features; report
	// the existing explicit policy even when an interactive form is malformed.
	if mode == pdfRebuild {
		const reason = "PDF 含签名、交互表单或附件；转换无法保留这些内容，已停止并保留原文件"
		if _, ok := ctx.RootDict.Find("AcroForm"); ok {
			return nil, errors.New(reason)
		}
		if _, ok := ctx.RootDict.Find("AF"); ok {
			return nil, errors.New(reason)
		}
		if names, ok := ctx.RootDict.Find("Names"); ok {
			nd, e := ctx.DereferenceDict(names)
			if e != nil {
				return nil, errors.New("无法核实 PDF 附件目录")
			}
			if _, ok := nd.Find("EmbeddedFiles"); ok {
				return nil, errors.New(reason)
			}
		}
	}
	if err = ctx.EnsurePageCount(); err != nil || ctx.PageCount < 1 {
		return nil, errors.New("无法核实 PDF 页数")
	}
	pages := ctx.PageCount
	for i := 1; i <= pages; i++ {
		if err = checkIndexPageContent(ctx, i); err != nil {
			return nil, fmt.Errorf("PDF 第 %d 页内容无法完整核实，已停止导出：%w", i, err)
		}
	}
	if err = api.ValidateContext(ctx); err != nil {
		return nil, errors.New("PDF 结构校验失败，请检查文件是否损坏")
	}
	if ctx.PageCount != pages {
		return nil, errors.New("PDF 页数与结构校验不一致，已停止导出")
	}
	return ctx, nil
}
func checkPDFImageSource(data []byte) (*model.Context, error) {
	return readPDFForDerivation(bytes.NewReader(data), int64(len(data)), model.NewDefaultConfiguration(), pdfVisibleImages)
}
func checkPDFRenderBytes(data []byte) (*model.Context, error) {
	return readPDFForDerivation(bytes.NewReader(data), int64(len(data)), model.NewDefaultConfiguration(), pdfRebuild)
}
func checkPDFFile(path string) (*model.Context, error) {
	f, e := os.Open(path)
	if e != nil {
		return nil, e
	}
	defer f.Close()
	st, e := f.Stat()
	if e != nil || !st.Mode().IsRegular() {
		return nil, errors.New("无法读取待核验的 PDF")
	}
	return readPDFForDerivation(f, st.Size(), model.NewDefaultConfiguration(), pdfRewrite)
}
