package core

import (
	"bytes"
	"io"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPDFDerivativeEntriesRejectUnverifiedSource(t *testing.T) {
	plain := fixtureFile(t, t.TempDir(), "plain.pdf", scanDuplexFixture("FRONT", 2, 0))
	protected := bytes.Replace(scanDuplexFixture("FRONT", 2, 0), []byte("trailer\n<<"), []byte("trailer\n<< /Encr#79pt << /Filter /Standard >> "), 1)
	for _, fixture := range []struct {
		name, reason string
		data         []byte
	}{
		{"encryption-marker", "加密", protected},
		{"broken-content", "第 1 页", scanDuplexFixture("BROKEN", 2, 0)},
	} {
		t.Run(fixture.name, func(t *testing.T) {
			src := fixtureFile(t, t.TempDir(), "source.pdf", fixture.data)
			for _, op := range []string{"merge", "split", "optimize"} {
				inputs := []File{src}
				if op == "merge" {
					inputs = []File{plain, src}
				}
				task := fidelityTask(t, BatchSpec{Op: "convert", ConvertOp: op}, nil, inputs...)
				requireNoProduct(t, task, fixture.reason)
			}
			task := fidelityTask(t, BatchSpec{Op: "ofd", Ofd: OfdOptions{Mode: "single", DPI: 150}}, nil, src)
			requireNoProduct(t, task, fixture.reason)
			engine := new(fidelityOCR)
			task = fidelityTask(t, BatchSpec{Op: "ocr", Ocr: OcrOptions{DPI: 150}}, engine, src)
			requireNoProduct(t, task, fixture.reason)
			if len(engine.input) > 0 {
				t.Fatal("invalid PDF reached OCR")
			}
			q := &Queue{jobs: []*Job{{state: State{ID: 1, Status: "done"}, files: []File{src}}}}
			w := httptest.NewRecorder()
			q.Preview(w, httptest.NewRequest("GET", "/preview/1", nil))
			// A read-only preview is still allowed; unverified output is not.
			token := w.Header().Get("X-Document")
			if w.Code != 200 || token == "" {
				t.Fatal("preview policy changed")
			}
			out := t.TempDir()
			r, e := q.Export(1, token, []Edit{{1, 0}, {2, 0}}, out)
			if e == nil || !strings.Contains(e.Error(), fixture.reason) || r.Dir != "" {
				t.Fatal(r, e)
			}
			im, e := q.StartImages(1, token, "png", 150, 2, out)
			if e == nil || !strings.Contains(e.Error(), fixture.reason) || im != nil {
				t.Fatal("image export admitted unsafe source", e)
			}
			items, e := os.ReadDir(out)
			if e != nil || len(items) != 0 {
				t.Fatal("unexpected output", items, e)
			}
			b, e := os.ReadFile(src.Path)
			if e != nil || !bytes.Equal(b, fixture.data) {
				t.Fatal("source changed", e)
			}
		})
	}
}
func TestPDFDerivativeUnknownOutputDoesNotPublish(t *testing.T) {
	dir := t.TempDir()
	bad := scanDuplexFixture("BROKEN", 2, 0)
	// A serializer may produce a file with correct page count but invalid
	// content streams. The existing atomic page exporter must never publish it.
	_, e := publishPageProduct(dir, 2, func(w io.Writer) error { _, err := w.Write(bad); return err })
	if e == nil {
		t.Fatal("damaged output accepted")
	}
	if _, e = os.Stat(filepath.Join(dir, "pages.pdf")); !os.IsNotExist(e) {
		t.Fatal("published damaged result", e)
	}
	items, e := os.ReadDir(dir)
	if e != nil || len(items) != 0 {
		t.Fatal("left output stage", items, e)
	}
}
