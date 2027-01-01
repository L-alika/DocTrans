package core

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"image/color"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/pdfcpu/pdfcpu/pkg/api"
)

func taskCapabilityState(t *testing.T, c *TaskCenter, id string, active bool) BatchTask {
	t.Helper()
	v, ok := c.Get(id)
	if !ok || v.WorkerActive == nil || *v.WorkerActive != active || v.ActionsFrozen == nil || *v.ActionsFrozen {
		t.Fatalf("incorrect runtime Get state: %+v", v)
	}
	found := false
	for _, row := range c.List() {
		if row.ID == id {
			found = true
			if row.WorkerActive == nil || *row.WorkerActive != active || row.ActionsFrozen == nil || *row.ActionsFrozen {
				t.Fatalf("incorrect List runtime state: %+v", row)
			}
		}
	}
	if !found {
		t.Fatal("not listed")
	}
	return v
}
func taskCapabilityWait(t *testing.T, c *TaskCenter, id string, status string, active bool) BatchTask {
	t.Helper()
	deadline := time.Now().Add(8 * time.Second)
	for time.Now().Before(deadline) {
		v, ok := c.Get(id)
		if ok && v.WorkerActive != nil && *v.WorkerActive == active && v.Status == status {
			return taskCapabilityState(t, c, id, active)
		}
		time.Sleep(10 * time.Millisecond)
	}
	v, _ := c.Get(id)
	t.Fatalf("waiting for %s active=%v, got %+v", status, active, v)
	return BatchTask{}
}
func taskCapabilityImage(t *testing.T, dir, name string) File {
	return writePNG(t, dir, name, 20, 24, func(x, y int) color.NRGBA { return color.NRGBA{R: uint8(5 * x), G: uint8(7 * y), B: 100, A: 255} })
}

func TestTaskRuntimeOwnershipIsSnapshotOnly(t *testing.T) {
	data := t.TempDir()
	src := t.TempDir()
	first, second := taskCapabilityImage(t, src, "甲.png"), taskCapabilityImage(t, src, "乙.png")
	hashes := [][32]byte{sha256.Sum256(mustReadScan(t, first.Path)), sha256.Sum256(mustReadScan(t, second.Path))}
	c, e := NewTaskCenter(data)
	if e != nil {
		t.Fatal(e)
	}
	task, e := c.Create("暂停与继续", processSpec(), []File{first, second}, t.TempDir(), false, "manual")
	if e != nil {
		t.Fatal(e)
	}
	taskCapabilityState(t, c, task.ID, false)
	var once sync.Once
	c.SetHooks(nil, func(_ string) {
		once.Do(func() {
			if err := c.Control(task.ID, "pause"); err != nil {
				t.Error(err)
			}
		})
	})
	if e = c.Start(task.ID); e != nil {
		t.Fatal(e)
	}
	v := taskCapabilityWait(t, c, task.ID, "paused", true)
	if v.Done != 1 || v.Pending != 1 || v.Running != 0 {
		t.Fatalf("not parked at file boundary: %+v", v)
	}
	if b := mustReadScan(t, filepath.Join(data, "tasks.json")); bytes.Contains(b, []byte("WorkerActive")) || bytes.Contains(b, []byte("ActionsFrozen")) {
		t.Fatal("runtime ownership persisted")
	}
	// The returned pointer is a snapshot, never the controller or stored record.
	*v.WorkerActive = false
	*v.ActionsFrozen = true
	taskCapabilityState(t, c, task.ID, true)
	for _, action := range []string{"retry", "delete"} {
		if e = c.Control(task.ID, action); e == nil || !strings.Contains(e.Error(), "等待处理停止") {
			t.Fatalf("%s not refused or unclear: %v", action, e)
		}
	}
	if e = c.RetryItem(task.ID, 1); e == nil || !strings.Contains(e.Error(), "等待处理停止") {
		t.Fatalf("single retry active: %v", e)
	}
	if _, e = c.ReviewBatchDelivery(task.ID, nil); e == nil {
		t.Fatal("delivery while parked")
	}
	firstProduct := v.Items[0].OutputPath
	sha := sha256.Sum256(mustReadScan(t, firstProduct))
	st, e := os.Stat(firstProduct)
	if e != nil {
		t.Fatal(e)
	}
	// Resume the existing worker without a restart or weakening the guard.
	if e = c.Control(task.ID, "resume"); e != nil {
		t.Fatal(e)
	}
	done := taskCapabilityWait(t, c, task.ID, "done", false)
	if done.Done != 2 || done.Items[0].Attempts != 1 || done.Items[1].Attempts != 1 {
		t.Fatalf("wrong continue %+v", done)
	}
	report := deliveryTestReview(t, c, task.ID)
	if report.Matching != 2 {
		t.Fatalf("report %+v", report)
	}
	now, e := os.Stat(firstProduct)
	if e != nil || sha256.Sum256(mustReadScan(t, firstProduct)) != sha || !now.ModTime().Equal(st.ModTime()) {
		t.Fatal("completed product changed")
	}
	for i, f := range []File{first, second} {
		if sha256.Sum256(mustReadScan(t, f.Path)) != hashes[i] {
			t.Fatal("original changed")
		}
	}
	c.Close()

	// Genuine closed-center reopen of an unstarted queued task. No fake running
	// second process, no automatic conversion. Old/forged runtime field ignored.
	c, e = NewTaskCenter(data)
	if e != nil {
		t.Fatal(e)
	}
	queued, e := c.Create("等待继续", processSpec(), []File{first}, t.TempDir(), false, "manual")
	if e != nil {
		t.Fatal(e)
	}
	c.Close()
	storePath := filepath.Join(data, "tasks.json")
	var persisted map[string]any
	if e = json.Unmarshal(mustReadScan(t, storePath), &persisted); e != nil {
		t.Fatal(e)
	}
	for _, x := range persisted["Tasks"].([]any) {
		x.(map[string]any)["WorkerActive"] = true
		x.(map[string]any)["ActionsFrozen"] = true
	}
	raw, e := json.Marshal(persisted)
	if e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(storePath, raw, 0600); e != nil {
		t.Fatal(e)
	}
	c, e = NewTaskCenter(data)
	if e != nil {
		t.Fatal(e)
	}
	defer c.Close()
	v = taskCapabilityState(t, c, queued.ID, false)
	if v.Status != "queued" || v.Done != 0 || v.Items[0].Attempts != 0 {
		t.Fatalf("unstarted not queued %+v", v)
	}
	taskCapabilityState(t, c, task.ID, false)
	if raw := mustReadScan(t, storePath); bytes.Contains(raw, []byte("WorkerActive")) || bytes.Contains(raw, []byte("ActionsFrozen")) {
		t.Fatal("disk runtime field wasn't discarded")
	}
	if e = c.Control(queued.ID, "resume"); e != nil {
		t.Fatal(e)
	}
	v = taskCapabilityWait(t, c, queued.ID, "done", false)
	if v.Done != 1 || v.Items[0].Attempts != 1 {
		t.Fatalf("queued resume %+v", v)
	}
}

func taskCapabilityProductCount(t *testing.T, root string) int {
	t.Helper()
	n := 0
	err := filepath.WalkDir(root, func(_ string, d os.DirEntry, e error) error {
		if e != nil {
			return e
		}
		if d.Type().IsRegular() {
			n++
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return n
}
func corruptSameSizePDF(raw []byte) []byte {
	out := bytes.Repeat([]byte{' '}, len(raw))
	copy(out, []byte("%PDF-1.7\ncorrupt\n"))
	return out
}
func TestMultiInputPDFRetryRequiresExplicitWholeBatch(t *testing.T) {
	src, parent := t.TempDir(), t.TempDir()
	a := fixtureFile(t, src, "原件甲.pdf", compareFixturePDF(t, compareFixturePage{Box: "0 0 120 100", Content: "0 g 8 8 30 30 re f"}))
	good := compareFixturePDF(t, compareFixturePage{Box: "0 0 160 140", Content: "0 g 9 9 35 35 re f"})
	b := fixtureFile(t, src, "原件乙.pdf", corruptSameSizePDF(good))
	dataDir := t.TempDir()
	c, e := NewTaskCenter(dataDir)
	if e != nil {
		t.Fatal(e)
	}
	defer c.Close()
	task := deliveryTestRun(t, c, parent, "merge", a, b)
	if task.Status != "failed" || task.Failed != 2 || len(task.Products) != 0 {
		t.Fatalf("unexpected first %+v", task)
	}
	rawBefore := sha256.Sum256(mustReadScan(t, a.Path))
	badBefore := sha256.Sum256(mustReadScan(t, b.Path))
	if e = c.RetryItem(task.ID, 1); e == nil || !strings.Contains(e.Error(), "重试整批") {
		t.Fatalf("single retry allowed %v", e)
	}
	task = taskCapabilityState(t, c, task.ID, false)
	if task.Items[0].Attempts != 1 || task.Items[1].Attempts != 1 || sha256.Sum256(mustReadScan(t, b.Path)) != badBefore {
		t.Fatal("rejected retry mutated files or attempts")
	}
	// User repairs the *synthetic* damaged second file, then explicitly retries
	// the whole batch. Output order is checked via real page dimensions.
	if e = os.WriteFile(b.Path, good, 0600); e != nil {
		t.Fatal(e)
	}
	repairedSHA := sha256.Sum256(good)
	if e = c.Control(task.ID, "retry"); e != nil {
		t.Fatal(e)
	}
	task = taskCapabilityWait(t, c, task.ID, "done", false)
	if task.Done != 2 || len(task.Products) != 1 || task.Products[0].Pages != 2 || task.Items[0].Attempts != 2 || task.Items[1].Attempts != 2 {
		t.Fatalf("bad whole batch %+v", task)
	}
	dims, e := api.PageDimsFile(task.Products[0].Path)
	if e != nil || len(dims) != 2 || dims[0].Width != 120 || dims[0].Height != 100 || dims[1].Width != 160 || dims[1].Height != 140 {
		t.Fatalf("incorrect actual page order: %+v %v", dims, e)
	}
	prod := sha256.Sum256(mustReadScan(t, task.Products[0].Path))
	st, e := os.Stat(task.Products[0].Path)
	if e != nil {
		t.Fatal(e)
	}
	if n := taskCapabilityProductCount(t, task.OutputDir); n != 1 {
		t.Fatalf("unexpected product count %d", n)
	}
	manifestPath := filepath.Join(dataDir, "tasks.json")
	manifestSHA := sha256.Sum256(mustReadScan(t, manifestPath))
	if e = c.Control(task.ID, "retry"); e == nil || !strings.Contains(e.Error(), "新建任务") {
		t.Fatalf("duplicate complete retry accepted or unclear: %v", e)
	}
	if e = c.Control(task.ID, "resume"); e == nil {
		t.Fatal("duplicate completed continue accepted")
	}
	if sha256.Sum256(mustReadScan(t, manifestPath)) != manifestSHA {
		t.Fatal("rejected duplicate mutated task record")
	}
	if e = c.RetryItem(task.ID, 1); e == nil {
		t.Fatal("single retry completed batch accepted")
	}
	now, e := os.Stat(task.Products[0].Path)
	if e != nil || sha256.Sum256(mustReadScan(t, task.Products[0].Path)) != prod || !now.ModTime().Equal(st.ModTime()) || sha256.Sum256(mustReadScan(t, a.Path)) != rawBefore || sha256.Sum256(mustReadScan(t, b.Path)) != repairedSHA {
		t.Fatal("original or published product changed")
	}

	if n := taskCapabilityProductCount(t, task.OutputDir); n != 1 {
		t.Fatalf("duplicate generated more products %d", n)
	}
	// Even if a shared product subsequently goes missing, a delayed retry
	// must not regenerate it. Delivery honestly records the loss instead.
	if e = os.Remove(task.Products[0].Path); e != nil {
		t.Fatal(e)
	}
	if e = c.Control(task.ID, "retry"); e == nil {
		t.Fatal("missing whole product triggered regeneration")
	}
	r := deliveryTestReview(t, c, task.ID)
	if r.Missing != 1 || r.Products != 1 {
		t.Fatalf("missing product not reported %+v", r)
	}
	if n := taskCapabilityProductCount(t, task.OutputDir); n != 0 {
		t.Fatalf("missing product unexpectedly regenerated %d", n)
	}
	if sha256.Sum256(mustReadScan(t, manifestPath)) != manifestSHA {
		t.Fatal("read-only delivery changed record")
	}
	// Single-input split remains genuinely one original and can still be retried.
	badSingle := fixtureFile(t, src, "单文件.pdf", corruptSameSizePDF(good))
	single := deliveryTestRun(t, c, parent, "split", badSingle)
	if single.Status != "failed" {
		t.Fatal("single not failed")
	}
	// A size change still needs an explicit rescan/new task; do not
	// weaken the existing input snapshot guard to allow a misleading retry.
	if e = os.WriteFile(badSingle.Path, append(append([]byte(nil), good...), '\n'), 0600); e != nil {
		t.Fatal(e)
	}
	if e = c.RetryItem(single.ID, 0); e != nil {
		t.Fatal(e)
	}
	single = taskCapabilityWait(t, c, single.ID, "failed", false)
	if single.Items[0].Attempts != 2 || !strings.Contains(single.Items[0].Error, "请重新扫描") || len(single.Products) != 0 {
		t.Fatalf("changed source was not refused %+v", single)
	}
	if e = os.WriteFile(badSingle.Path, good, 0600); e != nil {
		t.Fatal(e)
	}
	if e = c.RetryItem(single.ID, 0); e != nil {
		t.Fatalf("valid single-input retry rejected: %v", e)
	}
	single = taskCapabilityWait(t, c, single.ID, "done", false)
	if single.Done != 1 || len(single.Products) != 1 || single.Items[0].Attempts != 3 {
		t.Fatalf("single retry %+v", single)
	}
	if e = c.RetryItem(single.ID, 0); e == nil || !strings.Contains(e.Error(), "新建任务") {
		t.Fatalf("completed one-file split repeated: %v", e)
	}
	if e = c.Control(single.ID, "retry"); e == nil {
		t.Fatal("completed one-file split repeated via batch retry")
	}
	if n := taskCapabilityProductCount(t, single.OutputDir); n != 1 {
		t.Fatalf("split product count %d", n)
	}
}

// An indivisible PDF operation may finish after cancellation was requested.
// The completed product remains recorded; "cancelled" is not permission to
// regenerate a completed whole batch.
func TestCancelledCompleteWholeTaskCannotBeRegenerated(t *testing.T) {
	src, data := t.TempDir(), t.TempDir()
	a, b := deliveryTestPDF(t, src, "甲.pdf", 1), deliveryTestPDF(t, src, "乙.pdf", 1)
	originalA, originalB := sha256.Sum256(mustReadScan(t, a.Path)), sha256.Sum256(mustReadScan(t, b.Path))
	c, e := NewTaskCenter(data)
	if e != nil {
		t.Fatal(e)
	}
	defer c.Close()
	task, e := c.Create("", BatchSpec{Op: "convert", ConvertOp: "merge"}, []File{a, b}, t.TempDir(), false, "manual")
	if e != nil {
		t.Fatal(e)
	}
	var once sync.Once
	c.SetHooks(func(v BatchTask) {
		if v.ID == task.ID && v.Status == "running" && strings.HasPrefix(v.Message, "正在生成 PDF") {
			once.Do(func() {
				if err := c.Control(v.ID, "cancel"); err != nil {
					t.Error(err)
				}
			})
		}
	}, nil)
	if e = c.Start(task.ID); e != nil {
		t.Fatal(e)
	}
	done := taskCapabilityWait(t, c, task.ID, "cancelled", false)
	if done.Done != 2 || done.Pending != 0 || done.Failed != 0 || len(done.Products) != 1 {
		t.Fatalf("whole cancellation boundary %+v", done)
	}
	product := done.Products[0].Path
	productSHA := sha256.Sum256(mustReadScan(t, product))
	store := filepath.Join(data, "tasks.json")
	storeSHA := sha256.Sum256(mustReadScan(t, store))
	for _, action := range []string{"resume", "retry"} {
		if e = c.Control(task.ID, action); e == nil || !strings.Contains(e.Error(), "新建任务") {
			t.Fatalf("%s after completed cancellation: %v", action, e)
		}
	}
	if n := taskCapabilityProductCount(t, done.OutputDir); n != 1 {
		t.Fatalf("duplicate cancelled whole product count %d", n)
	}
	if sha256.Sum256(mustReadScan(t, product)) != productSHA || sha256.Sum256(mustReadScan(t, store)) != storeSHA || sha256.Sum256(mustReadScan(t, a.Path)) != originalA || sha256.Sum256(mustReadScan(t, b.Path)) != originalB {
		t.Fatal("rejected retry changed record or file")
	}
	if r := deliveryTestReview(t, c, task.ID); r.Matching != 1 || r.Products != 1 {
		t.Fatalf("incomplete delivery review %+v", r)
	}
}

// An accepted close can still be draining an index flush after its worker
// stops. The action freeze must be independent of worker state, including
// a completely empty queue. No watcher is started by this fixture.
func TestTaskCapabilitiesRespectExitFreeze(t *testing.T) {
	data, src, out := t.TempDir(), t.TempDir(), t.TempDir()
	a, b := taskCapabilityImage(t, src, "第一份.png"), taskCapabilityImage(t, src, "第二份.png")
	c, e := NewTaskCenter(data)
	if e != nil {
		t.Fatal(e)
	}
	ix, e := NewFulltextIndex(data)
	if e != nil {
		t.Fatal(e)
	}
	coordinator := NewExitCoordinator(c, nil, ix)
	indexHeld := false
	workerHeld := false
	release := make(chan struct{})
	entered := make(chan string, 1)
	defer func() {
		if workerHeld {
			close(release)
		}
		if indexHeld {
			ix.mu.Unlock()
		}
		coordinator.ContinueUsing()
		c.Close()
	}()
	// No task rows yet: the global accepting state still reports the freeze.
	ix.mu.Lock()
	indexHeld = true
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Millisecond)
	e = coordinator.TryClose(ctx)
	cancel()
	if !errors.Is(e, ErrExitBusy) || c.AcceptingTasks() || len(c.List()) != 0 {
		t.Fatalf("empty gate accepted: %v", e)
	}
	coordinator.ContinueUsing()
	if _, e = c.Create("禁止新建", processSpec(), []File{a}, out, false, "manual"); !errors.Is(e, errExitDraining) {
		t.Fatalf("empty create wasn't blocked %v", e)
	}
	if n := taskCapabilityProductCount(t, out); n != 0 {
		t.Fatal("empty gate produced output")
	}
	ls, e := os.ReadDir(out)
	if e != nil || len(ls) != 0 {
		t.Fatal("empty gate created folder")
	}
	ix.mu.Unlock()
	indexHeld = false
	exitWait(t, "empty queue reopened", c.AcceptingTasks)
	task, e := c.Create("安全退出待办", processSpec(), []File{a, b}, out, false, "manual")
	if e != nil {
		t.Fatal(e)
	}
	var hookOnce sync.Once
	c.SetHooks(nil, func(path string) { hookOnce.Do(func() { entered <- path; <-release }) })
	workerHeld = true
	if e = c.Start(task.ID); e != nil {
		t.Fatal(e)
	}
	var first string
	select {
	case first = <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("first product did not publish")
	}
	firstSHA := sha256.Sum256(mustReadScan(t, first))
	st, e := os.Stat(first)
	if e != nil {
		t.Fatal(e)
	}
	ix.mu.Lock()
	indexHeld = true
	ctx, cancel = context.WithTimeout(context.Background(), 50*time.Millisecond)
	e = coordinator.TryClose(ctx)
	cancel()
	if !errors.Is(e, ErrExitBusy) {
		t.Fatalf("unsafe close accepted %v", e)
	}
	coordinator.ContinueUsing() // native denied-close acknowledgement
	checkFrozen := func(active bool) {
		t.Helper()
		v, ok := c.Get(task.ID)
		if !ok || v.WorkerActive == nil || *v.WorkerActive != active || v.ActionsFrozen == nil || !*v.ActionsFrozen || c.AcceptingTasks() || v.Status != "paused" || v.Done != 1 || v.Pending != 1 {
			t.Fatalf("wrong freeze snapshot %+v", v)
		}
		rows := c.List()
		if len(rows) != 1 || rows[0].ActionsFrozen == nil || !*rows[0].ActionsFrozen || rows[0].WorkerActive == nil || *rows[0].WorkerActive != active {
			t.Fatalf("wrong freeze list %+v", rows)
		}
		for _, action := range []string{"resume", "retry", "delete", "cancel", "pause"} {
			if e = c.Control(task.ID, action); !errors.Is(e, errExitDraining) {
				t.Fatalf("%s leaked during close: %v", action, e)
			}
		}
		if e = c.RetryItem(task.ID, 1); !errors.Is(e, errExitDraining) {
			t.Fatalf("single retry leaked %v", e)
		}
		if e = c.Start(task.ID); !errors.Is(e, errExitDraining) {
			t.Fatalf("start leaked %v", e)
		}
		if _, e = c.Create("拒绝", processSpec(), []File{b}, out, false, "manual"); !errors.Is(e, errExitDraining) {
			t.Fatalf("create leaked %v", e)
		}
		if len(c.List()) != 1 {
			t.Fatal("new task or deletion during close")
		}
		raw := mustReadScan(t, filepath.Join(data, "tasks.json"))
		if bytes.Contains(raw, []byte("WorkerActive")) || bytes.Contains(raw, []byte("ActionsFrozen")) {
			t.Fatal("transient state persisted during close")
		}
	}
	checkFrozen(true)
	close(release)
	workerHeld = false
	exitWait(t, "worker released while index still held", func() bool { return !c.AnyRunning() })
	checkFrozen(false)
	ix.mu.Unlock()
	indexHeld = false
	exitWait(t, "both drains finished", c.AcceptingTasks)
	v := taskCapabilityState(t, c, task.ID, false)
	if v.Status != "paused" || v.Done != 1 || v.Pending != 1 || v.Items[1].Attempts != 0 {
		t.Fatalf("implicit resume %+v", v)
	}
	if e = c.Control(task.ID, "resume"); e != nil {
		t.Fatal(e)
	}
	v = taskCapabilityWait(t, c, task.ID, "done", false)
	now, e := os.Stat(first)
	if e != nil || sha256.Sum256(mustReadScan(t, first)) != firstSHA || !now.ModTime().Equal(st.ModTime()) || v.Items[0].Attempts != 1 || v.Items[1].Attempts != 1 {
		t.Fatal("resume changed prior product or duplicated work")
	}
	t.Log("empty queue create refused; actual completed file held, worker released but final index flush held; create/start/resume/retry/delete/cancel/pause all refused; recovered only after drain, paused work explicitly resumed, product SHA/mtime unchanged")
}
