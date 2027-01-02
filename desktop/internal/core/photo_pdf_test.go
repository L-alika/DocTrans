package core

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A synthetic, progressive 96x64 JPEG with red/green/blue/yellow quadrants.
// Generated with Pillow: RGB (225,25,30), (20,190,50), (25,65,205),
// (235,205,30); save(quality=94, subsampling=0, progressive=True).
const progressiveQuadrants = "/9j/4AAQSkZJRgABAQAAAQABAAD/2wBDAAIBAQIBAQICAgICAgICAwUDAwMDAwYEBAMFBwYHBwcGBwcICQsJCAgKCAcHCg0KCgsMDAwMBwkODw0MDgsMDAz/2wBDAQICAgMDAwYDAwYMCAcIDAwMDAwMDAwMDAwMDAwMDAwMDAwMDAwMDAwMDAwMDAwMDAwMDAwMDAwMDAwMDAwMDAz/wgARCABAAGADAREAAhEBAxEB/8QAFgABAQEAAAAAAAAAAAAAAAAAAAcI/8QAGQEBAQEBAQEAAAAAAAAAAAAAAAkHBQgG/9oADAMBAAIQAxAAAAGU/A+yAABTOXKMAATPqVcAAFM5cowABM+pVwAAUzlyjAAEz6lXAABTOXKMAARP3ZqwAA31KveAABgWqmDgADfUq94AAGBaqYOAAN9Sr3gAAYFqpg4AA31KveAAB//EABQQAQAAAAAAAAAAAAAAAAAAAGD/2gAIAQEAAQUCQf/EABQRAQAAAAAAAAAAAAAAAAAAAGD/2gAIAQMBAT8BQf/EABQRAQAAAAAAAAAAAAAAAAAAAGD/2gAIAQIBAT8BQf/EABQQAQAAAAAAAAAAAAAAAAAAAGD/2gAIAQEABj8CQf/EABQQAQAAAAAAAAAAAAAAAAAAAGD/2gAIAQEAAT8hQf/aAAwDAQACAAMAAAAQAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA/8QAFBEBAAAAAAAAAAAAAAAAAAAAYP/aAAgBAwEBPxBB/8QAFBEBAAAAAAAAAAAAAAAAAAAAYP/aAAgBAgEBPxBB/8QAFBABAAAAAAAAAAAAAAAAAAAAYP/aAAgBAQABPxBB/9k="

func cameraPhoto(t *testing.T, o int, bo binary.ByteOrder) []byte {
	t.Helper()
	raw, err := base64.StdEncoding.DecodeString(progressiveQuadrants)
	if err != nil {
		t.Fatal(err)
	}
	// Metadata is not always the first APP block. Keep JPEG fill bytes and
	// an opaque suffix, neither of which should require image recompression.
	tiff := make([]byte, 26)
	copy(tiff, "II")
	if bo == binary.BigEndian {
		copy(tiff, "MM")
	}
	bo.PutUint16(tiff[2:], 42)
	bo.PutUint32(tiff[4:], 8)
	bo.PutUint16(tiff[8:], 1)
	bo.PutUint16(tiff[10:], 0x112)
	bo.PutUint16(tiff[12:], 3)
	bo.PutUint32(tiff[14:], 1)
	bo.PutUint16(tiff[18:], uint16(o))
	seg := append([]byte("Exif\x00\x00"), tiff...)
	out := append([]byte{}, raw[:2]...)
	out = append(out, 0xff, 0xfe, 0, 5, 'a', 'b', 'c', 0xff, 0xff, 0xe1, 0, byte(len(seg)+2))
	out = append(out, seg...)
	out = append(out, raw[2:]...)
	return append(out, []byte("opaque suffix")...)
}

func onlyPhotoStream(t *testing.T, pdf string, n int) []byte {
	t.Helper()
	ctx, err := checkPDFFile(pdf)
	if err != nil {
		t.Fatal(err)
	}
	page, _, attrs, err := ctx.PageDict(n, false)
	if err != nil {
		t.Fatal(err)
	}
	res := attrs.Resources
	if obj, ok := page.Find("Resources"); ok {
		res, err = ctx.DereferenceDict(obj)
		if err != nil {
			t.Fatal(err)
		}
	}
	objects, err := ctx.DereferenceDict(res["XObject"])
	if err != nil || len(objects) != 1 {
		t.Fatalf("image objects: %v %v", objects, err)
	}
	for _, obj := range objects {
		sd, _, err := ctx.DereferenceStreamDict(obj)
		if err != nil || sd == nil {
			t.Fatalf("PDF image stream: %v", err)
		}
		return sd.Raw
	}
	t.Fatal("missing image")
	return nil
}

func TestPhotoPDFTaskKeepsAllCameraOrientations(t *testing.T) {
	in, out := t.TempDir(), t.TempDir()
	c, err := NewTaskCenter(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	var files []File
	var sources [][]byte
	for i := 1; i <= 8; i++ {
		var bo binary.ByteOrder = binary.LittleEndian
		if i%2 == 0 {
			bo = binary.BigEndian
		}
		source := cameraPhoto(t, i, bo)
		files = append(files, fixtureFile(t, in, fmt.Sprintf("手机%d.jpg", i), source))
		sources = append(sources, source)
	}
	files = append(files, writePNG(t, in, "透明.png", 48, 32, func(x, y int) color.NRGBA {
		if x < 24 {
			return color.NRGBA{235, 20, 80, 0}
		}
		return color.NRGBA{0, 0, 255, 128}
	}))
	pngSource, err := os.ReadFile(files[len(files)-1].Path)
	if err != nil {
		t.Fatal(err)
	}
	sources = append(sources, pngSource)
	task, err := c.Create("拍摄顺序", BatchSpec{Op: "convert", ConvertOp: "images"}, files, out, false, "manual")
	if err != nil {
		t.Fatal(err)
	}
	if err = c.Start(task.ID); err != nil {
		t.Fatal(err)
	}
	got := waitTask(t, c, task.ID, "done", "failed")
	if got.Status != "done" || len(got.Products) != 1 || got.Done != 9 || got.Failed != 0 {
		t.Fatalf("task: %+v", got)
	}
	p := got.Products[0]
	if p.Pages != 9 {
		t.Fatalf("reported %d pages", p.Pages)
	}
	expected := [...]string{"RGBY", "GRYB", "YBGR", "BYRG", "RBGY", "BRYG", "YGBR", "GYRB"}
	palette := map[byte]color.RGBA{'R': {225, 25, 30, 255}, 'G': {20, 190, 50, 255}, 'B': {25, 65, 205, 255}, 'Y': {235, 205, 30, 255}, 'W': {255, 255, 255, 255}, 'T': {127, 127, 255, 255}}
	index := 0
	err = visitPDFPages(File{Path: p.Path, Size: p.Bytes}, 72, false, nil, nil, func(im image.Image, pw, ph float64) error {
		if index >= 9 {
			return fmt.Errorf("extra page")
		}
		wantW, wantH := 96, 64
		seq := ""
		if index < 8 {
			seq = expected[index]
		} else {
			wantW, wantH, seq = 48, 32, "WTWT"
		}
		if index >= 4 && index < 8 {
			wantW, wantH = 64, 96
		}
		b := im.Bounds()
		if b.Dx() != wantW || b.Dy() != wantH || pw != float64(wantW) || ph != float64(wantH) {
			t.Errorf("page %d size: %v, %.0fx%.0f; want %dx%d", index+1, b, pw, ph, wantW, wantH)
		}
		for q := 0; q < 4; q++ {
			x, y := b.Min.X+b.Dx()*(1+2*(q%2))/4, b.Min.Y+b.Dy()*(1+2*(q/2))/4
			got := color.RGBAModel.Convert(im.At(x, y)).(color.RGBA)
			want := palette[seq[q]]
			for ch, diff := range []int{int(got.R) - int(want.R), int(got.G) - int(want.G), int(got.B) - int(want.B)} {
				if diff < -10 || diff > 10 {
					t.Errorf("page %d quadrant %d channel %d: %v, want %v", index+1, q, ch, got, want)
					break
				}
			}
		}
		index++
		return nil
	})
	if err != nil || index != 9 {
		t.Fatalf("readback: %d pages %v", index, err)
	}
	for i, source := range sources {
		if b, err := os.ReadFile(files[i].Path); err != nil || !bytes.Equal(b, source) {
			t.Errorf("source %d changed: %v", i+1, err)
		}
		if i < 8 && !bytes.Equal(onlyPhotoStream(t, p.Path, i+1), source) {
			t.Errorf("JPEG page %d was re-encoded or trimmed", i+1)
		}
	}
}

func TestPhotoPDFRejectsIncompleteScanBeforePublishing(t *testing.T) {
	// Use an ordinary baseline JPEG. Its header stays valid when the
	// entropy data is cut; even appending an EOI marker must not certify it.
	img := image.NewGray(image.Rect(0, 0, 160, 91))
	for y := 0; y < 91; y++ {
		for x := 0; x < 160; x++ {
			img.SetGray(x, y, color.Gray{Y: byte((7*x + 13*y) % 256)})
		}
	}
	var encoded bytes.Buffer
	if err := jpeg.Encode(&encoded, img, &jpeg.Options{Quality: 94}); err != nil {
		t.Fatal(err)
	}
	raw := encoded.Bytes()
	sos := bytes.Index(raw, []byte{0xff, 0xda})
	if sos < 0 {
		t.Fatal("missing scan")
	}
	start := sos + 2 + int(binary.BigEndian.Uint16(raw[sos+2:]))
	large := bytes.Clone(raw)
	marker := bytes.Index(large, []byte{0xff, 0xc0})
	if marker < 0 {
		t.Fatal("missing frame")
	}
	binary.BigEndian.PutUint16(large[marker+5:], 12000)
	binary.BigEndian.PutUint16(large[marker+7:], 12000)
	for _, test := range []struct {
		name   string
		src    []byte
		reason string
	}{
		{"unfinished", raw[:start+1], "JPEG"},
		{"premature-end-marker", append(bytes.Clone(raw[:start+1]), 0xff, 0xd9), "JPEG"},
		{"missing-end-marker", raw[:len(raw)-2], "JPEG"},
		{"over-pixel-budget", large, "8000"},
	} {
		t.Run(test.name, func(t *testing.T) {
			in, out := t.TempDir(), t.TempDir()
			good := fixtureFile(t, in, "先选.jpg", raw)
			bad := fixtureFile(t, in, "第二张.jpg", test.src)
			if _, _, err := image.DecodeConfig(bytes.NewReader(test.src)); err != nil {
				t.Fatalf("fixture header: %v", err)
			}
			r, err := Convert([]File{good, bad}, "images", out, func(string) {})
			if err == nil || !strings.Contains(err.Error(), test.reason) || r.Dir != "" {
				t.Errorf("invalid batch was not rejected: %+v %v", r, err)
			}
			items, e := os.ReadDir(out)
			if e != nil || len(items) != 0 {
				t.Errorf("partial delivery: %v %v", items, e)
			}
			for i, f := range []File{good, bad} {
				b, e := os.ReadFile(f.Path)
				if e != nil || !bytes.Equal(b, [][]byte{raw, test.src}[i]) {
					t.Fatal("source changed")
				}
			}
		})
	}
}

func TestPhotoPDFUsesCheckedBytesAfterPreflight(t *testing.T) {
	first := cameraPhoto(t, 6, binary.BigEndian)
	second := cameraPhoto(t, 2, binary.BigEndian)
	source := fixtureFile(t, t.TempDir(), "更新中的扫描.jpg", first)
	edited := false
	r, err := Convert([]File{source}, "images", t.TempDir(), func(step string) {
		if step == "正在生成 PDF…" {
			if e := os.WriteFile(source.Path, second, 0600); e != nil {
				t.Fatal(e)
			}
			edited = true
		}
	})
	if !edited || err != nil {
		t.Fatalf("fixture edit=%t: %v", edited, err)
	}
	if !bytes.Equal(onlyPhotoStream(t, filepath.Join(r.Dir, "images.pdf"), 1), first) {
		t.Fatal("output used a different image than the one checked")
	}
	if b, e := os.ReadFile(source.Path); e != nil || !bytes.Equal(b, second) {
		t.Fatal("conversion reverted an unrelated edit")
	}
}

func TestCameraPhotoMalformedExifDefaultsUpright(t *testing.T) {
	valid := cameraPhoto(t, 6, binary.BigEndian)
	start := bytes.Index(valid, []byte("Exif\x00\x00")) + 6
	for _, alter := range []func([]byte){
		func(b []byte) { copy(b, "??") }, func(b []byte) { binary.BigEndian.PutUint16(b[2:], 123) },
		func(b []byte) { binary.BigEndian.PutUint32(b[4:], 0xfffffff0) }, func(b []byte) { binary.BigEndian.PutUint16(b[12:], 4) },
		func(b []byte) { binary.BigEndian.PutUint32(b[14:], 2) }, func(b []byte) { binary.BigEndian.PutUint16(b[18:], 0) },
	} {
		raw := bytes.Clone(valid)
		alter(raw[start:])
		if got := jpegOrientation(raw); got != 1 {
			t.Errorf("malformed EXIF rotated page: %d", got)
		}
	}
}
