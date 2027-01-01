package core

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"doctrans/desktop/internal/datadir"
)

// Opt-in real engine test. Requires explicitly chosen sample scans,
// an existing output parent, and the already available OCR component:
//
//	DOCTRANS_TASK_E2E=1 DOCTRANS_OCR_PYTHON=... \
//	DOCTRANS_OCR_SERVICE=.../scripts/rapidocr_service.py \
//	RAPIDOCR_MODEL_DIR=.../models/rapidocr \
//	DOCTRANS_TASK_SAMPLE_DIR=/path/samples DOCTRANS_TASK_OUT=/tmp/out \
//	DOCTRANS_TASK_KEYWORD=保管期限 \
//	go test ./internal/core/ -run '^TestTaskCenterRealAutomation$' -v -timeout=22m
//
// No installation is performed. The three selected originals are read-only;
// the private unique proof directory is retained under the explicitly chosen
// output parent so the products/checkpoint can be independently reviewed.
// The child is the current Go test executable, never the actual desktop.
// It really exits with the data lease held after draining its own OCR resident
// at a paused checkpoint. This verifies restart persistence, not OnShutdown.
const childFlag = "DOCTRANS_TASK_E2E_RESTART_CHILD"
const restartRootEnv = "DOCTRANS_TASK_E2E_RESTART_ROOT"
const restartTokenEnv = "DOCTRANS_TASK_E2E_RESTART_TOKEN"

type restartSource struct {
	Path, SHA string
	Size      int64
}

func restartRoot(t *testing.T) string {
	t.Helper()
	r, token := os.Getenv(restartRootEnv), os.Getenv(restartTokenEnv)
	if !filepath.IsAbs(r) || len(token) != 32 {
		t.Fatal("missing private proof root/token")
	}
	if _, e := hex.DecodeString(token); e != nil {
		t.Fatal("invalid proof token")
	}
	b, e := os.ReadFile(filepath.Join(r, "proof-marker"))
	if e != nil || string(b) != token {
		t.Fatal("bad proof marker", e)
	}
	return r
}
func restartHash(t *testing.T, p string) string {
	t.Helper()
	f, e := os.Open(p)
	if e != nil {
		t.Fatal(e)
	}
	defer f.Close()
	h := sha256.New()
	if _, e = io.Copy(h, f); e != nil {
		t.Fatal(e)
	}
	return hex.EncodeToString(h.Sum(nil))
}
func restartPut(t *testing.T, p string, b []byte) {
	t.Helper()
	if e := os.WriteFile(p, b, 0600); e != nil {
		t.Fatal(e)
	}
}
func restartMk(t *testing.T, p string) {
	t.Helper()
	if e := os.MkdirAll(p, 0700); e != nil {
		t.Fatal(e)
	}
}
func prepareRestartRoot(t *testing.T) (string, string) {
	t.Helper()
	sample, parent := os.Getenv("DOCTRANS_TASK_SAMPLE_DIR"), os.Getenv("DOCTRANS_TASK_OUT")
	if sample == "" || parent == "" {
		t.Fatal("DOCTRANS_TASK_SAMPLE_DIR and DOCTRANS_TASK_OUT are required")
	}
	sample, e := filepath.Abs(sample)
	if e != nil {
		t.Fatal(e)
	}
	parent, e = filepath.Abs(parent)
	if e != nil {
		t.Fatal(e)
	}
	entries, e := os.ReadDir(sample)
	if e != nil {
		t.Fatal(e)
	}
	var sources []restartSource
	for _, v := range entries {
		st, e := v.Info()
		if e != nil {
			t.Fatal(e)
		}
		if !st.Mode().IsRegular() || st.Size() == 0 {
			continue
		}
		path := filepath.Join(sample, v.Name())
		sources = append(sources, restartSource{Path: path, SHA: restartHash(t, path), Size: st.Size()})
		if len(sources) == 3 {
			break
		}
	}
	if len(sources) != 3 {
		t.Fatal("three regular nonempty sample scans are required")
	}
	r, e := os.MkdirTemp(parent, "DocTrans-real-restart-")
	if e != nil {
		t.Fatal(e)
	}
	r, e = filepath.EvalSymlinks(r)
	if e != nil {
		t.Fatal(e)
	}
	tokenBytes := make([]byte, 16)
	if _, e = rand.Read(tokenBytes); e != nil {
		t.Fatal(e)
	}
	token := hex.EncodeToString(tokenBytes)
	restartPut(t, filepath.Join(r, "proof-marker"), []byte(token))
	b, e := json.MarshalIndent(sources, "", "  ")
	if e != nil {
		t.Fatal(e)
	}
	restartPut(t, filepath.Join(r, "inputs.json"), b)
	t.Logf("private real automation proof retained: %s", r)
	return r, token
}
func restartSamples(t *testing.T, root string) []File {
	t.Helper()
	b, e := os.ReadFile(filepath.Join(root, "inputs.json"))
	if e != nil {
		t.Fatal(e)
	}
	var sources []restartSource
	if e = json.Unmarshal(b, &sources); e != nil || len(sources) != 3 {
		t.Fatal("invalid source witnesses", e)
	}
	var xs []File
	for _, v := range sources {
		if !filepath.IsAbs(v.Path) || restartHash(t, v.Path) != v.SHA {
			t.Fatal("source SHA changed", v.Path)
		}
		st, e := os.Lstat(v.Path)
		if e != nil || !st.Mode().IsRegular() || st.Size() != v.Size {
			t.Fatal("source identity changed", v.Path, e)
		}
		xs = append(xs, File{Path: v.Path, Kind: "图片", Size: st.Size()})
	}
	return xs
}
func restartExe(root, name string) string {
	return filepath.Join(root, "slots", strings.Repeat(name, 32), "DocTrans.exe")
}
func restartSpec() BatchSpec { return BatchSpec{Op: "ocr", Ocr: OcrOptions{DPI: 300, Deskew: true}} }
func restartWait(t *testing.T, c *TaskCenter, id string, want int, paused bool) BatchTask {
	t.Helper()
	until := time.Now().Add(5 * time.Minute)
	for time.Now().Before(until) {
		got, ok := c.Get(id)
		if !ok {
			t.Fatal("missing task")
		}
		if got.Status == "failed" || got.Failed > 0 {
			t.Fatalf("real task failed: %+v", got)
		}
		if paused && got.Status == "paused" && got.Running == 0 && got.Done == want && got.Pending == 3-want {
			return got
		}
		if !paused && got.Status == "done" && got.Done == want && got.Running == 0 {
			return got
		}
		time.Sleep(50 * time.Millisecond)
	}
	got, _ := c.Get(id)
	t.Fatalf("task did not reach checkpoint: %+v", got)
	return BatchTask{}
}

type restartWitness struct {
	ID, Path, SHA, RecordedSHA    string
	ModTime                       time.Time
	Attempts, OwnerPID, EnginePID int
}

var restartLease *datadir.Lease

func TestTaskCenterRealAutomationRestartChild(t *testing.T) {
	if os.Getenv(childFlag) != "yes" {
		t.Skip("QA-only child")
	}
	root := restartRoot(t)
	xs := restartSamples(t, root)
	data := filepath.Join(root, datadir.DataName)
	var e error
	restartLease, e = datadir.Open(restartExe(root, "a"), data, strings.Repeat("c", 32))
	if e != nil {
		t.Fatal(e)
	}
	// Leave this lease open until the actual child process exits.
	if bad, err := datadir.Open(restartExe(root, "b"), data, strings.Repeat("c", 32)); err == nil {
		bad.Close()
		t.Fatal("second slot acquired active root")
	}
	center, e := NewTaskCenter(data)
	if e != nil {
		t.Fatal(e)
	}
	successful := false
	defer func() {
		if !successful {
			center.Close()
		}
	}()
	engCh := make(chan *residentEngine, 1)
	center.engineFactory = func() (OcrEngine, error) {
		eng, err := StartOcrEngine()
		if err == nil {
			engCh <- eng.(*residentEngine)
		}
		return eng, err
	}
	parked := make(chan struct{})
	var once sync.Once
	center.SetHooks(nil, func(_ string) { once.Do(func() { center.SuspendAll(); close(parked) }) })
	restartMk(t, filepath.Join(root, "products"))
	batch, e := center.Create("Native real restart", restartSpec(), xs, filepath.Join(root, "products"), false, "manual")
	if e != nil {
		t.Fatal(e)
	}
	if e = center.Start(batch.ID); e != nil {
		t.Fatal(e)
	}
	select {
	case <-parked:
	case <-time.After(5 * time.Minute):
		t.Fatal("no first-item checkpoint")
	}
	before := restartWait(t, center, batch.ID, 1, true)
	it := before.Items[0]
	st, e := os.Stat(it.OutputPath)
	if e != nil {
		t.Fatal(e)
	}
	sha := restartHash(t, it.OutputPath)
	if sha != it.OutputSHA256 || it.Attempts != 1 {
		t.Fatal("invalid recorded product")
	}
	eng := <-engCh
	pid := eng.cmd.Process.Pid
	w := restartWitness{ID: batch.ID, Path: it.OutputPath, SHA: sha, RecordedSHA: it.OutputSHA256, ModTime: st.ModTime(), Attempts: it.Attempts, OwnerPID: os.Getpid(), EnginePID: pid}
	// QA-only explicit close of our resident child, while the real worker
	// is paused between files. Not a claim about product OnShutdown.
	eng.Close()
	if eng.cmd.ProcessState == nil || (runtime.GOOS == "windows" && !eng.cmd.ProcessState.Exited()) || ocrProcessActive.Load() {
		t.Fatal("resident child not reaped/released", pid)
	}
	j, e := json.MarshalIndent(w, "", "  ")
	if e != nil {
		t.Fatal(e)
	}
	restartPut(t, filepath.Join(root, "checkpoint.json"), j)
	t.Logf("old process=%d own resident=%d reaped=true lease-held=true task=%s done=%d pending=%d original SHA=%s", w.OwnerPID, pid, batch.ID, before.Done, before.Pending, sha)
	restartSamples(t, root)
	successful = true
}
func TestTaskCenterRealAutomation(t *testing.T) {
	if os.Getenv("DOCTRANS_TASK_E2E") != "1" {
		t.Skip("opt-in actual component test")
	}
	if st := CheckOcr(); !st.Ready {
		t.Fatal(st.Message)
	}
	root, token := prepareRestartRoot(t)
	xs := restartSamples(t, root)
	for _, n := range []string{"a", "b"} {
		p := restartExe(root, n)
		restartMk(t, filepath.Dir(p))
		restartPut(t, p, []byte("synthetic path witness, not executable"))
	}
	data := filepath.Join(root, datadir.DataName)
	restartMk(t, data)
	restartPut(t, filepath.Join(data, datadir.IdentityName), []byte(strings.Repeat("c", 32)+"\n"))
	self, e := os.Executable()
	if e != nil {
		t.Fatal(e)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 7*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, self, "-test.run=^TestTaskCenterRealAutomationRestartChild$", "-test.v", "-test.timeout=6m30s")
	quietComponentProcess(cmd)
	cmd.WaitDelay = 2 * time.Second
	cmd.Env = append(os.Environ(), childFlag+"=yes", restartRootEnv+"="+root, restartTokenEnv+"="+token)
	output, e := cmd.CombinedOutput()
	restartPut(t, filepath.Join(root, "child.log"), output)
	t.Logf("actual child output:\n%s", output)
	if e != nil {
		t.Fatal("old OS process failed", e)
	}
	raw, e := os.ReadFile(filepath.Join(root, "checkpoint.json"))
	if e != nil {
		t.Fatal(e)
	}
	var w restartWitness
	if e = json.Unmarshal(raw, &w); e != nil {
		t.Fatal(e)
	}
	if w.OwnerPID == os.Getpid() || w.EnginePID <= 0 || w.SHA != w.RecordedSHA {
		t.Fatal("invalid separate-process witness", w)
	}
	lease, e := datadir.Open(restartExe(root, "b"), data, strings.Repeat("c", 32))
	if e != nil {
		t.Fatal("new slot refused after child exit", e)
	}
	defer lease.Close()
	center, e := NewTaskCenter(data)
	if e != nil {
		t.Fatal(e)
	}
	defer center.Close()
	old := restartWait(t, center, w.ID, 1, true)
	st, e := os.Stat(w.Path)
	if e != nil || !st.ModTime().Equal(w.ModTime) || restartHash(t, w.Path) != w.SHA || old.Items[0].Attempts != w.Attempts {
		t.Fatal("first product changed", e)
	}
	var engines atomic.Int32
	center.engineFactory = func() (OcrEngine, error) { engines.Add(1); return StartOcrEngine() }
	parked := make(chan error, 1)
	var once sync.Once
	center.SetHooks(nil, func(_ string) { once.Do(func() { parked <- center.Control(w.ID, "pause") }) })
	if e = center.Control(w.ID, "resume"); e != nil {
		t.Fatal(e)
	}
	select {
	case e = <-parked:
		if e != nil {
			t.Fatal(e)
		}
	case <-time.After(5 * time.Minute):
		t.Fatal("no second-item checkpoint")
	}
	middle := restartWait(t, center, w.ID, 2, true)
	it2 := middle.Items[1]
	s2 := restartHash(t, it2.OutputPath)
	st2, e := os.Stat(it2.OutputPath)
	if e != nil || s2 != it2.OutputSHA256 {
		t.Fatal("bad second product")
	}
	if e = center.Control(w.ID, "resume"); e != nil {
		t.Fatal(e)
	}
	done := restartWait(t, center, w.ID, 3, false)
	st, e = os.Stat(w.Path)
	if e != nil || !st.ModTime().Equal(w.ModTime) || restartHash(t, w.Path) != w.SHA || done.Items[0].Attempts != 1 {
		t.Fatal("first product redone")
	}
	st, e = os.Stat(it2.OutputPath)
	if e != nil || !st.ModTime().Equal(st2.ModTime()) || restartHash(t, it2.OutputPath) != s2 || done.Items[1].Attempts != 1 || engines.Load() != 1 {
		t.Fatal("same-center pause resumed with wrong engine/product", engines.Load())
	}
	for _, it := range done.Items {
		if restartHash(t, it.OutputPath) != it.OutputSHA256 || it.Attempts != 1 {
			t.Fatal("bad done item", it)
		}
		t.Logf("product %s SHA=%s attempts=%d", it.OutputPath, it.OutputSHA256, it.Attempts)
	}
	t.Logf("new OS parent=%d stable root reacquired, 1/3->2/3 pause->3/3 done, same runner engine launches=%d", os.Getpid(), engines.Load())
	center.SetHooks(nil, nil)
	watchSrc, watchOut := filepath.Join(root, "watch-src"), filepath.Join(root, "watch-out")
	restartMk(t, watchSrc)
	restartMk(t, watchOut)
	watch, e := NewWatchService(data, center)
	if e != nil {
		t.Fatal(e)
	}
	rule, e := watch.SaveRule(WatchRule{Name: "Native watch", SourceDir: watchSrc, OutputDir: watchOut, Spec: restartSpec(), Enabled: true, IncludeSubdirs: true, ScanIntervalSec: 2, StableScans: 1, MaxAttempts: 2, Disposition: "keep"})
	if e != nil {
		t.Fatal(e)
	}
	b, e := os.ReadFile(xs[0].Path)
	if e != nil {
		t.Fatal(e)
	}
	dropped := filepath.Join(watchSrc, filepath.Base(xs[0].Path))
	restartPut(t, dropped, b)
	if n, e := watch.ScanNow(rule.ID); e != nil || n != 1 {
		t.Fatal("watch submit", n, e)
	}
	until := time.Now().Add(5 * time.Minute)
	for center.AnyRunning() {
		if time.Now().After(until) {
			t.Fatal("watch did not finish")
		}
		time.Sleep(50 * time.Millisecond)
	}
	n0 := len(center.List())
	if n, e := watch.ScanNow(rule.ID); e != nil || n != 0 || len(center.List()) != n0 {
		t.Fatal("duplicate watch", n, e)
	}
	products, _ := filepath.Glob(filepath.Join(watchOut, "*.pdf"))
	if len(products) != 1 || restartHash(t, dropped) != restartHash(t, xs[0].Path) {
		t.Fatal("watch original/product mismatch", products)
	}
	t.Logf("watch exactly once: %s SHA=%s", products[0], restartHash(t, products[0]))
	index, e := NewFulltextIndex(data)
	if e != nil {
		t.Fatal(e)
	}
	res, e := index.IndexDir(done.OutputDir, nil)
	if e != nil || res.Indexed != 3 {
		t.Fatal("index result", res, e)
	}
	keyword := os.Getenv("DOCTRANS_TASK_KEYWORD")
	if keyword == "" {
		keyword = "保管期限"
	}
	hits := index.Search(keyword, 10)
	if hits.Total == 0 || !strings.Contains(hits.Hits[0].Snippet, keyword) {
		t.Fatal("keyword not found", hits)
	}
	t.Logf("indexed=%d hits=%d first page=%d", res.Indexed, hits.Total, hits.Hits[0].Page)
	restartSamples(t, root)
	final, e := json.MarshalIndent(done, "", "  ")
	if e != nil {
		t.Fatal(e)
	}
	restartPut(t, filepath.Join(root, "completed.json"), final)
}
