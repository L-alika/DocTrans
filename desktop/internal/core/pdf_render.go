package core

import (
	"errors"
	"fmt"
	"image"
	"math"
	"os"
	"strings"
	"sync"
	"time"

	pdfium "github.com/klippa-app/go-pdfium"
	"github.com/klippa-app/go-pdfium/enums"
	"github.com/klippa-app/go-pdfium/requests"
	"github.com/klippa-app/go-pdfium/webassembly"
	"github.com/tetratelabs/wazero"
)

// Embedded PDFium/WASM provides full-page rendering without installing
// an executable. Do not grant the module access to the host filesystem.
// Only one document worker is needed for the local desktop queue.
var renderPoolOnce sync.Once
var renderPool pdfium.Pool
var renderPoolErr error

// Reuse the same single, offline worker for rendering and logical page text.
func localPDFWorker() (pdfium.Pdfium, error) {
	renderPoolOnce.Do(func() {
		renderPool, renderPoolErr = webassembly.Init(webassembly.Config{MaxIdle: 1, MaxTotal: 1, FSConfig: wazero.NewFSConfig()})
	})
	if renderPoolErr != nil {
		return nil, fmt.Errorf("本地 PDF 组件不可用：%w", renderPoolErr)
	}
	return renderPool.GetInstance(30 * time.Second)
}

func visitPDFPages(file File, dpi int, preserveText bool, step func(string), cancelled func() bool, visit func(image.Image, float64, float64) error) error {
	if dpi == 0 {
		dpi = 200
	}
	if dpi < 72 || dpi > 600 {
		return errors.New("PDF 渲染分辨率不在 72–600 DPI 范围内")
	}
	if cancelled != nil && cancelled() {
		return errors.New("已取消")
	}
	data, err := readChecked(file)
	if err != nil {
		return err
	}
	verified, err := checkPDFRenderBytes(data)
	if err != nil {
		return err
	}
	instance, err := localPDFWorker()
	if err != nil {
		return err
	}
	defer instance.Close()
	d, err := instance.OpenDocument(&requests.OpenDocument{File: &data})
	if err != nil {
		return fmt.Errorf("无法完整打开 PDF（可能已加密或损坏），原文件已保留：%w", err)
	}
	defer instance.FPDF_CloseDocument(&requests.FPDF_CloseDocument{Document: d.Document})
	security, err := instance.FPDF_GetSecurityHandlerRevision(&requests.FPDF_GetSecurityHandlerRevision{Document: d.Document})
	if err != nil {
		return err
	}
	if security.SecurityHandlerRevision != -1 {
		return pdfEncrypted
	}
	sig, err := instance.FPDF_GetSignatureCount(&requests.FPDF_GetSignatureCount{Document: d.Document})
	if err != nil {
		return err
	}
	form, err := instance.FPDF_GetFormType(&requests.FPDF_GetFormType{Document: d.Document})
	if err != nil {
		return err
	}
	att, err := instance.FPDFDoc_GetAttachmentCount(&requests.FPDFDoc_GetAttachmentCount{Document: d.Document})
	if err != nil {
		return err
	}
	if sig.Count != 0 || form.FormType != 0 || att.AttachmentCount != 0 {
		return errors.New("PDF 含签名、交互表单或附件；转换无法保留这些内容，已停止并保留原文件")
	}
	count, err := instance.FPDF_GetPageCount(&requests.FPDF_GetPageCount{Document: d.Document})
	if err != nil {
		return err
	}
	if count.PageCount < 1 || count.PageCount != verified.PageCount {
		return errors.New("PDF 渲染页数与预检不一致，未生成结果")
	}
	var totalPixels float64
	for i := 0; i < count.PageCount; i++ {
		if cancelled != nil && cancelled() {
			return errors.New("已取消，未保留本批次结果")
		}
		page := requests.Page{ByIndex: &requests.PageByIndex{Document: d.Document, Index: i}}
		if preserveText {
			tx, e := instance.GetPageText(&requests.GetPageText{Page: page})
			if e != nil {
				return e
			}
			if strings.TrimSpace(tx.Text) != "" {
				return fmt.Errorf("PDF 第 %d 页已有文字层，重新 OCR 会替换其原文；已停止并保留原件。只需可视版面时可选择单层 OFD", i+1)
			}
		}
		size, e := instance.FPDF_GetPageSizeByIndexF(&requests.FPDF_GetPageSizeByIndexF{Document: d.Document, Index: i})
		if e != nil {
			return e
		}
		w, h := float64(size.Size.Width), float64(size.Size.Height)
		pixels := math.Ceil(w*float64(dpi)/72) * math.Ceil(h*float64(dpi)/72)
		totalPixels += pixels
		if totalPixels > 320000000 {
			return fmt.Errorf("整份 PDF 的渲染像素超出单次安全上限，第 %d 页起未生成；请降低分辨率或拆分副本", i+1)
		}
		if !(w > 0 && h > 0 && pixels > 0 && pixels <= 80000000) {
			return fmt.Errorf("第 %d 页尺寸超出安全上限，未生成不完整结果", i+1)
		}
		if step != nil {
			step(fmt.Sprintf("整页渲染 %d / %d", i+1, count.PageCount))
		}
		r, e := instance.RenderPageInDPI(&requests.RenderPageInDPI{Page: page, DPI: dpi, RenderFlags: enums.FPDF_RENDER_FLAG_ANNOT})
		if e != nil {
			return fmt.Errorf("第 %d 页无法完整渲染：%w", i+1, e)
		}
		e = func() error {
			defer r.Cleanup()
			if r.Result.Image == nil {
				return errors.New("PDF 渲染未返回页面")
			}
			return visit(r.Result.Image, w, h)
		}()
		if e != nil {
			return e
		}
	}
	return nil
}

func singleLayerPDF(file File, dpi int, step func(string), cancelled func() bool) ([]ofdPage, error) {
	var pages []ofdPage
	err := visitPDFPages(file, dpi, false, step, cancelled, func(img image.Image, w, h float64) error {
		// Use lossless PNG for text, diagrams and mixed vector/image pages.
		data, _, e := encodeImage(img, "png", ImageOptions{})
		if e != nil {
			return e
		}
		pages = append(pages, ofdPage{imgData: data, imgFormat: "PNG", imgW: img.Bounds().Dx(), imgH: img.Bounds().Dy(), pageWmm: w * 25.4 / 72, pageHmm: h * 25.4 / 72})
		return nil
	})
	if err != nil {
		return nil, err
	}
	return pages, nil
}

// One path for the Office tool and the persistent task center. A native
// text-bearing intermediate must not silently be replaced by OCR guesses.
func officePDFPages(engine OcrEngine, path string, opts OfficeOptions, tmp string, step func(string), cancelled func() bool) ([]ofdPage, error) {
	info, e := os.Lstat(path)
	if e != nil {
		return nil, e
	}
	file := File{Path: path, Size: info.Size()}
	if opts.Output == "ofd-double" {
		p, e := recognizePDF(engine, file, OcrOptions{DPI: 200, Deskew: opts.Deskew}, tmp, true, step, cancelled)
		if e != nil {
			return nil, fmt.Errorf("Office 双层 OFD 未生成：%w。保留原生可搜索文字请选 Office 转 PDF", e)
		}
		return ocrPagesToOfd(p), nil
	}
	return singleLayerPDF(file, 200, step, cancelled)
}
