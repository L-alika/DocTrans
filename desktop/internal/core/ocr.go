package core

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// OcrItem is one recognized text line. Box holds the four corner points
// in image pixel coordinates, as returned by the PP-OCR detector.
type OcrItem struct {
	Text       string
	Box        [][2]float64
	Confidence *float64
}

// OcrEngine recognizes one image file per call so batches can report
// progress and cancel between pages.
type OcrEngine interface {
	Recognize(imagePath string) ([]OcrItem, error)
	Close()
}

// OcrOptions controls one OCR batch. DPI is the assumed scan density
// used to size image pages (150/200/300/600, default 300). Deskew
// enables the conservative angle correction described in deskewAngle.
type OcrOptions struct {
	DPI    int
	Deskew bool
}

func (o OcrOptions) valid() error {
	switch o.DPI {
	case 0, 150, 200, 300, 600:
		return nil
	}
	return errors.New("DPI 需为 150/200/300/600")
}

// ---- model discovery (v6 preferred, fall back v5, then v4) ----

var ocrModelFiles = []struct {
	Version string
	Det     string
	Rec     string
}{
	{"v6", "ch_PP-OCRv6_medium_det_infer.onnx", "ch_PP-OCRv6_medium_rec_infer.onnx"},
	{"v5", "ch_PP-OCRv5_mobile_det_infer.onnx", "ch_PP-OCRv5_mobile_rec_infer.onnx"},
	{"v4", "ch_PP-OCRv4_det_infer.onnx", "ch_PP-OCRv4_rec_infer.onnx"},
}

func modelVersionIn(dir string) string {
	for _, m := range ocrModelFiles {
		ok := true
		for _, name := range []string{m.Det, m.Rec} {
			p := filepath.Join(dir, name)
			if componentFileIssue(p, 1024) != nil {
				ok = false
				break
			}
		}
		if ok {
			return m.Version
		}
	}
	return ""
}

func exeDir() string {
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	return filepath.Dir(exe)
}

func firstExisting(candidates []string) string {
	for _, c := range candidates {
		if c == "" {
			continue
		}
		if _, err := os.Stat(c); err == nil {
			return c
		}
	}
	return ""
}

// OcrStatus reports required file availability; Ready is only preflight
// eligibility, not proof the OCR engine can initialize. The diagnostic and
// the real resident service verify initialization separately.
type OcrStatus struct {
	Ready        bool
	ModelVersion string
	Message      string
}

func ocrComponentPaths() (python, script, modelDir, version string, searched []string) {
	return ocrComponentPathsAt(exeDir())
}
func ocrComponentPathsAt(base string) (python, script, modelDir, version string, searched []string) {
	python = os.Getenv("DOCTRANS_OCR_PYTHON")
	if python == "" {
		python = firstExisting([]string{
			filepath.Join(base, "ocr", "python", "python.exe"),
			filepath.Join(base, "ocr", "python", "bin", "python3"),
		})
	}
	if python == "" {
		if p, err := exec.LookPath("python3"); err == nil {
			python = p
		} else if p, err := exec.LookPath("python"); err == nil {
			python = p
		}
	}
	script = os.Getenv("DOCTRANS_OCR_SERVICE")
	if script == "" {
		script = firstExisting([]string{
			filepath.Join(base, "ocr", "rapidocr_service.py"),
			filepath.Join(base, "scripts", "rapidocr_service.py"),
			filepath.Join(base, "..", "scripts", "rapidocr_service.py"),
			filepath.Join("scripts", "rapidocr_service.py"),
		})
	}
	dirs := []string{os.Getenv("RAPIDOCR_MODEL_DIR"),
		filepath.Join(base, "ocr", "models"),
		filepath.Join(base, "models", "rapidocr"),
		filepath.Join(base, "..", "models", "rapidocr"),
		filepath.Join("models", "rapidocr")}
	for _, d := range dirs {
		if d == "" {
			continue
		}
		searched = append(searched, d)
		if v := modelVersionIn(d); v != "" {
			modelDir, version = d, v
			break
		}
	}
	return
}

func CheckOcr() OcrStatus { return inspectOCR(exeDir()).status() }

// ---- resident RapidOCR service client (scripts/rapidocr_service.py) ----

type residentEngine struct {
	mu      sync.Mutex
	cmd     *exec.Cmd
	stdin   io.WriteCloser
	stdout  *bufio.Reader
	seq     int
	closed  bool
	release func()
}

type ocrRequest struct {
	ID     string   `json:"id"`
	Action string   `json:"action"`
	Images []string `json:"images,omitempty"`
}

type ocrResponse struct {
	ID                string `json:"id"`
	OK                bool   `json:"ok"`
	Error             string `json:"error"`
	Status            string `json:"status"`
	ModelVersion      string `json:"model_version"`
	EngineInitialized bool   `json:"engine_initialized"`
	Pages             [][]struct {
		Text       string       `json:"text"`
		TextRegion [][2]float64 `json:"text_region"`
		Confidence *float64     `json:"confidence"`
	} `json:"pages"`
}

// StartOcrEngine launches the resident service and waits for its ping.
// It fails with a clear message when the component or models are absent;
// it never pretends OCR is available.
func StartOcrEngine() (OcrEngine, error) {
	return startOcrEngine(inspectOCR(exeDir()), ocrLaunchTimeout)
}
func startOcrEngine(r ocrResolved, timeout time.Duration) (OcrEngine, error) {
	if st := r.status(); !st.Ready {
		return nil, errors.New(st.Message)
	}
	if !reserveResidentOCR() {
		return nil, errors.New("OCR 正在进行组件自检或其它处理，请稍后继续")
	}
	owned := true
	defer func() {
		if owned {
			releaseResidentOCR()
		}
	}()
	cmd := exec.Command(r.python, "-B", "-X", "utf8", r.script)
	quietComponentProcess(cmd)
	cmd.Env = offlineOCREnv(r)
	cmd.Dir = filepath.Dir(r.script)
	cmd.WaitDelay = 2 * time.Second
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		stdin.Close()
		return nil, err
	}
	cmd.Stderr = os.Stderr
	if err = cmd.Start(); err != nil {
		stdin.Close()
		stdout.Close()
		return nil, fmt.Errorf("OCR 服务启动失败：%w。%s", err, privateRepair)
	}
	e := &residentEngine{cmd: cmd, stdin: stdin, stdout: bufio.NewReader(stdout)}
	type startReply struct {
		status *ocrResponse
		err    error
	}
	done := make(chan startReply, 1)
	go func() { p, err := e.call(ocrRequest{Action: "ping"}); done <- startReply{p, err} }()
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case res := <-done:
		if res.err != nil || res.status == nil || res.status.Status != "ready" || !res.status.EngineInitialized || res.status.ModelVersion != r.version {
			e.Close()
			if res.err == nil {
				res.err = errors.New("OCR 初始化状态或模型版本未核实")
			}
			return nil, fmt.Errorf("OCR 服务初始化未通过：%w。%s", res.err, privateRepair)
		}
	case <-timer.C:
		// Close both pipes and stop this exact child before releasing the
		// engine reservation. Close() must not wait on call's locked reader.
		cmd.Process.Kill()
		stdin.Close()
		stdout.Close()
		<-done
		e.Close()
		return nil, errors.New("OCR 服务初始化超时；本次未确认可用。" + privateRepair)
	}
	e.release = releaseResidentOCR
	owned = false
	return e, nil
}

func readOCRReplyLine(r *bufio.Reader) ([]byte, error) {
	const limit = 32 << 20
	var b bytes.Buffer
	for {
		x, e := r.ReadSlice('\n')
		if len(x) > limit-b.Len() {
			return nil, errors.New("OCR 服务响应过大")
		}
		b.Write(x)
		if e == bufio.ErrBufferFull {
			continue
		}
		return b.Bytes(), e
	}
}
func (e *residentEngine) call(req ocrRequest) (*ocrResponse, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed {
		return nil, errors.New("OCR 服务已关闭")
	}
	e.seq++
	req.ID = fmt.Sprint(e.seq)
	data, _ := json.Marshal(req)
	if _, err := e.stdin.Write(append(data, '\n')); err != nil {
		return nil, err
	}
	line, err := readOCRReplyLine(e.stdout)
	if err != nil {
		return nil, fmt.Errorf("OCR 服务中断：%w", err)
	}
	// encoding/json replaces malformed UTF-8 with U+FFFD instead of
	// returning an error. Never publish a searchable layer from such data.
	if !utf8.Valid(line) {
		return nil, errors.New("OCR 服务返回非 UTF-8 数据；为避免文字层损坏，已停止本次识别")
	}
	var resp ocrResponse
	if err := json.Unmarshal(line, &resp); err != nil {
		return nil, fmt.Errorf("OCR 服务返回无效数据：%w", err)
	}
	if !resp.OK {
		return nil, errors.New("OCR 识别失败：" + resp.Error)
	}
	if resp.ID != req.ID {
		return nil, errors.New("OCR 服务响应编号不匹配；为避免文字错页，已停止本次识别")
	}
	return &resp, nil
}

func (e *residentEngine) Recognize(imagePath string) ([]OcrItem, error) {
	resp, err := e.call(ocrRequest{Action: "ocr", Images: []string{imagePath}})
	if err != nil {
		return nil, err
	}
	if len(resp.Pages) != 1 {
		return nil, errors.New("OCR 服务返回页数不符")
	}
	items := make([]OcrItem, 0, len(resp.Pages[0]))
	for _, it := range resp.Pages[0] {
		// Reject replacement markers as well as invalid raw bytes: unpaired
		// JSON surrogate escapes are also silently replaced by encoding/json.
		if strings.ContainsRune(it.Text, utf8.RuneError) {
			return nil, errors.New("OCR 服务文字含 Unicode 替换字符；为避免生成乱码文字层，已停止本次识别")
		}
		if strings.TrimSpace(it.Text) == "" || len(it.TextRegion) < 4 {
			continue
		}
		items = append(items, OcrItem{Text: it.Text, Box: it.TextRegion, Confidence: it.Confidence})
	}
	return items, nil
}

func (e *residentEngine) Close() {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed {
		return
	}
	e.closed = true
	e.stdin.Close()
	if e.cmd != nil && e.cmd.Process != nil {
		e.cmd.Process.Kill()
		e.cmd.Wait()
	}
	if e.release != nil {
		e.release()
		e.release = nil
	}
}

// ---- deskew: only rotate when several long, confident boxes agree ----

// deskewAngle returns the correction angle in degrees, or 0 when the
// evidence is weak. Rotating a straight scan is worse than leaving a
// slight tilt, so this requires at least three long high-confidence
// boxes whose angles agree within one degree, between 1 and 8 degrees.
func deskewAngle(items []OcrItem) float64 {
	var angles []float64
	for _, it := range items {
		if it.Confidence == nil || *it.Confidence < 0.8 || len(it.Box) < 4 {
			continue
		}
		w := math.Hypot(it.Box[1][0]-it.Box[0][0], it.Box[1][1]-it.Box[0][1])
		h := math.Hypot(it.Box[3][0]-it.Box[0][0], it.Box[3][1]-it.Box[0][1])
		if h == 0 || w < 3*h {
			continue
		}
		angles = append(angles, math.Atan2(it.Box[1][1]-it.Box[0][1], it.Box[1][0]-it.Box[0][0])*180/math.Pi)
	}
	if len(angles) < 3 {
		return 0
	}
	sort.Float64s(angles)
	median := angles[len(angles)/2]
	agree := 0
	for _, a := range angles {
		if math.Abs(a-median) <= 1 {
			agree++
		}
	}
	if agree < 3 || math.Abs(median) < 1 || math.Abs(median) > 8 {
		return 0
	}
	return -median
}

func rotateImage(in *image.NRGBA, degrees float64) *image.NRGBA {
	w, h := in.Bounds().Dx(), in.Bounds().Dy()
	rad := degrees * math.Pi / 180
	cos, sin := math.Cos(rad), math.Sin(rad)
	nw := int(math.Abs(float64(w)*cos) + math.Abs(float64(h)*sin) + 0.5)
	nh := int(math.Abs(float64(w)*sin) + math.Abs(float64(h)*cos) + 0.5)
	out := image.NewNRGBA(image.Rect(0, 0, nw, nh))
	for i := 3; i < len(out.Pix); i += 4 {
		out.Pix[i] = 255
	}
	for i := 0; i < len(out.Pix); i += 4 {
		out.Pix[i], out.Pix[i+1], out.Pix[i+2] = 255, 255, 255
	}
	cx, cy := float64(w)/2, float64(h)/2
	ncx, ncy := float64(nw)/2, float64(nh)/2
	for y := 0; y < nh; y++ {
		for x := 0; x < nw; x++ {
			dx, dy := float64(x)-ncx, float64(y)-ncy
			sx := cx + dx*cos + dy*sin
			sy := cy - dx*sin + dy*cos
			ix, iy := int(math.Round(sx)), int(math.Round(sy))
			if ix >= 0 && ix < w && iy >= 0 && iy < h {
				out.SetNRGBA(x, y, in.NRGBAAt(ix, iy))
			}
		}
	}
	return out
}

func meanConfidence(items []OcrItem) float64 {
	sum, n := 0.0, 0
	for _, it := range items {
		if it.Confidence != nil {
			sum += *it.Confidence
			n++
		}
	}
	if n == 0 {
		return 0
	}
	return sum / float64(n)
}

// ---- batch ----

type ocrPage struct {
	jpegData   []byte
	imgW, imgH int
	pageW      float64 // points
	pageH      float64
	items      []OcrItem
}

// recognizePage OCRs one prepared page image, applying conservative
// deskew when enabled: the rotated result is kept only if its mean
// confidence is at least as good as the original.
func recognizePage(engine OcrEngine, img *image.NRGBA, tmpDir string, deskew bool) (*image.NRGBA, []OcrItem, error) {
	writeTmp := func(im *image.NRGBA) (string, error) {
		f, err := os.CreateTemp(tmpDir, "page-*.jpg")
		if err != nil {
			return "", err
		}
		defer f.Close()
		if err := jpeg.Encode(f, im, &jpeg.Options{Quality: 95}); err != nil {
			return "", err
		}
		return f.Name(), nil
	}
	path, err := writeTmp(img)
	if err != nil {
		return nil, nil, err
	}
	defer os.Remove(path)
	items, err := engine.Recognize(path)
	if err != nil {
		return nil, nil, err
	}
	if deskew {
		if angle := deskewAngle(items); angle != 0 {
			rotated := rotateImage(img, angle)
			rpath, err := writeTmp(rotated)
			if err == nil {
				defer os.Remove(rpath)
				if ritems, err := engine.Recognize(rpath); err == nil &&
					len(ritems) >= len(items) && meanConfidence(ritems) >= meanConfidence(items) {
					return rotated, ritems, nil
				}
			}
		}
	}
	return img, items, nil
}

func encodeJPEG(img image.Image) ([]byte, error) {
	var buf bytes.Buffer
	err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 95})
	return buf.Bytes(), err
}

func ocrImageFile(engine OcrEngine, file File, opts OcrOptions, tmpDir string) ([]ocrPage, error) {
	data, err := readChecked(file)
	if err != nil {
		return nil, err
	}
	var pages []ocrPage
	_, err = visitFrames(data, func(img image.Image) error {
		one, e := ocrRasterFrame(engine, img, opts, tmpDir)
		if e == nil {
			pages = append(pages, one...)
		}
		return e
	})
	if err != nil {
		return nil, err
	}
	return pages, nil
}

func ocrRasterFrame(engine OcrEngine, img image.Image, opts OcrOptions, tmpDir string) ([]ocrPage, error) {
	b := img.Bounds()
	if b.Dx() <= 0 || b.Dy() <= 0 || int64(b.Dx())*int64(b.Dy()) > 80000000 {
		return nil, errors.New("单张图片超过 8000 万像素或尺寸无效")
	}
	final, items, err := recognizePage(engine, onWhite(toNRGBA(img)), tmpDir, opts.Deskew)
	if err != nil {
		return nil, err
	}
	jpegData, err := encodeJPEG(final)
	if err != nil {
		return nil, err
	}
	dpi := opts.DPI
	if dpi == 0 {
		dpi = 300
	}
	w, h := final.Bounds().Dx(), final.Bounds().Dy()
	return []ocrPage{{jpegData: jpegData, imgW: w, imgH: h,
		pageW: float64(w) * 72 / float64(dpi), pageH: float64(h) * 72 / float64(dpi),
		items: items}}, nil
}

// OCR a rendered page, not an extracted image object. Refuse an existing
// text layer for double-layer re-export rather than replacing original text.
func ocrPdfFile(engine OcrEngine, file File, opts OcrOptions, tmpDir string, step func(string), cancelled func() bool) ([]ocrPage, error) {
	return recognizePDF(engine, file, opts, tmpDir, true, step, cancelled)
}
func recognizePDF(engine OcrEngine, file File, opts OcrOptions, tmpDir string, preserveText bool, step func(string), cancelled func() bool) ([]ocrPage, error) {
	var pages []ocrPage
	err := visitPDFPages(file, opts.DPI, preserveText, step, cancelled, func(img image.Image, w, h float64) error {
		p, e := ocrRasterFrame(engine, img, opts, tmpDir)
		if e != nil {
			return e
		}
		p[0].pageW, p[0].pageH = w, h
		pages = append(pages, p[0])
		return nil
	})
	if err != nil {
		return nil, err
	}
	return pages, nil
}
func rawRGB(data []byte, w, h int) *image.NRGBA {
	if w <= 0 || h <= 0 || len(data) < w*h*3 {
		return nil
	}
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for i := 0; i < w*h; i++ {
		img.Pix[i*4], img.Pix[i*4+1], img.Pix[i*4+2], img.Pix[i*4+3] =
			data[i*3], data[i*3+1], data[i*3+2], 255
	}
	return img
}

func readChecked(file File) ([]byte, error) {
	info, err := os.Lstat(file.Path)
	if err != nil || !info.Mode().IsRegular() || info.Size() != file.Size {
		return nil, errors.New("文件已变动或无法读取，请重新扫描")
	}
	return os.ReadFile(file.Path)
}

// RunOcr OCRs a batch of images/PDFs into double-layer PDFs in a fresh
// folder under parent. Originals are never modified; one bad file does
// not stop the batch; cancelling removes the whole result folder.
func RunOcr(files []File, opts OcrOptions, parent string, engine OcrEngine,
	step func(string), cancelled func() bool) (Result, error) {
	if len(files) == 0 {
		return Result{}, errors.New("请添加图片或 PDF")
	}
	if err := opts.valid(); err != nil {
		return Result{}, err
	}
	if engine == nil {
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
	used := map[string]bool{}
	var failures []string
	var result Result
	for i, file := range files {
		if cancelled != nil && cancelled() {
			return Result{}, errors.New("已取消，未保留本批次结果")
		}
		step(fmt.Sprintf("OCR %d / %d：%s", i+1, len(files), filepath.Base(file.Path)))
		var pages []ocrPage
		var err error
		if strings.EqualFold(filepath.Ext(file.Path), ".pdf") {
			pages, err = ocrPdfFile(engine, file, opts, dir, step, cancelled)
		} else {
			pages, err = ocrImageFile(engine, file, opts, dir)
		}
		if err == nil {
			var pdf []byte
			pdf, err = buildDoubleLayerPDF(pages)
			if err == nil {
				base := strings.TrimSuffix(filepath.Base(file.Path), filepath.Ext(file.Path))
				if base == "" {
					base = "ocr"
				}
				name := base + ".pdf"
				for n := 2; used[strings.ToLower(name)]; n++ {
					name = fmt.Sprintf("%s-%d.pdf", base, n)
				}
				used[strings.ToLower(name)] = true
				err = os.WriteFile(filepath.Join(dir, name), pdf, 0600)
				if err == nil {
					result.Done++
					result.Pages += len(pages)
					result.Bytes += int64(len(pdf))
					continue
				}
			}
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
		return Result{}, fmt.Errorf("没有文件 OCR 成功：%s", strings.Join(failures, "；"))
	}
	result.Dir = dir
	result.Message = fmt.Sprintf("成功 %d 个文件、%d 页", result.Done, result.Pages)
	if result.Failed > 0 {
		result.Message += fmt.Sprintf("，失败 %d 个：%s", result.Failed, strings.Join(failures, "；"))
	}
	keep = true
	return result, nil
}
