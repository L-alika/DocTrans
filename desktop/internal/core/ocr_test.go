package core

import (
	"bytes"
	"compress/zlib"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type fakeEngine struct {
	items []OcrItem
	err   error
	calls int
}

func (f *fakeEngine) Recognize(string) ([]OcrItem, error) {
	f.calls++
	return f.items, f.err
}
func (f *fakeEngine) Close() {}

func conf(v float64) *float64 { return &v }

func writeOcrPNG(t *testing.T, dir, name string, w, h int) File {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetNRGBA(x, y, color.NRGBA{255, 255, 255, 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, buf.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	return File{Path: path, Size: int64(buf.Len())}
}

func inflateStreams(t *testing.T, pdf []byte) string {
	t.Helper()
	var all strings.Builder
	rest := pdf
	for {
		i := bytes.Index(rest, []byte("stream\n"))
		if i < 0 {
			break
		}
		rest = rest[i+7:]
		j := bytes.Index(rest, []byte("\nendstream"))
		if j < 0 {
			break
		}
		r, err := zlib.NewReader(bytes.NewReader(rest[:j]))
		if err == nil {
			data, _ := io.ReadAll(r)
			r.Close()
			all.Write(data)
			all.WriteByte('\n')
		}
		rest = rest[j+10:]
	}
	return all.String()
}

func TestOcrBatchBuildsDoubleLayerPDF(t *testing.T) {
	dir := t.TempDir()
	src := writeOcrPNG(t, dir, "scan.png", 1240, 1754)
	engine := &fakeEngine{items: []OcrItem{
		{Text: "档案验收单", Box: [][2]float64{{100, 100}, {500, 100}, {500, 160}, {100, 160}}, Confidence: conf(0.99)},
		{Text: "档号2026", Box: [][2]float64{{100, 300}, {400, 300}, {400, 350}, {100, 350}}, Confidence: conf(0.98)},
	}}
	result, err := RunOcr([]File{src}, OcrOptions{DPI: 300}, dir, engine,
		func(string) {}, func() bool { return false })
	if err != nil {
		t.Fatal(err)
	}
	if result.Done != 1 || result.Pages != 1 {
		t.Fatalf("result = %+v", result)
	}
	pdf, err := os.ReadFile(filepath.Join(result.Dir, "scan.pdf"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(pdf, []byte("%PDF-")) || !bytes.Contains(pdf, []byte("/ToUnicode")) ||
		!bytes.Contains(pdf, []byte("/DCTDecode")) {
		t.Fatal("output is not a double-layer PDF")
	}
	streams := inflateStreams(t, pdf)
	if !strings.Contains(streams, "3 Tr") {
		t.Fatal("text layer is not invisible (rendering mode 3)")
	}
	// ToUnicode must map CIDs back to the Chinese code points.
	for _, r := range "档案验收单档号" {
		if !strings.Contains(streams, fmt.Sprintf("<%04X>", r)) {
			t.Fatalf("ToUnicode missing U+%04X in:\n%s", r, streams)
		}
	}
}

func TestOcrFailureIsolationAndCancel(t *testing.T) {
	dir := t.TempDir()
	good := writeOcrPNG(t, dir, "a.png", 200, 200)
	badPath := filepath.Join(dir, "b.png")
	os.WriteFile(badPath, []byte("not an image"), 0600)
	bad := File{Path: badPath, Size: 12}
	engine := &fakeEngine{items: []OcrItem{
		{Text: "测试", Box: [][2]float64{{10, 10}, {100, 10}, {100, 40}, {10, 40}}, Confidence: conf(0.9)}}}
	result, err := RunOcr([]File{bad, good, good}, OcrOptions{}, dir, engine,
		func(string) {}, func() bool { return false })
	if err != nil {
		t.Fatal(err)
	}
	if result.Done != 2 || result.Failed != 1 {
		t.Fatalf("result = %+v", result)
	}
	// Same-name outputs get suffixes.
	if _, err := os.Stat(filepath.Join(result.Dir, "a-2.pdf")); err != nil {
		t.Fatal("missing de-duplicated output a-2.pdf")
	}
	// Cancel removes the whole result folder.
	before, _ := filepath.Glob(filepath.Join(dir, "DocTrans-*"))
	if _, err := RunOcr([]File{good}, OcrOptions{}, dir, engine,
		func(string) {}, func() bool { return true }); err == nil {
		t.Fatal("cancel should error")
	}
	after, _ := filepath.Glob(filepath.Join(dir, "DocTrans-*"))
	if len(after) != len(before) {
		t.Fatal("cancel left a result folder behind")
	}
	// Missing engine is a clear error, never fake success.
	if _, err := RunOcr([]File{good}, OcrOptions{}, dir, nil,
		func(string) {}, func() bool { return false }); err == nil {
		t.Fatal("nil engine should error")
	}
}

func TestTextPlacement(t *testing.T) {
	// Box covering the top-left quarter of a 1000x1000 image on a
	// 500x500pt page: x=50, baseline near y=500-125.
	x, y, size, hScale, ok := textPlacement(
		[][2]float64{{100, 100}, {600, 100}, {600, 250}, {100, 250}},
		1000, 1000, 500, 500, 5)
	if !ok || x != 50 || math.Abs(size-67.5) > 0.01 {
		t.Fatalf("x=%v y=%v size=%v ok=%v", x, y, size, ok)
	}
	if y < 375 || y > 390 {
		t.Fatalf("baseline y=%v, want near 383", y)
	}
	// Natural width 5*67.5=337.5pt stretched to box width 250pt.
	if math.Abs(hScale-74.07) > 0.1 {
		t.Fatalf("hScale=%v", hScale)
	}
	if _, _, _, _, ok := textPlacement(nil, 100, 100, 100, 100, 1); ok {
		t.Fatal("empty box should not place")
	}
}

func TestDeskewAngleConservative(t *testing.T) {
	tilted := func(deg float64, n int, c float64) []OcrItem {
		rad := deg * math.Pi / 180
		var items []OcrItem
		for i := 0; i < n; i++ {
			y := float64(100 + i*100)
			items = append(items, OcrItem{Text: "一行足够长的档案文字内容", Confidence: conf(c),
				Box: [][2]float64{{100, y}, {100 + 600*math.Cos(rad), y + 600*math.Sin(rad)},
					{100 + 600*math.Cos(rad), y + 600*math.Sin(rad) + 40}, {100, y + 40}}})
		}
		return items
	}
	if got := deskewAngle(tilted(3, 4, 0.95)); math.Abs(got+3) > 0.2 {
		t.Fatalf("3 degree tilt: correction %v", got)
	}
	if got := deskewAngle(tilted(0.3, 4, 0.95)); got != 0 {
		t.Fatalf("near-straight scan must not rotate, got %v", got)
	}
	if got := deskewAngle(tilted(3, 2, 0.95)); got != 0 {
		t.Fatalf("two boxes are not enough evidence, got %v", got)
	}
	if got := deskewAngle(tilted(3, 4, 0.5)); got != 0 {
		t.Fatalf("low confidence must not rotate, got %v", got)
	}
	if got := deskewAngle(tilted(20, 4, 0.95)); got != 0 {
		t.Fatalf("large angle is orientation, not skew, got %v", got)
	}
}

func TestModelVersionFallback(t *testing.T) {
	dir := t.TempDir()
	if v := modelVersionIn(dir); v != "" {
		t.Fatalf("empty dir version %q", v)
	}
	write := func(name string, size int) {
		os.WriteFile(filepath.Join(dir, name), bytes.Repeat([]byte("x"), size), 0600)
	}
	// LFS pointers do not count as models.
	os.WriteFile(filepath.Join(dir, "ch_PP-OCRv6_medium_det_infer.onnx"),
		[]byte("version https://git-lfs.github.com/spec/v1\noid sha256:abc\nsize 123\n"), 0600)
	write("ch_PP-OCRv6_medium_rec_infer.onnx", 2048)
	write("ch_PP-OCRv5_mobile_det_infer.onnx", 2048)
	write("ch_PP-OCRv5_mobile_rec_infer.onnx", 2048)
	if v := modelVersionIn(dir); v != "v5" {
		t.Fatalf("want v5 fallback, got %q", v)
	}
	write("ch_PP-OCRv6_medium_det_infer.onnx", 2048)
	if v := modelVersionIn(dir); v != "v6" {
		t.Fatalf("want v6 preferred, got %q", v)
	}
}
