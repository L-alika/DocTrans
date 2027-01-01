package core

import (
	"bytes"
	"crypto/sha256"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"image/color"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func deliveryTestRun(t *testing.T, c *TaskCenter, parent string, op string, files ...File) BatchTask {
	t.Helper()
	task, e := c.Create("", BatchSpec{Op: "convert", ConvertOp: op}, files, parent, false, "manual")
	if e != nil {
		t.Fatal(e)
	}
	if e = c.Start(task.ID); e != nil {
		t.Fatal(e)
	}
	return waitTask(t, c, task.ID, "done", "failed")
}
func deliveryTestReview(t *testing.T, c *TaskCenter, id string) DeliveryReview {
	t.Helper()
	r, e := c.ReviewBatchDelivery(id, nil)
	if e != nil {
		t.Fatal(e)
	}
	if !deliveryValidHash(r.Version) || r.CheckedAt == "" {
		t.Fatalf("bad review %+v", r)
	}
	return r
}
func deliveryTestReadCSV(t *testing.T, p string) [][]string {
	t.Helper()
	b := mustReadScan(t, p)
	if !bytes.HasPrefix(b, []byte{0xef, 0xbb, 0xbf}) {
		t.Fatal("missing UTF-8 BOM")
	}
	rows, e := csv.NewReader(bytes.NewReader(b[3:])).ReadAll()
	if e != nil {
		t.Fatal(e)
	}
	if len(rows) == 0 || len(rows[0]) != len(deliveryHeader) {
		t.Fatal("bad CSV header")
	}
	return rows
}
func deliveryTestExport(t *testing.T, c *TaskCenter, id string, r DeliveryReview, folder string, paths bool) DeliveryReceipt {
	t.Helper()
	out, e := c.ExportBatchDelivery(id, r.Version, folder, paths, nil)
	if e != nil {
		t.Fatal(e)
	}
	if out.Cancelled || out.Path == "" || out.Review.Version != r.Version || out.Rows != r.Inputs+r.Products+r.Unresolved {
		t.Fatalf("bad export %+v", out)
	}
	return out
}
func deliveryTestEmpty(t *testing.T, dir string) {
	t.Helper()
	v, e := os.ReadDir(dir)
	if e != nil || len(v) != 0 {
		t.Fatalf("unexpected report/temp %+v %v", v, e)
	}
}
func deliveryTestPDF(t *testing.T, dir, name string, pages int) File {
	vectors := make([]compareFixturePage, pages)
	for i := range vectors {
		vectors[i] = compareFixturePage{Box: "0 0 120 120", Content: "0 g 5 5 30 30 re f"}
	}
	return fixtureFile(t, dir, name, compareFixturePDF(t, vectors...))
}

func TestDeliveryWholeBatchArtifactsPersistenceAndMutation(t *testing.T) {
	data, source, parent := t.TempDir(), t.TempDir(), t.TempDir()
	a := deliveryTestPDF(t, source, "=甲,资产.pdf", 2)
	b := deliveryTestPDF(t, source, "乙.pdf", 1)
	hashes := map[string][32]byte{a.Path: sha256.Sum256(mustReadScan(t, a.Path)), b.Path: sha256.Sum256(mustReadScan(t, b.Path))}
	c, e := NewTaskCenter(data)
	if e != nil {
		t.Fatal(e)
	}
	merged := deliveryTestRun(t, c, parent, "merge", a, b)
	split := deliveryTestRun(t, c, parent, "split", a)
	c.Close()
	c, e = NewTaskCenter(data)
	if e != nil {
		t.Fatal(e)
	}
	defer c.Close()
	merged, _ = c.Get(merged.ID)
	split, _ = c.Get(split.ID)
	if merged.WholeOutcome != "produced" || len(merged.Products) != 1 || merged.Products[0].Pages != 3 || split.WholeOutcome != "produced" || len(split.Products) != 2 {
		t.Fatalf("whole manifest missing after restart %+v %+v", merged.Products, split.Products)
	}
	for _, job := range []BatchTask{merged, split} {
		for _, prod := range job.Products {
			raw := mustReadScan(t, prod.Path)
			if prod.SHA256 != deliveryDigestBytes(raw) || prod.Bytes != int64(len(raw)) {
				t.Fatal("published hash or size mismatch")
			}
		}
	}
	exportStage12Vector(t, "delivery-merge-artifact.pdf", mustReadScan(t, merged.Products[0].Path))
	for i, prod := range split.Products {
		exportStage12Vector(t, fmt.Sprintf("delivery-split-artifact-%d.pdf", i+1), mustReadScan(t, prod.Path))
	}

	mergedOriginal := sha256.Sum256(mustReadScan(t, merged.Products[0].Path))
	beforeStore := sha256.Sum256(mustReadScan(t, filepath.Join(data, "tasks.json")))
	rm := deliveryTestReview(t, c, merged.ID)
	if rm.Inputs != 2 || rm.Succeeded != 2 || rm.Products != 1 || rm.Matching != 1 || rm.Unresolved != 0 {
		t.Fatalf("merged duplicate or uncertainty %+v", rm)
	}
	outDir := t.TempDir()
	one := deliveryTestExport(t, c, merged.ID, rm, outDir, false)
	rows := deliveryTestReadCSV(t, one.Path)
	if len(rows) != 4 || rows[1][10] != "'=甲,资产.pdf" || rows[1][11] != "" || rows[3][8] != "产物" || rows[3][9] != "整批" || rows[3][16] != "3" || rows[3][20] != merged.Products[0].SHA256 || rows[3][21] != merged.Products[0].SHA256 {
		t.Fatalf("wrong merge CSV %+v", rows)
	}
	if bytes.Contains(mustReadScan(t, one.Path), []byte(source)) || bytes.Contains(mustReadScan(t, one.Path), []byte(parent)) {
		t.Fatal("default paths leaked")
	}
	two := deliveryTestExport(t, c, merged.ID, rm, outDir, true)
	if two.Path == one.Path {
		t.Fatal("overwrote first manifest")
	}
	full := deliveryTestReadCSV(t, two.Path)
	if full[1][11] != a.Path || full[3][11] != merged.Products[0].Path {
		t.Fatal("explicit path option lost")
	}
	exportStage12Vector(t, "delivery-merge-private.csv", mustReadScan(t, one.Path))
	exportStage12Vector(t, "delivery-merge-paths.csv", mustReadScan(t, two.Path))
	if sha256.Sum256(mustReadScan(t, filepath.Join(data, "tasks.json"))) != beforeStore {
		t.Fatal("export modified task store")
	}
	rs := deliveryTestReview(t, c, split.ID)
	if rs.Products != 2 || rs.Matching != 2 || rs.Succeeded != 1 {
		t.Fatalf("split %+v", rs)
	}
	saved := deliveryTestExport(t, c, split.ID, rs, t.TempDir(), false)
	exportStage12Vector(t, "delivery-split-intact.csv", mustReadScan(t, saved.Path))
	// A user-added unrelated file is not an artifact. Delete one synthetic
	// output and replace the other at same byte length and time.
	if e = os.WriteFile(filepath.Join(filepath.Dir(split.Products[0].Path), "unrelated.pdf"), []byte("not a product"), 0600); e != nil {
		t.Fatal(e)
	}
	if e = os.Remove(split.Products[0].Path); e != nil {
		t.Fatal(e)
	}
	other := split.Products[1].Path
	st, _ := os.Stat(other)
	raw := mustReadScan(t, other)
	raw[10] ^= 1
	if e = os.WriteFile(other, raw, 0600); e != nil {
		t.Fatal(e)
	}
	if e = os.Chtimes(other, st.ModTime(), st.ModTime()); e != nil {
		t.Fatal(e)
	}
	staleOut := t.TempDir()
	if _, e = c.ExportBatchDelivery(split.ID, rs.Version, staleOut, false, nil); !errors.Is(e, errDeliveryStale) {
		t.Fatalf("stale export allowed: %v", e)
	}
	deliveryTestEmpty(t, staleOut)
	rs = deliveryTestReview(t, c, split.ID)
	if rs.Products != 2 || rs.Missing != 1 || rs.Changed != 1 || rs.Matching != 0 {
		t.Fatalf("missing/tampered output hidden %+v", rs)
	}
	after := deliveryTestExport(t, c, split.ID, rs, t.TempDir(), false)
	exportStage12Vector(t, "delivery-split-changed.pdf", mustReadScan(t, other))
	exportStage12Vector(t, "delivery-split-damaged.csv", mustReadScan(t, after.Path))
	for p, h := range hashes {
		if sha256.Sum256(mustReadScan(t, p)) != h {
			t.Fatal("source affected")
		}
	}
	if sha256.Sum256(mustReadScan(t, merged.Products[0].Path)) != mergedOriginal {
		t.Fatal("unrelated merge changed")
	}
	t.Logf("actual merge 2 inputs -> 1 recorded 3-page product; split 1 -> 2 recorded products, restart, same-size+mtime tamper and missing both detected, no directory enumeration")
}

func TestDeliveryNoGainAndRealRetryCollision(t *testing.T) {
	c, e := NewTaskCenter(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	defer c.Close()
	input := deliveryTestPDF(t, t.TempDir(), "already-small.pdf", 1)
	parent := t.TempDir()
	// Establish a previously optimized input using the actual existing tool.
	first, e := Convert([]File{input}, "optimize", parent, func(string) {})
	if e != nil {
		t.Fatal(e)
	}
	if first.Dir != "" {
		p := filepath.Join(first.Dir, "optimize.pdf")
		input = fixtureFile(t, t.TempDir(), "already-optimized.pdf", mustReadScan(t, p))
	}
	original := mustReadScan(t, input.Path)
	task := deliveryTestRun(t, c, parent, "optimize", input)
	if task.Status != "done" || task.WholeOutcome != "no-gain" || len(task.Products) != 0 {
		t.Fatalf("expected real no-gain optimize %+v", task)
	}
	r := deliveryTestReview(t, c, task.ID)
	if r.Skipped != 1 || r.Succeeded != 0 || r.Products != 0 || r.Unresolved != 0 {
		t.Fatalf("no-gain treated as product %+v", r)
	}
	report := deliveryTestExport(t, c, task.ID, r, t.TempDir(), false)
	rows := deliveryTestReadCSV(t, report.Path)
	if len(rows) != 2 || !strings.Contains(rows[1][12], "未生成副本") {
		t.Fatal("no-gain receipt incorrect")
	}
	exportStage12Vector(t, "delivery-no-gain.csv", mustReadScan(t, report.Path))
	if !bytes.Equal(original, mustReadScan(t, input.Path)) {
		t.Fatal("optimize original changed")
	}
	// Actual per-file process, failure due missing second source, same
	// input name in two directories, then restore original bytes for retry.
	a := writePNG(t, t.TempDir(), "资料.png", 40, 30, func(x, y int) color.NRGBA { return color.NRGBA{200, 30, 20, 255} })
	b := writePNG(t, t.TempDir(), "资料.png", 40, 30, func(x, y int) color.NRGBA { return color.NRGBA{20, 30, 200, 255} })
	ab, bb := mustReadScan(t, a.Path), mustReadScan(t, b.Path)
	job, e := c.Create("", processSpec(), []File{a, b}, parent, false, "manual")
	if e != nil {
		t.Fatal(e)
	}
	if e = os.Remove(b.Path); e != nil {
		t.Fatal(e)
	}
	if e = c.Start(job.ID); e != nil {
		t.Fatal(e)
	}
	failed := waitTask(t, c, job.ID, "failed")
	old := deliveryTestReview(t, c, job.ID)
	if old.Succeeded != 1 || old.Failed != 1 || old.Products != 1 || old.SourceIssues != 1 || old.Matching != 1 {
		t.Fatalf("partial run %+v", old)
	}
	csv := deliveryTestExport(t, c, job.ID, old, t.TempDir(), false)
	exportStage12Vector(t, "delivery-partial.csv", mustReadScan(t, csv.Path))
	existing := failed.Items[0].OutputPath
	existingBytes := mustReadScan(t, existing)
	collision := filepath.Join(failed.OutputDir, failed.Items[1].OutputName)
	if e = os.WriteFile(collision, []byte("unrelated collision"), 0600); e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(b.Path, bb, 0600); e != nil {
		t.Fatal(e)
	}
	if e = c.RetryItem(job.ID, 1); e != nil {
		t.Fatal(e)
	}
	done := waitTask(t, c, job.ID, "done")
	newReview := deliveryTestReview(t, c, job.ID)
	if done.Items[1].Attempts != 2 || done.Items[1].OutputPath == collision || newReview.Products != 2 || newReview.Matching != 2 || newReview.Failed != 0 || newReview.Succeeded != 2 {
		t.Fatalf("retry collision %+v %+v", done.Items, newReview)
	}
	folder := t.TempDir()
	if _, e = c.ExportBatchDelivery(job.ID, old.Version, folder, false, nil); !errors.Is(e, errDeliveryStale) {
		t.Fatal("old revision exported", e)
	}
	deliveryTestEmpty(t, folder)
	if !bytes.Equal(existingBytes, mustReadScan(t, existing)) || string(mustReadScan(t, collision)) != "unrelated collision" || !bytes.Equal(ab, mustReadScan(t, a.Path)) || !bytes.Equal(bb, mustReadScan(t, b.Path)) {
		t.Fatal("existing sources/products/collision changed")
	}
	csv = deliveryTestExport(t, c, job.ID, newReview, t.TempDir(), false)
	exportStage12Vector(t, "delivery-retry.csv", mustReadScan(t, csv.Path))
	t.Log("actual no-gain optimize recorded as skipped, not delivered; real same-name process failure + restored source retry respects existing product and reserved collision, stale receipt rejected")
}

func TestDeliveryHistoryPrivacyAndCSVLiteral(t *testing.T) {
	data, private, folder := t.TempDir(), t.TempDir(), t.TempDir()
	src := deliveryTestPDF(t, private, "中文资料.pdf", 1)
	product := fixtureFile(t, private, "=表格,回执.csv", []byte("legacy product bytes"))
	historicDir := filepath.Join(private, "其他文件")
	if e := os.Mkdir(historicDir, 0700); e != nil {
		t.Fatal(e)
	}
	if e := os.WriteFile(filepath.Join(historicDir, "绝不枚举.csv"), []byte("unrelated"), 0600); e != nil {
		t.Fatal(e)
	}
	oldID := "旧记录/" + private
	detail := "=危险，失败\r\n公式\t@" + private
	// Java history must not be modified, and an existing file without a
	// historical digest is never presented as matched.
	legacy := []map[string]any{{"ID": oldID, "Name": "内部/" + private, "Status": "SUCCESS", "OutputDir": historicDir, "Files": []map[string]any{
		{"Path": src.Path, "Name": "中文资料.pdf", "Status": "SUCCESS", "OutputPath": product.Path, "Attempts": 1},
		{"Path": src.Path, "Name": "共享", "Status": "SUCCESS", "OutputPath": historicDir, "Attempts": 1},
		{"Path": src.Path, "Name": "共享2", "Status": "SUCCESS", "OutputPath": historicDir, "Attempts": 1},
		{"Path": filepath.Join(private, "\t=恶意,\n前导.pdf"), "Name": "失败", "Status": "FAILED", "Error": detail, "Attempts": 2},
	}}}
	b, _ := json.Marshal(legacy)
	if e := os.WriteFile(filepath.Join(data, legacyTaskArchive), b, 0600); e != nil {
		t.Fatal(e)
	}
	c, e := NewTaskCenter(data)
	if e != nil {
		t.Fatal(e)
	}
	defer c.Close()
	r := deliveryTestReview(t, c, historyID(oldID))
	if r.Inputs != 4 || r.Products != 1 || r.Unverified != 1 || r.Matching != 0 || r.Unresolved != 1 || r.Failed != 1 {
		t.Fatalf("historic uncertainty %+v", r)
	}
	hidden := deliveryTestExport(t, c, historyID(oldID), r, folder, false)
	hb := mustReadScan(t, hidden.Path)
	if bytes.Contains(hb, []byte(private)) || bytes.Contains(hb, []byte("绝不枚举.csv")) || bytes.Contains(hb, []byte("=危险")) {
		t.Fatal("private path/free error/unrelated file leaked")
	}
	rows := deliveryTestReadCSV(t, hidden.Path)
	if rows[4][10] != "'"+"\t=恶意,\n前导.pdf" || rows[4][19] != "" || rows[4][18] == "" || rows[5][10] != "'=表格,回执.csv" || rows[5][20] != "" {
		t.Fatalf("unsafe CSV cell / unverified history %+v", rows)
	}
	explicit := deliveryTestExport(t, c, historyID(oldID), r, folder, true)
	rb := mustReadScan(t, explicit.Path)
	if !bytes.Contains(rb, []byte(private)) || !bytes.Contains(rb, []byte("'=危险")) || !bytes.Contains(rb, []byte("\r\n")) {
		t.Fatal("explicit paths/details/literal missing")
	}
	exportStage12Vector(t, "delivery-legacy-private.csv", hb)
	exportStage12Vector(t, "delivery-legacy-paths.csv", rb)
	if !bytes.Equal(b, mustReadScan(t, filepath.Join(data, legacyTaskArchive))) {
		t.Fatal("historical source mutated")
	}
	for _, s := range []string{"=1", "-1", "+cmd", "@SUM", "'=1", "\t=1", "\r=1", "\n=1", "　＝1", "\uFEFF+1", "\u200b=1", "＝1"} {
		if deliveryCell(s) != "'"+s {
			t.Fatalf("unsafe cell %q", s)
		}
	}
	for _, s := range []string{"中文", "正常,换行\n内容", "2027-01-01", ""} {
		if deliveryCell(s) != s {
			t.Fatalf("ordinary text changed %q", s)
		}
	}
	t.Log("actual legacy JSON unchanged: no directory enumeration, SHA-unverified present file, private raw errors/paths opt-in only, UTF8 BOM + formula/leading/control quoting")
}

func TestDeliveryCancelConcurrentRevisionAndBudget(t *testing.T) {
	data, folder := t.TempDir(), t.TempDir()
	c, e := NewTaskCenter(data)
	if e != nil {
		t.Fatal(e)
	}
	defer c.Close()
	a := writePNG(t, t.TempDir(), "停在处理中.png", 20, 20, func(x, y int) color.NRGBA { return color.NRGBA{10, 20, 30, 255} })
	task, e := c.Create("", processSpec(), []File{a}, t.TempDir(), false, "manual")
	if e != nil {
		t.Fatal(e)
	}
	ready, release := make(chan struct{}), make(chan struct{})
	c.convertOne = func(BatchSpec, File, string, OcrEngine, func(string), func() bool) (convertOutcome, error) {
		close(ready)
		<-release
		return convertOutcome{data: []byte("synthetic"), pages: 1}, nil
	}
	if e = c.Start(task.ID); e != nil {
		t.Fatal(e)
	}
	<-ready
	if _, e = c.ReviewBatchDelivery(task.ID, nil); e == nil {
		t.Fatal("active task review accepted")
	}
	if e = c.Control(task.ID, "cancel"); e != nil {
		t.Fatal(e)
	}
	if _, e = c.ReviewBatchDelivery(task.ID, nil); e == nil {
		t.Fatal("active cancelled runner accepted")
	}
	close(release)
	c.wg.Wait()
	r := deliveryTestReview(t, c, task.ID)
	if r.Pending != 1 || r.Products != 0 {
		t.Fatalf("cancelled state %+v", r)
	}
	// Cancel *after* a temporary CSV has been opened; must not leave it.
	cancelDuringCSV := func() bool {
		entries, _ := os.ReadDir(folder)
		for _, v := range entries {
			if strings.HasPrefix(v.Name(), ".doctrans-delivery-") {
				return true
			}
		}
		return false
	}
	if _, e = c.ExportBatchDelivery(task.ID, r.Version, folder, false, cancelDuringCSV); !errors.Is(e, ErrDeliveryCancelled) {
		t.Fatalf("temp-write cancellation %v", e)
	}
	deliveryTestEmpty(t, folder)
	var once sync.Once
	changeAtCSV := func() bool {
		entries, _ := os.ReadDir(folder)
		for _, v := range entries {
			if strings.HasPrefix(v.Name(), ".doctrans-delivery-") {
				once.Do(func() {
					if e := c.Control(task.ID, "delete"); e != nil {
						t.Error(e)
					}
				})
			}
		}
		return false
	}
	if _, e = c.ExportBatchDelivery(task.ID, r.Version, folder, false, changeAtCSV); !errors.Is(e, errDeliveryStale) {
		t.Fatalf("concurrent revision accepted %v", e)
	}
	deliveryTestEmpty(t, folder)
	if _, e = os.Stat(a.Path); e != nil {
		t.Fatal("source removed")
	}
	// Budget checks use an actual sparse synthetic file, no 2GiB of writes.
	big := filepath.Join(t.TempDir(), "large.bin")
	f, e := os.Create(big)
	if e != nil {
		t.Fatal(e)
	}
	if e = f.Truncate(deliveryHashBudget + 1); e != nil {
		f.Close()
		t.Skipf("sparse fixture unavailable: %v", e)
	}
	f.Close()
	budget := deliveryHashBudget
	row, e := deliveryCheckProduct(BatchProduct{Path: big, Bytes: deliveryHashBudget + 1, SHA256: strings.Repeat("a", 64)}, "1", "synthetic", &budget, nil)
	if e != nil || !strings.Contains(row.Check, "预算") || row.ActualSHA != "" || budget != deliveryHashBudget {
		t.Fatalf("budget %+v %v", row, e)
	}
	t.Log("active and still-cancelling runner refused; cancellation after temp opened leaves no output; record delete racing publish refused; oversized sparse artifact not hashed")
}

func TestDeliveryHistoricalWholeDirectoryNotEnumerated(t *testing.T) {
	data, source, parent := t.TempDir(), t.TempDir(), t.TempDir()
	a := deliveryTestPDF(t, source, "甲.pdf", 1)
	b := deliveryTestPDF(t, source, "乙.pdf", 1)
	c, e := NewTaskCenter(data)
	if e != nil {
		t.Fatal(e)
	}
	merged := deliveryTestRun(t, c, parent, "merge", a, b)
	c.Close()
	c.mu.Lock()
	live := c.findLocked(merged.ID)
	live.Products = nil
	live.WholeOutcome = ""
	if e = c.persistLocked(); e != nil {
		t.Fatal(e)
	}
	c.mu.Unlock()
	c, e = NewTaskCenter(data)
	if e != nil {
		t.Fatal(e)
	}
	defer c.Close()
	r := deliveryTestReview(t, c, merged.ID)
	if r.Products != 0 || r.Unresolved != 1 || r.Inputs != 2 {
		t.Fatalf("historic directory falsely identified %+v", r)
	}
	rc := deliveryTestExport(t, c, merged.ID, r, t.TempDir(), false)
	rows := deliveryTestReadCSV(t, rc.Path)
	if len(rows) != 4 || rows[3][8] != "未核实历史引用" || !strings.Contains(rows[3][13], "不枚举") {
		t.Fatalf("old directory misrepresented %+v", rows)
	}
	if e = os.Chtimes(a.Path, time.Now(), time.Now()); e != nil {
		t.Fatal(e)
	}
	t.Log("real old-shape whole-PDF task persisted/reopened: no inferred output from existing directory")
}

func TestDeliveryMissingLegacyPathAndNonregularArtifacts(t *testing.T) {
	data, dir := t.TempDir(), t.TempDir()
	a := deliveryTestPDF(t, dir, "历史原件.pdf", 1)
	archive := []map[string]any{{"ID": "older-ambiguous", "Status": "SUCCESS", "Files": []map[string]any{{"Path": a.Path, "Status": "SUCCESS", "OutputPath": filepath.Join(dir, "曾经的目录")}}}}
	raw, _ := json.Marshal(archive)
	if e := os.WriteFile(filepath.Join(data, legacyTaskArchive), raw, 0600); e != nil {
		t.Fatal(e)
	}
	c, e := NewTaskCenter(data)
	if e != nil {
		t.Fatal(e)
	}
	defer c.Close()
	r := deliveryTestReview(t, c, historyID("older-ambiguous"))
	if r.Products != 0 || r.Missing != 0 || r.Unresolved != 1 {
		t.Fatalf("ambiguous old path reported as artifact %+v", r)
	}
	b := new(bytes.Buffer)
	wr := &deliveryBoundedWriter{w: b, remaining: 4}
	if _, e = wr.Write([]byte("12345")); e == nil || b.Len() != 0 {
		t.Fatal("oversized text chunk accepted")
	}
	if got := deliveryCell("\x00=COMMAND"); got != "'\\u0000=COMMAND" {
		t.Fatalf("binary control not made visible %q", got)
	}
	if got := deliveryCell(string([]byte{255, 'a'})); got != "�a" {
		t.Fatalf("invalid UTF8 left as bytes %q", got)
	}
	p := filepath.Join(dir, "link.pdf")
	if e = os.Symlink(a.Path, p); e == nil {
		budget := deliveryHashBudget
		row, e := deliveryCheckProduct(BatchProduct{Path: p, Bytes: a.Size, SHA256: deliveryDigestBytes(mustReadScan(t, a.Path))}, "1", "record", &budget, nil)
		if e != nil || row.ActualSHA != "" || !strings.Contains(row.Check, "未核实") || budget != deliveryHashBudget {
			t.Fatalf("symlink read unexpectedly %+v %v", row, e)
		}
	}
	t.Log("missing legacy unknown-type path is historical reference; bounded output, invalid UTF-8/control protection and no symlink hashing")
}
