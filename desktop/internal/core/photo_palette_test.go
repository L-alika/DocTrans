package core

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"
	"testing"
)

func TestPhotoPDFIndexedPNGDisplaysStraightColorsAndTrueOpacity(t *testing.T) {
	in := t.TempDir()
	var files []File
	var original [][32]byte
	var colors [][]color.NRGBA
	for _, n := range []int{2, 4, 16, 256} {
		palette := make(color.Palette, n)
		for i := range palette {
			palette[i] = color.NRGBA{byte(i), byte(255 - i), byte(3 * i), 255}
		}
		values := []color.NRGBA{{235, 17, 58, 0}, {0, 255, 0, 128}, {23, 75, 242, 255}, {4, 48, 200, 192}}
		for i := 0; i < n && i < 4; i++ {
			palette[i] = values[i]
		}
		im := image.NewPaletted(image.Rect(0, 0, 64, 48), palette)
		wants := make([]color.NRGBA, 4)
		for y := 0; y < 48; y++ {
			for x := 0; x < 64; x++ {
				quad := x/32 + (y/24)*2
				index := quad % n
				im.SetColorIndex(x, y, uint8(index))
				wants[quad] = values[index]
			}
		}
		var picture bytes.Buffer
		if e := png.Encode(&picture, im); e != nil {
			t.Fatal(e)
		}
		// Verify the fixtures actually cover compact and full-byte palette indexes.
		expectedBits := map[int]byte{2: 1, 4: 2, 16: 4, 256: 8}
		if len(picture.Bytes()) < 26 || picture.Bytes()[24] != expectedBits[n] || picture.Bytes()[25] != 3 {
			t.Fatalf("unexpected indexed PNG header, palette=%d", n)
		}
		files = append(files, fixtureFile(t, in, fmt.Sprintf("索引%d.png", n), picture.Bytes()))
		colors = append(colors, wants)
		original = append(original, sha256.Sum256(picture.Bytes()))
	}
	c, e := NewTaskCenter(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	defer c.Close()
	task, e := c.Create("透明图标", BatchSpec{Op: "convert", ConvertOp: "images"}, files, t.TempDir(), false, "manual")
	if e != nil {
		t.Fatal(e)
	}
	if e = c.Start(task.ID); e != nil {
		t.Fatal(e)
	}
	done := waitTask(t, c, task.ID, "done", "failed")
	if done.Done != 4 || done.Failed != 0 || len(done.Products) != 1 {
		t.Fatalf("unexpected task: %+v", done)
	}
	out := done.Products[0]
	index := 0
	e = visitPDFPages(File{Path: out.Path, Size: out.Bytes}, 72, false, nil, nil, func(im image.Image, w, h float64) error {
		if index >= 4 || w != 64 || h != 48 {
			return fmt.Errorf("unexpected PDF page %d, %.0fx%.0f", index+1, w, h)
		}
		for i, c := range colors[index] {
			rgb := color.RGBAModel.Convert(im.At(16+32*(i%2), 12+24*(i/2))).(color.RGBA)
			for k, expected := range []byte{c.R, c.G, c.B} {
				want := (int(expected)*int(c.A) + 255*(255-int(c.A)) + 127) / 255
				got := int([]byte{rgb.R, rgb.G, rgb.B}[k])
				if d := got - want; d < -2 || d > 2 {
					t.Errorf("page %d quadrant %d channel %d: got %d want %d", index+1, i, k, got, want)
				}
			}
		}
		index++
		return nil
	})
	if e != nil || index != 4 {
		t.Fatalf("readback pages=%d: %v", index, e)
	}
	// A white-flattened PNG could match the visual test but would lose opacity.
	ctx, e := checkPDFFile(out.Path)
	if e != nil {
		t.Fatal(e)
	}
	for i, f := range files {
		page, _, attrs, e := ctx.PageDict(i+1, false)
		if e != nil {
			t.Fatal(e)
		}
		res := attrs.Resources
		if r, ok := page.Find("Resources"); ok {
			res, e = ctx.DereferenceDict(r)
			if e != nil {
				t.Fatal(e)
			}
		}
		xo, e := ctx.DereferenceDict(res["XObject"])
		if e != nil || len(xo) != 1 {
			t.Fatal("missing image", e)
		}
		for _, xref := range xo {
			sd, _, e := ctx.DereferenceStreamDict(xref)
			if e != nil || sd == nil {
				t.Fatal("unreadable image", e)
			}
			mask, _, e := ctx.DereferenceStreamDict(sd.Dict["SMask"])
			if e != nil || mask == nil {
				t.Fatal("lost alpha mask", e)
			}
			if e = mask.Decode(); e != nil || len(mask.Content) != 64*48 {
				t.Fatal("invalid alpha mask", e)
			}
			for q, c := range colors[i] {
				offset := (12+24*(q/2))*64 + 16 + 32*(q%2)
				if mask.Content[offset] != c.A {
					t.Fatalf("page %d alpha at quadrant %d: %d want %d", i+1, q, mask.Content[offset], c.A)
				}
			}
		}
		b, e := os.ReadFile(f.Path)
		if e != nil || sha256.Sum256(b) != original[i] {
			t.Fatal("source changed")
		}
	}
}
