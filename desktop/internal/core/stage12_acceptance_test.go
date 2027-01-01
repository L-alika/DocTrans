package core

import (
	"bytes"
	"golang.org/x/image/bmp"
	"image"
	"image/color"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestIntegrityTIFFPagesThroughOFDAndOCR(t *testing.T) {
	s := fixtureFile(t, t.TempDir(), "原件.tif", pairedTIFF())
	noop := func(string) {}
	r, e := RunOfd([]File{s}, OfdOptions{Mode: "single", DPI: 300}, t.TempDir(), nil, noop, nil)
	if e != nil || r.Done != 1 || r.Pages != 2 {
		t.Fatal(r, e)
	}
	data, e := os.ReadFile(filepath.Join(r.Dir, "原件.ofd"))
	if e != nil {
		t.Fatal(e)
	}
	if e = validateOFD(data, 2); e != nil {
		t.Fatal(e)
	}
	for i, name := range []string{"Doc_0/Res/page_0.jpg", "Doc_0/Res/page_1.jpg"} {
		v := unzipText(t, data, name)
		im, _, e := image.Decode(strings.NewReader(v))
		if e != nil || im.Bounds().Dx() != 2+i || im.Bounds().Dy() != 1 {
			t.Fatal("page dimensions", i, e)
		}
		r, _, _, _ := im.At(0, 0).RGBA()
		if i == 0 && r >= 90*257 || i == 1 && r <= 100*257 {
			t.Fatal("wrong image content", i, r)
		}
	}
	engine := &fakeEngine{items: []OcrItem{{Text: "X", Box: [][2]float64{{0, 0}, {1, 0}, {1, 1}, {0, 1}}}}}
	o, e := RunOcr([]File{s}, OcrOptions{DPI: 300}, t.TempDir(), engine, noop, nil)
	if e != nil || o.Done != 1 || o.Pages != 2 {
		t.Fatal(o, e)
	}
	original, _ := os.ReadFile(s.Path)
	if !bytes.Equal(original, pairedTIFF()) {
		t.Fatal("original TIFF changed")
	}
}

func TestIntegrityMixedPDFRefusesDestructiveOCROverExistingText(t *testing.T) {
	s := fixtureFile(t, t.TempDir(), "混排.pdf", mixedFixture())
	engine := &fakeEngine{items: []OcrItem{{Text: "never replace existing text"}}}
	r, e := RunOcr([]File{s}, OcrOptions{DPI: 150}, t.TempDir(), engine, func(string) {}, nil)
	if e == nil || r.Done != 0 || !strings.Contains(e.Error(), "已有文字层") {
		t.Fatal("expected honest rejection", r, e)
	}
	original, _ := os.ReadFile(s.Path)
	if !bytes.Equal(original, mixedFixture()) {
		t.Fatal("modified mixed PDF")
	}
}

func TestIntegrityWatchConvertsTheVersionActuallyScanned(t *testing.T) {
	c, e := NewTaskCenter(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	defer c.Close()
	started, proceed := make(chan struct{}), make(chan struct{})
	c.convertOne = func(s BatchSpec, f File, d string, eng OcrEngine, step func(string), stop func() bool) (convertOutcome, error) {
		close(started)
		<-proceed
		return convertOneReal(s, f, d, eng, step, stop)
	}
	w, e := NewWatchService(t.TempDir(), c)
	if e != nil {
		t.Fatal(e)
	}
	src, dst, archive := t.TempDir(), t.TempDir(), t.TempDir()
	rule, e := w.SaveRule(WatchRule{SourceDir: src, OutputDir: dst, ProcessedDir: archive, Spec: processSpec(), StableScans: 1, ScanIntervalSec: 5, MaxAttempts: 2, Enabled: true, Disposition: "move"})
	if e != nil || rule.Disposition != "archive-copy" || rule.DispositionNotice == "" {
		t.Fatal(rule, e)
	}
	bitmap := func(rgb color.RGBA) []byte {
		img := image.NewRGBA(image.Rect(0, 0, 16, 16))
		for y := 0; y < 16; y++ {
			for x := 0; x < 16; x++ {
				img.Set(x, y, rgb)
			}
		}
		var b bytes.Buffer
		if e := bmp.Encode(&b, img); e != nil {
			t.Fatal(e)
		}
		return b.Bytes()
	}
	red, blue := bitmap(color.RGBA{R: 255, A: 255}), bitmap(color.RGBA{B: 255, A: 255})
	old := fixtureFile(t, src, "业务原件.bmp", red)
	st, e := os.Stat(old.Path)
	if e != nil {
		t.Fatal(e)
	}
	if n, e := w.ScanNow(rule.ID); e != nil || n != 1 {
		t.Fatalf("scan %d: %v", n, e)
	}
	select {
	case <-started:
	case <-time.After(10 * time.Second):
		close(proceed)
		t.Fatal("worker did not start")
	}
	// The UI has queued the red revision. An external scanner now writes
	// a different valid image of exactly the same size and modification time.
	e = os.WriteFile(old.Path, blue, 0600)
	if e == nil {
		e = os.Chtimes(old.Path, st.ModTime(), st.ModTime())
	}
	close(proceed)
	if e != nil {
		t.Fatal(e)
	}
	tasks := c.List()
	if len(tasks) != 1 {
		t.Fatal(tasks)
	}
	got := waitTask(t, c, tasks[0].ID, "done", "failed")
	if got.Done != 1 {
		t.Fatal(got)
	}
	w.reconcile(&rule)
	b, e := os.ReadFile(got.Items[0].OutputPath)
	if e != nil {
		t.Fatal(e)
	}
	converted, _, e := image.Decode(bytes.NewReader(b))
	if e != nil {
		t.Fatal(e)
	}
	r, _, bl, _ := converted.At(0, 0).RGBA()
	if r < 50000 || bl > 6000 {
		t.Fatal("did not convert pinned red input", r, bl)
	}
	current, e := os.ReadFile(old.Path)
	if e != nil || !bytes.Equal(current, blue) {
		t.Fatal("replacement did not remain intact")
	}
	files, e := os.ReadDir(archive)
	if e != nil || len(files) != 0 {
		t.Fatal("archived wrong revision", files, e)
	}
}

func TestIntegrityMalformedMigrationWritesNothing(t *testing.T) {
	src, dst := t.TempDir(), t.TempDir()
	fixtureFile(t, src, "tasks.json", []byte("[{wrong"))
	fixtureFile(t, src, "preferences.json", []byte(`{"keep":true}`))
	for _, dry := range []bool{true, false} {
		r, e := MigrateLegacyData(src, dst, dry)
		if e != nil || r.Errors < 1 {
			t.Fatal(r, e)
		}
	}
	ls, e := os.ReadDir(dst)
	if e != nil || len(ls) != 0 {
		t.Fatal("malformed source imported files", ls, e)
	}
}

func TestIntegrityOldMisplacedJavaArrayKeepsNewTasksSeparate(t *testing.T) {
	d := t.TempDir()
	old := []byte("[]\n")
	fixtureFile(t, d, "tasks.json", old)
	c, e := NewTaskCenter(d)
	if e != nil {
		t.Fatal(e)
	}
	in := writeOcrPNG(t, t.TempDir(), "a.png", 8, 8)
	task, e := c.Create("当前队列", processSpec(), []File{in}, t.TempDir(), true, "manual")
	if e != nil {
		c.Close()
		t.Fatal(e)
	}
	c.Close()
	original, e := os.ReadFile(filepath.Join(d, "tasks.json"))
	if e != nil || !bytes.Equal(original, old) {
		t.Fatal("Java bytes were overwritten")
	}
	fresh, e := NewTaskCenter(d)
	if e != nil {
		t.Fatal(e)
	}
	defer fresh.Close()
	if _, ok := fresh.Get(task.ID); !ok {
		t.Fatal("could not reopen new task")
	}
}

func TestIntegrityTIFFQualityReportDisclosesPerPageScope(t *testing.T) {
	src := fixtureFile(t, t.TempDir(), "两页.tif", pairedTIFF())
	for _, n := range []int{1, 2} {
		out, e := RunQc([]File{src}, QcOptions{MaxPages: n}, t.TempDir(), func(string) {}, nil)
		if e != nil || len(out.Files) != 1 || out.Files[0].Pages != 2 {
			t.Fatal(out, e)
		}
		seen := map[string]bool{}
		for _, x := range out.Files[0].Checks {
			seen[x.Name] = true
		}
		if !seen["第1页 完整性"] || seen["第2页 完整性"] != (n == 2) || seen["逐页检测范围"] != (n == 1) {
			t.Fatal(seen)
		}
	}
}
