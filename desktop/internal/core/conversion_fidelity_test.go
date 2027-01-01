package core

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"image"
	"image/color"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pdfcpu/pdfcpu/pkg/api"
)

// Exercise the same persisted tasks used by CreateBatchTask. Only the OCR
// model is substituted, so the images it receives can be checked directly.
func fidelityTask(t *testing.T, spec BatchSpec, engine OcrEngine, files ...File) BatchTask {
	t.Helper()
	c, err := NewTaskCenter(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if engine != nil {
		c.engineFactory = func() (OcrEngine, error) { return engine, nil }
	}
	task, err := c.Create("", spec, files, t.TempDir(), false, "manual")
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Start(task.ID); err != nil {
		t.Fatal(err)
	}
	return waitTask(t, c, task.ID, "done", "failed", "paused")
}

func fidelityBytes(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func requireNoProduct(t *testing.T, task BatchTask, reason string) {
	t.Helper()
	entries, err := os.ReadDir(task.OutputDir)
	if err != nil || len(entries) != 0 || task.Status != "failed" || task.Done != 0 || task.Failed != len(task.Items) {
		t.Fatalf("unexpected output or status: %v %+v %v", entries, task, err)
	}
	for _, item := range task.Items {
		if item.OutputPath != "" || !strings.Contains(item.Error, reason) {
			t.Fatalf("wrong failure: %+v", item)
		}
	}
}

func TestFidelitySignatureStopsPDFRewrites(t *testing.T) {
	// Shape-only fixtures exercise the guard, not certificate verification.
	const field = "<< /Type /Annot /Subtype /Widget /Rect [0 0 0 0] /FT /Sig /T (Approval) /V 6 0 R >>"
	const sig = "<< /Type /Sig /Filter /Adobe.PPKLite /ByteRange [0 1 3 4] /Contents <00> >>"
	plain := fixtureFile(t, t.TempDir(), "普通.pdf", mixedFixture())
	for label, data := range map[string][]byte{
		"flagged":       featurePDF("/AcroForm 4 0 R", "<< /Fields [5 0 R] /SigFlags 3 >>", field, sig),
		"noFlags":       featurePDF("/AcroForm 4 0 R", "<< /Fields [5 0 R] >>", field, sig),
		"certified":     featurePDF("/Perms << /DocMDP 4 0 R >>", sig),
		"unsignedField": featurePDF("/AcroForm 4 0 R", "<< /Fields [5 0 R] >>", "<< /Type /Annot /Subtype /Widget /Rect [0 0 0 0] /FT /Sig /T (Approval) >>"),
	} {
		t.Run(label, func(t *testing.T) {
			src := fixtureFile(t, t.TempDir(), "签章.pdf", data)
			for _, op := range []string{"merge", "split", "optimize"} {
				inputs := []File{src}
				if op == "merge" {
					inputs = []File{plain, src}
				}
				task := fidelityTask(t, BatchSpec{Op: "convert", ConvertOp: op}, nil, inputs...)
				requireNoProduct(t, task, "签名")
			}
			q := Queue{jobs: []*Job{{state: State{ID: 1, Status: "done"}, files: []File{src}}}}
			w := httptest.NewRecorder()
			q.Preview(w, httptest.NewRequest("GET", "/preview/1", nil))
			out := t.TempDir()
			res, err := q.Export(1, w.Header().Get("X-Document"), []Edit{{1, 90}}, out)
			if w.Code != 200 || err == nil || !strings.Contains(err.Error(), "签名") || res.Dir != "" {
				t.Fatal(w.Code, res, err)
			}
			if entries, e := os.ReadDir(out); e != nil || len(entries) != 0 || !bytes.Equal(fidelityBytes(t, src.Path), data) {
				t.Fatal("published result or modified source", entries, e)
			}
		})
	}
}

func TestFidelityPDFUsesCheckedCopy(t *testing.T) {
	// The source path is replaced between preflight and pdfcpu opening it.
	original := mixedFixture()
	other := featurePDF("/AcroForm 4 0 R", "<< /Fields [5 0 R] /SigFlags 3 >>", "<< /Type /Annot /Subtype /Widget /Rect [0 0 0 0] /FT /Sig /T (Approval) >>")
	src := fixtureFile(t, t.TempDir(), "same.pdf", original)
	backup := src.Path + ".original"
	result, err := Convert([]File{src}, "split", t.TempDir(), func(step string) {
		if strings.Contains(step, "正在生成") {
			if e := os.Rename(src.Path, backup); e != nil {
				t.Fatal(e)
			}
			fixtureFile(t, filepath.Dir(src.Path), filepath.Base(src.Path), other)
		}
	})
	if err != nil || result.Pages != 1 {
		t.Fatal(result, err)
	}
	ctx, err := api.ReadContextFile(filepath.Join(result.Dir, "same_1.pdf"))
	if err != nil {
		t.Fatal(err)
	}
	_, _, attr, err := ctx.PageDict(1, false)
	if err != nil || ctx.SignatureExist || attr.MediaBox.Width() != 120 ||
		!bytes.Equal(fidelityBytes(t, src.Path), other) || !bytes.Equal(fidelityBytes(t, backup), original) {
		t.Fatal("converted a different file or changed source", err)
	}
}

type fidelityOCR struct{ input []byte }

func (e *fidelityOCR) Close() {}
func (e *fidelityOCR) Recognize(path string) ([]OcrItem, error) {
	var err error
	e.input, err = os.ReadFile(path)
	return []OcrItem{{Text: "X", Box: [][2]float64{{32, 4}, {56, 4}, {56, 24}, {32, 24}}}}, err
}

func TestFidelityTransparentScan(t *testing.T) {
	src := writePNG(t, t.TempDir(), "透明.png", 96, 32, func(x, y int) color.NRGBA {
		switch {
		case x < 32:
			return color.NRGBA{0, 0, 120, 0}
		case x < 64:
			return color.NRGBA{0, 0, 0, 255}
		default:
			return color.NRGBA{255, 0, 0, 128}
		}
	})
	original := fidelityBytes(t, src.Path)
	check := func(t *testing.T, data []byte) {
		t.Helper()
		im, _, e := image.Decode(bytes.NewReader(data))
		if e != nil {
			t.Fatal(e)
		}
		for i, want := range [][3]int{{255, 255, 255}, {0, 0, 0}, {255, 127, 127}} {
			r, g, b, _ := im.At(16+32*i, 16).RGBA()
			got := [3]int{int(r >> 8), int(g >> 8), int(b >> 8)}
			for k, v := range got {
				if v < want[k]-5 || v > want[k]+5 {
					t.Fatalf("region %d RGB=%v want %v", i, got, want)
				}
			}
		}
	}
	for name, spec := range map[string]BatchSpec{
		"jpeg":   processSpec(),
		"png":    {Op: "process", Image: ImageOptions{Format: "png"}},
		"single": {Op: "ofd", Ofd: OfdOptions{Mode: "single"}},
		"double": {Op: "ofd", Ofd: OfdOptions{Mode: "double"}},
		"ocr":    {Op: "ocr"},
	} {
		t.Run(name, func(t *testing.T) {
			engine := new(fidelityOCR)
			task := fidelityTask(t, spec, engine, src)
			if task.Status != "done" || task.Items[0].Pages != 1 {
				t.Fatal(task)
			}
			data := fidelityBytes(t, task.Items[0].OutputPath)
			if spec.needsOcr() {
				check(t, engine.input)
			}
			switch name {
			case "png":
				im := decodeFile(t, task.Items[0].OutputPath)
				_, _, _, a := im.At(16, 16).RGBA()
				_, _, _, half := im.At(80, 16).RGBA()
				if a != 0 || half != 128*257 {
					t.Fatal("lost alpha", a, half)
				}
				return
			case "single", "double":
				data = []byte(unzipText(t, data, "Doc_0/Res/page_0.jpg"))
			case "ocr":
				i := bytes.Index(data, []byte{0xff, 0xd8, 0xff})
				if i < 0 {
					t.Fatal("missing PDF image")
				}
				data = data[i:]
			}
			check(t, data)
		})
	}
	if !bytes.Equal(fidelityBytes(t, src.Path), original) {
		t.Fatal("changed transparent original")
	}
}

// Hand-encoded classic TIFF. Each quadrant has a distinct grey value.
func fidelityTIFF(bo binary.ByteOrder, orientations ...uint16) []byte {
	const w, h, ifdSize = 48, 32, 2 + 10*12 + 4
	var b bytes.Buffer
	put := func(n any) { _ = binary.Write(&b, bo, n) }
	if bo == binary.LittleEndian {
		b.WriteString("II")
	} else {
		b.WriteString("MM")
	}
	put(uint16(42))
	put(uint32(8))
	for i, o := range orientations {
		put(uint16(10))
		start := uint32(8 + len(orientations)*ifdSize + i*w*h)
		for _, v := range [][3]uint32{
			{256, 4, w}, {257, 4, h}, {258, 3, 8}, {259, 3, 1}, {262, 3, 1},
			{273, 4, start}, {274, 3, uint32(o)}, {277, 3, 1}, {278, 4, h}, {279, 4, w * h},
		} {
			put(uint16(v[0]))
			put(uint16(v[1]))
			put(uint32(1))
			if v[1] == 3 {
				put(uint16(v[2]))
				put(uint16(0))
			} else {
				put(v[2])
			}
		}
		next := uint32(8 + (i+1)*ifdSize)
		if i+1 == len(orientations) {
			next = 0
		}
		put(next)
	}
	for range orientations {
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				b.WriteByte(byte(20 + 60*(x/(w/2)+2*(y/(h/2)))))
			}
		}
	}
	return b.Bytes()
}

func TestFidelityTIFFOrientationPerPage(t *testing.T) {
	data := fidelityTIFF(binary.LittleEndian, 1, 2, 3, 4, 5, 6, 7, 8)
	src := fixtureFile(t, t.TempDir(), "八页.tif", data)
	spec := BatchSpec{Op: "ofd", Ofd: OfdOptions{Mode: "single"}}
	task := fidelityTask(t, spec, nil, src)
	if task.Status != "done" || task.Items[0].Pages != 8 {
		t.Fatal(task)
	}
	ofd := fidelityBytes(t, task.Items[0].OutputPath)
	for i, order := range []string{"0123", "1032", "3210", "2301", "0213", "2031", "3120", "1302"} {
		raw := unzipText(t, ofd, fmt.Sprintf("Doc_0/Res/page_%d.jpg", i))
		im, _, e := image.Decode(strings.NewReader(raw))
		if e != nil {
			t.Fatal(e)
		}
		w, h := 48, 32
		if i >= 4 {
			w, h = h, w
		}
		if im.Bounds().Size() != image.Pt(w, h) {
			t.Fatalf("page %d: %v", i+1, im.Bounds())
		}
		for k, ch := range order {
			r, _, _, _ := im.At((1+2*(k%2))*w/4, (1+2*(k/2))*h/4).RGBA()
			got, want := int(r>>8), 20+60*int(ch-'0')
			if got < want-3 || got > want+3 {
				t.Fatalf("page %d corner %d: %d want %d", i+1, k, got, want)
			}
		}
	}
	if !bytes.Equal(fidelityBytes(t, src.Path), data) {
		t.Fatal("changed TIFF original")
	}
	single := fixtureFile(t, t.TempDir(), "单页.tif", fidelityTIFF(binary.BigEndian, 6))
	png := fidelityTask(t, BatchSpec{Op: "process", Image: ImageOptions{Format: "png"}}, nil, single)
	im := decodeFile(t, png.Items[0].OutputPath)
	r, _, _, _ := im.At(8, 12).RGBA()
	if im.Bounds().Size() != image.Pt(32, 48) || r>>8 != 140 {
		t.Fatal(im.Bounds(), r>>8)
	}
	bad := fixtureFile(t, t.TempDir(), "坏页.tif", fidelityTIFF(binary.LittleEndian, 1, 9))
	requireNoProduct(t, fidelityTask(t, spec, nil, bad), "第 2 页")
}
