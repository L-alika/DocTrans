package core

import (
	"github.com/pdfcpu/pdfcpu/pkg/api"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
	"image"
	"image/png"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestEditPages(t *testing.T) {
	dir := t.TempDir()
	var images []string
	for i, name := range []string{"a.png", "b.png", "c.png"} {
		path := filepath.Join(dir, name)
		images = append(images, path)
		f, e := os.Create(path)
		if e != nil {
			t.Fatal(e)
		}
		if e = png.Encode(f, image.NewRGBA(image.Rect(0, 0, 100+i*20, 200))); e != nil {
			t.Fatal(e)
		}
		f.Close()
	}
	path := filepath.Join(dir, "sample.pdf")
	if e := api.ImportImagesFile(images, path, nil, nil); e != nil {
		t.Fatal(e)
	}
	info, _ := os.Stat(path)
	q := Queue{jobs: []*Job{{state: State{ID: 1, Status: "done"}, files: []File{{Path: path, Size: info.Size()}}}}}
	w := httptest.NewRecorder()
	q.Preview(w, httptest.NewRequest("GET", "/preview/1", nil))
	key := w.Header().Get("X-Document")
	if key == "" || w.Body.Len() != int(info.Size()) {
		t.Fatal(w.Code)
	}
	for _, items := range [][]Edit{nil, {{1, 45}}, {{0, 0}}, {{4, 0}}, {{1, 0}, {1, 90}}} {
		if _, e := q.Export(1, key, items, dir); e == nil {
			t.Fatal(items)
		}
	}
	edits := []Edit{{3, 90}, {1, 270}}
	res, e := q.Export(1, key, edits, dir)
	if e != nil || res.Pages != 2 {
		t.Fatal(res, e)
	}
	f, e := os.Open(filepath.Join(res.Dir, "pages.pdf"))
	if e != nil {
		t.Fatal(e)
	}
	defer f.Close()
	ctx, e := api.ReadAndValidate(f, model.NewDefaultConfiguration())
	if e != nil {
		t.Fatal(e)
	}
	for i, p := range edits {
		_, _, attr, e := ctx.PageDict(i+1, false)
		if e != nil || attr.Rotate != p.Turn || attr.MediaBox.Width() != float64(100+(p.Page-1)*20) {
			t.Fatal(i, attr, e)
		}
	}
	data := w.Body.Bytes()
	data[6] = '0'
	if e = os.WriteFile(path, data, 0600); e != nil {
		t.Fatal(e)
	}
	if _, e = q.Export(1, key, edits, dir); e == nil {
		t.Fatal("changed source accepted")
	}
}
