package core

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func healthFile(t *testing.T, path, content string, mode os.FileMode) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), mode); err != nil {
		t.Fatal(err)
	}
	return path
}

func healthFixture(t *testing.T) (base, python, office, models string) {
	t.Helper()
	base = t.TempDir()
	python = healthFile(t, filepath.Join(base, "ocr", "python", "python.exe"), "fixture (not a real Python)", 0700)
	script := healthFile(t, filepath.Join(base, "ocr", "rapidocr_service.py"), "fixture script", 0600)
	healthFile(t, filepath.Join(base, "ocr", "rapidocr_wrapper.py"), "fixture wrapper", 0600)
	models = filepath.Join(base, "ocr", "models")
	for _, name := range []string{ocrModelFiles[0].Det, ocrModelFiles[0].Rec, "ch_ppocr_mobile_v2.0_cls_infer.onnx"} {
		healthFile(t, filepath.Join(models, name), strings.Repeat("fixture-", 200), 0600)
	}
	healthFile(t, filepath.Join(models, "ppocr_keys_v6.txt"), "中文\n", 0600)
	office = healthFile(t, filepath.Join(base, "libreoffice", "program", "soffice.exe"), "fixture (not a real LibreOffice)", 0700)
	t.Setenv("DOCTRANS_OCR_PYTHON", python)
	t.Setenv("DOCTRANS_OCR_SERVICE", script)
	t.Setenv("RAPIDOCR_MODEL_DIR", models)
	t.Setenv("DOCTRANS_LIBREOFFICE", office)
	t.Setenv("LIBREOFFICE_PATH", "")
	return
}

func TestRuntimeFilesOnlyAndMissingComponents(t *testing.T) {
	base, python, office, models := healthFixture(t)
	report := DiagnoseRuntime(context.Background(), filepath.Join(base, "DocTrans.exe"), false, false)
	if report.Probed || report.Cancelled || len(report.Components) != 3 || report.Components[0].State != "files" || report.Components[1].State != "files" || report.Components[2].State != "unverified" {
		t.Fatalf("%+v", report)
	}
	if !strings.Contains(report.Components[0].Message, "未验证引擎初始化") || report.Components[0].Source != "程序旁的私有组件" {
		t.Fatal(report.Components[0])
	}
	for _, name := range []string{"ppocr_keys_v6.txt", "ch_ppocr_mobile_v2.0_cls_infer.onnx"} {
		p := filepath.Join(models, name)
		if err := os.Remove(p); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Remove(filepath.Join(base, "ocr", "rapidocr_wrapper.py")); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(python); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(python, 0700); err != nil {
		t.Fatal(err)
	}
	healthFile(t, office, "version https://git-lfs.github.com/spec/v1", 0700)
	report = DiagnoseRuntime(context.Background(), filepath.Join(base, "DocTrans.exe"), true, false)
	if report.Components[0].State != "missing" || report.Components[1].State != "missing" || report.Components[2].State != "failed" {
		t.Fatal(report)
	}
	for _, s := range []string{"不是普通文件", "rapidocr_wrapper.py", "ppocr_keys_v6.txt", "ch_ppocr_mobile_v2.0_cls_infer.onnx"} {
		if !strings.Contains(report.Components[0].Message, s) {
			t.Fatalf("missing reason %q: %+v", s, report.Components[0])
		}
	}
	if CheckOcr().Ready || CheckOffice().Ready {
		t.Fatal("invalid components marked ready")
	}
}

func TestRuntimeOfficeVersionActualChild(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX child fixtures; Windows cross-built separately")
	}
	_, _, office, _ := healthFixture(t)
	for _, tc := range []struct {
		name, script string
		ready        bool
	}{
		{"nonzero", "printf 'LibreOffice 99.9\\n'; exit 7", false},
		{"empty", "exit 0", false},
		{"not-version", "printf 'not LibreOffice\\n'", false},
		{"valid", "printf 'LibreOffice 26.2.1.2 b60c\\n'", true},
		{"development-version", "printf 'LibreOfficeDev 26.8.0.0.alpha0 2c87e5\\n'", true},
		{"invalid-UTF8", "printf 'LibreOffice 26.2.1 \\377\\n'", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			healthFile(t, office, "#!/bin/sh\n"+tc.script+"\n", 0700)
			status := CheckOffice()
			if status.Ready != tc.ready {
				t.Fatal(status)
			}
			if tc.ready && !strings.Contains(status.Message, "未执行文档转换") {
				t.Fatal(status)
			}
		})
	}
	// Actual invocation must use the console launcher and isolated profile.
	console := healthFile(t, filepath.Join(filepath.Dir(office), "soffice.com"), `#!/bin/sh
case "$4" in -env:UserInstallation=file:/*doctrans-office-check-*) ;; *) exit 3;; esac
[ "$5" = --version ] || exit 4
printf 'LibreOffice 26.2.1.2\n'
`, 0700)
	healthFile(t, office, "#!/bin/sh\nexit 5\n", 0700)
	if st := CheckOffice(); !st.Ready {
		t.Fatal(st)
	}
	healthFile(t, console, "#!/bin/sh\nexec /bin/sleep 10\n", 0700)
	start := time.Now()
	if _, e := probeOffice(context.Background(), office, 100*time.Millisecond); e == nil || !strings.Contains(e.Error(), "超时") {
		t.Fatalf("%v", e)
	}
	if time.Since(start) > 3*time.Second {
		t.Fatal("unbounded version probe")
	}
	ctx, cancel := context.WithCancel(context.Background())
	go func() { time.Sleep(100 * time.Millisecond); cancel() }()
	if _, err := probeOffice(ctx, office, time.Second); !errors.Is(err, context.Canceled) {
		t.Fatalf("%v", err)
	}
}

func TestRuntimeOCRProbeAndResidentLifecycle(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX child fixtures; Windows cross-built separately")
	}
	base, python, _, _ := healthFixture(t)
	r := inspectOCR(base)
	if !r.status().Ready {
		t.Fatal(r.status())
	}
	for _, tc := range []struct {
		name, body string
		valid      bool
	}{
		{"incomplete", "printf '{\"ok\":true,\"status\":\"initialized\",\"model_version\":\"v6\"}\\n'", false},
		{"wrong-version", "printf '{\"ok\":true,\"status\":\"initialized\",\"engine_initialized\":true,\"model_version\":\"v4\"}\\n'", false},
		{"nonzero", "printf '{\"ok\":true,\"status\":\"initialized\",\"engine_initialized\":true,\"model_version\":\"v6\"}\\n'; exit 2", false},
		{"success", "[ \"$5\" = --check-runtime ] && [ \"$HF_HUB_OFFLINE\" = 1 ] && [ \"$PYTHONUTF8\" = 1 ] || exit 8; printf '{\"ok\":true,\"status\":\"initialized\",\"engine_initialized\":true,\"model_version\":\"v6\"}\\n'", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			healthFile(t, python, "#!/bin/sh\n"+tc.body+"\n", 0700)
			v, e := probeOCR(context.Background(), r, time.Second)
			if (e == nil) != tc.valid {
				t.Fatalf("%s %v", v, e)
			}
			if ocrProcessActive.Load() {
				t.Fatal("slot leaked")
			}
		})
	}
	// Explicit self-check never overlaps a resident engine.
	healthFile(t, python, `#!/bin/sh
read req || exit 2
printf '{"id":"1","ok":true,"status":"ready","engine_initialized":true,"model_version":"v6"}\n'
while read next; do :; done
`, 0700)
	engine, err := startOcrEngine(r, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := probeOCR(context.Background(), r, time.Second); err == nil {
		t.Fatal("probe overlapped resident")
	}
	engine.Close()
	if ocrProcessActive.Load() {
		t.Fatal("resident slot leaked")
	}
	healthFile(t, python, `#!/bin/sh
read req
printf '{"id":"1","ok":true,"status":"ready","model_version":"v6"}\n'
`, 0700)
	if engine, e := startOcrEngine(r, time.Second); e == nil {
		engine.Close()
		t.Fatal("old false-ready protocol accepted")
	}
	healthFile(t, python, "#!/bin/sh\nexec /bin/sleep 10\n", 0700)
	now := time.Now()
	if _, e := startOcrEngine(r, 100*time.Millisecond); e == nil || !strings.Contains(e.Error(), "超时") {
		t.Fatalf("%v", e)
	}
	if time.Since(now) > 3*time.Second || ocrProcessActive.Load() {
		t.Fatal("timed-out init leaked")
	}
	ctx, cancel := context.WithCancel(context.Background())
	go func() { time.Sleep(100 * time.Millisecond); cancel() }()
	report := DiagnoseRuntime(ctx, filepath.Join(base, "DocTrans.exe"), false, true)
	if !report.Cancelled || len(report.Components) != 0 || ocrProcessActive.Load() {
		t.Fatal(report)
	}
}

func TestRuntimeDiagnosticYieldsToRealQueueEngine(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX synthetic child process")
	}
	base, python, _, _ := healthFixture(t)
	started := filepath.Join(base, "probe-marker")
	healthFile(t, python, `#!/bin/sh
if [ "$5" = --check-runtime ]; then
 printf started > "`+started+`"
 exec /bin/sleep 10
fi
read req || exit 2
printf '{"id":"1","ok":true,"status":"ready","engine_initialized":true,"model_version":"v6"}\n'
while read next; do :; done
`, 0700)
	r := inspectOCR(base)
	done := make(chan error, 1)
	go func() { _, e := probeOCR(context.Background(), r, 15*time.Second); done <- e }()
	deadline := time.Now().Add(3 * time.Second)
	for {
		if _, e := os.Stat(started); e == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("probe did not start")
		}
		time.Sleep(10 * time.Millisecond)
	}
	eng, e := startOcrEngine(r, time.Second)
	if e != nil {
		t.Fatal(e)
	}
	defer eng.Close()
	select {
	case err := <-done:
		if err == nil || !strings.Contains(err.Error(), "让位") {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("check did not give way to new queue task")
	}
	if !ocrProcessActive.Load() {
		t.Fatal("resident reservation lost")
	}
}

func TestRuntimeOfficeQueueFailedProbePausesBeforeAnyDocument(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX component child fixture")
	}
	_, _, office, _ := healthFixture(t)
	marker := filepath.Join(filepath.Dir(office), "version-probes")
	prefix := "#!/bin/sh\nprintf 'v\\n' >> \"" + marker + "\"\n"
	healthFile(t, office, prefix+"exit 7\n", 0700)
	sources := dummyFiles(t, t.TempDir(), "a.docx", "b.docx")
	for i := range sources {
		sources[i].Kind = "Office"
	}
	original, err := os.ReadFile(sources[0].Path)
	if err != nil {
		t.Fatal(err)
	}
	center, err := NewTaskCenter(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	task, err := center.Create("synthetic Office", BatchSpec{Op: "office", Office: OfficeOptions{Output: "pdf"}}, sources, t.TempDir(), false, "manual")
	if err != nil {
		t.Fatal(err)
	}
	called := 0
	center.convertOne = func(spec BatchSpec, f File, work string, engine OcrEngine, step func(string), cancelled func() bool) (convertOutcome, error) {
		called++
		return convertOutcome{data: []byte("synthetic output"), pages: 1}, nil
	}
	if err := center.Start(task.ID); err != nil {
		t.Fatal(err)
	}
	stopped := waitTask(t, center, task.ID, "paused")
	if stopped.Done != 0 || stopped.Failed != 0 || stopped.Pending != 2 || called != 0 || !strings.Contains(stopped.Message, "版本检查未通过") {
		t.Fatalf("%+v; calls=%d", stopped, called)
	}
	// Fix the same component, explicitly continue from the paused task; no
	// previously pending document was reported failed or needed a new task.
	healthFile(t, office, prefix+"printf 'LibreOffice 26.2.1.2\\n'\n", 0700)
	if err := center.Control(task.ID, "resume"); err != nil {
		t.Fatal(err)
	}
	done := waitTask(t, center, task.ID, "done")
	if done.Done != 2 || done.Failed != 0 || called != 2 {
		t.Fatalf("%+v; calls=%d", done, called)
	}
	out, err := os.ReadFile(marker)
	if err != nil || string(out) != "v\nv\n" {
		t.Fatalf("wanted exactly 1 version check per run, got %q %v", out, err)
	}
	after, err := os.ReadFile(sources[0].Path)
	if err != nil || string(original) != string(after) {
		t.Fatal("source changed")
	}
}

// Optional real existing LibreOffice version check. No document, download,
// installation, user profile, or global environment modification.
func TestRuntimeExistingOfficeVersion(t *testing.T) {
	path := os.Getenv("DOCTRANS_TEST_EXISTING_OFFICE")
	if path == "" {
		t.Skip("no explicitly supplied existing LibreOffice")
	}
	t.Setenv("DOCTRANS_LIBREOFFICE", path)
	st := CheckOffice()
	if !st.Ready || !strings.Contains(st.Message, "未执行文档转换") {
		t.Fatalf("%+v", st)
	}
	t.Log(st.Message)
}

func TestRuntimeSourceLabelDoesNotClaimExternalModelIsPrivate(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX symlink fixture")
	}
	base, _, _, models := healthFixture(t)
	external := healthFile(t, filepath.Join(t.TempDir(), "external.onnx"), strings.Repeat("fixture-", 200), 0600)
	model := filepath.Join(models, ocrModelFiles[0].Det)
	if e := os.Remove(model); e != nil {
		t.Fatal(e)
	}
	if e := os.Symlink(external, model); e != nil {
		t.Fatal(e)
	}
	r := inspectOCR(base)
	if !r.status().Ready || r.source == "程序旁的私有组件" {
		t.Fatalf("%+v", r)
	}
}
