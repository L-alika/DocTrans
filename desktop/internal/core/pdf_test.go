package core

import (
	"bytes"
	"image"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPDF(t *testing.T) {
	dir := t.TempDir()
	file := func(path string) File {
		info, e := os.Stat(path)
		if e != nil {
			t.Fatal(e)
		}
		return File{Path: path, Size: info.Size()}
	}
	pic := func(name string) File {
		path := filepath.Join(dir, name)
		f, e := os.Create(path)
		if e != nil {
			t.Fatal(e)
		}
		img := image.NewRGBA(image.Rect(0, 0, 120, 200))
		if strings.HasSuffix(name, "png") {
			e = png.Encode(f, img)
		} else {
			e = jpeg.Encode(f, img, nil)
		}
		f.Close()
		if e != nil {
			t.Fatal(e)
		}
		return file(path)
	}
	a, b := pic("第一张.png"), pic("second.jpg")
	step := func(string) {}
	run := func(op string, n int, inputs ...File) Result {
		r, e := Convert(inputs, op, dir, step)
		if e != nil || r.Pages != n || r.Dir == "" {
			t.Fatalf("%s: %+v %v", op, r, e)
		}
		return r
	}
	r := run("images", 2, a, b)
	src := file(filepath.Join(r.Dir, "images.pdf"))
	before, _ := os.ReadFile(src.Path)
	spl := run("split", 2, src)
	entries, _ := os.ReadDir(spl.Dir)
	run("merge", 3, src, file(filepath.Join(spl.Dir, entries[0].Name())))
	opt, e := Convert([]File{src}, "optimize", dir, step)
	if e != nil || (opt.Dir != "" && opt.Bytes >= src.Size) {
		t.Fatal(opt, e)
	}
	after, _ := os.ReadFile(src.Path)
	if !bytes.Equal(before, after) {
		t.Fatal("source modified")
	}
	bad := filepath.Join(dir, "bad.pdf")
	os.WriteFile(bad, []byte("broken"), 0600)
	for _, tt := range []struct {
		op     string
		inputs []File
	}{{"images", []File{src}}, {"merge", []File{src}}, {"split", []File{file(bad)}}, {"merge", []File{src, b}}, {"other", nil}} {
		if _, e := Convert(tt.inputs, tt.op, dir, step); e == nil {
			t.Fatal(tt)
		}
	}
}

func TestOrderedInputs(t *testing.T) {
	j := &Job{state: State{ID: 1, Status: "done"}, files: []File{{Path: "a"}, {Path: "b"}}}
	q := &Queue{jobs: []*Job{j}}
	orig, _ := q.Inputs(1)
	if e := q.Move(1, 0, 1); e != nil {
		t.Fatal(e)
	}
	now, _ := q.Inputs(1)
	if orig[0].Path != "a" || now[0].Path != "b" || q.Move(1, 0, -1) == nil {
		t.Fatal("order")
	}
	j.state.Status = "cancelled"
	if _, e := q.Inputs(1); e == nil {
		t.Fatal("cancelled scan accepted")
	}
}
