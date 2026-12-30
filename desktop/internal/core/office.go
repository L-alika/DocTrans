package core

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/pdfcpu/pdfcpu/pkg/api"
)

// Office conversion follows the old Java route: LibreOffice headless
// does the format work (Word/Excel/PPT -> PDF). No built-in Office
// renderer exists in the old version either, so a missing LibreOffice
// is reported with install guidance instead of pretending to convert.
//
// Office -> OFD: LibreOffice makes a PDF, pdfcpu splits it into
// single pages, LibreOffice renders each page to PNG (its PNG export
// only ever exports the first page, hence the split), and the pages
// become an image OFD. Double-layer OFD OCRs the rendered pages;
// the PDF text layer LibreOffice produced cannot be reused because
// pdfcpu exposes no text coordinates.

var officeExts = map[string]bool{
	".doc": true, ".docx": true, ".xls": true, ".xlsx": true,
	".ppt": true, ".pptx": true, ".odt": true, ".ods": true,
	".odp": true, ".rtf": true,
}

func libreOfficeCandidates() []string {
	var out []string
	if v := os.Getenv("DOCTRANS_LIBREOFFICE"); v != "" {
		out = append(out, v)
	}
	if v := os.Getenv("LIBREOFFICE_PATH"); v != "" {
		out = append(out, v)
	}
	base := exeDir()
	out = append(out,
		filepath.Join(base, "libreoffice", "program", "soffice.exe"),
		filepath.Join(base, "libreoffice", "program", "soffice"),
	)
	switch runtime.GOOS {
	case "windows":
		out = append(out,
			`C:\Program Files\LibreOffice\program\soffice.exe`,
			`C:\Program Files (x86)\LibreOffice\program\soffice.exe`,
		)
	case "darwin":
		out = append(out, "/Applications/LibreOffice.app/Contents/MacOS/soffice")
	}
	return out
}

func findLibreOffice() (string, error) {
	for _, c := range libreOfficeCandidates() {
		if info, err := os.Stat(c); err == nil && !info.IsDir() {
			return c, nil
		}
	}
	for _, name := range []string{"soffice", "libreoffice"} {
		if p, err := exec.LookPath(name); err == nil {
			return p, nil
		}
	}
	return "", errors.New("未找到 LibreOffice，Office 转换无法进行：请安装 LibreOffice（https://www.libreoffice.org/download/），或把便携版放在程序同目录的 libreoffice 文件夹，或设置环境变量 DOCTRANS_LIBREOFFICE 指向 soffice")
}

// OfficeStatus reports LibreOffice availability for the UI.
type OfficeStatus struct {
	Ready   bool
	Version string
	Message string
}

func CheckOffice() OfficeStatus {
	path, err := findLibreOffice()
	if err != nil {
		return OfficeStatus{Message: err.Error()}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, path, "--version").Output()
	version := strings.TrimSpace(string(out))
	if err != nil || version == "" {
		return OfficeStatus{Ready: true, Message: "LibreOffice 就绪（" + path + "）"}
	}
	return OfficeStatus{Ready: true, Version: version, Message: version + " 就绪"}
}

// runLibreOffice converts one file with a private user profile so a
// running LibreOffice instance or a locked profile cannot block it.
func runLibreOffice(soffice, profileDir, convertTo, outDir, inPath string, timeout time.Duration) error {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	profileURL := "file:///" + filepath.ToSlash(profileDir)
	cmd := exec.CommandContext(ctx, soffice,
		"--headless", "--norestore", "--nologo",
		"-env:UserInstallation="+profileURL,
		"--convert-to", convertTo,
		"--outdir", outDir, inPath)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	cmd.Stdout = &stderr
	if err := cmd.Run(); err != nil {
		if ctx.Err() == context.DeadlineExceeded {
			return fmt.Errorf("LibreOffice 转换超时（%s）", filepath.Base(inPath))
		}
		msg := strings.TrimSpace(stderr.String())
		if len(msg) > 300 {
			msg = msg[len(msg)-300:]
		}
		return fmt.Errorf("LibreOffice 转换失败（%s）：%v %s", filepath.Base(inPath), err, msg)
	}
	return nil
}

// officeToPdf converts one Office file to a PDF inside workDir and
// returns its path. The PDF keeps LibreOffice's vector text layer.
func officeToPdf(soffice string, file File, workDir string) (string, error) {
	if _, err := readChecked(file); err != nil {
		return "", err
	}
	profile := filepath.Join(workDir, "lo-profile")
	outDir := filepath.Join(workDir, "lo-out")
	if err := os.MkdirAll(outDir, 0700); err != nil {
		return "", err
	}
	if err := runLibreOffice(soffice, profile, "pdf", outDir, file.Path, 10*time.Minute); err != nil {
		return "", err
	}
	base := strings.TrimSuffix(filepath.Base(file.Path), filepath.Ext(file.Path))
	pdfPath := filepath.Join(outDir, base+".pdf")
	if _, err := os.Stat(pdfPath); err != nil {
		return "", fmt.Errorf("LibreOffice 未生成 PDF（%s），文件可能损坏或有密码", filepath.Base(file.Path))
	}
	if n, err := api.PageCountFile(pdfPath); err != nil || n < 1 {
		return "", fmt.Errorf("LibreOffice 生成的 PDF 无效（%s）", filepath.Base(file.Path))
	}
	return pdfPath, nil
}

// renderPdfToOfdPages renders every PDF page to a PNG through
// LibreOffice (split into single-page PDFs first, because its PNG
// export only exports page 1) and returns image OFD pages.
func renderPdfToOfdPages(pdfPath string, dpi int, workDir string,
	step func(string), cancelled func() bool) ([]ofdPage, error) {
	soffice, err := findLibreOffice()
	if err != nil {
		return nil, err
	}
	dims, err := api.PageDimsFile(pdfPath)
	if err != nil {
		return nil, fmt.Errorf("无法读取 PDF：%w", err)
	}
	if len(dims) == 0 {
		return nil, errors.New("PDF 没有页面")
	}
	splitDir := filepath.Join(workDir, "split")
	if err := os.MkdirAll(splitDir, 0700); err != nil {
		return nil, err
	}
	if err := api.SplitFile(pdfPath, splitDir, 1, nil); err != nil {
		return nil, fmt.Errorf("拆分 PDF 页失败：%w", err)
	}
	entries, err := os.ReadDir(splitDir)
	if err != nil {
		return nil, err
	}
	// pdfcpu names split files <base>_1.pdf, <base>_2.pdf, ... in
	// page order when sorted numerically by suffix.
	pageFiles := make([]string, len(dims))
	base := strings.TrimSuffix(filepath.Base(pdfPath), filepath.Ext(pdfPath))
	for i := range dims {
		want := fmt.Sprintf("%s_%d.pdf", base, i+1)
		for _, e := range entries {
			if e.Name() == want {
				pageFiles[i] = filepath.Join(splitDir, want)
			}
		}
		if pageFiles[i] == "" {
			return nil, fmt.Errorf("拆分 PDF 缺第 %d 页", i+1)
		}
	}
	profile := filepath.Join(workDir, "lo-profile")
	pngDir := filepath.Join(workDir, "png")
	if err := os.MkdirAll(pngDir, 0700); err != nil {
		return nil, err
	}
	pages := make([]ofdPage, 0, len(dims))
	for i, dim := range dims {
		if cancelled != nil && cancelled() {
			return nil, errors.New("已取消，未保留本批次结果")
		}
		step(fmt.Sprintf("渲染第 %d / %d 页", i+1, len(dims)))
		pw := int(dim.Width/72*float64(dpi) + 0.5)
		ph := int(dim.Height/72*float64(dpi) + 0.5)
		filter := fmt.Sprintf(`png:impress_png_Export:{"PixelWidth":{"type":"long","value":%d},"PixelHeight":{"type":"long","value":%d}}`, pw, ph)
		if err := runLibreOffice(soffice, profile, filter, pngDir, pageFiles[i], 5*time.Minute); err != nil {
			return nil, err
		}
		pngName := strings.TrimSuffix(filepath.Base(pageFiles[i]), ".pdf") + ".png"
		data, err := os.ReadFile(filepath.Join(pngDir, pngName))
		if err != nil {
			return nil, fmt.Errorf("第 %d 页渲染未生成图片", i+1)
		}
		img, _, err := decodeImage(data)
		if err != nil {
			return nil, fmt.Errorf("第 %d 页渲染图片无法解码：%w", i+1, err)
		}
		jpegData, err := encodeJPEG(toNRGBA(img))
		if err != nil {
			return nil, err
		}
		pages = append(pages, ofdPage{imgData: jpegData, imgFormat: "JPEG",
			imgW: img.Bounds().Dx(), imgH: img.Bounds().Dy(),
			pageWmm: dim.Width * 25.4 / 72, pageHmm: dim.Height * 25.4 / 72})
	}
	return pages, nil
}

// extractPdfImages pulls each page's largest embedded image out of a
// scanned PDF, mirroring ocrPdfFile but without recognition.
func extractPdfImages(file File, step func(string), cancelled func() bool) ([]pdfPageImage, error) {
	if _, err := readChecked(file); err != nil {
		return nil, err
	}
	dims, err := api.PageDimsFile(file.Path)
	if err != nil {
		return nil, fmt.Errorf("无法读取 PDF：%w", err)
	}
	f, err := os.Open(file.Path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	extracted, err := api.ExtractImagesRaw(f, nil, nil)
	if err != nil {
		return nil, fmt.Errorf("提取 PDF 页图失败：%w", err)
	}
	extracted = reorderExtractedImages(extracted, len(dims))
	pages := make([]pdfPageImage, 0, len(dims))
	for i, dim := range dims {
		if cancelled != nil && cancelled() {
			return nil, errors.New("已取消，未保留本批次结果")
		}
		step(fmt.Sprintf("提取 %s 第 %d / %d 页", filepath.Base(file.Path), i+1, len(dims)))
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
		if bestData == nil {
			return nil, fmt.Errorf("第 %d 页没有可提取的扫描图：%w", i+1, errNoPageImage)
		}
		decoded, _, err := decodeImage(bestData)
		if err != nil {
			if raw := rawRGB(bestData, bestW, bestH); raw != nil {
				decoded = raw
			} else {
				return nil, fmt.Errorf("第 %d 页扫描图无法解码：%w", i+1, err)
			}
		}
		pages = append(pages, pdfPageImage{img: toNRGBA(decoded), pageWpt: dim.Width, pageHpt: dim.Height})
	}
	return pages, nil
}

// OfficeOptions: Output is "pdf", "ofd-single" or "ofd-double".
type OfficeOptions struct {
	Output string
	Deskew bool
}

func (o OfficeOptions) valid() error {
	switch o.Output {
	case "pdf", "ofd-single", "ofd-double":
		return nil
	}
	return errors.New("Office 输出需为 PDF、单层 OFD 或双层 OFD")
}

// RunOffice converts a batch of Office documents to PDF or OFD in a
// fresh folder under parent, with the same isolation/cancel rules as
// the other tools. LibreOffice absence fails fast with guidance.
func RunOffice(files []File, opts OfficeOptions, parent string, engine OcrEngine,
	step func(string), cancelled func() bool) (Result, error) {
	if len(files) == 0 {
		return Result{}, errors.New("请添加 Office 文档")
	}
	if err := opts.valid(); err != nil {
		return Result{}, err
	}
	soffice, err := findLibreOffice()
	if err != nil {
		return Result{}, err
	}
	if opts.Output == "ofd-double" && engine == nil {
		return Result{}, errors.New(CheckOcr().Message)
	}
	dir, err := os.MkdirTemp(parent, "DocTrans-")
	if err != nil {
		return Result{}, err
	}
	keep := false
	defer func() {
		if !keep {
			os.RemoveAll(dir)
		}
	}()
	workDir := filepath.Join(dir, ".work")
	if err := os.MkdirAll(workDir, 0700); err != nil {
		return Result{}, err
	}
	defer os.RemoveAll(workDir)
	used := map[string]bool{}
	var failures []string
	var result Result
	for i, file := range files {
		if cancelled != nil && cancelled() {
			return Result{}, errors.New("已取消，未保留本批次结果")
		}
		step(fmt.Sprintf("Office %d / %d：%s", i+1, len(files), filepath.Base(file.Path)))
		err := func() error {
			if !officeExts[strings.ToLower(filepath.Ext(file.Path))] {
				return fmt.Errorf("不支持 %s 文件，请添加 Word/Excel/PPT 文档", filepath.Ext(file.Path))
			}
			fileWork := filepath.Join(workDir, fmt.Sprint(i))
			if err := os.MkdirAll(fileWork, 0700); err != nil {
				return err
			}
			pdfPath, err := officeToPdf(soffice, file, fileWork)
			if err != nil {
				return err
			}
			if opts.Output == "pdf" {
				data, err := os.ReadFile(pdfPath)
				if err != nil {
					return err
				}
				name := uniqueName(used, file.Path, ".pdf", "office")
				if err := os.WriteFile(filepath.Join(dir, name), data, 0600); err != nil {
					return err
				}
				n, _ := api.PageCountFile(pdfPath)
				result.Pages += n
				result.Bytes += int64(len(data))
				return nil
			}
			pages, err := renderPdfToOfdPages(pdfPath, 200, fileWork, step, cancelled)
			if err != nil {
				return err
			}
			if opts.Output == "ofd-double" {
				for pi := range pages {
					img, _, err := decodeImage(pages[pi].imgData)
					if err != nil {
						return err
					}
					final, items, err := recognizePage(engine, toNRGBA(img), fileWork, opts.Deskew)
					if err != nil {
						return err
					}
					jpegData, err := encodeJPEG(final)
					if err != nil {
						return err
					}
					pages[pi].imgData = jpegData
					pages[pi].imgW, pages[pi].imgH = final.Bounds().Dx(), final.Bounds().Dy()
					pages[pi].items = items
				}
			}
			data, err := buildOFD(pages)
			if err != nil {
				return err
			}
			if err := validateOFD(data, len(pages)); err != nil {
				return err
			}
			name := uniqueName(used, file.Path, ".ofd", "office")
			if err := os.WriteFile(filepath.Join(dir, name), data, 0600); err != nil {
				return err
			}
			result.Pages += len(pages)
			result.Bytes += int64(len(data))
			return nil
		}()
		if err == nil {
			result.Done++
			continue
		}
		if cancelled != nil && cancelled() {
			return Result{}, errors.New("已取消，未保留本批次结果")
		}
		result.Failed++
		if len(failures) < 5 {
			failures = append(failures, fmt.Sprintf("%s（%s）", filepath.Base(file.Path), err))
		}
	}
	if result.Done == 0 {
		return Result{}, fmt.Errorf("没有文件转换成功：%s", strings.Join(failures, "；"))
	}
	result.Dir = dir
	what := map[string]string{"pdf": "PDF", "ofd-single": "单层 OFD", "ofd-double": "双层 OFD"}[opts.Output]
	result.Message = fmt.Sprintf("成功 %d 个%s、%d 页", result.Done, what, result.Pages)
	if result.Failed > 0 {
		result.Message += fmt.Sprintf("，失败 %d 个：%s", result.Failed, strings.Join(failures, "；"))
	}
	keep = true
	return result, nil
}
