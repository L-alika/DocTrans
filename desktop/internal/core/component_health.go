package core

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"
	"unicode/utf8"

	"doctrans/desktop/internal/fixedwebview"
)

const ocrLaunchTimeout = 90 * time.Second
const officeVersionTimeout = 15 * time.Second

var ocrProcessActive atomic.Bool

// A new queued job takes precedence over a voluntary diagnostic, including
// a folder-monitoring job scheduled after the user pressed "run check".
// Reserve/release under this mutex so the probe and resident engine cannot
// overlap or cause a new business job to pause solely because of a check.
var ocrGate sync.Mutex

type ocrProbeReservation struct {
	cancel context.CancelFunc
	done   chan struct{}
}

var currentOCRProbe *ocrProbeReservation

func reserveResidentOCR() bool {
	ocrGate.Lock()
	if p := currentOCRProbe; p != nil {
		p.cancel()
		done := p.done
		ocrGate.Unlock()
		// CommandContext kills the exact probe child; WaitDelay bounds
		// inherited output handles. Never create a second resident engine.
		timer := time.NewTimer(4 * time.Second)
		defer timer.Stop()
		select {
		case <-done:
		case <-timer.C:
			return false
		}
		ocrGate.Lock()
	}
	defer ocrGate.Unlock()
	return ocrProcessActive.CompareAndSwap(false, true)
}
func releaseResidentOCR() {
	ocrGate.Lock()
	ocrProcessActive.Store(false)
	ocrGate.Unlock()
}

// Source inspection never executes a file. Existing development symlinks
// (e.g. python3 on Linux) remain usable but are labelled external if resolved
// outside the program's private component directory.
func componentFileIssue(path string, minBytes int64) error {
	if path == "" {
		return errors.New("未找到文件")
	}
	st, err := os.Stat(path)
	if err != nil {
		return errors.New("文件不存在或不可访问")
	}
	if !st.Mode().IsRegular() {
		return errors.New("不是普通文件")
	}
	if st.Size() < minBytes {
		return errors.New("文件为空或明显不完整")
	}
	f, err := os.Open(path)
	if err != nil {
		return errors.New("文件不能读取")
	}
	defer f.Close()
	var b [128]byte
	n, e := f.Read(b[:])
	if n == 0 || (e != nil && e != io.EOF) {
		return errors.New("文件不能读取")
	}
	if bytes.Contains(b[:n], []byte("git-lfs")) {
		return errors.New("仍是 Git LFS 占位指针")
	}
	return nil
}
func privateComponent(root, p string) bool {
	if root == "" || p == "" {
		return false
	}
	r, e := filepath.Abs(root)
	if e != nil {
		return false
	}
	r, e = filepath.EvalSymlinks(r)
	if e != nil {
		return false
	}
	p, e = filepath.Abs(p)
	if e != nil {
		return false
	}
	p, e = filepath.EvalSymlinks(p)
	if e != nil {
		return false
	}
	rel, e := filepath.Rel(r, p)
	return e == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}
func sourceLabel(private bool) string {
	if private {
		return "程序旁的私有组件"
	}
	return "开发配置或系统回退（非随包证明）"
}

const privateRepair = "请用完整的档通程序包修复随包组件；无需单独安装依赖或修改 PATH。"

type RuntimeComponent struct {
	ID, Title, State, Source, Message string
	Details                           []string
}
type RuntimeDiagnostics struct {
	Components        []RuntimeComponent
	Probed, Cancelled bool
	Notice            string
}

type ocrResolved struct {
	python, script, models, version, source string
	reasons, details                        []string
}

func absoluteComponentPath(p string) string {
	if p == "" {
		return p
	}
	if abs, e := filepath.Abs(p); e == nil {
		return abs
	}
	return p
}
func inspectOCR(base string) ocrResolved {
	python, script, models, version, searched := ocrComponentPathsAt(base)
	python, script, models = absoluteComponentPath(python), absoluteComponentPath(script), absoluteComponentPath(models)
	r := ocrResolved{python: python, script: script, models: models, version: version}
	ocrRoot := filepath.Join(base, "ocr")
	private := privateComponent(base, ocrRoot) && privateComponent(ocrRoot, python) && privateComponent(ocrRoot, script) && privateComponent(ocrRoot, models)
	if script != "" {
		private = private && privateComponent(ocrRoot, filepath.Join(filepath.Dir(script), "rapidocr_wrapper.py"))
	}
	for _, m := range ocrModelFiles {
		if m.Version == version {
			for _, file := range []string{m.Det, m.Rec, "ch_ppocr_mobile_v2.0_cls_infer.onnx"} {
				private = private && privateComponent(ocrRoot, filepath.Join(models, file))
			}
			break
		}
	}
	if version == "v6" {
		private = private && privateComponent(ocrRoot, filepath.Join(models, "ppocr_keys_v6.txt"))
	} else if version == "v4" {
		private = private && privateComponent(ocrRoot, filepath.Join(models, "ppocr_keys_v1.txt"))
	}
	r.source = sourceLabel(private)
	if python == "" || script == "" || models == "" {
		r.source = "部分组件缺失"
	}
	detail := func(label, value string) {
		if value == "" {
			value = "未找到"
		}
		r.details = append(r.details, label+"："+value)
	}
	detail("Python", python)
	detail("OCR 脚本", script)
	detail("模型目录", models)
	if version != "" {
		detail("选择的模型版本", version)
	}
	record := func(label, p string, minimum int64) {
		if e := componentFileIssue(p, minimum); e != nil {
			r.reasons = append(r.reasons, label+"："+e.Error())
		}
	}
	record("Python 运行时", python, 1)
	record("rapidocr_service.py", script, 1)
	if script != "" {
		record("rapidocr_wrapper.py", filepath.Join(filepath.Dir(script), "rapidocr_wrapper.py"), 1)
	} else {
		r.reasons = append(r.reasons, "OCR 服务及包装脚本未找到")
	}
	if version == "" {
		r.reasons = append(r.reasons, "没有找到可读取的 PP-OCR v6/v5/v4 检测与识别模型")
		if len(searched) > 0 {
			detail("已检查模型目录", strings.Join(searched, "；"))
		}
	} else {
		record("分类模型 ch_ppocr_mobile_v2.0_cls_infer.onnx", filepath.Join(models, "ch_ppocr_mobile_v2.0_cls_infer.onnx"), 1024)
		switch version {
		case "v6":
			record("识别字典 ppocr_keys_v6.txt", filepath.Join(models, "ppocr_keys_v6.txt"), 1)
		case "v4":
			record("识别字典 ppocr_keys_v1.txt", filepath.Join(models, "ppocr_keys_v1.txt"), 1)
		}
	}
	// A configured model directory with no usable pair may fall back just as
	// before, but an explicit diagnostic now exposes the chosen directory.
	if configured := os.Getenv("RAPIDOCR_MODEL_DIR"); configured != "" && absoluteComponentPath(configured) != models {
		detail("配置的模型目录未被选用", configured)
	}
	if len(r.reasons) > 0 {
		r.source = "部分组件缺失或损坏（见实际路径）"
	}
	if r.source != "程序旁的私有组件" {
		detail("预期私有组件目录", ocrRoot)
	}
	return r
}
func (r ocrResolved) status() OcrStatus {
	if len(r.reasons) > 0 {
		return OcrStatus{Message: strings.Join(r.reasons, "；") + "。" + privateRepair}
	}
	msg := "PP-OCR " + r.version + " 所需文件检查通过（未验证引擎初始化，实际处理时加载）"
	if r.source != "程序旁的私有组件" {
		msg += "；当前使用开发或系统回退"
	}
	return OcrStatus{Ready: true, ModelVersion: r.version, Message: msg}
}
func offlineOCREnv(r ocrResolved) []string {
	return append(os.Environ(), "PYTHONUTF8=1", "PYTHONIOENCODING=utf-8:strict", "PYTHONDONTWRITEBYTECODE=1",
		"RAPIDOCR_MODEL_DIR="+r.models, "RAPIDOCR_MODEL_VERSION="+r.version,
		"HF_HUB_OFFLINE=1", "TRANSFORMERS_OFFLINE=1", "DISABLE_MODEL_SOURCE_CHECK=True")
}

// Child output can be malformed or enormous. Bound diagnostic memory while
// still allowing the child to drain. Never echo unrestricted stderr to the UI.
type probeOutput struct {
	buf       bytes.Buffer
	truncated bool
}

func (p *probeOutput) Write(b []byte) (int, error) {
	n := len(b)
	avail := (64 << 10) - p.buf.Len()
	if avail < n {
		p.truncated = true
		avail = max(0, avail)
		b = b[:avail]
	}
	p.buf.Write(b)
	return n, nil
}
func probeDetail(s string) string {
	s = strings.TrimSpace(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) && r != '\n' && r != '\t' {
			return ' '
		}
		return r
	}, strings.ToValidUTF8(s, "�")))
	rs := []rune(s)
	if len(rs) > 600 {
		s = string(rs[:600]) + "…"
	}
	return s
}

func componentErrorDetail(raw string) string {
	var lines []string
	for _, line := range strings.Split(raw, "\n") {
		low := strings.ToLower(line)
		// Legacy development scripts can print manual dependency/install
		// instructions. Keep the actual error, not those instructions.
		if strings.Contains(low, "pip install") || strings.Contains(low, "git lfs pull") || strings.Contains(low, "https://") || strings.Contains(line, "请单独安装") {
			continue
		}
		if strings.TrimSpace(line) != "" {
			lines = append(lines, line)
		}
	}
	return probeDetail(strings.Join(lines, "；"))
}

type ocrProbeReply struct {
	OK                bool   `json:"ok"`
	Status            string `json:"status"`
	Version           string `json:"model_version"`
	EngineInitialized bool   `json:"engine_initialized"`
	Error             string `json:"error"`
}

func probeOCR(ctx context.Context, r ocrResolved, timeout time.Duration) (string, error) {
	if st := r.status(); !st.Ready {
		return "", errors.New(st.Message)
	}
	child, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	ocrGate.Lock()
	if !ocrProcessActive.CompareAndSwap(false, true) {
		ocrGate.Unlock()
		return "", errors.New("OCR 正在处理文件或执行另一次自检，请稍后再试")
	}
	p := &ocrProbeReservation{cancel: cancel, done: make(chan struct{})}
	currentOCRProbe = p
	ocrGate.Unlock()
	defer func() {
		ocrGate.Lock()
		currentOCRProbe = nil
		ocrProcessActive.Store(false)
		close(p.done)
		ocrGate.Unlock()
	}()
	cmd := exec.CommandContext(child, r.python, "-B", "-X", "utf8", r.script, "--check-runtime")
	quietComponentProcess(cmd)
	cmd.Env = offlineOCREnv(r)
	cmd.Dir = filepath.Dir(r.script)
	cmd.WaitDelay = 2 * time.Second
	var stdout, stderr probeOutput
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	runErr := cmd.Run()
	if child.Err() != nil {
		if ctx.Err() != nil {
			return "", context.Canceled
		}
		if child.Err() == context.Canceled {
			return "", errors.New("OCR 自检已让位于新处理任务，未确认可用；请在任务结束后重新检查")
		}
		return "", errors.New("OCR 引擎初始化自检超时，未确认可用")
	}
	var reply ocrProbeReply
	parseErr := json.Unmarshal(stdout.buf.Bytes(), &reply)
	if runErr != nil || stdout.truncated || parseErr != nil || !utf8.Valid(stdout.buf.Bytes()) || !reply.OK || !reply.EngineInitialized || reply.Status != "initialized" || reply.Version != r.version {
		msg := "OCR 引擎初始化未通过"
		if reply.Error != "" {
			msg += "：" + probeDetail(reply.Error)
		} else if runErr != nil {
			msg += "：" + probeDetail(runErr.Error())
		} else {
			msg += "：自检协议无效或模型版本不一致"
		}
		if detail := componentErrorDetail(stderr.buf.String()); detail != "" {
			msg += "；" + detail
		}
		return "", errors.New(msg + "。" + privateRepair)
	}
	return reply.Version, nil
}

func DiagnoseRuntime(ctx context.Context, exe string, privateWebviewRequired, probe bool) RuntimeDiagnostics {
	report := RuntimeDiagnostics{Notice: "文件检查和本机初始化自检只反映此刻的组件状态，不执行用户文档转换，不联网下载、不安装依赖或改动 PATH；不能替代正式安装包在干净 Windows 上的完整离线验收。", Probed: probe}
	base := filepath.Dir(exe)
	cancelled := func() bool {
		if ctx.Err() != nil {
			report.Cancelled = true
			report.Components = nil
			return true
		}
		return false
	}
	r := inspectOCR(base)
	ocr := RuntimeComponent{ID: "ocr", Title: "OCR 识别组件", Source: r.source, Details: r.details, State: "files", Message: r.status().Message}
	if len(r.reasons) > 0 {
		ocr.State = "missing"
		ocr.Details = append(ocr.Details, r.reasons...)
	}
	if probe && len(r.reasons) == 0 {
		v, e := probeOCR(ctx, r, ocrLaunchTimeout)
		if cancelled() {
			return report
		}
		if e != nil {
			ocr.State = "failed"
			ocr.Message = e.Error()
		} else {
			ocr.State = "verified"
			ocr.Message = "PP-OCR " + v + " 引擎初始化成功（未执行样张识别）"
		}
	}
	if cancelled() {
		return report
	}
	report.Components = append(report.Components, ocr)
	office := inspectOffice(base)
	row := RuntimeComponent{ID: "office", Title: "Office 导出组件", Source: office.source, State: "files", Details: office.details, Message: office.message}
	if office.err != nil {
		row.State = "missing"
	}
	if probe && office.err == nil {
		v, e := probeOffice(ctx, office.path, officeVersionTimeout)
		if cancelled() {
			return report
		}
		if e != nil {
			row.State = "failed"
			row.Message = e.Error()
		} else {
			row.State = "verified"
			row.Message = v + " 版本响应已核实（未执行文档转换）"
		}
	}
	report.Components = append(report.Components, row)
	if cancelled() {
		return report
	}
	w := RuntimeComponent{ID: "webview", Title: "Windows 界面组件 WebView2", Details: []string{"预期目录：" + filepath.Join(base, "webview2")}, Source: "程序旁的私有组件"}
	p, e := fixedwebview.Resolve(exe, privateWebviewRequired)
	switch {
	case e != nil:
		w.State = "failed"
		w.Message = e.Error()
	case p == "":
		w.State = "unverified"
		w.Source = "开发构建可使用系统 WebView2"
		w.Message = "未发现私有界面组件；当前检查不证明系统或私有运行时完整"
	default:
		w.State = "files"
		w.Message = "私有目录结构及基本文件标记通过；未验证干净机启动或完整运行时"
	}
	report.Components = append(report.Components, w)
	if cancelled() {
		return report
	}
	return report
}

// Invalid executable format must be reported as failed rather than using
// a fallback message that says the component is ready.
func versionProbeError(msg string) error {
	return fmt.Errorf("LibreOffice 版本检查未通过：%s。%s", msg, privateRepair)
}
