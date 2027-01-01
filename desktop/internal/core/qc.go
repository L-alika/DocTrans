package core

// Conversion preflight QC, ported from the old Java PreflightQcService
// with the same checks and default thresholds (QcProperties): format
// consistency, DPI (warn <200, fail <150), blank page (non-white ratio
// warn <1%, fail <0.1%), blur (Laplacian variance warn <500, fail <100).
// Thresholds are adjustable per run. Differences from the Java version,
// forced by the Go stack: PDF pages are judged on their largest
// embedded image (pdfcpu cannot render pages), so a vector PDF gets a
// "no embedded scan" warning instead of rendered blank/blur checks,
// and PDF effective DPI assumes the scan fills the page. Multi-frame
// TIFF checks each main image directory, with an explicit quality limit. Skew detection is not ported.

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"io"
	"math"
	"os"
	"path/filepath"
	"strings"

	"github.com/pdfcpu/pdfcpu/pkg/api"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
)

// QcOptions holds the adjustable thresholds. Zero fields take the old
// defaults, so the UI can send only what the user changed.
type QcOptions struct {
	DpiWarn          int     // default 200
	DpiFail          int     // default 150
	BlankPercent     float64 // non-white % below this = blank, default 0.1
	NearBlankPercent float64 // non-white % below this = near blank, default 1
	BlurWarn         float64 // Laplacian variance, default 500
	BlurFail         float64 // default 100
	MaxPages         int     // per-PDF page check cap, default 100
}

func (o QcOptions) withDefaults() QcOptions {
	if o.DpiWarn == 0 {
		o.DpiWarn = 200
	}
	if o.DpiFail == 0 {
		o.DpiFail = 150
	}
	if o.BlankPercent == 0 {
		o.BlankPercent = 0.1
	}
	if o.NearBlankPercent == 0 {
		o.NearBlankPercent = 1
	}
	if o.BlurWarn == 0 {
		o.BlurWarn = 500
	}
	if o.BlurFail == 0 {
		o.BlurFail = 100
	}
	if o.MaxPages == 0 {
		o.MaxPages = 100
	}
	return o
}

func (o QcOptions) valid() error {
	o = o.withDefaults()
	switch {
	case o.DpiFail < 1 || o.DpiWarn < o.DpiFail || o.DpiWarn > 2400:
		return errors.New("DPI 阈值无效（不合格线须不高于警告线）")
	case o.BlankPercent < 0 || o.NearBlankPercent < o.BlankPercent || o.NearBlankPercent > 100:
		return errors.New("空白页阈值无效（空白线须不高于近空白线）")
	case o.BlurFail < 0 || o.BlurWarn < o.BlurFail:
		return errors.New("模糊阈值无效（不合格线须不高于警告线）")
	case o.MaxPages < 1 || o.MaxPages > 10000:
		return errors.New("逐页检测上限无效")
	}
	return nil
}

// QcCheck is one check line. Status: PASS / WARN / FAIL, as in the old
// report model.
type QcCheck struct {
	Name     string
	Status   string
	Measured string
	Message  string
}

type QcFileResult struct {
	Path   string
	Name   string
	Status string
	Size   int64
	Pages  int
	Checks []QcCheck
}

// QcReport is the batch result. Dir holds the exported CSV report in a
// fresh folder under the chosen parent, like other tools.
type QcReport struct {
	Dir     string
	Message string
	Total   int
	Pass    int
	Warn    int
	Fail    int
	Files   []QcFileResult
}

// RunQc checks a batch of images/PDFs and writes the CSV report. One
// bad file is a FAIL line, never a batch failure; cancelling removes
// the report folder. Originals are never modified.
func RunQc(files []File, opts QcOptions, parent string, step func(string), cancelled func() bool) (QcReport, error) {
	if len(files) == 0 {
		return QcReport{}, errors.New("请添加图片或 PDF")
	}
	if err := opts.valid(); err != nil {
		return QcReport{}, err
	}
	opts = opts.withDefaults()
	dir, err := os.MkdirTemp(parent, "DocTrans-")
	if err != nil {
		return QcReport{}, err
	}
	keep := false
	defer func() {
		if !keep {
			os.RemoveAll(dir)
		}
	}()
	report := QcReport{Total: len(files)}
	for i, file := range files {
		if cancelled != nil && cancelled() {
			return QcReport{}, errors.New("已取消，未保留本批次结果")
		}
		step(fmt.Sprintf("质检 %d / %d：%s", i+1, len(files), filepath.Base(file.Path)))
		result := inspectQc(file, opts, cancelled)
		if cancelled != nil && cancelled() {
			return QcReport{}, errors.New("已取消，未保留本批次结果")
		}
		switch result.Status {
		case "FAIL":
			report.Fail++
		case "WARN":
			report.Warn++
		default:
			report.Pass++
		}
		report.Files = append(report.Files, result)
	}
	csv := qcReportCSV(report)
	if err := os.WriteFile(filepath.Join(dir, "质检报告.csv"), csv, 0600); err != nil {
		return QcReport{}, err
	}
	report.Dir = dir
	report.Message = fmt.Sprintf("质检 %d 个文件：通过 %d、警告 %d、不合格 %d",
		report.Total, report.Pass, report.Warn, report.Fail)
	keep = true
	return report, nil
}

func qcReportCSV(report QcReport) []byte {
	var b strings.Builder
	b.WriteString("\uFEFF文件,路径,大小字节,页数,总体结论,检测项,结论,实测值,说明\r\n")
	for _, f := range report.Files {
		for _, c := range f.Checks {
			cells := []string{f.Name, f.Path, fmt.Sprint(f.Size), fmt.Sprint(f.Pages),
				qcStatusCn(f.Status), c.Name, qcStatusCn(c.Status), c.Measured, c.Message}
			for i, cell := range cells {
				if i > 0 {
					b.WriteByte(',')
				}
				b.WriteString(csvCell(cell))
			}
			b.WriteString("\r\n")
		}
	}
	return []byte(b.String())
}

func qcStatusCn(s string) string {
	switch s {
	case "FAIL":
		return "不合格"
	case "WARN":
		return "警告"
	}
	return "通过"
}

// csvCell quotes a cell and neutralizes spreadsheet formula injection,
// exactly as the old export did.
func csvCell(v string) string {
	stripped := strings.TrimLeft(v, " \t\r\n")
	if stripped != "" && strings.ContainsRune("=+-@\t\r", rune(stripped[0])) {
		v = "'" + v
	}
	return `"` + strings.ReplaceAll(v, `"`, `""`) + `"`
}

func finishQc(r *QcFileResult) QcFileResult {
	r.Status = "PASS"
	for _, c := range r.Checks {
		if c.Status == "FAIL" {
			r.Status = "FAIL"
			break
		}
		if c.Status == "WARN" {
			r.Status = "WARN"
		}
	}
	return *r
}

func sniffFormat(head []byte) string {
	switch {
	case len(head) >= 4 && string(head[:4]) == "%PDF":
		return "pdf"
	case len(head) >= 2 && head[0] == 0xff && head[1] == 0xd8:
		return "jpeg"
	case len(head) >= 4 && head[0] == 0x89 && string(head[1:4]) == "PNG":
		return "png"
	case len(head) >= 2 && string(head[:2]) == "BM":
		return "bmp"
	case len(head) >= 4 && (string(head[:4]) == "II*\x00" || string(head[:4]) == "MM\x00*"):
		return "tiff"
	case len(head) >= 12 && string(head[:4]) == "RIFF" && string(head[8:12]) == "WEBP":
		return "webp"
	}
	return ""
}

func inspectQc(file File, opts QcOptions, cancelled func() bool) QcFileResult {
	r := QcFileResult{Path: file.Path, Name: filepath.Base(file.Path), Size: file.Size}
	data, err := readChecked(file)
	if err != nil {
		r.Checks = append(r.Checks, QcCheck{"完整性", "FAIL", "-", err.Error()})
		return finishQc(&r)
	}
	r.Size = int64(len(data))
	if len(data) == 0 {
		r.Checks = append(r.Checks, QcCheck{"完整性", "FAIL", "0 字节", "零字节文件，需重新扫描/导出"})
		return finishQc(&r)
	}
	magic := sniffFormat(data)
	if magic == "" {
		r.Checks = append(r.Checks, QcCheck{"完整性", "FAIL", "无法识别", "文件头无法识别，疑似损坏"})
		return finishQc(&r)
	}
	ext := strings.TrimPrefix(strings.ToLower(filepath.Ext(file.Path)), ".")
	matches := magic == ext || (magic == "jpeg" && ext == "jpg") || (magic == "tiff" && ext == "tif")
	if !matches {
		r.Checks = append(r.Checks, QcCheck{"格式一致性", "FAIL",
			"实际 " + magic + " / 扩展名 ." + ext, "格式与扩展名不符，转换可能失败"})
	} else {
		r.Checks = append(r.Checks, QcCheck{"格式一致性", "PASS", magic, ""})
	}
	if magic == "pdf" {
		inspectQcPdf(file, &r, opts, cancelled)
	} else {
		inspectQcImage(data, magic, &r, opts)
	}
	return finishQc(&r)
}

func dpiCheck(dpi float64, source string, opts QcOptions) QcCheck {
	measured := fmt.Sprintf("%.0f DPI（%s）", dpi, source)
	switch {
	case dpi < float64(opts.DpiFail):
		return QcCheck{"分辨率", "FAIL", measured, fmt.Sprintf("低于 %d DPI，建议重扫", opts.DpiFail)}
	case dpi < float64(opts.DpiWarn):
		return QcCheck{"分辨率", "WARN", measured, fmt.Sprintf("低于 %d DPI，OCR 精度可能受影响", opts.DpiWarn)}
	}
	return QcCheck{"分辨率", "PASS", measured, ""}
}

func inspectQcImage(data []byte, magic string, r *QcFileResult, opts QcOptions) {
	bo, offsets, problem := tiffPageOffsets(data)
	if problem != nil {
		r.Checks = append(r.Checks, QcCheck{"完整性", "FAIL", "-", problem.Error()})
		return
	}
	if len(offsets) > 1 {
		r.Pages = len(offsets)
		checked := 0
		_, e := visitFrames(data, func(img image.Image) error {
			n := checked
			checked++
			if n >= opts.MaxPages {
				return nil
			}
			dpi, ok := tiffDPIAt(data, bo, int(offsets[n]))
			first := len(r.Checks)
			inspectQcFrame(img, dpi, ok, r, opts)
			for j := first; j < len(r.Checks); j++ {
				r.Checks[j].Name = fmt.Sprintf("第%d页 %s", n+1, r.Checks[j].Name)
			}
			return nil
		})
		if e != nil {
			r.Checks = append(r.Checks, QcCheck{"完整性", "FAIL", "-", e.Error()})
			return
		}
		if len(offsets) > opts.MaxPages {
			r.Checks = append(r.Checks, QcCheck{"逐页检测范围", "WARN", fmt.Sprintf("前 %d/%d 页", opts.MaxPages, len(offsets)), "其余页仅核对可解码，未进行空白/模糊/DPI检测"})
		}
		return
	}
	img, _, err := decodeImage(data)
	if err != nil {
		r.Checks = append(r.Checks, QcCheck{"完整性", "FAIL", "-", "图片无法解码：" + err.Error()})
		return
	}
	r.Pages = 1
	dpi, ok := imageDPI(data, magic)
	inspectQcFrame(img, dpi, ok, r, opts)
}

func inspectQcFrame(img image.Image, dpi float64, hasDPI bool, r *QcFileResult, opts QcOptions) {
	b := img.Bounds()
	if b.Dx() <= 0 || b.Dy() <= 0 || int64(b.Dx())*int64(b.Dy()) > 80000000 {
		r.Checks = append(r.Checks, QcCheck{"完整性", "FAIL",
			fmt.Sprintf("%dx%d", b.Dx(), b.Dy()), "单张图片超过 8000 万像素或尺寸无效"})
		return
	}
	r.Checks = append(r.Checks, QcCheck{"完整性", "PASS", fmt.Sprintf("%dx%d", b.Dx(), b.Dy()), ""})
	if hasDPI {
		r.Checks = append(r.Checks, dpiCheck(dpi, "元数据", opts))
	} else {
		// No DPI metadata: estimate from the A4 long edge, as the old
		// version did, and never let the estimate pass silently.
		est := float64(max(b.Dx(), b.Dy())) / (297.0 / 25.4)
		item := dpiCheck(est, "按A4估算", opts)
		if item.Status == "PASS" {
			item.Status = "WARN"
			item.Message = "无 DPI 元数据，按 A4 估算达标，请人工确认扫描分辨率"
		} else {
			item.Message += "（无 DPI 元数据，按 A4 估算）"
		}
		r.Checks = append(r.Checks, item)
	}
	r.Checks = append(r.Checks, pageQualityChecks(img, "", opts)...)
}

func inspectQcPdf(file File, r *QcFileResult, opts QcOptions, cancelled func() bool) {
	dims, err := api.PageDimsFile(file.Path)
	if err != nil {
		name := "完整性"
		msg := "PDF 无法打开：" + err.Error()
		if strings.Contains(strings.ToLower(err.Error()), "password") {
			name = "加密"
			msg = "PDF 已加密且无口令，无法转换"
		}
		r.Checks = append(r.Checks, QcCheck{name, "FAIL", "-", msg})
		return
	}
	r.Pages = len(dims)
	if len(dims) == 0 {
		r.Checks = append(r.Checks, QcCheck{"页数", "FAIL", "0 页", "PDF 无页面"})
		return
	}
	if len(dims) > 1000 {
		r.Checks = append(r.Checks, QcCheck{"页数", "WARN", fmt.Sprintf("%d 页", len(dims)), "页数异常多，确认是否为合并件"})
	} else {
		r.Checks = append(r.Checks, QcCheck{"页数", "PASS", fmt.Sprintf("%d 页", len(dims)), ""})
	}
	f, err := os.Open(file.Path)
	if err != nil {
		r.Checks = append(r.Checks, QcCheck{"完整性", "FAIL", "-", err.Error()})
		return
	}
	defer f.Close()
	extracted, err := api.ExtractImagesRaw(f, nil, nil)
	if err != nil {
		r.Checks = append(r.Checks, QcCheck{"完整性", "FAIL", "-", "提取 PDF 页图失败：" + err.Error()})
		return
	}
	extracted = reorderExtractedImages(extracted, len(dims))
	checked := min(len(dims), opts.MaxPages)
	minDpi := math.Inf(1)
	anyImage := false
	for i := 0; i < checked; i++ {
		if cancelled != nil && cancelled() {
			return
		}
		var bestData []byte
		var bestW, bestH int
		if i < len(extracted) {
			for _, img := range extracted[i] {
				if img.IsImgMask || img.Thumb {
					continue
				}
				data, err := io.ReadAll(img.Reader)
				if err != nil {
					continue
				}
				w, h := embeddedImageDims(data, img.Width, img.Height)
				if bestData == nil || w*h > bestW*bestH {
					bestData, bestW, bestH = data, w, h
				}
			}
		}
		label := fmt.Sprintf("第%d页", i+1)
		if bestData == nil {
			continue
		}
		anyImage = true
		// Effective DPI assuming the scan fills the page; the Java
		// version used the exact placement matrix, which pdfcpu does
		// not expose. Small placed images (logos) read low here.
		if dims[i].Width > 0 && dims[i].Height > 0 {
			dpi := math.Min(float64(bestW)/(dims[i].Width/72), float64(bestH)/(dims[i].Height/72))
			if dpi < minDpi {
				minDpi = dpi
			}
		}
		decoded, _, err := decodeImage(bestData)
		if err != nil {
			if raw := rawRGB(bestData, bestW, bestH); raw != nil {
				decoded = raw
			} else {
				r.Checks = append(r.Checks, QcCheck{label + " 完整性", "FAIL", "-", "该页扫描图无法解码"})
				continue
			}
		}
		r.Checks = append(r.Checks, pageQualityChecks(decoded, label, opts)...)
	}
	if !anyImage {
		r.Checks = append(r.Checks, QcCheck{"分辨率", "WARN", "无内嵌扫描图",
			"未检出内嵌扫描图，可能是原生电子 PDF；空白/模糊未逐页检测"})
	} else if !math.IsInf(minDpi, 1) {
		r.Checks = append(r.Checks, dpiCheck(minDpi, "内嵌图最低有效DPI（按整页估算）", opts))
	}
	if len(dims) > checked {
		r.Checks = append(r.Checks, QcCheck{"逐页检测范围", "WARN",
			fmt.Sprintf("前 %d/%d 页", checked, len(dims)), "超出逐页检测上限，其余页未检"})
	}
}

// pageQualityChecks mirrors the old blank/blur logic: only non-PASS
// items are recorded per page, with one summary PASS for single images.
func pageQualityChecks(img image.Image, label string, opts QcOptions) []QcCheck {
	gray, w, h := graySample(img, 800)
	if w == 0 || h == 0 {
		return nil
	}
	nonWhite := 0
	for _, v := range gray {
		if v < 200 {
			nonWhite++
		}
	}
	ratio := float64(nonWhite) / float64(len(gray)) * 100
	prefix := ""
	if label != "" {
		prefix = label + " "
	}
	var checks []QcCheck
	switch {
	case ratio < opts.BlankPercent:
		checks = append(checks, QcCheck{prefix + "空白页", "FAIL",
			fmt.Sprintf("非白占比 %.3f%%", ratio), "疑似空白页，确认是否漏扫"})
	case ratio < opts.NearBlankPercent:
		checks = append(checks, QcCheck{prefix + "空白页", "WARN",
			fmt.Sprintf("非白占比 %.3f%%", ratio), "近空白，确认内容完整"})
	}
	// Blank pages are not judged for blur, to avoid false alarms.
	if ratio >= opts.BlankPercent {
		variance := laplacianVariance(gray, w, h)
		switch {
		case variance < opts.BlurFail:
			checks = append(checks, QcCheck{prefix + "模糊", "FAIL",
				fmt.Sprintf("拉普拉斯方差 %.1f", variance), "图像模糊，建议重扫"})
		case variance < opts.BlurWarn:
			checks = append(checks, QcCheck{prefix + "模糊", "WARN",
				fmt.Sprintf("拉普拉斯方差 %.1f", variance), "清晰度偏低"})
		}
	}
	if len(checks) == 0 && label == "" {
		checks = append(checks, QcCheck{"空白/模糊", "PASS",
			fmt.Sprintf("非白占比 %.2f%%", ratio), ""})
	}
	return checks
}

// graySample downscales to at most maxDim on the long edge with box
// averaging, like the old 800px bilinear sample.
func graySample(img image.Image, maxDim int) ([]uint8, int, int) {
	src := toNRGBA(img)
	w, h := src.Bounds().Dx(), src.Bounds().Dy()
	if w <= 0 || h <= 0 {
		return nil, 0, 0
	}
	scale := math.Min(1, float64(maxDim)/float64(max(w, h)))
	nw := max(1, int(math.Round(float64(w)*scale)))
	nh := max(1, int(math.Round(float64(h)*scale)))
	out := make([]uint8, nw*nh)
	for y := 0; y < nh; y++ {
		y0 := y * h / nh
		y1 := max(y0+1, (y+1)*h/nh)
		for x := 0; x < nw; x++ {
			x0 := x * w / nw
			x1 := max(x0+1, (x+1)*w/nw)
			sum, n := 0, 0
			for sy := y0; sy < y1; sy++ {
				row := src.Pix[sy*src.Stride:]
				for sx := x0; sx < x1; sx++ {
					p := row[sx*4:]
					sum += (299*int(p[0]) + 587*int(p[1]) + 114*int(p[2])) / 1000
					n++
				}
			}
			out[y*nw+x] = uint8(sum / n)
		}
	}
	return out, nw, nh
}

func laplacianVariance(gray []uint8, w, h int) float64 {
	if w < 3 || h < 3 {
		return 0
	}
	var sum, sumSq float64
	var n int
	for y := 1; y < h-1; y++ {
		for x := 1; x < w-1; x++ {
			lap := int(gray[(y-1)*w+x]) + int(gray[(y+1)*w+x]) +
				int(gray[y*w+x-1]) + int(gray[y*w+x+1]) - 4*int(gray[y*w+x])
			sum += float64(lap)
			sumSq += float64(lap) * float64(lap)
			n++
		}
	}
	mean := sum / float64(n)
	return sumSq/float64(n) - mean*mean
}

// ---- DPI metadata ----

func imageDPI(data []byte, magic string) (float64, bool) {
	switch magic {
	case "jpeg":
		return jpegDPI(data)
	case "png":
		return pngDPI(data)
	case "tiff":
		return tiffDPI(data)
	case "bmp":
		return bmpDPI(data)
	}
	return 0, false
}

func jpegDPI(data []byte) (float64, bool) {
	// JFIF APP0 density first, then EXIF XResolution.
	for i := 2; i+4 <= len(data) && data[i] == 0xff; {
		marker := data[i+1]
		if marker == 0xda || marker == 0xd9 {
			break
		}
		size := int(binary.BigEndian.Uint16(data[i+2:]))
		if size < 2 || i+2+size > len(data) {
			break
		}
		seg := data[i+4 : i+2+size]
		if marker == 0xe0 && bytes.HasPrefix(seg, []byte("JFIF\x00")) && len(seg) >= 12 {
			units := seg[7]
			x := float64(binary.BigEndian.Uint16(seg[8:]))
			if x > 0 {
				switch units {
				case 1:
					return x, true
				case 2:
					return x * 2.54, true
				}
			}
		}
		if marker == 0xe1 && bytes.HasPrefix(seg, []byte("Exif\x00\x00")) {
			if dpi, ok := tiffDPI(seg[6:]); ok {
				return dpi, true
			}
		}
		i += 2 + size
	}
	return 0, false
}

func pngDPI(data []byte) (float64, bool) {
	for i := 8; i+12 <= len(data); {
		n := int(binary.BigEndian.Uint32(data[i:]))
		if n < 0 || i+12+n > len(data) {
			return 0, false
		}
		if string(data[i+4:i+8]) == "pHYs" && n >= 9 {
			ppm := binary.BigEndian.Uint32(data[i+8:])
			if data[i+16] == 1 && ppm > 0 {
				return float64(ppm) * 0.0254, true
			}
			return 0, false
		}
		if string(data[i+4:i+8]) == "IDAT" {
			return 0, false
		}
		i += 12 + n
	}
	return 0, false
}

func bmpDPI(data []byte) (float64, bool) {
	// BITMAPINFOHEADER: xPelsPerMeter at offset 38.
	if len(data) >= 42 {
		ppm := int32(binary.LittleEndian.Uint32(data[38:]))
		if ppm > 0 {
			return float64(ppm) * 0.0254, true
		}
	}
	return 0, false
}

// tiffDPI reads XResolution (282) and ResolutionUnit (296) from the
// first IFD of a TIFF or EXIF block.
func tiffDPI(data []byte) (float64, bool) {
	if len(data) < 8 {
		return 0, false
	}
	var bo binary.ByteOrder = binary.LittleEndian
	if data[0] == 'M' {
		bo = binary.BigEndian
	} else if data[0] != 'I' {
		return 0, false
	}
	return tiffDPIAt(data, bo, int(bo.Uint32(data[4:])))
}
func tiffDPIAt(data []byte, bo binary.ByteOrder, ifd int) (float64, bool) {
	if ifd+2 > len(data) {
		return 0, false
	}
	count := int(bo.Uint16(data[ifd:]))
	var xRes float64
	unit := 2 // inches by default
	for n := 0; n < count; n++ {
		entry := ifd + 2 + n*12
		if entry+12 > len(data) {
			break
		}
		tag := bo.Uint16(data[entry:])
		switch tag {
		case 282: // XResolution, RATIONAL
			off := int(bo.Uint32(data[entry+8:]))
			if bo.Uint16(data[entry+2:]) == 5 && off+8 <= len(data) {
				num := bo.Uint32(data[off:])
				den := bo.Uint32(data[off+4:])
				if den > 0 {
					xRes = float64(num) / float64(den)
				}
			}
		case 296: // ResolutionUnit, SHORT
			unit = int(bo.Uint16(data[entry+8:]))
		}
	}
	if xRes <= 0 {
		return 0, false
	}
	switch unit {
	case 2:
		return xRes, true
	case 3: // per centimetre
		return xRes * 2.54, true
	}
	return 0, false
}

// embeddedImageDims returns an embedded image's pixel size. pdfcpu's
// ExtractImagesRaw leaves Width/Height at zero, so read the image
// header instead; the pdfcpu values are only a fallback.
func embeddedImageDims(data []byte, fallbackW, fallbackH int) (int, int) {
	if cfg, _, err := image.DecodeConfig(bytes.NewReader(data)); err == nil &&
		cfg.Width > 0 && cfg.Height > 0 {
		return cfg.Width, cfg.Height
	}
	return fallbackW, fallbackH
}

// reorderExtractedImages puts pdfcpu's extracted page images back in
// page order. ExtractImagesRaw iterates a page-selection map, so its
// result order is random; each image carries its 1-based PageNr.
// Without this, multi-page scanned PDFs could come out shuffled.
func reorderExtractedImages(extracted []map[int]model.Image, pages int) []map[int]model.Image {
	out := make([]map[int]model.Image, pages)
	placed := false
	for _, page := range extracted {
		for _, img := range page {
			if img.PageNr >= 1 && img.PageNr <= pages {
				if out[img.PageNr-1] == nil {
					out[img.PageNr-1] = map[int]model.Image{}
				}
				out[img.PageNr-1][img.ObjNr] = img
				placed = true
			}
		}
	}
	if !placed {
		return extracted
	}
	return out
}
