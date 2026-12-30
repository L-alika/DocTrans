package core

import (
	"errors"
	"image/color"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func waitTask(t *testing.T, c *TaskCenter, id string, statuses ...string) BatchTask {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		task, ok := c.Get(id)
		if !ok {
			t.Fatalf("task %s disappeared", id)
		}
		for _, s := range statuses {
			if task.Status == s {
				return task
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("task %s stuck at %s (%s), want %v", id, task.Status, task.Message, statuses)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func dummyFiles(t *testing.T, dir string, names ...string) []File {
	t.Helper()
	var files []File
	for _, name := range names {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("data-"+name), 0600); err != nil {
			t.Fatal(err)
		}
		info, _ := os.Stat(path)
		files = append(files, File{Path: path, Kind: "图片", Size: info.Size()})
	}
	return files
}

func processSpec() BatchSpec {
	return BatchSpec{Op: "process", Image: ImageOptions{Format: "jpeg", Quality: 90}}
}

// Persistence + interrupted recovery + resume skipping done files.
func TestTaskCenterRecoverySkipsDone(t *testing.T) {
	dataDir := t.TempDir()
	srcDir := t.TempDir()
	outParent := t.TempDir()
	files := dummyFiles(t, srcDir, "a.png", "b.png", "c.png")

	center, err := NewTaskCenter(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	task, err := center.Create("批处理", processSpec(), files, outParent, false, "manual")
	if err != nil {
		t.Fatal(err)
	}
	// Simulate a crash mid-batch: a done with product on disk,
	// b in flight, c pending, task running.
	center.mu.Lock()
	live := center.findLocked(task.ID)
	live.Status = "running"
	live.Items[0].Status = "done"
	live.Items[0].OutputPath = filepath.Join(live.OutputDir, live.Items[0].OutputName)
	os.WriteFile(live.Items[0].OutputPath, []byte("done-a"), 0600)
	live.Items[1].Status = "running"
	center.persistLocked()
	center.mu.Unlock()

	// "Restart": a fresh center over the same data directory.
	center2, err := NewTaskCenter(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	recovered, ok := center2.Get(task.ID)
	if !ok || recovered.Status != "paused" {
		t.Fatalf("recovered=%+v ok=%v", recovered, ok)
	}
	if recovered.Items[0].Status != "done" ||
		recovered.Items[1].Status != "pending" ||
		recovered.Items[2].Status != "pending" {
		t.Fatalf("items=%+v", recovered.Items)
	}
	var mu sync.Mutex
	called := map[string]int{}
	center2.convertOne = func(spec BatchSpec, file File, workDir string,
		engine OcrEngine, step func(string), cancelled func() bool) (convertOutcome, error) {
		mu.Lock()
		called[filepath.Base(file.Path)]++
		mu.Unlock()
		return convertOutcome{data: []byte("out"), pages: 1}, nil
	}
	if err := center2.Control(task.ID, "resume"); err != nil {
		t.Fatal(err)
	}
	done := waitTask(t, center2, task.ID, "done")
	if done.Done != 3 {
		t.Fatalf("done=%+v", done)
	}
	mu.Lock()
	defer mu.Unlock()
	if called["a.png"] != 0 || called["b.png"] != 1 || called["c.png"] != 1 {
		t.Fatalf("resume must skip done files, called=%v", called)
	}
	// Product of a was not overwritten.
	data, _ := os.ReadFile(done.Items[0].OutputPath)
	if string(data) != "done-a" {
		t.Fatalf("done product overwritten: %s", data)
	}
	// And the final state persisted for the next restart.
	center3, err := NewTaskCenter(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := center3.Get(task.ID); got.Status != "done" || got.Done != 3 {
		t.Fatalf("persisted=%+v", got)
	}
}

func TestTaskCenterPauseCancelResume(t *testing.T) {
	center, err := NewTaskCenter(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	files := dummyFiles(t, t.TempDir(), "a.png", "b.png")
	started := make(chan string, 4)
	release := make(chan struct{})
	var mu sync.Mutex
	calls := 0
	center.convertOne = func(spec BatchSpec, file File, workDir string,
		engine OcrEngine, step func(string), cancelled func() bool) (convertOutcome, error) {
		mu.Lock()
		calls++
		n := calls
		mu.Unlock()
		started <- filepath.Base(file.Path)
		if n == 1 {
			<-release // first file blocks until the test lets go
		}
		return convertOutcome{data: []byte("out"), pages: 1}, nil
	}
	task, err := center.Create("", processSpec(), files, t.TempDir(), false, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := center.Start(task.ID); err != nil {
		t.Fatal(err)
	}
	if name := <-started; name != "a.png" {
		t.Fatalf("started %s", name)
	}
	if err := center.Control(task.ID, "pause"); err != nil {
		t.Fatal(err)
	}
	close(release)
	// a finishes, then the runner must stop before b.
	deadline := time.Now().Add(5 * time.Second)
	for {
		got, _ := center.Get(task.ID)
		if got.Items[0].Status == "done" && got.Status == "paused" {
			if got.Items[1].Status != "pending" {
				t.Fatalf("b should stay pending while paused: %+v", got.Items[1])
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("pause not honored: %+v", got)
		}
		time.Sleep(5 * time.Millisecond)
	}
	select {
	case name := <-started:
		t.Fatalf("b started while paused: %s", name)
	case <-time.After(150 * time.Millisecond):
	}
	if err := center.Control(task.ID, "resume"); err != nil {
		t.Fatal(err)
	}
	waitTask(t, center, task.ID, "done")

	// Cancel: in-flight file returns an error after cancel; it must
	// go back to pending (not failed) and the task can continue.
	center2, err := NewTaskCenter(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	block := make(chan struct{})
	entered := make(chan struct{}, 1)
	var once sync.Once
	center2.convertOne = func(spec BatchSpec, file File, workDir string,
		engine OcrEngine, step func(string), cancelled func() bool) (convertOutcome, error) {
		blocked := false
		once.Do(func() { blocked = true })
		if blocked {
			entered <- struct{}{}
			<-block
			return convertOutcome{}, errors.New("interrupted")
		}
		return convertOutcome{data: []byte("out"), pages: 1}, nil
	}
	task2, err := center2.Create("", processSpec(), files, t.TempDir(), false, "")
	if err != nil {
		t.Fatal(err)
	}
	center2.Start(task2.ID)
	<-entered
	if err := center2.Control(task2.ID, "cancel"); err != nil {
		t.Fatal(err)
	}
	close(block)
	waitTask(t, center2, task2.ID, "cancelled")
	// Wait for the runner to actually stop before resuming.
	deadline = time.Now().Add(5 * time.Second)
	for center2.AnyRunning() {
		if time.Now().After(deadline) {
			t.Fatal("runner did not stop after cancel")
		}
		time.Sleep(5 * time.Millisecond)
	}
	cancelled, _ := center2.Get(task2.ID)
	if cancelled.Items[0].Status != "pending" || cancelled.Failed != 0 {
		t.Fatalf("cancelled items=%+v", cancelled.Items)
	}
	if err := center2.Control(task2.ID, "resume"); err != nil {
		t.Fatal(err)
	}
	waitTask(t, center2, task2.ID, "done")
}

func TestTaskCenterFailureRetryItemAndBatch(t *testing.T) {
	center, err := NewTaskCenter(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	files := dummyFiles(t, t.TempDir(), "a.png", "b.png")
	var mu sync.Mutex
	attempts := map[string]int{}
	center.convertOne = func(spec BatchSpec, file File, workDir string,
		engine OcrEngine, step func(string), cancelled func() bool) (convertOutcome, error) {
		mu.Lock()
		attempts[filepath.Base(file.Path)]++
		n := attempts[filepath.Base(file.Path)]
		mu.Unlock()
		if filepath.Base(file.Path) == "b.png" && n == 1 {
			return convertOutcome{}, errors.New("模拟失败")
		}
		return convertOutcome{data: []byte("out"), pages: 1}, nil
	}
	task, err := center.Create("", processSpec(), files, t.TempDir(), false, "")
	if err != nil {
		t.Fatal(err)
	}
	center.Start(task.ID)
	failed := waitTask(t, center, task.ID, "failed")
	if failed.Done != 1 || failed.Failed != 1 ||
		!strings.Contains(failed.Items[1].Error, "模拟失败") {
		t.Fatalf("failed=%+v", failed)
	}
	// Single-file retry: a must not run again.
	if err := center.RetryItem(task.ID, 1); err != nil {
		t.Fatal(err)
	}
	waitTask(t, center, task.ID, "done")
	mu.Lock()
	if attempts["a.png"] != 1 || attempts["b.png"] != 2 {
		t.Fatalf("attempts=%v", attempts)
	}
	mu.Unlock()
	// Deleting a product and continuing redoes just that file.
	got, _ := center.Get(task.ID)
	os.Remove(got.Items[0].OutputPath)
	if err := center.Control(task.ID, "resume"); err != nil {
		t.Fatal(err)
	}
	waitTask(t, center, task.ID, "done")
	mu.Lock()
	if attempts["a.png"] != 2 {
		t.Fatalf("deleted product not redone: %v", attempts)
	}
	mu.Unlock()

	// Whole-batch retry.
	center2, _ := NewTaskCenter(t.TempDir())
	failAll := true
	center2.convertOne = func(spec BatchSpec, file File, workDir string,
		engine OcrEngine, step func(string), cancelled func() bool) (convertOutcome, error) {
		if failAll {
			return convertOutcome{}, errors.New("全失败")
		}
		return convertOutcome{data: []byte("out"), pages: 1}, nil
	}
	task2, _ := center2.Create("", processSpec(), files, t.TempDir(), false, "")
	center2.Start(task2.ID)
	waitTask(t, center2, task2.ID, "failed")
	failAll = false
	if err := center2.Control(task2.ID, "retry"); err != nil {
		t.Fatal(err)
	}
	waitTask(t, center2, task2.ID, "done")
	// Delete removes the record, keeps products.
	got2, _ := center2.Get(task2.ID)
	if err := center2.Control(task2.ID, "delete"); err != nil {
		t.Fatal(err)
	}
	if _, ok := center2.Get(task2.ID); ok {
		t.Fatal("deleted task still listed")
	}
	if !fileExists(got2.Items[0].OutputPath) {
		t.Fatal("delete removed products")
	}
}

func TestTaskCenterMissingEnginePauses(t *testing.T) {
	center, _ := NewTaskCenter(t.TempDir())
	center.engineFactory = func() (OcrEngine, error) {
		return nil, errors.New("OCR 组件缺失")
	}
	files := dummyFiles(t, t.TempDir(), "a.png")
	spec := BatchSpec{Op: "ocr", Ocr: OcrOptions{DPI: 300}}
	task, err := center.Create("", spec, files, t.TempDir(), false, "")
	if err != nil {
		t.Fatal(err)
	}
	center.Start(task.ID)
	paused := waitTask(t, center, task.ID, "paused")
	if !strings.Contains(paused.Message, "OCR 组件缺失") || paused.Failed != 0 {
		t.Fatalf("paused=%+v", paused)
	}
	// Component installed: continue succeeds.
	center.engineFactory = func() (OcrEngine, error) { return &fakeEngine{}, nil }
	center.convertOne = func(spec BatchSpec, file File, workDir string,
		engine OcrEngine, step func(string), cancelled func() bool) (convertOutcome, error) {
		return convertOutcome{data: []byte("%PDF-fake"), pages: 1}, nil
	}
	if err := center.Control(task.ID, "resume"); err != nil {
		t.Fatal(err)
	}
	waitTask(t, center, task.ID, "done")
}

// Real converters through the task engine: image processing with
// duplicate basenames, and a whole-batch images-to-PDF convert.
func TestTaskCenterRealProcessAndConvert(t *testing.T) {
	center, _ := NewTaskCenter(t.TempDir())
	src := t.TempDir()
	a := writePNG(t, src, "scan.png", 40, 30, func(x, y int) color.NRGBA {
		return color.NRGBA{200, 30, 30, 255}
	})
	sub := filepath.Join(src, "sub")
	os.MkdirAll(sub, 0700)
	b := writePNG(t, sub, "scan.png", 40, 30, func(x, y int) color.NRGBA {
		return color.NRGBA{30, 30, 200, 255}
	})
	task, err := center.Create("", processSpec(), []File{a, b}, t.TempDir(), false, "")
	if err != nil {
		t.Fatal(err)
	}
	center.Start(task.ID)
	done := waitTask(t, center, task.ID, "done")
	names := map[string]bool{}
	for _, item := range done.Items {
		if !fileExists(item.OutputPath) {
			t.Fatalf("missing product %s", item.OutputPath)
		}
		names[item.OutputName] = true
	}
	if !names["scan.jpg"] || !names["scan-2.jpg"] {
		t.Fatalf("output names=%v", names)
	}

	conv, err := center.Create("", BatchSpec{Op: "convert", ConvertOp: "images"},
		[]File{a, b}, t.TempDir(), false, "")
	if err != nil {
		t.Fatal(err)
	}
	center.Start(conv.ID)
	convDone := waitTask(t, center, conv.ID, "done")
	matches, _ := filepath.Glob(filepath.Join(convDone.Items[0].OutputPath, "*.pdf"))
	if len(matches) != 1 {
		t.Fatalf("convert products=%v task=%+v", matches, convDone)
	}
}
