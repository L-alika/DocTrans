package core

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"
)

// Real-engine end-to-end check for stage 9, opt-in because it needs
// the Python RapidOCR component, PP-OCR models and sample scans:
//
//	DOCTRANS_TASK_E2E=1 DOCTRANS_OCR_PYTHON=... \
//	DOCTRANS_OCR_SERVICE=.../scripts/rapidocr_service.py \
//	RAPIDOCR_MODEL_DIR=.../models/rapidocr \
//	DOCTRANS_TASK_SAMPLE_DIR=/path/samples DOCTRANS_TASK_OUT=/tmp/out \
//	DOCTRANS_TASK_KEYWORD=保管期限 \
//	go test ./internal/core/ -run TestTaskCenterRealAutomation -v
//
// It proves, with real OCR: (1) a batch interrupted mid-run (suspend
// + a fresh TaskCenter over the same data directory, as after a
// program restart) resumes and skips finished files; (2) folder
// watching converts a dropped file once and does not reprocess it;
// (3) the double-layer PDF products are indexed and a Chinese keyword
// search hits with page and context.
func TestTaskCenterRealAutomation(t *testing.T) {
	if os.Getenv("DOCTRANS_TASK_E2E") == "" {
		t.Skip("set DOCTRANS_TASK_E2E=1 to run real task-center automation")
	}
	sampleDir := os.Getenv("DOCTRANS_TASK_SAMPLE_DIR")
	out := os.Getenv("DOCTRANS_TASK_OUT")
	keyword := os.Getenv("DOCTRANS_TASK_KEYWORD")
	if keyword == "" {
		keyword = "保管期限"
	}
	if sampleDir == "" || out == "" {
		t.Fatal("DOCTRANS_TASK_SAMPLE_DIR and DOCTRANS_TASK_OUT are required")
	}
	if st := CheckOcr(); !st.Ready {
		t.Fatal(st.Message)
	}
	entries, err := os.ReadDir(sampleDir)
	if err != nil {
		t.Fatal(err)
	}
	var samples []File
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		info, _ := e.Info()
		samples = append(samples, File{
			Path: filepath.Join(sampleDir, e.Name()), Kind: "图片", Size: info.Size()})
	}
	sort.Slice(samples, func(i, j int) bool { return samples[i].Path < samples[j].Path })
	if len(samples) < 3 {
		t.Fatalf("need at least 3 samples, got %d", len(samples))
	}
	dataDir := filepath.Join(out, "data")
	os.MkdirAll(dataDir, 0700)
	spec := BatchSpec{Op: "ocr", Ocr: OcrOptions{DPI: 300, Deskew: true}}

	// (1) Interrupt mid-batch, "restart", resume skipping done files.
	center, err := NewTaskCenter(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	task, err := center.Create("真实样本 OCR", spec, samples, out, false, "manual")
	if err != nil {
		t.Fatal(err)
	}
	if err := center.Start(task.ID); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Minute)
	for {
		got, _ := center.Get(task.ID)
		if got.Status == "paused" {
			t.Fatalf("task paused before first file (OCR component?): %s", got.Message)
		}
		if got.Done >= 1 || got.Status == "done" || got.Status == "failed" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("first file never finished: %+v", got)
		}
		time.Sleep(20 * time.Millisecond)
	}
	center.SuspendAll()
	// Wait until the runner is parked between files, then abandon
	// this center exactly like a program exit would.
	for {
		got, _ := center.Get(task.ID)
		if got.Running == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("runner never parked: %+v", got)
		}
		time.Sleep(20 * time.Millisecond)
	}
	before, _ := center.Get(task.ID)
	doneBefore := before.Done
	mtimes := map[string]time.Time{}
	for _, item := range before.Items {
		if item.Status == "done" {
			info, err := os.Stat(item.OutputPath)
			if err != nil {
				t.Fatal(err)
			}
			mtimes[item.OutputPath] = info.ModTime()
		}
	}
	t.Logf("interrupted: status=%s done=%d/%d", before.Status, doneBefore, len(samples))

	center2, err := NewTaskCenter(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	recovered, ok := center2.Get(task.ID)
	if !ok {
		t.Fatal("task lost after restart")
	}
	t.Logf("recovered: status=%s done=%d pending=%d message=%s",
		recovered.Status, recovered.Done, recovered.Pending, recovered.Message)
	if recovered.Status != "done" {
		if err := center2.Control(task.ID, "resume"); err != nil {
			t.Fatal(err)
		}
	}
	done := func() BatchTask {
		deadline := time.Now().Add(5 * time.Minute)
		for {
			got, _ := center2.Get(task.ID)
			if got.Status == "done" || got.Status == "failed" {
				return got
			}
			if time.Now().After(deadline) {
				t.Fatalf("resumed task stuck: %+v", got)
			}
			time.Sleep(50 * time.Millisecond)
		}
	}()
	if done.Status != "done" || done.Done != len(samples) {
		t.Fatalf("resumed task=%+v", done)
	}
	for path, mtime := range mtimes {
		info, err := os.Stat(path)
		if err != nil || !info.ModTime().Equal(mtime) {
			t.Fatalf("finished product was redone: %s", path)
		}
	}
	t.Logf("resumed and finished: %s", done.Message)

	// (2) Folder watching converts once, never twice.
	watchSrc := filepath.Join(out, "watch-src")
	watchOut := filepath.Join(out, "watch-out")
	os.MkdirAll(watchSrc, 0700)
	watch, err := NewWatchService(dataDir, center2)
	if err != nil {
		t.Fatal(err)
	}
	rule, err := watch.SaveRule(WatchRule{
		Name: "真实样本监控", SourceDir: watchSrc, OutputDir: watchOut,
		Spec: spec, Enabled: true, IncludeSubdirs: true,
		ScanIntervalSec: 2, StableScans: 1, MaxAttempts: 2, Disposition: "keep",
	})
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(samples[0].Path)
	if err != nil {
		t.Fatal(err)
	}
	dropped := filepath.Join(watchSrc, filepath.Base(samples[0].Path))
	if err := os.WriteFile(dropped, data, 0600); err != nil {
		t.Fatal(err)
	}
	if n, err := watch.ScanNow(rule.ID); err != nil || n != 1 {
		t.Fatalf("watch submit n=%d err=%v", n, err)
	}
	deadline = time.Now().Add(5 * time.Minute)
	for center2.AnyRunning() {
		if time.Now().After(deadline) {
			t.Fatal("watch task never finished")
		}
		time.Sleep(50 * time.Millisecond)
	}
	tasksBefore := len(center2.List())
	if n, err := watch.ScanNow(rule.ID); err != nil || n != 0 {
		t.Fatalf("watch reprocessed done file: n=%d err=%v", n, err)
	}
	if len(center2.List()) != tasksBefore {
		t.Fatal("watch created a duplicate task")
	}
	products, _ := filepath.Glob(filepath.Join(watchOut, "*.pdf"))
	if len(products) != 1 {
		t.Fatalf("watch products=%v", products)
	}
	t.Logf("watch product: %s (no duplicate on rescan)", products[0])

	// (3) Full-text index over the double-layer products.
	index, err := NewFulltextIndex(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	res, err := index.IndexDir(done.OutputDir, func(step string) { t.Log(step) })
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("index: %+v stats=%+v", res, index.Stats())
	if res.Indexed == 0 {
		t.Fatalf("nothing indexed: %+v", res)
	}
	got := index.Search(keyword, 10)
	t.Logf("search %q: total=%d", keyword, got.Total)
	for _, hit := range got.Hits {
		t.Logf("hit %s page %d: %s", hit.Name, hit.Page, hit.Snippet)
	}
	if got.Total == 0 || !strings.Contains(got.Hits[0].Snippet, keyword) {
		t.Fatalf("keyword %q not found in indexed text: %+v", keyword, got)
	}
}
