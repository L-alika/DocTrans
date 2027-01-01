package core

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// A real TaskCenter and production Office subprocess adapter operate on
// throwaway inputs. The Office renderer boundary is deliberately synthetic:
// it returns known, separately generated valid PDF files, never user data.
func TestSixthOfficePauseRecoveryDelivery(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX executable fixture; native Windows not tested")
	}
	base, _, office, _ := healthFixture(t)
	marker := filepath.Join(base, "office-calls")
	t.Setenv("QA_SIXTH_OFFICE_MARKER", marker)
	srcdir, known, data, out := t.TempDir(), t.TempDir(), t.TempDir(), t.TempDir()
	files := make([]File, 2)
	originals := make([][]byte, 2)
	products := make([]File, 2)
	for i, name := range []string{"alpha", "beta"} {
		raw := []byte("{\\rtf1\\ansi Synthetic Office input " + name + "}")
		files[i] = fixtureFile(t, srcdir, name+".rtf", raw)
		files[i].Kind = "Office"
		originals[i] = raw
		products[i] = deliveryTestPDF(t, known, name+".pdf", i+1)
	}
	t.Setenv("QA_SIXTH_KNOWN_PDF_DIR", known)
	healthFile(t, office, `#!/bin/sh
printf 'version\n' >> "$QA_SIXTH_OFFICE_MARKER"
[ "$5" = --version ] || exit 99
exit 7
`, 0700)
	center, e := NewTaskCenter(data)
	if e != nil {
		t.Fatal(e)
	}
	defer center.Close()
	task, e := center.Create("Synthetic Office+delivery", BatchSpec{Op: "office", Office: OfficeOptions{Output: "pdf"}}, files, out, false, "manual")
	if e != nil {
		t.Fatal(e)
	}
	if e = center.Start(task.ID); e != nil {
		t.Fatal(e)
	}
	paused := waitTask(t, center, task.ID, "paused")
	if paused.Done != 0 || paused.Failed != 0 || paused.Pending != 2 || !strings.Contains(paused.Message, "版本检查未通过") {
		t.Fatal(paused)
	}
	if x, e := os.ReadDir(paused.OutputDir); e != nil || len(x) != 0 {
		t.Fatal("failed preflight published output", x, e)
	}
	p := deliveryTestReview(t, center, task.ID)
	if p.Inputs != 2 || p.Pending != 2 || p.Succeeded != 0 || p.Failed != 0 || p.Products != 0 || p.Matching != 0 || p.Unresolved != 0 {
		t.Fatal("paused report misrepresents task", p)
	}
	receipt := deliveryTestExport(t, center, task.ID, p, t.TempDir(), false)
	exportStage12Vector(t, "office-paused.csv", mustReadScan(t, receipt.Path))
	healthFile(t, office, `#!/bin/sh
if [ "$5" = --version ]; then
  printf 'version\n' >> "$QA_SIXTH_OFFICE_MARKER"
  printf 'LibreOffice 26.2.1.2\n'
  exit 0
fi
[ "$5" = --convert-to ] && [ "$6" = pdf ] && [ "$7" = --outdir ] || exit 98
name=${9##*/}
printf 'convert %s\n' "$name" >> "$QA_SIXTH_OFFICE_MARKER"
cp "$QA_SIXTH_KNOWN_PDF_DIR/${name%.*}.pdf" "$8/${name%.*}.pdf"
`, 0700)
	if e = center.Control(task.ID, "resume"); e != nil {
		t.Fatal(e)
	}
	done := waitTask(t, center, task.ID, "done")
	if done.Done != 2 || done.Failed != 0 {
		t.Fatal(done)
	}
	if string(mustReadScan(t, marker)) != "version\nversion\nconvert alpha.rtf\nconvert beta.rtf\n" {
		t.Fatal("probe and renderer count", string(mustReadScan(t, marker)))
	}
	review := deliveryTestReview(t, center, task.ID)
	if review.Products != 2 || review.Matching != 2 || review.Succeeded != 2 || review.Pending != 0 || review.Unknown != 0 {
		t.Fatal(review)
	}
	if p.Version == review.Version {
		t.Fatal("old paused review version not invalidated")
	}
	saved := deliveryTestExport(t, center, task.ID, review, t.TempDir(), false)
	exportStage12Vector(t, "office-done.csv", mustReadScan(t, saved.Path))
	for i, item := range done.Items {
		b := mustReadScan(t, item.OutputPath)
		if !bytes.Equal(b, mustReadScan(t, products[i].Path)) || item.OutputSHA256 != fmt.Sprintf("%x", sha256.Sum256(b)) || item.Pages != i+1 || item.Attempts != 1 || !bytes.Equal(originals[i], mustReadScan(t, files[i].Path)) {
			t.Fatal("wrong published product, attempts or identity", item)
		}
		exportStage12Vector(t, fmt.Sprintf("office-done-%d.pdf", i+1), b)
	}
	t.Log("bad Office version paused 2 pending / zero attempts and products; honest CSV; same task explicit recovery actual subprocess adapter 2/2, one version each run, one- and two-page output SHA verified, stale review invalidated, originals unchanged (synthetic renderer boundary)")
}

func waitSixthMarker(t *testing.T, p string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(p); err == nil {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("marker not reached", filepath.Base(p))
}

// Test using the production Go resident protocol and actual TaskCenter. The
// local fixture speaks protocol deterministically; no real AI model or
// external download is needed or claimed.
func TestSixthOCRQueuePreemptsDiagnosticDelivery(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX executable fixture")
	}
	py, e := exec.LookPath("python3")
	if e != nil {
		t.Skip("no existing synthetic Python fixture runtime")
	}
	base, python, office, _ := healthFixture(t)
	marker, recognizing, release := filepath.Join(base, "probe"), filepath.Join(base, "recognizing"), filepath.Join(base, "release")
	t.Setenv("QA_SIXTH_PROBE", marker)
	t.Setenv("QA_SIXTH_RECOGNIZING", recognizing)
	t.Setenv("QA_SIXTH_RELEASE", release)
	healthFile(t, office, "#!/bin/sh\nprintf 'LibreOffice 26.2.1.2\\n'\n", 0700)
	healthFile(t, python, `#!`+py+`
import json,sys
for line in sys.stdin:
 r=json.loads(line)
 print(json.dumps({"id":r["id"],"ok":True,"status":"ready","model_version":"v6"}),flush=True)
`, 0700)
	src := writeOcrPNG(t, t.TempDir(), "synthetic-scan.png", 120, 60)
	initial := mustReadScan(t, src.Path)
	center, e := NewTaskCenter(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	defer center.Close()
	task, e := center.Create("Synthetic OCR+delivery", BatchSpec{Op: "ocr", Ocr: OcrOptions{DPI: 300}}, []File{src}, t.TempDir(), false, "manual")
	if e != nil {
		t.Fatal(e)
	}
	if e = center.Start(task.ID); e != nil {
		t.Fatal(e)
	}
	paused := waitTask(t, center, task.ID, "paused")
	if paused.Pending != 1 || paused.Done != 0 || paused.Failed != 0 || !strings.Contains(paused.Message, "初始化未通过") {
		t.Fatal(paused)
	}
	if r := deliveryTestReview(t, center, task.ID); r.Pending != 1 || r.Products != 0 || r.Matching != 0 {
		t.Fatal(r)
	}
	healthFile(t, python, `#!`+py+`
import json,sys,os,time
if '--check-runtime' in sys.argv:
 open(os.environ['QA_SIXTH_PROBE'],'w').write('started')
 time.sleep(15)
 sys.exit(2)
for line in sys.stdin:
 r=json.loads(line)
 if r["action"]=="ping":
  z={"id":r["id"],"ok":True,"status":"ready","engine_initialized":True,"model_version":"v6"}
 elif r["action"]=="ocr":
  open(os.environ['QA_SIXTH_RECOGNIZING'],'w').write('recognize')
  for _ in range(500):
   if os.path.exists(os.environ['QA_SIXTH_RELEASE']):break
   time.sleep(0.01)
  else:raise RuntimeError("QA release timeout")
  z={"id":r["id"],"ok":True,"pages":[[{"text":"SIXTH OCR SYNTHETIC","text_region":[[2,2],[105,2],[105,16],[2,16]],"confidence":0.99}]]}
 else:raise RuntimeError("unexpected request")
 print(json.dumps(z),flush=True)
`, 0700)
	r := inspectOCR(base)
	check := make(chan error, 1)
	go func() { _, err := probeOCR(context.Background(), r, 15*time.Second); check <- err }()
	waitSixthMarker(t, marker)
	if e = center.Control(task.ID, "resume"); e != nil {
		t.Fatal(e)
	}
	waitSixthMarker(t, recognizing)
	select {
	case e := <-check:
		if e == nil || !strings.Contains(e.Error(), "让位") {
			t.Fatal(e)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("diagnostic did not yield")
	}
	if _, e := probeOCR(context.Background(), r, time.Second); e == nil || !strings.Contains(e.Error(), "正在处理文件") {
		t.Fatal("diagnostic overlapped actual resident engine", e)
	}
	if _, e = center.ReviewBatchDelivery(task.ID, nil); e == nil {
		t.Fatal("running delivery incorrectly allowed")
	}
	healthFile(t, release, "release", 0600)
	done := waitTask(t, center, task.ID, "done")
	if done.Done != 1 || done.Failed != 0 || ocrProcessActive.Load() {
		t.Fatal(done, ocrProcessActive.Load())
	}
	review := deliveryTestReview(t, center, task.ID)
	if review.Products != 1 || review.Matching != 1 || review.Pending != 0 || review.Succeeded != 1 {
		t.Fatal(review)
	}
	item := done.Items[0]
	out := mustReadScan(t, item.OutputPath)
	text, e := ReviewTextPage([]File{{Path: item.OutputPath, Size: int64(len(out))}}, 1, "")
	if e != nil || text.Status != "text" || !strings.Contains(text.Text, "SIXTH OCR SYNTHETIC") || item.OutputSHA256 != fmt.Sprintf("%x", sha256.Sum256(out)) || !bytes.Equal(initial, mustReadScan(t, src.Path)) {
		t.Fatal("real OCR pipeline and delivery mismatch", text, e)
	}
	saved := deliveryTestExport(t, center, task.ID, review, t.TempDir(), false)
	exportStage12Vector(t, "ocr-done.csv", mustReadScan(t, saved.Path))
	exportStage12Vector(t, "ocr-done.pdf", out)
	t.Log("invalid old ping paused real queue, no product; resumed actual OCR protocol task preempted diagnostic, second diagnostic blocked while recognition active, running delivery rejected, same task product SHA+real physical text layer verified; source SHA unchanged (synthetic OCR service)")
}
