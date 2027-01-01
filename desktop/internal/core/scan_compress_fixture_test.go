package core

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pdfcpu/pdfcpu/pkg/api"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/types"
)

// Synthetic scan artwork: paper texture, different line widths, small
// lettering-like strokes, red/blue marks and a gradient photo area.
func compressionArtwork(w, h int, gray bool) image.Image {
	if gray {
		im := image.NewGray(image.Rect(0, 0, w, h))
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				v := scanArtworkPixel(x, y, w, h)
				im.Pix[y*im.Stride+x] = uint8((299*int(v.R) + 587*int(v.G) + 114*int(v.B)) / 1000)
			}
		}
		return im
	}
	im := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			v := scanArtworkPixel(x, y, w, h)
			i := y*im.Stride + x*4
			im.Pix[i] = v.R
			im.Pix[i+1] = v.G
			im.Pix[i+2] = v.B
			im.Pix[i+3] = 255
		}
	}
	return im
}
func scanArtworkPixel(x, y, w, h int) color.NRGBA {
	u, v := x*1000/w, y*1000/h
	noise := int(uint32(x*73856093)^uint32(y*19349663)) & 15
	white := uint8(248 - noise/2)
	switch {
	case u > 64 && u < 935 && v > 75 && v < 610 && (v-75)%25 < 9 && ((u+(v/25)*13)%30) < 21:
		return color.NRGBA{25, 28, 32, 255}
	case u > 650 && u < 875 && v > 655 && v < 805 && (u < 662 || u > 863 || v < 667 || v > 793 || ((u+v)%19 < 3)):
		return color.NRGBA{188, 31, 54, 255}
	case u > 86 && u < 575 && v > 650 && v < 890:
		return color.NRGBA{uint8(60 + u/3 + noise), uint8(65 + v/8 + noise), uint8(165 + u/9 + noise), 255}
	case u > 80 && u < 850 && v > 920 && v < 925:
		return color.NRGBA{24, 50, 158, 255}
	default:
		return color.NRGBA{white, white, white, 255}
	}
}

type scanFixtureImage struct {
	W, H                 int
	Space, Filter, Extra string
	Raw                  []byte
}

func scanFixtureJPEG(t *testing.T, w, h, quality int, gray bool) *scanFixtureImage {
	t.Helper()
	im := compressionArtwork(w, h, gray)
	var b bytes.Buffer
	if e := jpeg.Encode(&b, im, &jpeg.Options{Quality: quality}); e != nil {
		t.Fatal(e)
	}
	space := "DeviceRGB"
	if gray {
		space = "DeviceGray"
	}
	return &scanFixtureImage{W: w, H: h, Space: space, Filter: "DCTDecode", Raw: b.Bytes()}
}
func scanFixtureFlate(t *testing.T, w, h int, gray bool) *scanFixtureImage {
	t.Helper()
	im := compressionArtwork(w, h, gray)
	var raw []byte
	space := "DeviceRGB"
	if g, ok := im.(*image.Gray); ok {
		space = "DeviceGray"
		raw = g.Pix
	} else {
		pix := im.(*image.NRGBA).Pix
		raw = make([]byte, w*h*3)
		for i := 0; i < w*h; i++ {
			copy(raw[i*3:i*3+3], pix[i*4:i*4+3])
		}
	}
	return &scanFixtureImage{W: w, H: h, Space: space, Filter: "FlateDecode", Raw: flate(raw)}
}

type scanFixturePage struct {
	Image                          *scanFixtureImage
	Box, Extra, Content, Resources string
}

func scanFixturePDF(t *testing.T, catalog string, pages ...scanFixturePage) []byte {
	t.Helper()
	objects := [][]byte{nil, nil, []byte("<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>")}
	imgRefs := map[*scanFixtureImage]int{}
	add := func(b []byte) int { objects = append(objects, b); return len(objects) }
	var kids []string
	for _, p := range pages {
		img := p.Image
		ref := imgRefs[img]
		if ref == 0 {
			filter := ""
			if img.Filter != "" {
				filter = "/Filter /" + img.Filter
			}
			ref = add(streamObject(fmt.Sprintf("/Type /XObject /Subtype /Image /Width %d /Height %d /ColorSpace /%s /BitsPerComponent 8 %s %s", img.W, img.H, img.Space, filter, img.Extra), img.Raw))
			imgRefs[img] = ref
		}
		box := p.Box
		if box == "" {
			box = "0 0 595.28 841.89"
		}
		content := p.Content
		if content == "" {
			content = "q 595.28 0 0 841.89 0 0 cm /Scan Do Q"
		}
		contentRef := add(streamObject("/Filter /FlateDecode", flate([]byte(content))))
		id := add([]byte(fmt.Sprintf("<< /Type /Page /Parent 2 0 R /MediaBox [%s] %s /Resources << /XObject << /Scan %d 0 R >> %s >> /Contents %d 0 R >>", box, p.Extra, ref, p.Resources, contentRef)))
		kids = append(kids, fmt.Sprintf("%d 0 R", id))
	}
	objects[0] = []byte("<< /Type /Catalog /Pages 2 0 R " + catalog + " >>")
	objects[1] = []byte(fmt.Sprintf("<< /Type /Pages /Count %d /Kids [%s] >>", len(pages), strings.Join(kids, " ")))
	var out bytes.Buffer
	out.WriteString("%PDF-1.7\n")
	offsets := []int{0}
	for i, b := range objects {
		offsets = append(offsets, out.Len())
		fmt.Fprintf(&out, "%d 0 obj\n%s\nendobj\n", i+1, b)
	}
	off := out.Len()
	fmt.Fprintf(&out, "xref\n0 %d\n0000000000 65535 f \n", len(offsets))
	for _, o := range offsets[1:] {
		fmt.Fprintf(&out, "%010d 00000 n \n", o)
	}
	fmt.Fprintf(&out, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(offsets), off)
	return out.Bytes()
}
func scanLargeFixture(t *testing.T) []byte {
	return scanFixturePDF(t, "",
		scanFixturePage{Image: scanFixtureJPEG(t, 3000, 4200, 100, false)},
		scanFixturePage{Image: scanFixtureFlate(t, 2480, 3508, true), Box: "10 20 610 860", Extra: "/CropBox [20 30 600 850] /Rotate 90", Content: "q 600 0 0 840 10 20 cm /Scan Do Q"})
}
func baselineScanImages(t *testing.T, data []byte) [][32]byte {
	t.Helper()
	conf := model.NewDefaultConfiguration()
	conf.Offline = true
	ctx, e := api.ReadAndValidate(bytes.NewReader(data), conf)
	if e != nil {
		t.Fatal(e)
	}
	var hashes [][32]byte
	for i := 1; i <= ctx.PageCount; i++ {
		_, _, a, e := ctx.PageDict(i, false)
		if e != nil {
			t.Fatal(e)
		}
		r, e := ctx.DereferenceDict(a.Resources["XObject"])
		if e != nil {
			t.Fatal(e)
		}
		for _, v := range r {
			object, e := ctx.Dereference(v)
			if e != nil {
				t.Fatal(e)
			}
			sd, ok := object.(types.StreamDict)
			if !ok {
				t.Fatalf("bad image")
			}
			hashes = append(hashes, sha256.Sum256(sd.Raw))
		}
	}
	return hashes
}
func TestScanCompressionStructureBaseline(t *testing.T) {
	dir := t.TempDir()
	before := scanLargeFixture(t)
	file := fixtureFile(t, dir, "高分辨率彩色和灰度扫描.pdf", before)
	output := t.TempDir()
	original := sha256.Sum256(before)
	r, e := Convert([]File{file}, "optimize", output, func(string) {})
	if e != nil {
		t.Fatal(e)
	}
	exportStage12Vector(t, "scan-before.pdf", before)
	if r.Dir != "" {
		after, e := os.ReadFile(filepath.Join(r.Dir, "optimize.pdf"))
		if e != nil {
			t.Fatal(e)
		}
		change := 100 * float64(file.Size-int64(len(after))) / float64(file.Size)
		if change > 5 {
			t.Fatalf("fixture structure optimization unexpectedly removed %.2f%%", change)
		}
		a, b := baselineScanImages(t, before), baselineScanImages(t, after)
		if len(a) != 2 || len(b) != 2 || a[0] != b[0] || a[1] != b[1] {
			t.Fatal("structure optimization unexpectedly changed image bytes")
		}
		t.Logf("old real Convert(optimize): input=%d output=%d saved=%.5f%% unchanged image SHA-256", file.Size, len(after), change)
		exportStage12Vector(t, "scan-structure.pdf", after)
	} else {
		t.Logf("old real Convert(optimize): input=%d; no smaller output; %s", file.Size, r.Message)
	}
	after, e := os.ReadFile(file.Path)
	if e != nil || sha256.Sum256(after) != original {
		t.Fatal("structure optimization changed original")
	}
	t.Logf("input SHA-256 %x", original)
}
