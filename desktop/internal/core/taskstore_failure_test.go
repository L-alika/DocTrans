package core

import (
	"bytes"
	"errors"
	"fmt"
	"image/color"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
)

// Induce a real rename failure, including on Windows, without a disk fill,
// process-global permissions, or an injectable persistence implementation. All
// paths are inside t.TempDir. The former durable bytes remain available for restart.
func blockTaskStore(t *testing.T, c *TaskCenter) func() {
	t.Helper()
	store := filepath.Join(c.dir, c.storeFile)
	backup := store + ".test-before"
	old, err := os.ReadFile(store)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(store, backup); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(store, 0700); err != nil {
		t.Fatal(err)
	}
	restored := false
	restore := func() {
		t.Helper()
		if restored {
			return
		}
		if err := os.Remove(store); err != nil {
			t.Fatal(err)
		}
		saved, err := os.ReadFile(backup)
		if err != nil || !bytes.Equal(saved, old) {
			t.Fatalf("old durable bytes changed: %v", err)
		}
		if err := os.Rename(backup, store); err != nil {
			t.Fatal(err)
		}
		restored = true
	}
	t.Cleanup(restore)
	return restore
}

func assertTaskStoreFailure(t *testing.T, err error) {
	t.Helper()
	var link *os.LinkError
	if !errors.As(err, &link) || link.Op != "rename" {
		t.Fatalf("expected an actual rename failure: %v", err)
	}
	if !strings.Contains(err.Error(), "本次操作未生效") {
		t.Errorf("storage failure did not tell the user the action was rejected: %v", err)
	}
}

func assertTaskStoreSame(t *testing.T, c *TaskCenter, before BatchTask) {
	t.Helper()
	got, exists := c.Get(before.ID)
	if !exists || !reflect.DeepEqual(got, before) {
		t.Errorf("failed save changed task state: exists=%v status=%s/%s item=%+v expected=%+v", exists, got.Status, before.Status, got.Items, before.Items)
	}
}

func waitTaskStoreIdle(t *testing.T, c *TaskCenter, id string, status string) BatchTask {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		got, ok := c.Get(id)
		if ok && got.Status == status && got.WorkerActive != nil && !*got.WorkerActive {
			return got
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("worker did not release ownership with status " + status)
	return BatchTask{}
}

func TestTaskStoreFailureCreateDoesNotPruneOrLeaveGhost(t *testing.T) {
	c, err := NewTaskCenter(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	src, out := t.TempDir(), t.TempDir()
	files := dummyFiles(t, src, "original.png")
	oldProduct := filepath.Join(out, "already-delivered.jpg")
	if err := os.WriteFile(oldProduct, []byte("prior product"), 0600); err != nil {
		t.Fatal(err)
	}
	// The old finished records are deliberately at the normal retention cap.
	// A failed create must not evict one; a later successful create may evict exactly one.
	c.mu.Lock()
	for i := 0; i < maxKeptTasks; i++ {
		id := fmt.Sprintf("old-%d", i)
		c.tasks = append(c.tasks, &BatchTask{ID: id, Status: "done", OutputDir: out, Items: []BatchItem{{Path: files[0].Path, Status: "done", OutputPath: oldProduct}}})
		c.controls[id] = &batchControl{onlyIndex: -1}
	}
	c.seq = maxKeptTasks
	err = c.persistLocked()
	c.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	before := c.List()
	restore := blockTaskStore(t, c)
	_, err = c.Create("never-created", processSpec(), files, out, true, "manual")
	assertTaskStoreFailure(t, err)
	if got := c.List(); !reflect.DeepEqual(got, before) {
		t.Errorf("failed Create changed list; old-first=%v new-first=%v", before[len(before)-1].ID, got[len(got)-1].ID)
	}
	if c.seq != maxKeptTasks || len(c.controls) != maxKeptTasks {
		t.Errorf("failed Create consumed sequence/owner: seq=%d controls=%d", c.seq, len(c.controls))
	}
	restore()
	reopened, err := NewTaskCenter(c.dir)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(reopened.List(), before) {
		t.Error("restart lost prior history")
	}
	created, err := c.Create("explicit new task", processSpec(), files, out, true, "manual")
	if err != nil {
		t.Fatal(err)
	}
	reopened, err = NewTaskCenter(c.dir)
	if err != nil {
		t.Fatal(err)
	}
	reopenedList := reopened.List()
	if len(reopenedList) != maxKeptTasks {
		t.Errorf("after successful write len=%d", len(reopenedList))
	}
	if _, ok := reopened.Get("old-1"); !ok {
		t.Error("failed Create evicted extra historical record")
	}
	for _, task := range reopenedList {
		if task.Name == "never-created" {
			t.Error("failed Create persisted ghost")
		}
	}
	if _, ok := reopened.Get(created.ID); !ok {
		t.Error("accepted task missing after restart")
	}
	for p, want := range map[string]string{files[0].Path: "data-original.png", oldProduct: "prior product"} {
		b, err := os.ReadFile(p)
		if err != nil || string(b) != want {
			t.Errorf("source or old output changed: %v", err)
		}
	}
}

func TestTaskStoreFailureDeleteKeepsRecordUntilAccepted(t *testing.T) {
	c, err := NewTaskCenter(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	src := writePNG(t, t.TempDir(), "原始图像.png", 80, 60, func(x, y int) color.NRGBA {
		return color.NRGBA{uint8(x), uint8(y), 20, 255}
	})
	files := []File{src}
	original := mustReadScan(t, src.Path)
	task, err := c.Create("keep delivered record until saved", processSpec(), files, t.TempDir(), false, "manual")
	if err != nil {
		t.Fatal(err)
	}
	if err = c.Start(task.ID); err != nil {
		t.Fatal(err)
	}
	task = waitTaskStoreIdle(t, c, task.ID, "done")
	product := task.Items[0].OutputPath
	produced := mustReadScan(t, product)
	// These are actual PNG -> JPEG conversion bytes; compare independent
	// decoding and the existing delivery review before exercising delete.
	if img := decodeFile(t, product); img.Bounds().Dx() != 80 || img.Bounds().Dy() != 60 {
		t.Fatal("wrong actual product dimensions")
	}
	review := deliveryTestReview(t, c, task.ID)
	if review.Matching != 1 {
		t.Fatal("product did not verify")
	}
	reports := t.TempDir()
	first := deliveryTestExport(t, c, task.ID, review, reports, false)
	firstCSV := mustReadScan(t, first.Path)

	restore := blockTaskStore(t, c)
	assertTaskStoreFailure(t, c.Control(task.ID, "delete"))
	assertTaskStoreSame(t, c, task)
	// A failed record deletion must not invalidate an otherwise unchanged
	// delivery review. The export is a separate read-only task operation.
	current, err := c.ReviewBatchDelivery(task.ID, nil)
	if err != nil || current.Version != review.Version {
		t.Errorf("failed deletion invalidated delivery review: %v", err)
	}
	restore()
	// Unrelated successful writes must not turn the earlier failure into deletion.
	for _, name := range []string{"second", "third"} {
		if _, err := c.Create(name, processSpec(), files, t.TempDir(), false, "manual"); err != nil {
			t.Fatal(err)
		}
	}
	reopened, err := NewTaskCenter(c.dir)
	if err != nil {
		t.Fatal(err)
	}
	assertTaskStoreSame(t, reopened, task)
	second, err := reopened.ExportBatchDelivery(task.ID, review.Version, reports, false, nil)
	if err != nil || second.Path == first.Path {
		t.Errorf("could not separately export reviewed delivery after failed deletion: %v", err)
	}
	if err := c.Control(task.ID, "delete"); err != nil {
		t.Errorf("retry delete: %v", err)
	}
	reopened, err = NewTaskCenter(c.dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := reopened.Get(task.ID); ok {
		t.Error("accepted deletion was not durable")
	}
	thirdFolder := t.TempDir()
	if _, err := reopened.ExportBatchDelivery(task.ID, review.Version, thirdFolder, false, nil); err == nil {
		t.Error("deleted task incorrectly exported")
	}
	deliveryTestEmpty(t, thirdFolder)
	for p, want := range map[string][]byte{src.Path: original, product: produced, first.Path: firstCSV} {
		if got := mustReadScan(t, p); !bytes.Equal(got, want) {
			t.Errorf("deleting history modified original, delivered product or older report: %s", filepath.Base(p))
		}
	}
	if second.Path != "" {
		rows := deliveryTestReadCSV(t, second.Path)
		if len(rows) != 3 {
			t.Errorf("expected header, source and product: %d rows", len(rows))
		}
	}
}

func TestTaskStoreFailureExplicitRetriesKeepFailedItem(t *testing.T) {
	for _, action := range []string{"resume", "retry", "retryItem"} {
		t.Run(action, func(t *testing.T) {
			c, err := NewTaskCenter(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			files := dummyFiles(t, t.TempDir(), "already-completed.png", "original.png")
			attempts := map[string]int{}
			c.convertOne = func(_ BatchSpec, file File, _ string, _ OcrEngine, _ func(string), _ func() bool) (convertOutcome, error) {
				attempts[file.Path]++
				if file.Path == files[0].Path {
					return convertOutcome{data: []byte("previously published"), pages: 1}, nil
				}
				if attempts[file.Path] == 1 {
					return convertOutcome{}, fmt.Errorf("synthetic processing failure")
				}
				return convertOutcome{data: []byte("retry output"), pages: 1}, nil
			}
			task, err := c.Create("retry after storage return", processSpec(), files, t.TempDir(), false, "manual")
			if err != nil {
				t.Fatal(err)
			}
			if err := c.Start(task.ID); err != nil {
				t.Fatal(err)
			}
			failed := waitTaskStoreIdle(t, c, task.ID, "failed")
			if failed.Done != 1 || failed.Failed != 1 {
				t.Fatal("expected a completed file and a failed file")
			}
			previousProduct := failed.Items[0]
			originalProductBytes := mustReadScan(t, previousProduct.OutputPath)
			restore := blockTaskStore(t, c)
			perform := func() error {
				if action == "retryItem" {
					return c.RetryItem(task.ID, 1)
				}
				return c.Control(task.ID, action)
			}
			assertTaskStoreFailure(t, perform())
			assertTaskStoreSame(t, c, failed)
			restore()
			normal, err := NewTaskCenter(c.dir)
			if err != nil {
				t.Fatal(err)
			}
			assertTaskStoreSame(t, normal, failed)
			if err := perform(); err != nil {
				t.Fatal(err)
			}
			done := waitTaskStoreIdle(t, c, task.ID, "done")
			if done.Done != 2 || done.Items[1].Attempts != 2 || attempts[files[0].Path] != 1 || attempts[files[1].Path] != 2 {
				t.Errorf("unexpected repeat work: %v", attempts)
			}
			if !reflect.DeepEqual(done.Items[0], previousProduct) || !bytes.Equal(mustReadScan(t, previousProduct.OutputPath), originalProductBytes) {
				t.Error("retry altered already published output or its history")
			}
			b, err := os.ReadFile(done.Items[1].OutputPath)
			if err != nil || string(b) != "retry output" {
				t.Fatal("missing result", err)
			}
			normal, err = NewTaskCenter(c.dir)
			if err != nil {
				t.Fatal(err)
			}
			assertTaskStoreSame(t, normal, done)
			for _, f := range files {
				source, err := os.ReadFile(f.Path)
				if err != nil || string(source) != "data-"+filepath.Base(f.Path) {
					t.Fatal("source changed", err)
				}
			}
		})
	}
}

func TestTaskStoreFailureWorkerControlKeepsPriorState(t *testing.T) {
	for _, action := range []string{"pause", "cancel", "resume"} {
		t.Run(action, func(t *testing.T) {
			c, err := NewTaskCenter(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			files := dummyFiles(t, t.TempDir(), "original.png")
			entered, release := make(chan struct{}), make(chan struct{})
			var once sync.Once
			unblock := func() { once.Do(func() { close(release) }) }
			defer func() { unblock(); c.Close() }()
			c.convertOne = func(_ BatchSpec, _ File, _ string, _ OcrEngine, _ func(string), _ func() bool) (convertOutcome, error) {
				close(entered)
				<-release
				return convertOutcome{data: []byte("actual worker output"), pages: 1}, nil
			}
			task, err := c.Create("active worker", processSpec(), files, t.TempDir(), false, "manual")
			if err != nil {
				t.Fatal(err)
			}
			if err := c.Start(task.ID); err != nil {
				t.Fatal(err)
			}
			select {
			case <-entered:
			case <-time.After(10 * time.Second):
				t.Fatal("worker never entered")
			}
			if action == "resume" {
				if err := c.Control(task.ID, "pause"); err != nil {
					t.Fatal(err)
				}
			}
			before, _ := c.Get(task.ID)
			priorPaused, priorCancelled := c.flags(task.ID)
			restore := blockTaskStore(t, c)
			assertTaskStoreFailure(t, c.Control(task.ID, action))
			assertTaskStoreSame(t, c, before)
			paused, cancelled := c.flags(task.ID)
			if paused != priorPaused || cancelled != priorCancelled {
				t.Errorf("failed persisted control changed active flags: %v/%v expected %v/%v", paused, cancelled, priorPaused, priorCancelled)
			}
			restore()
			if err := c.Control(task.ID, action); err != nil {
				t.Fatal(err)
			}
			if action == "pause" {
				if err := c.Control(task.ID, "resume"); err != nil {
					t.Fatal(err)
				}
			}
			unblock()
			if action == "cancel" {
				got := waitTaskStoreIdle(t, c, task.ID, "cancelled")
				if got.Done != 0 || got.Pending != 1 {
					t.Errorf("cancel published an output: %+v", got)
				}
			} else {
				got := waitTaskStoreIdle(t, c, task.ID, "done")
				b, err := os.ReadFile(got.Items[0].OutputPath)
				if err != nil || string(b) != "actual worker output" {
					t.Fatal("real worker completion lost", err)
				}
			}
			source, err := os.ReadFile(files[0].Path)
			if err != nil || string(source) != "data-original.png" {
				t.Fatal("source changed", err)
			}
		})
	}
}
