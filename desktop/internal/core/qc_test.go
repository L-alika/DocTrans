package core

import (
	"bytes"
	"image"
	"image/color"
	"image/jpeg"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// sharpTextImage draws crisp black bars like text lines on white.
func sharpTextImage(w, h int) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetNRGBA(x, y, color.NRGBA{255, 255, 255, 255})
		}
	}
	for line := 0; line < h/40; line++ {
		y0 := 20 + line*40
		for x := 40; x < w-40; x += 18 {
			for y := y0; y < y0+16 && y < h; y++ {
				for dx := 0; dx < 10; dx++ {
					img.SetNRGBA(x+dx, y, color.NRGBA{0, 0, 0, 255})
				}
			}
		}
	}
	return img
}

// blurredImage renders the text pattern tiny and upscales it with
// bilinear interpolation, so every edge is spread over many pixels
// like an out-of-focus scan.
func blurredImage(w, h int) *image.NRGBA {
	small := sharpTextImage(w/6, h/6)
	sw, sh := small.Bounds().Dx(), small.Bounds().Dy()
	out := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		sy := float64(y) * float64(sh-1) / float64(h-1)
		y0, fy := int(sy), sy-float64(int(sy))
		y1 := min(sh-1, y0+1)
		for x := 0; x < w; x++ {
			sx := float64(x) * float64(sw-1) / float64(w-1)
			x0, fx := int(sx), sx-float64(int(sx))
			x1 := min(sw-1, x0+1)
			v := func(px, py int) float64 { return float64(small.NRGBAAt(px, py).R) }
			g := v(x0, y0)*(1-fx)*(1-fy) + v(x1, y0)*fx*(1-fy) +
				v(x0, y1)*(1-fx)*fy + v(x1, y1)*fx*fy
			out.SetNRGBA(x, y, color.NRGBA{uint8(g), uint8(g), uint8(g), 255})
		}
	}
	return out
}

func writeJPEG(t *testing.T, dir, name string, img image.Image, dpi int) File {
	t.Helper()
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 92}); err != nil {
		t.Fatal(err)
	}
	data := buf.Bytes()
	if dpi > 0 {
		var err error
		data, err = setDensity(data, "jpeg", dpi)
		if err != nil {
			t.Fatal(err)
		}
	}
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	return File{Path: path, Kind: "图片", Size: int64(len(data))}
}

func qcCheckNamed(r QcFileResult, substr string) *QcCheck {
	for i := range r.Checks {
		if strings.Contains(r.Checks[i].Name, substr) {
			return &r.Checks[i]
		}
	}
	return nil
}

func TestQcDetectsBlankBlurLowDpiAndPassesSharp(t *testing.T) {
	dir := t.TempDir()
	sharp := sharpTextImage(1240, 1754) // A4 at 150dpi pixels, tagged 300
	blank := image.NewNRGBA(image.Rect(0, 0, 1240, 1754))
	for i := range blank.Pix {
		blank.Pix[i] = 255
	}
	files := []File{
		writeJPEG(t, dir, "sharp.jpg", sharp, 300),
		writeJPEG(t, dir, "blank.jpg", blank, 300),
		writeJPEG(t, dir, "blur.jpg", blurredImage(800, 1000), 300),
		writeJPEG(t, dir, "lowdpi.jpg", sharp, 72),
		writeJPEG(t, dir, "nodpi.jpg", sharp, 0),
	}
	out := t.TempDir()
	report, err := RunQc(files, QcOptions{}, out, func(string) {}, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range report.Files {
		t.Logf("%s -> %s", f.Name, f.Status)
		for _, c := range f.Checks {
			t.Logf("  %s %s %s %s", c.Name, c.Status, c.Measured, c.Message)
		}
	}
	byName := map[string]QcFileResult{}
	for _, f := range report.Files {
		byName[f.Name] = f
	}
	if got := byName["sharp.jpg"].Status; got != "PASS" {
		t.Errorf("sharp scan should PASS, got %s", got)
	}
	if c := qcCheckNamed(byName["blank.jpg"], "空白"); c == nil || c.Status != "FAIL" {
		t.Errorf("blank page not FAIL: %+v", byName["blank.jpg"].Checks)
	}
	if c := qcCheckNamed(byName["blur.jpg"], "模糊"); c == nil || c.Status != "FAIL" {
		t.Errorf("blurred page not FAIL: %+v", byName["blur.jpg"].Checks)
	}
	if c := qcCheckNamed(byName["lowdpi.jpg"], "分辨率"); c == nil || c.Status != "FAIL" ||
		!strings.Contains(c.Measured, "72 DPI") {
		t.Errorf("72 DPI not FAIL: %+v", c)
	}
	if c := qcCheckNamed(byName["nodpi.jpg"], "分辨率"); c == nil || c.Status != "WARN" {
		t.Errorf("missing DPI metadata should WARN, got %+v", c)
	}
	if report.Total != 5 || report.Pass != 1 || report.Fail != 3 || report.Warn != 1 {
		t.Errorf("summary = %+v", report)
	}
	csv, err := os.ReadFile(filepath.Join(report.Dir, "质检报告.csv"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(csv, []byte("\xEF\xBB\xBF")) || !strings.Contains(string(csv), "blank.jpg") {
		t.Error("CSV report missing BOM or rows")
	}
	// Originals untouched.
	for _, f := range files {
		info, err := os.Stat(f.Path)
		if err != nil || info.Size() != f.Size {
			t.Errorf("original changed: %s", f.Path)
		}
	}
}

func TestQcThresholdsAdjustableAndValidated(t *testing.T) {
	dir := t.TempDir()
	file := writeJPEG(t, dir, "scan.jpg", sharpTextImage(800, 1000), 180)
	// 180 DPI: WARN under defaults, PASS when warn line drops to 150.
	report, err := RunQc([]File{file}, QcOptions{}, t.TempDir(), func(string) {}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if report.Files[0].Status != "WARN" {
		t.Fatalf("180 DPI default = %s, want WARN", report.Files[0].Status)
	}
	report, err = RunQc([]File{file}, QcOptions{DpiWarn: 150, DpiFail: 100},
		t.TempDir(), func(string) {}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if report.Files[0].Status != "PASS" {
		t.Fatalf("180 DPI relaxed = %s, want PASS", report.Files[0].Status)
	}
	if _, err := RunQc([]File{file}, QcOptions{DpiWarn: 100, DpiFail: 200},
		t.TempDir(), func(string) {}, nil); err == nil {
		t.Error("inverted DPI thresholds accepted")
	}
}

func TestQcBadFilesAreIsolated(t *testing.T) {
	dir := t.TempDir()
	good := writeJPEG(t, dir, "good.jpg", sharpTextImage(800, 1000), 300)
	badPath := filepath.Join(dir, "fake.jpg")
	if err := os.WriteFile(badPath, []byte("not an image at all........"), 0600); err != nil {
		t.Fatal(err)
	}
	mismatch := writeJPEG(t, dir, "actually-jpeg.png", sharpTextImage(800, 1000), 300)
	files := []File{good,
		{Path: badPath, Kind: "图片", Size: 27},
		mismatch,
		{Path: filepath.Join(dir, "gone.jpg"), Kind: "图片", Size: 10},
	}
	report, err := RunQc(files, QcOptions{}, t.TempDir(), func(string) {}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if report.Pass != 1 || report.Fail != 3 {
		t.Fatalf("summary = %+v", report)
	}
	// Cancel removes the report folder.
	out := t.TempDir()
	if _, err := RunQc(files, QcOptions{}, out, func(string) {},
		func() bool { return true }); err == nil {
		t.Error("cancelled QC succeeded")
	}
	entries, _ := os.ReadDir(out)
	if len(entries) != 0 {
		t.Errorf("cancel left %d entries", len(entries))
	}
}

func TestQcPdfEmbeddedImage(t *testing.T) {
	// Build a scanned PDF through the double-layer builder: one sharp
	// page image at A4/300dpi pixels, one blank page.
	dir := t.TempDir()
	sharpJPEG, err := encodeJPEG(sharpTextImage(2480, 3508))
	if err != nil {
		t.Fatal(err)
	}
	blank := image.NewNRGBA(image.Rect(0, 0, 2480, 3508))
	for i := range blank.Pix {
		blank.Pix[i] = 255
	}
	blankJPEG, err := encodeJPEG(blank)
	if err != nil {
		t.Fatal(err)
	}
	pdf, err := buildDoubleLayerPDF([]ocrPage{
		{jpegData: sharpJPEG, imgW: 2480, imgH: 3508, pageW: 595.28, pageH: 841.89},
		{jpegData: blankJPEG, imgW: 2480, imgH: 3508, pageW: 595.28, pageH: 841.89},
	})
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "scan.pdf")
	if err := os.WriteFile(path, pdf, 0600); err != nil {
		t.Fatal(err)
	}
	report, err := RunQc([]File{{Path: path, Kind: "PDF", Size: int64(len(pdf))}},
		QcOptions{}, t.TempDir(), func(string) {}, nil)
	if err != nil {
		t.Fatal(err)
	}
	r := report.Files[0]
	for _, c := range r.Checks {
		t.Logf("%s %s %s %s", c.Name, c.Status, c.Measured, c.Message)
	}
	if r.Pages != 2 {
		t.Errorf("pages = %d", r.Pages)
	}
	if c := qcCheckNamed(r, "第2页 空白"); c == nil || c.Status != "FAIL" {
		t.Errorf("blank PDF page not detected: %+v", r.Checks)
	}
	if c := qcCheckNamed(r, "分辨率"); c == nil || c.Status != "PASS" {
		t.Errorf("300 DPI embedded scan should PASS resolution: %+v", c)
	}
}

func TestImageDPIReaders(t *testing.T) {
	// PNG pHYs via setDensity.
	img := sharpTextImage(100, 100)
	pngFile := writePNG(t, t.TempDir(), "a.png", 100, 100, func(x, y int) color.NRGBA {
		return img.NRGBAAt(x, y)
	})
	data, _ := os.ReadFile(pngFile.Path)
	data, err := setDensity(data, "png", 200)
	if err != nil {
		t.Fatal(err)
	}
	if dpi, ok := imageDPI(data, "png"); !ok || dpi < 199 || dpi > 201 {
		t.Errorf("png dpi = %v %v", dpi, ok)
	}
	// Noise image is sharp (high Laplacian variance), not blank.
	rng := rand.New(rand.NewSource(1))
	noise := image.NewNRGBA(image.Rect(0, 0, 400, 400))
	for y := 0; y < 400; y++ {
		for x := 0; x < 400; x++ {
			g := uint8(rng.Intn(256))
			noise.SetNRGBA(x, y, color.NRGBA{g, g, g, 255})
		}
	}
	checks := pageQualityChecks(noise, "", QcOptions{}.withDefaults())
	if len(checks) != 1 || checks[0].Status != "PASS" {
		t.Errorf("noise checks = %+v", checks)
	}
}
