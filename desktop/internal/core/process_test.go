package core

import (
	"bytes"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writePNG(t *testing.T, dir, name string, w, h int, fill func(x, y int) color.NRGBA) File {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetNRGBA(x, y, fill(x, y))
		}
	}
	path := filepath.Join(dir, name)
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(f, img); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	return File{Path: path, Kind: "图片", Size: info.Size()}
}

func decodeFile(t *testing.T, path string) image.Image {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	return img
}

func TestProcessImagesConvertResizeGray(t *testing.T) {
	dir := t.TempDir()
	src := writePNG(t, dir, "scan.png", 200, 100, func(x, y int) color.NRGBA {
		return color.NRGBA{uint8(x), 40, 200, 255}
	})
	out := t.TempDir()
	res, err := ProcessImages([]File{src}, ImageOptions{
		Format: "jpeg", Quality: 80, MaxWidth: 100, DPI: 300, Gray: true,
	}, out, func(string) {}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if res.Done != 1 || res.Failed != 0 {
		t.Fatalf("done=%d failed=%d", res.Done, res.Failed)
	}
	img := decodeFile(t, filepath.Join(res.Dir, "scan.jpg"))
	if img.Bounds().Dx() != 100 || img.Bounds().Dy() != 50 {
		t.Fatalf("size=%v", img.Bounds())
	}
	r, g, b, _ := img.At(50, 25).RGBA()
	if r != g || g != b {
		t.Fatalf("not gray: %d %d %d", r, g, b)
	}
	data, _ := os.ReadFile(filepath.Join(res.Dir, "scan.jpg"))
	if data[13] != 1 || int(data[14])<<8|int(data[15]) != 300 {
		t.Fatal("DPI not recorded")
	}
	if _, err := os.Stat(src.Path); err != nil {
		t.Fatal("original removed")
	}
}

func TestProcessImagesTrimAndEnhance(t *testing.T) {
	dir := t.TempDir()
	src := writePNG(t, dir, "page.png", 120, 120, func(x, y int) color.NRGBA {
		if x >= 40 && x < 80 && y >= 40 && y < 80 {
			return color.NRGBA{150, 150, 150, 255}
		}
		return color.NRGBA{255, 255, 255, 255}
	})
	res, err := ProcessImages([]File{src}, ImageOptions{
		Format: "png", Trim: true, Enhance: true,
	}, t.TempDir(), func(string) {}, nil)
	if err != nil {
		t.Fatal(err)
	}
	img := decodeFile(t, filepath.Join(res.Dir, "page.png"))
	if img.Bounds().Dx() >= 120 || img.Bounds().Dy() >= 120 {
		t.Fatalf("not trimmed: %v", img.Bounds())
	}
}

func TestProcessImagesFailureIsolationAndDedup(t *testing.T) {
	dir := t.TempDir()
	good := writePNG(t, dir, "a.png", 20, 20, func(x, y int) color.NRGBA {
		return color.NRGBA{10, 20, 30, 255}
	})
	sub := filepath.Join(dir, "sub")
	os.MkdirAll(sub, 0700)
	same := writePNG(t, sub, "a.png", 20, 20, func(x, y int) color.NRGBA {
		return color.NRGBA{90, 20, 30, 255}
	})
	badPath := filepath.Join(dir, "bad.png")
	os.WriteFile(badPath, []byte("not an image"), 0600)
	info, _ := os.Stat(badPath)
	bad := File{Path: badPath, Kind: "图片", Size: info.Size()}

	res, err := ProcessImages([]File{good, bad, same}, ImageOptions{Format: "keep"},
		t.TempDir(), func(string) {}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if res.Done != 2 || res.Failed != 1 {
		t.Fatalf("done=%d failed=%d msg=%s", res.Done, res.Failed, res.Message)
	}
	for _, name := range []string{"a.png", "a-2.png"} {
		if _, err := os.Stat(filepath.Join(res.Dir, name)); err != nil {
			t.Fatal(name, err)
		}
	}
	if !strings.Contains(res.Message, "bad.png") {
		t.Fatalf("failure not reported: %s", res.Message)
	}
}

func TestProcessImagesCancelAndValidation(t *testing.T) {
	dir := t.TempDir()
	src := writePNG(t, dir, "a.png", 20, 20, func(x, y int) color.NRGBA {
		return color.NRGBA{0, 0, 0, 255}
	})
	out := t.TempDir()
	if _, err := ProcessImages([]File{src}, ImageOptions{Format: "keep"}, out,
		func(string) {}, func() bool { return true }); err == nil {
		t.Fatal("cancel should fail")
	}
	entries, _ := os.ReadDir(out)
	if len(entries) != 0 {
		t.Fatal("cancel left results behind")
	}
	if _, err := ProcessImages([]File{src}, ImageOptions{Format: "gif"}, out,
		func(string) {}, nil); err == nil {
		t.Fatal("bad format should fail")
	}
}

func TestJPEGExifOrientation(t *testing.T) {
	img := image.NewNRGBA(image.Rect(0, 0, 40, 20))
	for y := 0; y < 20; y++ {
		for x := 0; x < 40; x++ {
			img.SetNRGBA(x, y, color.NRGBA{200, 100, 50, 255})
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, nil); err != nil {
		t.Fatal(err)
	}
	// Insert a minimal EXIF APP1 segment with orientation=6 (rotate 90 CW).
	exif := []byte("Exif\x00\x00II*\x00\x08\x00\x00\x00\x01\x00\x12\x01\x03\x00\x01\x00\x00\x00\x06\x00\x00\x00\x00\x00\x00\x00")
	segLen := len(exif) + 2
	seg := append([]byte{0xff, 0xe1, byte(segLen >> 8), byte(segLen)}, exif...)
	data := append([]byte{0xff, 0xd8}, append(seg, buf.Bytes()[2:]...)...)
	if got := jpegOrientation(data); got != 6 {
		t.Fatalf("orientation=%d", got)
	}
	decoded, kind, err := decodeImage(data)
	if err != nil || kind != "jpeg" {
		t.Fatal(kind, err)
	}
	if decoded.Bounds().Dx() != 20 || decoded.Bounds().Dy() != 40 {
		t.Fatalf("not rotated upright: %v", decoded.Bounds())
	}
}
