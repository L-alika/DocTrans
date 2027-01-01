package core

import (
	"bytes"
	"context"
	"crypto/sha256"
	"doctrans/desktop/internal/datadir"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func exitSlot(r, id string) string {
	return filepath.Join(r, "slots", strings.Repeat(id, 32), "DocTrans.exe")
}
func exitFixture(t *testing.T) (r, d, out string, f []File) {
	t.Helper()
	r = t.TempDir()
	d = filepath.Join(r, datadir.DataName)
	out = filepath.Join(r, "output")
	for _, p := range []string{d, out, filepath.Join(r, "input"), filepath.Dir(exitSlot(r, "a")), filepath.Dir(exitSlot(r, "b"))} {
		if e := os.MkdirAll(p, 0700); e != nil {
			t.Fatal(e)
		}
	}
	for _, id := range []string{"a", "b"} {
		healthFile(t, exitSlot(r, id), "synthetic slot executable never run", 0600)
	}
	healthFile(t, filepath.Join(d, datadir.IdentityName), strings.Repeat("c", 32)+"\n", 0600)
	for i := 0; i < 3; i++ {
		f = append(f, writeOcrPNG(t, filepath.Join(r, "input"), fmt.Sprintf("原件-%d.png", i), 80, 40))
	}
	return
}
func exitEngineFixture(t *testing.T, r string) {
	t.Helper()
	py := os.Getenv("DOCTRANS_EXIT_FIXTURE_PYTHON")
	if runtime.GOOS != "windows" && py == "" {
		py, _ = exec.LookPath("python3")
	}
	if py == "" {
		t.Skip("supply existing private Python for synthetic fixture on Windows")
	}
	base, python, _, _ := healthFixture(t)
	t.Setenv("DOCTRANS_EXIT_TEST_ROOT", r)
	prefix := "#!" + py
	script := python
	if runtime.GOOS == "windows" {
		script = filepath.Join(base, "ocr", "rapidocr_service.py")
		t.Setenv("DOCTRANS_OCR_PYTHON", py)
		prefix = ""
	}
	healthFile(t, script, prefix+`
import json,sys,os,time
root=os.environ['DOCTRANS_EXIT_TEST_ROOT']
for line in sys.stdin:
 r=json.loads(line)
 if r['action']=='ping':z={'id':r['id'],'ok':True,'status':'ready','engine_initialized':True,'model_version':'v6'}
 elif r['action']=='ocr':
  item=os.path.basename(os.path.dirname(r['images'][0]))
  with open(os.path.join(root,'calls'),'a',newline='\n') as f:f.write(item+'\n')
  if item=='1':
   open(os.path.join(root,'blocked'),'w').write(str(os.getpid()))
   for _ in range(3000):
    if os.path.exists(os.path.join(root,'release')):break
    time.sleep(0.01)
   else:raise RuntimeError('bounded synthetic marker wait expired')
  z={'id':r['id'],'ok':True,'pages':[[{'text':'EXIT SYNTHETIC ITEM '+item,'text_region':[[1,1],[70,1],[70,10],[1,10]],'confidence':0.99}]]}
 else:raise RuntimeError('unexpected action')
 print(json.dumps(z),flush=True)
`, 0700)
}
func exitUntil(d time.Duration, f func() bool) bool {
	for end := time.Now().Add(d); time.Now().Before(end); {
		if f() {
			return true
		}
		time.Sleep(10 * time.Millisecond)
	}
	return false
}
func exitWait(t *testing.T, what string, f func() bool) {
	t.Helper()
	if !exitUntil(45*time.Second, f) {
		t.Fatal("never reached", what)
	}
}
func exitMarker(t *testing.T, p string) {
	t.Helper()
	exitWait(t, filepath.Base(p), func() bool { _, e := os.Stat(p); return e == nil })
}
func exitTry(c *ExitCoordinator, d time.Duration) error {
	cx, cancel := context.WithTimeout(context.Background(), d)
	defer cancel()
	return c.TryClose(cx)
}
func exitReadTask(t *testing.T, d string) BatchTask {
	t.Helper()
	var s taskStore
	if e := json.Unmarshal(mustReadScan(t, filepath.Join(d, "tasks.json")), &s); e != nil || len(s.Tasks) != 1 {
		t.Fatal(e, s)
	}
	return snapshotTask(s.Tasks[0])
}
func exitReadFiles(t *testing.T, r string) []File {
	t.Helper()
	f := make([]File, 3)
	for i := range f {
		p := filepath.Join(r, "input", fmt.Sprintf("原件-%d.png", i))
		f[i] = File{Path: p, Size: int64(len(mustReadScan(t, p))), Kind: "图片"}
	}
	return f
}

var exitHelperLease *datadir.Lease

// Real separate Go process. This invokes the same coordinator used by the
// desktop callback, not a running GUI or an actual installer.
func TestExitLifecycleProcessHelper(t *testing.T) {
	if os.Getenv("DOCTRANS_EXIT_TEST_PHASE") != "helper" {
		t.Skip("private synthetic subprocess")
	}
	r := os.Getenv("DOCTRANS_EXIT_TEST_ROOT")
	var e error
	exitHelperLease, e = datadir.Open(exitSlot(r, "a"), filepath.Join(r, datadir.DataName), strings.Repeat("c", 32))
	if e != nil {
		t.Fatal(e)
	}
	c, e := NewTaskCenter(exitHelperLease.Dir())
	if e != nil {
		t.Fatal(e)
	}
	ix, e := NewFulltextIndex(exitHelperLease.Dir())
	if e != nil {
		t.Fatal(e)
	}
	c.SetHooks(nil, func(p string) {
		started := time.Now()
		fmt.Fprintf(os.Stderr, "QA auto-index begin %s\n", filepath.Base(p))
		result := ix.IndexFilesDeferred([]string{p})
		fmt.Fprintf(os.Stderr, "QA auto-index end %s elapsed=%s indexed=%d failed=%d\n", filepath.Base(p), time.Since(started), result.Indexed, result.Failed)
	})
	w, e := NewWatchService(exitHelperLease.Dir(), c)
	if e != nil {
		t.Fatal(e)
	}
	w.Start()
	x := NewExitCoordinator(c, w, ix)
	j, e := c.Create("Close workflow", BatchSpec{Op: "ocr", Ocr: OcrOptions{DPI: 300}}, exitReadFiles(t, r), filepath.Join(r, "output"), false, "manual")
	if e != nil {
		t.Fatal(e)
	}
	if e = c.Start(j.ID); e != nil {
		t.Fatal(e)
	}
	start := time.Now()
	// The first automatic PDF text index in a fresh race-instrumented
	// process may compile the embedded WASM engine. This handshake is not
	// the application close timeout (checked separately below).
	if !exitUntil(90*time.Second, func() bool { _, e := os.Stat(filepath.Join(r, "blocked")); return e == nil }) {
		g, _ := c.Get(j.ID)
		calls, _ := os.ReadFile(filepath.Join(r, "calls"))
		stack := make([]byte, 64<<10)
		n := runtime.Stack(stack, true)
		t.Fatalf("helper marker deadline: status=%s done=%d running=%d pending=%d message=%s synthetic-calls=%q\n%s", g.Status, g.Done, g.Running, g.Pending, g.Message, calls, stack[:n])
	}
	t.Logf("helper reached active second synthetic recognition after %s", time.Since(start))
	if e = exitTry(x, 150*time.Millisecond); !errors.Is(e, ErrExitBusy) {
		t.Fatal(e)
	}
	g, _ := c.Get(j.ID)
	if g.Status != "paused" || g.Done != 1 || g.Running != 1 || g.Pending != 1 || !ocrProcessActive.Load() || c.AcceptingTasks() {
		t.Fatal(g)
	}
	if _, e = c.Create("must not queue", processSpec(), exitReadFiles(t, r), filepath.Join(r, "output"), false, "manual"); !errors.Is(e, errExitDraining) {
		t.Fatal(e)
	}
	if e = c.Control(j.ID, "resume"); !errors.Is(e, errExitDraining) {
		t.Fatal(e)
	}
	if _, e = w.ScanNow("not yet"); !errors.Is(e, errExitDraining) {
		t.Fatal(e)
	}
	healthFile(t, filepath.Join(r, "denied"), "close denied while actual child active", 0600)
	t.Log("timeout: old real protocol child active, no new task/resume/scan admitted")
	exitMarker(t, filepath.Join(r, "release"))
	if e = exitTry(x, 30*time.Second); e != nil {
		t.Fatal(e)
	}
	g, _ = c.Get(j.ID)
	if g.Status != "paused" || g.Done != 2 || g.Running != 0 || g.Pending != 1 || c.AnyRunning() || ocrProcessActive.Load() {
		t.Fatal(g)
	}
	assertExitFixtureProcessEnded(t, strings.TrimSpace(string(mustReadScan(t, filepath.Join(r, "blocked")))))
	if len(ix.Search("EXIT SYNTHETIC", 10).Hits) != 2 {
		t.Fatal("automatic indexing not drained")
	}
	healthFile(t, filepath.Join(r, "safe"), "old child reaped, two done and one pending", 0600)
	exitMarker(t, filepath.Join(r, "exit-go"))
	runtime.KeepAlive(exitHelperLease)
	t.Log("retry: exact old child reaped, paused state and index durable, lease rooted until Go exit")
}
func TestExitLifecycleRealProcessRestart(t *testing.T) {
	r, d, _, files := exitFixture(t)
	exitEngineFixture(t, r)
	t.Setenv("DOCTRANS_EXIT_TEST_PHASE", "helper")
	sums := make([][32]byte, 3)
	for i, f := range files {
		sums[i] = sha256.Sum256(mustReadScan(t, f.Path))
	}
	exe, e := os.Executable()
	if e != nil {
		t.Fatal(e)
	}
	cx, cancel := context.WithTimeout(context.Background(), 240*time.Second)
	defer cancel()
	cmd := exec.CommandContext(cx, exe, "-test.run=^TestExitLifecycleProcessHelper$", "-test.v")
	log := filepath.Join(r, "helper.log")
	f, e := os.Create(log)
	if e != nil {
		t.Fatal(e)
	}
	defer f.Close()
	cmd.Stdout = f
	cmd.Stderr = f
	if e = cmd.Start(); e != nil {
		t.Fatal(e)
	}
	waited := false
	defer func() {
		if !waited {
			_ = os.WriteFile(filepath.Join(r, "release"), []byte("cleanup"), 0600)
			_ = os.WriteFile(filepath.Join(r, "exit-go"), []byte("exit"), 0600)
			_ = cmd.Wait()
			t.Log(string(mustReadScan(t, log)))
		}
	}()
	if !exitUntil(120*time.Second, func() bool { _, e := os.Stat(filepath.Join(r, "denied")); return e == nil }) {
		store, _ := os.ReadFile(filepath.Join(d, "tasks.json"))
		calls, _ := os.ReadFile(filepath.Join(r, "calls"))
		t.Fatalf("parent handshake deadline; synthetic calls %q; persisted state %s", calls, store)
	}
	first := exitReadTask(t, d)
	if first.Done != 1 || first.Running != 1 || first.Pending != 1 || first.Status != "paused" {
		t.Fatal(first)
	}
	p := first.Items[0].OutputPath
	oldHash := sha256.Sum256(mustReadScan(t, p))
	oldInfo, e := os.Stat(p)
	if e != nil {
		t.Fatal(e)
	}
	checkBusy := func() {
		if q, e := datadir.Open(exitSlot(r, "b"), d, strings.Repeat("c", 32)); e == nil {
			q.Close()
			t.Fatal("second slot entered before old Go exit")
		}
	}
	checkBusy()
	healthFile(t, filepath.Join(r, "release"), "release our synthetic page", 0600)
	exitMarker(t, filepath.Join(r, "safe"))
	after := exitReadTask(t, d)
	if after.ID != first.ID || after.Done != 2 || after.Pending != 1 || after.Running != 0 || after.Status != "paused" {
		t.Fatal(after)
	}
	checkBusy()
	healthFile(t, filepath.Join(r, "exit-go"), "allow Go process to exit", 0600)
	e = cmd.Wait()
	waited = true
	t.Log(string(mustReadScan(t, log)))
	if e != nil {
		t.Fatal(e)
	}
	l, e := datadir.Open(exitSlot(r, "b"), d, strings.Repeat("c", 32))
	if e != nil {
		t.Fatal(e)
	}
	defer l.Close()
	c, e := NewTaskCenter(l.Dir())
	if e != nil {
		t.Fatal(e)
	}
	defer c.Close()
	g, _ := c.Get(first.ID)
	if g.Status != "paused" || g.Done != 2 || g.Pending != 1 {
		t.Fatal(g)
	}
	if e = c.Control(first.ID, "resume"); e != nil {
		t.Fatal(e)
	}
	g = waitTask(t, c, first.ID, "done", "failed")
	if g.Done != 3 || g.Status != "done" || ocrProcessActive.Load() {
		t.Fatal(g)
	}
	if string(mustReadScan(t, filepath.Join(r, "calls"))) != "0\n1\n2\n" {
		t.Fatal("duplicate/skipped recognition")
	}
	for i, it := range g.Items {
		raw := mustReadScan(t, it.OutputPath)
		v, e := ReviewTextPage([]File{{Path: it.OutputPath, Size: int64(len(raw))}}, 1, "")
		if e != nil || !strings.Contains(v.Text, fmt.Sprintf("EXIT SYNTHETIC ITEM %d", i)) || it.Attempts != 1 || it.OutputSHA256 != fmt.Sprintf("%x", sha256.Sum256(raw)) || sha256.Sum256(mustReadScan(t, files[i].Path)) != sums[i] {
			t.Fatal(it, v, e)
		}
	}
	info, e := os.Stat(p)
	if e != nil || info.ModTime() != oldInfo.ModTime() || sha256.Sum256(mustReadScan(t, p)) != oldHash {
		t.Fatal("completed product changed", e)
	}
	ls, e := filepath.Glob(filepath.Join(g.OutputDir, "*.pdf"))
	if e != nil || len(ls) != 3 {
		t.Fatal(ls, e)
	}
	t.Log("two Go processes and stable slot lease; old OCR child reaped before close, old products SHA/mtime preserved, one pending resumed, all 3 actual text layers and original SHA verified")
}
func TestExitLifecycleContinueAfterTimeout(t *testing.T) {
	r, d, out, fs := exitFixture(t)
	exitEngineFixture(t, r)
	c, e := NewTaskCenter(d)
	if e != nil {
		t.Fatal(e)
	}
	defer c.Close()
	w, e := NewWatchService(d, c)
	if e != nil {
		t.Fatal(e)
	}
	w.Start()
	defer w.Stop()
	x := NewExitCoordinator(c, w, nil)
	j, e := c.Create("Cancel close", BatchSpec{Op: "ocr", Ocr: OcrOptions{DPI: 300}}, fs, out, false, "manual")
	if e != nil {
		t.Fatal(e)
	}
	if e = c.Start(j.ID); e != nil {
		t.Fatal(e)
	}
	exitMarker(t, filepath.Join(r, "blocked"))
	if e = exitTry(x, 100*time.Millisecond); !errors.Is(e, ErrExitBusy) {
		t.Fatal(e)
	}
	x.ContinueUsing()
	if c.AcceptingTasks() {
		t.Fatal("reopened before drain")
	}
	if e = c.Control(j.ID, "resume"); !errors.Is(e, errExitDraining) {
		t.Fatal(e)
	}
	w.mu.Lock()
	frozen, stopped := w.exitFrozen, w.stop == nil
	w.mu.Unlock()
	if !frozen || !stopped {
		t.Fatal("watch restarted early")
	}
	healthFile(t, filepath.Join(r, "release"), "done", 0600)
	exitWait(t, "queue reopen", c.AcceptingTasks)
	exitWait(t, "polling restored", func() bool { w.mu.Lock(); defer w.mu.Unlock(); return !w.exitFrozen && w.stop != nil })
	g, _ := c.Get(j.ID)
	if g.Status != "paused" || g.Done != 2 || g.Pending != 1 || c.AnyRunning() || ocrProcessActive.Load() {
		t.Fatal(g)
	}
	if string(mustReadScan(t, filepath.Join(r, "calls"))) != "0\n1\n" {
		t.Fatal("implicit resume")
	}
	if e = c.Control(j.ID, "resume"); e != nil {
		t.Fatal(e)
	}
	if g = waitTask(t, c, j.ID, "done", "failed"); g.Done != 3 {
		t.Fatal(g)
	}
	if e = exitTry(x, 3*time.Second); e != nil {
		t.Fatal(e)
	}
	if c.AcceptingTasks() {
		t.Fatal("accepted close reopened queue")
	}
	t.Log("explicit acknowledgement cancels close, reopen only after drain, watch polling restored and unfinished work stays paused, manual resume and later close work")
}
func TestExitLifecycleOfficeWaitAndPreserve(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX Office subprocess fixture")
	}
	_, _, office, _ := healthFixture(t)
	r := t.TempDir()
	marker, block, release := filepath.Join(r, "calls"), filepath.Join(r, "blocked"), filepath.Join(r, "release")
	t.Setenv("EXIT_OFFICE_MARKER", marker)
	t.Setenv("EXIT_OFFICE_BLOCK", block)
	t.Setenv("EXIT_OFFICE_RELEASE", release)
	known := t.TempDir()
	t.Setenv("EXIT_OFFICE_KNOWN", known)
	for i, n := range []string{"alpha", "beta", "gamma"} {
		deliveryTestPDF(t, known, n+".pdf", i+1)
	}
	healthFile(t, office, `#!/bin/sh
if [ "$5" = --version ];then printf 'version\n' >> "$EXIT_OFFICE_MARKER";printf 'LibreOffice 26.2.1.2\n';exit 0;fi
[ "$5" = --convert-to ] && [ "$6" = pdf ] && [ "$7" = --outdir ] || exit 97
name=${9##*/};printf '%s\n' "$name" >> "$EXIT_OFFICE_MARKER"
if [ "$name" = beta.rtf ];then printf '%s' "$$" > "$EXIT_OFFICE_BLOCK";i=0;while [ ! -e "$EXIT_OFFICE_RELEASE" ] && [ "$i" -lt 500 ];do sleep 0.01;i=$((i+1));done;fi
cp "$EXIT_OFFICE_KNOWN/${name%.*}.pdf" "$8/${name%.*}.pdf"
`, 0700)
	var files []File
	src := t.TempDir()
	for _, n := range []string{"alpha", "beta", "gamma"} {
		f := fixtureFile(t, src, n+".rtf", []byte("{\\rtf1\\ansi synthetic "+n+"}"))
		f.Kind = "Office"
		files = append(files, f)
	}
	c, e := NewTaskCenter(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	defer c.Close()
	j, e := c.Create("Office safe exit", BatchSpec{Op: "office", Office: OfficeOptions{Output: "pdf"}}, files, t.TempDir(), false, "manual")
	if e != nil {
		t.Fatal(e)
	}
	if e = c.Start(j.ID); e != nil {
		t.Fatal(e)
	}
	exitMarker(t, block)
	x := NewExitCoordinator(c, nil, nil)
	if e = exitTry(x, 100*time.Millisecond); !errors.Is(e, ErrExitBusy) {
		t.Fatal(e)
	}
	healthFile(t, release, "release", 0600)
	if e = exitTry(x, 3*time.Second); e != nil {
		t.Fatal(e)
	}
	g, _ := c.Get(j.ID)
	if g.Status != "paused" || g.Done != 2 || g.Pending != 1 || c.AnyRunning() {
		t.Fatal(g)
	}
	assertExitFixtureProcessEnded(t, strings.TrimSpace(string(mustReadScan(t, block))))
	if string(mustReadScan(t, marker)) != "version\nalpha.rtf\nbeta.rtf\n" {
		t.Fatal("unexpected next file")
	}
	for i, it := range g.Items[:2] {
		if !bytes.Equal(mustReadScan(t, it.OutputPath), mustReadScan(t, filepath.Join(known, []string{"alpha.pdf", "beta.pdf"}[i]))) || it.Attempts != 1 {
			t.Fatal(it)
		}
	}
	x.ContinueUsing()
	if e = c.Control(j.ID, "resume"); e != nil {
		t.Fatal(e)
	}
	if g = waitTask(t, c, j.ID, "done", "failed"); g.Done != 3 {
		t.Fatal(g)
	}
	t.Log("actual Office subprocess returns/reaped before close; no next document launched; prior products verified and manual resume succeeds")
}
func TestExitLifecycleWatchAndPersistence(t *testing.T) {
	c, e := NewTaskCenter(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	defer c.Close()
	w, e := NewWatchService(t.TempDir(), c)
	if e != nil {
		t.Fatal(e)
	}
	w.scanMu.Lock()
	x := NewExitCoordinator(c, w, nil)
	if e = exitTry(x, 100*time.Millisecond); !errors.Is(e, ErrExitBusy) {
		w.scanMu.Unlock()
		t.Fatal(e)
	}
	if _, e = w.ScanNow("new"); !errors.Is(e, errExitDraining) {
		w.scanMu.Unlock()
		t.Fatal(e)
	}
	x.ContinueUsing()
	if c.AcceptingTasks() {
		w.scanMu.Unlock()
		t.Fatal("reopened before accepted scan ended")
	}
	w.scanMu.Unlock()
	exitWait(t, "reopened", c.AcceptingTasks)
	src := writeOcrPNG(t, t.TempDir(), "source.png", 20, 20)
	j, e := c.Create("queued", processSpec(), []File{src}, t.TempDir(), false, "manual")
	if e != nil {
		t.Fatal(e)
	}
	store := filepath.Join(c.dir, c.storeFile)
	backup := mustReadScan(t, store)
	if e = os.Remove(store); e != nil {
		t.Fatal(e)
	}
	if e = os.Mkdir(store, 0700); e != nil {
		t.Fatal(e)
	}
	if e = exitTry(x, 2*time.Second); e == nil || errors.Is(e, ErrExitBusy) {
		t.Fatal("persistence failure accepted", e)
	}
	x.ContinueUsing()
	if e = os.Remove(store); e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(store, backup, 0600); e != nil {
		t.Fatal(e)
	}
	if e = exitTry(x, 2*time.Second); e != nil {
		t.Fatal(e)
	}
	g, _ := c.Get(j.ID)
	if g.Status != "paused" || g.Pending != 1 || exitReadTask(t, c.dir).Status != "paused" {
		t.Fatal(g)
	}
	t.Log("accepted scan must drain; save failure blocks close; repaired state retry succeeds, queued work durable paused")
}
func TestExitLifecycleUserCancelAndPause(t *testing.T) {
	for _, mode := range []string{"cancel", "pause"} {
		t.Run(mode, func(t *testing.T) {
			r, d, out, files := exitFixture(t)
			exitEngineFixture(t, r)
			c, e := NewTaskCenter(d)
			if e != nil {
				t.Fatal(e)
			}
			defer c.Close()
			j, e := c.Create("Existing control", BatchSpec{Op: "ocr", Ocr: OcrOptions{DPI: 300}}, files, out, false, "manual")
			if e != nil {
				t.Fatal(e)
			}
			if mode == "pause" {
				c.SetHooks(nil, func(string) {
					if g, _ := c.Get(j.ID); g.Done == 1 {
						_ = c.Control(j.ID, "pause")
					}
				})
			}
			if e = c.Start(j.ID); e != nil {
				t.Fatal(e)
			}
			if mode == "pause" {
				exitWait(t, "parked after first file", func() bool { g, _ := c.Get(j.ID); return g.Status == "paused" && g.Done == 1 && g.Running == 0 })
			} else {
				exitMarker(t, filepath.Join(r, "blocked"))
				if e = c.Control(j.ID, "cancel"); e != nil {
					t.Fatal(e)
				}
			}
			x := NewExitCoordinator(c, nil, nil)
			if mode == "cancel" {
				if e = exitTry(x, 100*time.Millisecond); !errors.Is(e, ErrExitBusy) {
					t.Fatal(e)
				}
				healthFile(t, filepath.Join(r, "release"), "release", 0600)
			}
			if e = exitTry(x, 3*time.Second); e != nil {
				t.Fatal(e)
			}
			g, _ := c.Get(j.ID)
			want := "paused"
			if mode == "cancel" {
				want = "cancelled"
			}
			if g.Status != want || g.Done != 1 || g.Pending != 2 || g.Running != 0 || c.AnyRunning() || ocrProcessActive.Load() {
				t.Fatal(g)
			}
			ls, e := filepath.Glob(filepath.Join(g.OutputDir, "*.pdf"))
			if e != nil || len(ls) != 1 {
				t.Fatal(ls, e)
			}
			t.Log("existing", mode, "preserved, one product, two pending; engine closed")
		})
	}
}
func TestExitLifecycleRealWatchAndWaitingPDF(t *testing.T) {
	c, e := NewTaskCenter(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	defer c.Close()
	p1 := deliveryTestPDF(t, t.TempDir(), "one.pdf", 1)
	p2 := deliveryTestPDF(t, t.TempDir(), "two.pdf", 2)
	c.execMu.Lock()
	j, e := c.Create("waiting merge", BatchSpec{Op: "convert", ConvertOp: "merge"}, []File{p1, p2}, t.TempDir(), false, "manual")
	if e != nil {
		c.execMu.Unlock()
		t.Fatal(e)
	}
	if e = c.Start(j.ID); e != nil {
		c.execMu.Unlock()
		t.Fatal(e)
	}
	w, e := NewWatchService(t.TempDir(), c)
	if e != nil {
		c.execMu.Unlock()
		t.Fatal(e)
	}
	src, dst := t.TempDir(), t.TempDir()
	rule, e := w.SaveRule(WatchRule{Name: "late drop", SourceDir: src, OutputDir: dst, Spec: processSpec(), Enabled: true, StableScans: 1, ScanIntervalSec: 2, Disposition: "keep"})
	if e != nil {
		c.execMu.Unlock()
		t.Fatal(e)
	}
	w.Start()
	defer w.Stop()
	x := NewExitCoordinator(c, w, nil)
	if e = exitTry(x, 100*time.Millisecond); !errors.Is(e, ErrExitBusy) {
		c.execMu.Unlock()
		t.Fatal(e)
	}
	drop := writeOcrPNG(t, src, "late.png", 20, 20)
	h := sha256.Sum256(mustReadScan(t, drop.Path))
	if _, e = w.ScanNow(rule.ID); !errors.Is(e, errExitDraining) {
		c.execMu.Unlock()
		t.Fatal(e)
	}
	if len(c.List()) != 1 {
		c.execMu.Unlock()
		t.Fatal("unexpected watch batch")
	}
	c.execMu.Unlock()
	if e = exitTry(x, 3*time.Second); e != nil {
		t.Fatal(e)
	}
	g, _ := c.Get(j.ID)
	if g.Status != "paused" || g.Pending != 2 || g.Done != 0 || len(g.Products) != 0 {
		t.Fatal(g)
	}
	if ls, e := os.ReadDir(g.OutputDir); e != nil || len(ls) != 0 {
		t.Fatal(ls, e)
	}
	x.ContinueUsing()
	exitWait(t, "real polling restored and late file done", func() bool {
		for _, g := range c.List() {
			if g.Source == "watch:"+rule.ID && g.Status == "done" && g.Done == 1 {
				return true
			}
		}
		return false
	})
	if n, e := w.ScanNow(rule.ID); e != nil || n != 0 {
		t.Fatal(n, e)
	}
	if ls, e := os.ReadDir(dst); e != nil || len(ls) != 1 || sha256.Sum256(mustReadScan(t, drop.Path)) != h {
		t.Fatal(ls, e)
	}
	if e = c.Control(j.ID, "resume"); e != nil {
		t.Fatal(e)
	}
	if g = waitTask(t, c, j.ID, "done", "failed"); g.Status != "done" || len(g.Products) != 1 || g.Products[0].Pages != 3 {
		t.Fatal(g)
	}
	if e = exitTry(x, 2*time.Second); e != nil {
		t.Fatal(e)
	}
	t.Log("actual waiting PDF blocked while closing, acknowledged denial restores real watch once with source unchanged, manually resumed PDF 3 pages")
}
