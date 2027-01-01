package core

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"testing"
)

func TestImages(t *testing.T) {
	parent := t.TempDir()
	path := filepath.Join(parent, "source.pdf")
	source := featurePDF("")
	if e := os.WriteFile(path, source, 0600); e != nil {
		t.Fatal(e)
	}
	q := Queue{jobs: []*Job{{state: State{ID: 1, Status: "done"}, files: []File{{Path: path, Size: int64(len(source))}}}}}
	_, v, _ := q.document(1)
	if _, e := q.StartImages(1, "changed", "png", 150, 1, parent); e == nil {
		t.Fatal("source changed")
	}
	for _, format := range []string{"png", "jpeg"} {
		var data bytes.Buffer
		img := image.NewRGBA(image.Rect(0, 0, 40, 30))
		ext := format
		if format == "png" {
			png.Encode(&data, img)
		} else {
			jpeg.Encode(&data, img, nil)
			ext = "jpg"
		}
		start := func() *Images {
			b, e := q.StartImages(1, v, format, 300, 1, parent)
			if e != nil {
				t.Fatal(e)
			}
			return b
		}
		b := start()
		if b.Write(2, data.Bytes()) == nil || b.Write(1, []byte("bad")) == nil {
			t.Fatal("invalid input accepted")
		}
		if e := b.Write(1, bytes.Clone(data.Bytes())); e != nil {
			t.Fatal(e)
		}
		dir, e := b.Finish(true)
		if e != nil {
			t.Fatal(e)
		}
		output, e := os.ReadFile(filepath.Join(dir, "page-000001."+ext))
		if e != nil {
			t.Fatal(e)
		}
		if _, kind, e := image.Decode(bytes.NewReader(output)); e != nil || kind != format {
			t.Fatal(kind, e)
		}
		if format == "png" {
			i := bytes.Index(output, []byte("pHYs"))
			if i < 0 || binary.BigEndian.Uint32(output[i+4:]) != 11811 {
				t.Fatal("PNG density")
			}
		} else if binary.BigEndian.Uint16(output[14:]) != 300 || output[13] != 1 {
			t.Fatal("JPEG density")
		}
		b = start()
		dir = b.dir
		if e = b.Write(1, data.Bytes()); e != nil {
			t.Fatal(e)
		}
		if _, e = b.Finish(false); e != nil {
			t.Fatal(e)
		}
		if _, e = os.Stat(dir); !os.IsNotExist(e) {
			t.Fatal("cancel failed")
		}
		b = start()
		if _, e = b.Finish(true); e == nil {
			t.Fatal("partial export accepted")
		}
	}
}
