package core

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pdfcpu/pdfcpu/pkg/api"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
)

func numberedQueue(file File) *Queue {
	return &Queue{jobs: []*Job{{state: State{ID: 1, Status: "done"}, files: []File{file}}}}
}
func TestPageNumbersPreserveSourceAndPublishExclusively(t *testing.T) {
	data := mixedFixture()
	src := fixtureFile(t, t.TempDir(), "document.pdf", data)
	q := numberedQueue(src)
	info, e := q.PageNumberInfo(1)
	if e != nil {
		t.Fatal(e)
	}
	dir := t.TempDir()
	for i := 0; i < 2; i++ {
		r, e := q.NumberPages(1, info.Version, PageNumberOptions{First: 1, Last: 1, Start: 8, FontSize: 10, Position: "right"}, dir)
		if e != nil {
			t.Fatal(e)
		}
		if r.Dir == "" || r.Pages != info.Pages || r.Numbered != 1 {
			t.Fatal(r)
		}
		p := filepath.Join(r.Dir, "numbered.pdf")
		ctx, e := api.ReadContextFile(p)
		if e != nil {
			t.Fatal(e)
		}
		d, _, _, e := ctx.PageDict(1, false)
		if e != nil {
			t.Fatal(e)
		}
		stream, e := ctx.PageContent(d)
		if e != nil || !strings.Contains(string(stream), "(8) Tj") {
			t.Fatal(string(stream), e)
		}
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 2 {
		t.Fatal(entries)
	}
	if !bytes.Equal(fidelityBytes(t, src.Path), data) {
		t.Fatal("source modified")
	}
}
func TestPageNumbersRejectUnsafeInputs(t *testing.T) {
	sig := featurePDF("/AcroForm 4 0 R", "<< /Fields [5 0 R] >>", "<< /Type /Annot /Subtype /Widget /Rect [0 0 0 0] /FT /Sig /T (Approval) >>")
	form := featurePDF("/AcroForm 4 0 R", "<< /Fields [5 0 R] >>", "<< /FT /Tx /T (name) /V (test) >>")
	meta := `<x:xmpmeta xmlns:x="adobe:ns:meta/"><rdf:RDF xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#"><rdf:Description xmlns:pdfaid="http://www.aiim.org/pdfa/ns/id/" pdfaid:part="2" pdfaid:conformance="B"/></rdf:RDF></x:xmpmeta>`
	archival := featurePDF("/Metadata 4 0 R", fmt.Sprintf("<< /Type /Metadata /Subtype /XML /Length %d >>\nstream\n%s\nendstream", len(meta), meta))
	for _, test := range []struct {
		name   string
		data   []byte
		reason string
	}{{"signature", sig, "签名"}, {"form", form, "表单"}, {"pdfa", archival, "PDF/A"}, {"broken", []byte("not a PDF"), "PDF"}} {
		t.Run(test.name, func(t *testing.T) {
			src := fixtureFile(t, t.TempDir(), "unsafe.pdf", test.data)
			q := numberedQueue(src)
			dir := t.TempDir()
			if i, e := q.PageNumberInfo(1); e == nil || !strings.Contains(e.Error(), test.reason) {
				t.Fatal(i, e)
			}
			_, key, _ := numberInput(q, 1)
			if r, e := q.NumberPages(1, key, PageNumberOptions{First: 1, Last: 1, Start: 1, FontSize: 12, Position: "center"}, dir); e == nil || r.Dir != "" {
				t.Fatal(r, e)
			}
			a, _ := os.ReadDir(dir)
			if len(a) != 0 || !bytes.Equal(fidelityBytes(t, src.Path), test.data) {
				t.Fatal("published output or changed source")
			}
		})
	}
}
func TestPageNumbersEncrypted(t *testing.T) {
	src := fixtureFile(t, t.TempDir(), "plain.pdf", mixedFixture())
	for _, password := range []string{"", "synthetic-password"} {
		t.Run(fmt.Sprintf("password-%t", password != ""), func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "protected.pdf")
			conf := model.NewAESConfiguration(password, "synthetic-owner", 256)
			if e := api.EncryptFile(src.Path, path, conf); e != nil {
				t.Fatal(e)
			}
			raw := fidelityBytes(t, path)
			q := numberedQueue(File{Path: path, Size: int64(len(raw))})
			if _, e := q.PageNumberInfo(1); e == nil {
				t.Fatal("encrypted input accepted")
			}
			_, key, _ := numberInput(q, 1)
			dir := t.TempDir()
			if r, e := q.NumberPages(1, key, PageNumberOptions{First: 1, Last: 1, Start: 1, FontSize: 12, Position: "center"}, dir); e == nil || r.Dir != "" {
				t.Fatal(r, e)
			}
			a, _ := os.ReadDir(dir)
			if len(a) != 0 || !bytes.Equal(raw, fidelityBytes(t, path)) {
				t.Fatal("original changed or output published")
			}
		})
	}
}
func TestPageNumbersRejectWrongRevisionAndOptions(t *testing.T) {
	raw := mixedFixture()
	src := fixtureFile(t, t.TempDir(), "source.pdf", raw)
	q := numberedQueue(src)
	info, e := q.PageNumberInfo(1)
	if e != nil {
		t.Fatal(e)
	}
	out := t.TempDir()
	for _, o := range []PageNumberOptions{{0, 1, 1, 12, "center"}, {1, 10000, 1, 12, "center"}, {1, 1, 0, 12, "center"}, {1, 1, 1, 19, "center"}, {1, 1, 1, 10, "formula"}, {2, 1, 1, 10, "center"}} {
		if r, e := q.NumberPages(1, info.Version, o, out); e == nil || r.Dir != "" {
			t.Fatalf("%+v %+v %v", o, r, e)
		}
	}
	// Same byte count, different contents: a scanned version is not enough.
	next := append([]byte(nil), raw...)
	next[5] = '2'
	if e := os.WriteFile(src.Path, next, 0600); e != nil {
		t.Fatal(e)
	}
	r, e := q.NumberPages(1, info.Version, PageNumberOptions{First: 1, Last: 1, Start: 1, FontSize: 12, Position: "center"}, out)
	if e == nil || !strings.Contains(e.Error(), "源文件内容已改变") || r.Dir != "" {
		t.Fatal(r, e)
	}
	entries, _ := os.ReadDir(out)
	if len(entries) != 0 {
		t.Fatal(entries)
	}
}

func TestPageNumbersTooSmallNoOutput(t *testing.T) {
	raw := featurePDF("")
	src := fixtureFile(t, t.TempDir(), "tiny.pdf", raw)
	q := numberedQueue(src)
	i, e := q.PageNumberInfo(1)
	if e != nil {
		t.Fatal(e)
	}
	out := t.TempDir()
	r, e := q.NumberPages(1, i.Version, PageNumberOptions{First: 1, Last: 1, Start: 999999, FontSize: 18, Position: "right"}, out)
	if e == nil || !strings.Contains(e.Error(), "太小") || r.Dir != "" {
		t.Fatal(r, e)
	}
	entries, _ := os.ReadDir(out)
	if len(entries) != 0 || !bytes.Equal(raw, fidelityBytes(t, src.Path)) {
		t.Fatal("unexpected output or source change")
	}
}
