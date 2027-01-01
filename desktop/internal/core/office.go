package core

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"
	"unicode/utf8"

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

func libreOfficeCandidates() []string { return libreOfficeCandidatesAt(exeDir()) }
func libreOfficeCandidatesAt(base string) []string {
	var out []string
	if v := os.Getenv("DOCTRANS_LIBREOFFICE"); v != "" {
		out = append(out, v)
	}
	if v := os.Getenv("LIBREOFFICE_PATH"); v != "" {
		out = append(out, v)
	}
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

func findLibreOffice() (string, error) { return findLibreOfficeAt(exeDir()) }
func findLibreOfficeAt(base string) (string, error) {
	for _, c := range libreOfficeCandidatesAt(base) {
		if _, err := os.Stat(c); err == nil {
			if e := componentFileIssue(c, 1); e != nil {
				return "", fmt.Errorf("LibreOffice 文件不可用：%s（%s）。%s", c, e, privateRepair)
			}
			return absoluteComponentPath(c), nil
		}
	}
	for _, name := range []string{"soffice", "libreoffice"} {
		if p, err := exec.LookPath(name); err == nil {
			if e := componentFileIssue(p, 1); e != nil {
				return "", fmt.Errorf("LibreOffice 文件不可用：%s。%s", e, privateRepair)
			}
			return absoluteComponentPath(p), nil
		}
	}
	return "", errors.New("未找到 LibreOffice，Office 转换无法进行。" + privateRepair + "开发联调可核对 DOCTRANS_LIBREOFFICE 的已有便携组件路径。")
}

type OfficeStatus struct {
	Ready   bool
	Version string
	Message string
}
type officeInspection struct {
	path, source, message string
	details               []string
	err                   error
}

func inspectOffice(base string) officeInspection {
	p, e := findLibreOfficeAt(base)
	root := filepath.Join(base, "libreoffice")
	private := privateComponent(base, root) && privateComponent(root, p)
	r := officeInspection{path: p, err: e, source: sourceLabel(private)}
	r.details = []string{"预期私有组件目录：" + filepath.Join(base, "libreoffice", "program")}
	if e != nil {
		r.source = "未找到可用组件"
		r.message = e.Error()
		return r
	}
	r.details = append(r.details, "实际选用："+p)
	if strings.EqualFold(filepath.Base(p), "soffice.exe") {
		console := filepath.Join(filepath.Dir(p), "soffice.com")
		if _, err := os.Stat(console); err == nil {
			r.details = append(r.details, "版本查询使用："+console)
			r.source = sourceLabel(private && privateComponent(root, console))
			if e := componentFileIssue(console, 1); e != nil {
				r.err = versionProbeError(e.Error())
				r.message = r.err.Error()
				return r
			}
		}
	}
	r.message = "LibreOffice 可执行文件存在；尚未核实版本响应或转换能力"
	for _, key := range []string{"DOCTRANS_LIBREOFFICE", "LIBREOFFICE_PATH"} {
		if value := os.Getenv(key); value != "" && value != p {
			r.details = append(r.details, "配置的路径未被选用："+value)
		}
	}
	return r
}

var libreOfficeVersionLine = regexp.MustCompile(`(?i)^LibreOffice(Dev)?[ 	]+[0-9]+(\.[0-9]+){1,4}(\.?(alpha|beta|rc)[0-9]+)?([ 	].*)?$`)

func probeOffice(ctx context.Context, path string, timeout time.Duration) (string, error) {
	executable := path
	// Windows' console launcher is the supported version-response path;
	// use it if included, rather than accepting an empty GUI response.
	if strings.EqualFold(filepath.Base(path), "soffice.exe") {
		console := filepath.Join(filepath.Dir(path), "soffice.com")
		if _, e := os.Stat(console); e == nil {
			if fe := componentFileIssue(console, 1); fe != nil {
				return "", versionProbeError("soffice.com：" + fe.Error())
			}
			executable = console
		}
	}
	if e := componentFileIssue(executable, 1); e != nil {
		return "", versionProbeError(e.Error())
	}
	profile, e := os.MkdirTemp("", "doctrans-office-check-")
	if e != nil {
		return "", versionProbeError("无法准备专用临时配置目录")
	}
	defer os.RemoveAll(profile)
	profileURL, e := officeProfileURL(profile)
	if e != nil {
		return "", versionProbeError("无法准备专用临时目录：" + e.Error())
	}
	child, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(child, executable, "--headless", "--norestore", "--nologo", "-env:UserInstallation="+profileURL, "--version")
	quietComponentProcess(cmd)
	cmd.Dir = filepath.Dir(executable)
	cmd.WaitDelay = 2 * time.Second
	var stdout, stderr probeOutput
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	if child.Err() != nil {
		if ctx.Err() != nil {
			return "", context.Canceled
		}
		return "", versionProbeError("执行超时")
	}
	if err != nil {
		msg := probeDetail(err.Error())
		if detail := probeDetail(stderr.buf.String()); detail != "" {
			msg += "；" + detail
		}
		return "", versionProbeError(msg)
	}
	if !stdout.truncated && utf8.Valid(stdout.buf.Bytes()) {
		for _, line := range strings.Split(stdout.buf.String(), "\n") {
			line = strings.TrimSpace(line)
			if len(line) <= 256 && libreOfficeVersionLine.MatchString(line) {
				return line, nil
			}
		}
	}
	return "", versionProbeError("没有取得可信的 LibreOffice 版本响应")
}
func CheckOffice() OfficeStatus {
	r := inspectOffice(exeDir())
	if r.err != nil {
		return OfficeStatus{Message: r.message}
	}
	v, e := probeOffice(context.Background(), r.path, officeVersionTimeout)
	if e != nil {
		return OfficeStatus{Message: e.Error()}
	}
	note := v + " 版本响应已核实（未执行文档转换）"
	if r.source != "程序旁的私有组件" {
		note += "；当前使用开发或系统回退"
	}
	return OfficeStatus{Ready: true, Version: v, Message: note}
}

// officeProfileURL encodes a local temporary profile as a file URL. Do not
// concatenate an unescaped Windows path: '#' and '%' have URI meanings.
func officeProfileURL(path string) (string, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	slash := filepath.ToSlash(abs)
	u := url.URL{Scheme: "file"}
	if runtime.GOOS == "windows" {
		if strings.HasPrefix(slash, "//") {
			// A conventional UNC path has a host and an absolute share path.
			host, share, ok := strings.Cut(strings.TrimPrefix(slash, "//"), "/")
			if !ok || host == "" || host == "?" || host == "." || share == "" {
				return "", errors.New("不支持的 LibreOffice 临时目录路径")
			}
			u.Host, u.Path = host, "/"+share
		} else {
			u.Path = "/" + strings.TrimPrefix(slash, "/")
		}
	} else {
		u.Path = slash
	}
	return u.String(), nil
}

// runLibreOffice converts one file with a private user profile so a
// running LibreOffice instance or a locked profile cannot block it.
// Retain bounded diagnostics even if the launcher exits zero without output.
func runLibreOffice(soffice, profileDir, convertTo, outDir, inPath string, timeout time.Duration) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	profileURL, err := officeProfileURL(profileDir)
	if err != nil {
		return "", fmt.Errorf("无法准备 LibreOffice 专用临时目录：%w", err)
	}
	cmd := exec.CommandContext(ctx, soffice,
		"--headless", "--norestore", "--nologo",
		"-env:UserInstallation="+profileURL,
		"--convert-to", convertTo,
		"--outdir", outDir, inPath)
	quietComponentProcess(cmd)
	cmd.WaitDelay = 2 * time.Second
	var stdout, stderr probeOutput
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err = cmd.Run()
	detail := probeDetail(stderr.buf.String() + "\n" + stdout.buf.String())
	if ctx.Err() == context.DeadlineExceeded {
		note := detail
		if note == "" {
			note = "组件未返回诊断信息"
		}
		return detail, fmt.Errorf("LibreOffice 转换超时（%s）。%s；请核对组件自检、系统临时目录的路径长度和读写权限，以及文档可读性。", filepath.Base(inPath), note)
	}
	if err != nil {
		return detail, fmt.Errorf("LibreOffice 转换失败（%s）：%v %s", filepath.Base(inPath), err, detail)
	}
	return detail, nil
}

// officeToPdf converts one Office file to a PDF inside workDir and
// returns its path. The PDF keeps LibreOffice's vector text layer.
func officeToPdf(soffice string, file File, workDir string) (string, error) {
	if _, err := readChecked(file); err != nil {
		return "", err
	}
	// LibreOffice creates many nested configuration files. In deeply nested
	// destination directories its profile can exceed Windows component path
	// limits while the launcher erroneously exits zero. Keep only the private
	// profile in the process temporary directory; conversion output remains in
	// the existing same-volume work directory and publication stays unchanged.
	profile, err := os.MkdirTemp("", "dtlo-")
	if err != nil {
		return "", fmt.Errorf("无法准备 LibreOffice 专用临时目录，请检查系统临时目录权限和路径：%w", err)
	}
	defer os.RemoveAll(profile)
	outDir := filepath.Join(workDir, "lo-out")
	if err := os.MkdirAll(outDir, 0700); err != nil {
		return "", err
	}
	detail, err := runLibreOffice(soffice, profile, "pdf", outDir, file.Path, 10*time.Minute)
	if err != nil {
		return "", err
	}
	base := strings.TrimSuffix(filepath.Base(file.Path), filepath.Ext(file.Path))
	pdfPath := filepath.Join(outDir, base+".pdf")
	if _, err := os.Stat(pdfPath); err != nil {
		if detail == "" {
			detail = "组件未返回诊断信息"
		}
		return "", fmt.Errorf("LibreOffice 未生成 PDF（%s）。%s；请核对组件自检、系统临时目录路径和文档可读性。", filepath.Base(file.Path), detail)
	}
	if n, err := api.PageCountFile(pdfPath); err != nil || n < 1 {
		return "", fmt.Errorf("LibreOffice 生成的 PDF 无效（%s）", filepath.Base(file.Path))
	}
	return pdfPath, nil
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
			pages, err := officePDFPages(engine, pdfPath, opts, fileWork, step, cancelled)
			if err != nil {
				return err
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
