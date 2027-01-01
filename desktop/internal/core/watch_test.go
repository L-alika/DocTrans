package core

import (
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

type watchHarness struct {
	center *TaskCenter
	watch  *WatchService
	now    time.Time
	mu     sync.Mutex
	calls  map[string]int
	fail   bool
}

func newWatchHarness(t *testing.T) *watchHarness {
	t.Helper()
	center, err := NewTaskCenter(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	h := &watchHarness{center: center, now: time.Now(), calls: map[string]int{}}
	center.convertOne = func(spec BatchSpec, file File, workDir string,
		engine OcrEngine, step func(string), cancelled func() bool) (convertOutcome, error) {
		h.mu.Lock()
		h.calls[filepath.Base(file.Path)]++
		fail := h.fail
		h.mu.Unlock()
		if fail {
			return convertOutcome{}, errors.New("模拟转换失败")
		}
		return convertOutcome{data: []byte("converted:" + filepath.Base(file.Path)), pages: 1}, nil
	}
	watch, err := NewWatchService(t.TempDir(), center)
	if err != nil {
		t.Fatal(err)
	}
	watch.now = func() time.Time { return h.now }
	h.watch = watch
	return h
}

func (h *watchHarness) rule(t *testing.T, src, out string) WatchRule {
	t.Helper()
	rule, err := h.watch.SaveRule(WatchRule{
		SourceDir: src, OutputDir: out, Spec: processSpec(),
		IncludeSubdirs: true, Enabled: true,
		ScanIntervalSec: 10, StableScans: 2, MaxAttempts: 2,
		Disposition: "keep",
	})
	if err != nil {
		t.Fatal(err)
	}
	return rule
}

func (h *watchHarness) advance(sec int) { h.now = h.now.Add(time.Duration(sec) * time.Second) }

func (h *watchHarness) waitIdle(t *testing.T) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for h.center.AnyRunning() {
		if time.Now().After(deadline) {
			t.Fatal("watch task did not finish")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// Debounce, fingerprint dedupe (touch vs replace), no reprocessing.
func TestWatchDebounceAndDedupe(t *testing.T) {
	h := newWatchHarness(t)
	src, out := t.TempDir(), t.TempDir()
	rule := h.rule(t, src, out)
	path := filepath.Join(src, "scan1.png")
	os.WriteFile(path, []byte("image-v1"), 0600)

	// First scan only observes; the file is not yet stable.
	if n, err := h.watch.ScanNow(rule.ID); err != nil || n != 0 {
		t.Fatalf("first scan n=%d err=%v", n, err)
	}
	// Still inside the stability window.
	h.advance(5)
	if n, _ := h.watch.ScanNow(rule.ID); n != 0 {
		t.Fatalf("unstable file submitted: %d", n)
	}
	// Stable across scans and time: submit once.
	h.advance(6)
	if n, err := h.watch.ScanNow(rule.ID); err != nil || n != 1 {
		t.Fatalf("stable scan n=%d err=%v", n, err)
	}
	h.waitIdle(t)
	if !fileExists(filepath.Join(out, "scan1.jpg")) {
		t.Fatal("watch product missing")
	}
	// Reconcile + rescan: fingerprint dedupe, no new task.
	h.advance(60)
	if n, _ := h.watch.ScanNow(rule.ID); n != 0 {
		t.Fatalf("done file resubmitted: %d", n)
	}
	if got := len(h.center.List()); got != 1 {
		t.Fatalf("tasks=%d", got)
	}
	views := h.watch.Rules()
	if views[0].Done != 1 {
		t.Fatalf("view=%+v", views[0])
	}
	// Touch (mtime changes, content same): hash dedupe, no reprocess.
	later := time.Now().Add(time.Hour)
	os.Chtimes(path, later, later)
	h.advance(60)
	if n, _ := h.watch.ScanNow(rule.ID); n != 0 {
		t.Fatalf("touched file resubmitted: %d", n)
	}
	// Replace content: new version is processed again.
	os.WriteFile(path, []byte("image-v2-longer"), 0600)
	h.advance(60)
	if n, _ := h.watch.ScanNow(rule.ID); n != 0 {
		t.Fatalf("replaced file submitted without stability: %d", n)
	}
	h.advance(11)
	if n, _ := h.watch.ScanNow(rule.ID); n != 1 {
		t.Fatalf("replaced file not resubmitted: %d", n)
	}
	h.waitIdle(t)
	h.mu.Lock()
	if h.calls["scan1.png"] != 2 {
		t.Fatalf("calls=%v", h.calls)
	}
	h.mu.Unlock()
	// The second product did not overwrite the first.
	if !fileExists(filepath.Join(out, "scan1-2.jpg")) {
		t.Fatal("second version product missing (scan1-2.jpg)")
	}
}

// Bounded retries with backoff, then manual retry.
func TestWatchBoundedRetry(t *testing.T) {
	h := newWatchHarness(t)
	h.fail = true
	src, out := t.TempDir(), t.TempDir()
	rule := h.rule(t, src, out) // MaxAttempts=2
	os.WriteFile(filepath.Join(src, "bad.png"), []byte("x"), 0600)

	h.watch.ScanNow(rule.ID)
	h.advance(11)
	if n, _ := h.watch.ScanNow(rule.ID); n != 1 {
		t.Fatalf("submit n=%d", n)
	}
	h.waitIdle(t)
	// Reconcile records failure #1 with backoff; immediate rescan
	// must not retry inside the backoff window.
	h.watch.ScanNow(rule.ID)
	h.advance(5)
	if n, _ := h.watch.ScanNow(rule.ID); n != 0 {
		t.Fatalf("retried inside backoff: %d", n)
	}
	// Past backoff (20s): stability re-confirm, then attempt #2.
	h.advance(30)
	h.watch.ScanNow(rule.ID)
	h.advance(11)
	if n, _ := h.watch.ScanNow(rule.ID); n != 1 {
		t.Fatalf("second attempt not submitted: %d", n)
	}
	h.waitIdle(t)
	h.watch.ScanNow(rule.ID) // reconcile -> failed-final
	h.mu.Lock()
	if h.calls["bad.png"] != 2 {
		t.Fatalf("attempts=%v, want exactly MaxAttempts", h.calls)
	}
	h.mu.Unlock()
	// No infinite retry.
	h.advance(3600)
	h.watch.ScanNow(rule.ID)
	h.advance(11)
	if n, _ := h.watch.ScanNow(rule.ID); n != 0 {
		t.Fatalf("failed-final resubmitted automatically: %d", n)
	}
	if views := h.watch.Rules(); views[0].Failed != 1 {
		t.Fatalf("view=%+v", views[0])
	}
	// Manual retry after fixing the cause succeeds.
	h.mu.Lock()
	h.fail = false
	h.mu.Unlock()
	if n, err := h.watch.RetryFailed(rule.ID); err != nil || n != 1 {
		t.Fatalf("retry n=%d err=%v", n, err)
	}
	h.waitIdle(t)
	h.watch.ScanNow(rule.ID)
	if views := h.watch.Rules(); views[0].Done != 1 {
		t.Fatalf("after manual retry view=%+v", views[0])
	}
	if !fileExists(filepath.Join(out, "bad.jpg")) {
		t.Fatal("product missing after manual retry")
	}
}

// Move disposition + same-name new file afterwards.
func TestWatchLegacyMoveArchivesCopy(t *testing.T) {
	h := newWatchHarness(t)
	src, out, processed := t.TempDir(), t.TempDir(), t.TempDir()
	rule, err := h.watch.SaveRule(WatchRule{
		SourceDir: src, OutputDir: out, Spec: processSpec(),
		Enabled: true, ScanIntervalSec: 10, StableScans: 1, MaxAttempts: 3,
		Disposition: "move", ProcessedDir: processed,
	})
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(src, "a.png")
	os.WriteFile(path, []byte("v1"), 0600)
	if n, _ := h.watch.ScanNow(rule.ID); n != 1 {
		t.Fatalf("submit n=%d", n)
	}
	h.waitIdle(t)
	h.watch.ScanNow(rule.ID) // reconcile + move
	if data, err := os.ReadFile(path); err != nil || string(data) != "v1" {
		t.Fatal("original must remain unchanged after archiving")
	}
	if !fileExists(filepath.Join(processed, "a.png")) {
		t.Fatal("processed file missing")
	}
	// A new file with the same name is new work.
	os.WriteFile(path, []byte("v2-new"), 0600)
	h.advance(11)
	if n, _ := h.watch.ScanNow(rule.ID); n != 1 {
		t.Fatalf("same-name new file not submitted: %d", n)
	}
	h.waitIdle(t)
}

func TestWatchRuleValidation(t *testing.T) {
	h := newWatchHarness(t)
	src := t.TempDir()
	inside := filepath.Join(src, "out")
	os.MkdirAll(inside, 0700)
	if _, err := h.watch.SaveRule(WatchRule{
		SourceDir: src, OutputDir: inside, Spec: processSpec(),
	}); err == nil {
		t.Fatal("output inside source accepted")
	}
	if _, err := h.watch.SaveRule(WatchRule{
		SourceDir: src, OutputDir: t.TempDir(),
		Spec: BatchSpec{Op: "convert", ConvertOp: "merge"},
	}); err == nil {
		t.Fatal("convert op accepted for watch")
	}
	if _, err := h.watch.SaveRule(WatchRule{
		SourceDir: filepath.Join(src, "missing"), OutputDir: t.TempDir(),
		Spec: processSpec(),
	}); err == nil {
		t.Fatal("missing source accepted")
	}
}
