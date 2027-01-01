package core

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"image"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Two classic TIFF pages: distinct dimensions and grey values. Produced
// here without using the program's reader or writer.
func pairedTIFF() []byte {
	const blocks = 2 + 9*12 + 4
	var b bytes.Buffer
	b.Write([]byte{'I', 'I', 42, 0, 8, 0, 0, 0})
	u16 := func(v uint16) { _ = binary.Write(&b, binary.LittleEndian, v) }
	u32 := func(v uint32) { _ = binary.Write(&b, binary.LittleEndian, v) }
	for p := 0; p < 2; p++ {
		w := uint32(2 + p)
		start := uint32(8 + p*blocks)
		pix := uint32(8 + 2*blocks + p*2)
		u16(9)
		for _, v := range [][3]uint32{{256, 4, w}, {257, 4, 1}, {258, 3, 8}, {259, 3, 1}, {262, 3, 1}, {273, 4, pix}, {277, 3, 1}, {278, 4, 1}, {279, 4, w}} {
			u16(uint16(v[0]))
			u16(uint16(v[1]))
			u32(1)
			u32(v[2])
		}
		if p == 0 {
			u32(start + blocks)
		} else {
			u32(0)
		}
	}
	b.Write([]byte{5, 7, 181, 191, 201})
	return b.Bytes()
}

func fixtureFile(t *testing.T, dir, name string, data []byte) File {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	return File{Path: path, Size: int64(len(data)), Kind: kinds[filepath.Ext(name)]}
}

// Optional exports contain only generated test vectors, never input from the desktop app.
func exportStage12Vector(t *testing.T, name string, data []byte) {
	t.Helper()
	dir := os.Getenv("DOCTRANS_STAGE12_VECTOR_DIR")
	if dir == "" {
		return
	}
	if filepath.Base(name) != name || !filepath.IsAbs(dir) {
		t.Fatal("invalid synthetic vector export path")
	}
	out, err := os.OpenFile(filepath.Join(dir, name), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		t.Fatal(err)
	}
	_, werr := out.Write(data)
	cerr := out.Close()
	if werr != nil || cerr != nil {
		t.Fatalf("exporting synthetic vector: %v %v", werr, cerr)
	}
}

func TestIntegrityMultiTIFFKeepAndSingleImageDestination(t *testing.T) {
	original := pairedTIFF()
	src := fixtureFile(t, t.TempDir(), "两页.tif", original)
	noop := func(string) {}
	r, e := ProcessImages([]File{src}, ImageOptions{Format: "keep"}, t.TempDir(), noop, nil)
	if e != nil || r.Pages != 2 || r.Done != 1 {
		t.Fatalf("two complete pages required: %+v %v", r, e)
	}
	got, e := os.ReadFile(filepath.Join(r.Dir, "两页.tiff"))
	if e != nil || !bytes.Equal(got, original) {
		t.Fatal("keep should preserve the complete source")
	}
	exportStage12Vector(t, "two-frames-input.tif", original)
	exportStage12Vector(t, "two-frames-preserved.tiff", got)
	t.Logf("TIFF pages=%d inputSHA256=%x resultSHA256=%x", r.Pages, sha256.Sum256(original), sha256.Sum256(got))
	if _, e = ProcessImages([]File{src}, ImageOptions{Format: "png"}, t.TempDir(), noop, nil); e == nil {
		t.Fatal("single PNG silently accepted two frames")
	}
	b, _ := os.ReadFile(src.Path)
	if sha256.Sum256(b) != sha256.Sum256(original) {
		t.Fatal("source changed")
	}
}

func TestIntegrityTaskLateOutput(t *testing.T) {
	c, e := NewTaskCenter(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	defer c.Close()
	src := writeOcrPNG(t, t.TempDir(), "合同.png", 32, 20)
	task, e := c.Create("图像", processSpec(), []File{src}, t.TempDir(), true, "manual")
	if e != nil {
		t.Fatal(e)
	}
	reserved := filepath.Join(task.OutputDir, task.Items[0].OutputName)
	if e = os.WriteFile(reserved, []byte("user document"), 0600); e != nil {
		t.Fatal(e)
	}
	if e = c.Start(task.ID); e != nil {
		t.Fatal(e)
	}
	got := waitTask(t, c, task.ID, "done", "failed")
	b, _ := os.ReadFile(reserved)
	if string(b) != "user document" || got.Done != 1 || strings.EqualFold(got.Items[0].OutputPath, reserved) {
		t.Fatalf("late name was not preserved; task status=%s output=%s", got.Status, got.Items[0].OutputName)
	}
	f, e := os.Open(got.Items[0].OutputPath)
	if e != nil {
		t.Fatal(e)
	}
	defer f.Close()
	cfg, _, e := image.DecodeConfig(f)
	if e != nil || cfg.Width != 32 || cfg.Height != 20 {
		t.Fatal("new product invalid", cfg, e)
	}
	product, e := os.ReadFile(got.Items[0].OutputPath)
	if e != nil {
		t.Fatal(e)
	}
	if h := fmt.Sprintf("%x", sha256.Sum256(product)); h != got.Items[0].OutputSHA256 {
		t.Fatalf("task receipt digest %s != %s", h, got.Items[0].OutputSHA256)
	}
	t.Logf("reserved file SHA256=%x; new artifact %q SHA256=%s", sha256.Sum256(b), got.Items[0].OutputName, got.Items[0].OutputSHA256)
}

func TestIntegrityLegacyArrayLoadsWithoutScheduling(t *testing.T) {
	for _, v := range []string{"[]", `[{"id":"j-01","name":"历史","status":"RUNNING","createdAt":1700000000000,"files":[{"path":"old/a.tif","name":"a.tif","status":"SUCCESS","outputPath":"old/a.pdf"}]}]`} {
		src, dst := t.TempDir(), t.TempDir()
		f := fixtureFile(t, src, "tasks.json", []byte(v))
		p, e := MigrateLegacyData(src, dst, true)
		if e != nil || p.Errors != 0 {
			t.Fatal(p, e)
		}
		r, e := MigrateLegacyData(src, dst, false)
		if e != nil || r.Errors != 0 {
			t.Fatal(r, e)
		}
		c, e := NewTaskCenter(dst)
		if e != nil {
			t.Fatalf("new session cannot open: %v", e)
		}
		if v != "[]" {
			ts := c.List()
			if len(ts) != 1 || ts[0].Name != "历史" || ts[0].Done != 1 {
				t.Fatalf("history not preserved: %+v", ts)
			}
			if e = c.Start(ts[0].ID); e == nil {
				t.Fatal("legacy inputs must never run as a new Go task")
			}
		}
		c.Close()
		b, _ := os.ReadFile(f.Path)
		if string(b) != v {
			t.Fatal("modified legacy store")
		}
	}
}

func mixedFixture() []byte {
	var doc bytes.Buffer
	doc.WriteString("%PDF-1.4\n")
	objs := []string{
		"<< /Type /Catalog /Pages 2 0 R >>", "<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 120 90] /Resources << /XObject << /ImA 5 0 R /ImB 6 0 R >> /Font << /F1 7 0 R >> >> /Contents 4 0 R >>",
		"", "", "", "<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>"}
	stream := func(dic, data string) string {
		return fmt.Sprintf("<< %s /Length %d >>\nstream\n%s\nendstream", dic, len(data), data)
	}
	objs[3] = stream("", "q 30 0 0 30 0 0 cm /ImA Do Q q 30 0 0 30 90 0 cm /ImB Do Q BT /F1 12 Tf 20 60 Td (KEEP TEXT) Tj ET")
	objs[4] = stream("/Type /XObject /Subtype /Image /Width 2 /Height 1 /ColorSpace /DeviceRGB /BitsPerComponent 8", string([]byte{255, 0, 0, 255, 0, 0}))
	objs[5] = stream("/Type /XObject /Subtype /Image /Width 1 /Height 1 /ColorSpace /DeviceRGB /BitsPerComponent 8", string([]byte{0, 0, 255}))
	offsets := []int{0}
	for i, v := range objs {
		offsets = append(offsets, doc.Len())
		fmt.Fprintf(&doc, "%d 0 obj\n%s\nendobj\n", i+1, v)
	}
	x := doc.Len()
	fmt.Fprintf(&doc, "xref\n0 %d\n0000000000 65535 f \n", len(offsets))
	for _, off := range offsets[1:] {
		fmt.Fprintf(&doc, "%010d 00000 n \n", off)
	}
	fmt.Fprintf(&doc, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(offsets), x)
	return doc.Bytes()
}

func TestIntegrityMixedPDFAllPaint(t *testing.T) {
	src := fixtureFile(t, t.TempDir(), "混排.pdf", mixedFixture())
	r, e := RunOfd([]File{src}, OfdOptions{Mode: "single", DPI: 150}, t.TempDir(), nil, func(string) {}, nil)
	if e != nil {
		t.Fatal(e)
	}
	if r.Done != 1 || r.Pages != 1 {
		t.Fatal(r)
	}
	output, e := os.ReadFile(filepath.Join(r.Dir, "混排.ofd"))
	if e != nil {
		t.Fatal(e)
	}
	if e = validateOFD(output, 1); e != nil {
		t.Fatal(e)
	}
	exportStage12Vector(t, "mixed-two-pictures-and-text.pdf", mixedFixture())
	exportStage12Vector(t, "mixed-whole-page.ofd", output)
	resource := unzipText(t, output, "Doc_0/Res/page_0.png")
	exportStage12Vector(t, "mixed-whole-page.png", []byte(resource))
	img, _, e := image.Decode(strings.NewReader(resource))
	if e != nil {
		t.Fatal(e)
	}
	b := img.Bounds()
	red, blue, ink := 0, 0, 0
	for y := 0; y < b.Dy(); y++ {
		for x := 0; x < b.Dx(); x++ {
			r, g, bl, _ := img.At(x, y).RGBA()
			if y > b.Dy()*2/3 && x < b.Dx()/3 && r > 40000 && g < 20000 && bl < 20000 {
				red++
			}
			if y > b.Dy()*2/3 && x > b.Dx()*2/3 && bl > 40000 && r < 20000 && g < 20000 {
				blue++
			}
			if y < b.Dy()/2 && r < 22000 && g < 22000 && bl < 22000 {
				ink++
			}
		}
	}
	t.Logf("mixed PDF encoded as OFD: pages=%d bitmap=%v red=%d blue=%d text=%d sourceSHA256=%x ofdSHA256=%x", r.Pages, b, red, blue, ink, sha256.Sum256(mixedFixture()), sha256.Sum256(output))
	if red < 10 || blue < 10 || ink < 10 {
		t.Fatalf("whole page lost content: %v red=%d blue=%d text=%d", b, red, blue, ink)
	}
}

func TestIntegrityWatchReplacedFilePreserved(t *testing.T) {
	h := newWatchHarness(t)
	defer h.center.Close()
	src, out, archive := t.TempDir(), t.TempDir(), t.TempDir()
	rule, e := h.watch.SaveRule(WatchRule{SourceDir: src, OutputDir: out, Spec: processSpec(), Enabled: true, ScanIntervalSec: 10, StableScans: 1, MaxAttempts: 3, Disposition: "move", ProcessedDir: archive})
	if e != nil {
		t.Fatal(e)
	}
	f := fixtureFile(t, src, "a.png", []byte("v1"))
	info, _ := os.Stat(f.Path)
	if n, e := h.watch.ScanNow(rule.ID); e != nil || n != 1 {
		t.Fatal(n, e)
	}
	h.waitIdle(t)
	if e = os.WriteFile(f.Path, []byte("v2"), 0600); e != nil {
		t.Fatal(e)
	}
	if e = os.Chtimes(f.Path, info.ModTime(), info.ModTime()); e != nil {
		t.Fatal(e)
	}
	h.watch.reconcile(&rule)
	if b, e := os.ReadFile(f.Path); e != nil || string(b) != "v2" {
		t.Fatal("replacement must remain in the source folder", e)
	}
	if _, e = os.Stat(filepath.Join(archive, "a.png")); !os.IsNotExist(e) {
		t.Fatal("archived a different revision", e)
	}
}
