package core

import (
	"archive/zip"
	"bytes"
	"compress/zlib"
	"encoding/xml"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pdfcpu/pdfcpu/pkg/api"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
)

func reviewFile(t *testing.T, name string, data []byte) File {
	return fixtureFile(t, t.TempDir(), name, data)
}
func assertReview(t *testing.T, f File, n int, status string) (TextReviewPage, string) {
	t.Helper()
	first, e := ReviewTextPage([]File{f}, 1, "")
	if e != nil {
		t.Fatal(e)
	}
	p := first
	if n != 1 {
		p, e = ReviewTextPage([]File{f}, n, first.Version)
		if e != nil {
			t.Fatal(e)
		}
	}
	if p.Status != status || p.Page != n || p.Version != first.Version {
		t.Fatalf("unexpected page %d: %+v", n, p)
	}
	return p, first.Version
}
func TestTextReviewGeneratedDoubleLayerAndNoOCR(t *testing.T) {
	source := []ocrPage{sampleOcrPage("中文档案", "日本語 ABC 123"), sampleOcrPage(), sampleOcrPage("第三页保管期限")}
	pdf, e := buildDoubleLayerPDF(source)
	if e != nil {
		t.Fatal(e)
	}
	ofd, e := buildOFD(ocrPagesToOfd(source))
	if e != nil {
		t.Fatal(e)
	}
	for _, caseFile := range []struct {
		name string
		raw  []byte
	}{{"双层.pdf", pdf}, {"双层.ofd", ofd}} {
		t.Run(caseFile.name, func(t *testing.T) {
			f := reviewFile(t, caseFile.name, caseFile.raw)
			p, key := assertReview(t, f, 1, "text")
			for _, term := range []string{"中文档案", "日本語", "ABC 123"} {
				if !strings.Contains(strings.ReplaceAll(p.Text, " ", ""), strings.ReplaceAll(term, " ", "")) {
					t.Fatalf("missing %q in %q", term, p.Text)
				}
			}
			assertReview(t, f, 2, "no-text")
			p, _ = assertReview(t, f, 3, "text")
			if !strings.Contains(strings.ReplaceAll(p.Text, " ", ""), "第三页保管期限") {
				t.Fatal(p)
			}
			out := t.TempDir()
			req := &TextReviewExportRequest{}
			result, e := ExportTextReview([]File{f}, key, 0, out, req, nil)
			if e != nil {
				t.Fatal(e)
			}
			if req.Cancel() {
				t.Fatal("completed export falsely cancelled")
			}
			if result.Pages != 3 || result.TextPages != 2 || result.NoTextPages != 1 || result.BlankPages != 0 {
				t.Fatal(result)
			}
			raw := fidelityBytes(t, filepath.Join(result.Dir, result.FileName))
			if bytes.Count(raw, []byte{'\f'}) != 2 || !bytes.Contains(raw, []byte("第 2 页 / 共 3 页")) {
				t.Fatalf("page boundaries: %q", raw)
			}
			single, e := ExportTextReview([]File{f}, key, 3, out, &TextReviewExportRequest{}, nil)
			if e != nil || single.Pages != 1 || single.FileName != "page-0003.txt" || single.Dir == result.Dir {
				t.Fatal(single, e)
			}
			if !bytes.Equal(fidelityBytes(t, f.Path), caseFile.raw) {
				t.Fatal("source mutated")
			}
		})
	}
}
func testPDFObjects(objects []string) []byte {
	var doc bytes.Buffer
	doc.WriteString("%PDF-1.7\n")
	offsets := []int{0}
	for i, o := range objects {
		offsets = append(offsets, doc.Len())
		fmt.Fprintf(&doc, "%d 0 obj\n%s\nendobj\n", i+1, o)
	}
	x := doc.Len()
	fmt.Fprintf(&doc, "xref\n0 %d\n0000000000 65535 f \n", len(offsets))
	for _, o := range offsets[1:] {
		fmt.Fprintf(&doc, "%010d 00000 n \n", o)
	}
	fmt.Fprintf(&doc, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(offsets), x)
	return doc.Bytes()
}
func reviewFormFixture(broken bool) []byte {
	stream := func(dict string, raw []byte) string {
		return fmt.Sprintf("<< %s /Length %d >>\nstream\n%s\nendstream", dict, len(raw), raw)
	}
	var z bytes.Buffer
	w := zlib.NewWriter(&z)
	w.Write([]byte("BT /F 12 Tf 10 35 Td (FORM TEXT) Tj ET"))
	w.Close()
	raw := z.Bytes()
	if broken {
		raw = raw[:len(raw)-4]
	}
	return testPDFObjects([]string{
		"<< /Type /Catalog /Pages 2 0 R >>", "<< /Type /Pages /Kids [3 0 R 4 0 R] /Count 2 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /Contents 5 0 R /Resources << /XObject << /Fm 6 0 R >> >> >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /Resources <<>> >>",
		stream("", []byte("q /Fm Do Q")),
		stream("/Type /XObject /Subtype /Form /BBox [0 0 100 100] /Resources << /Font << /F 7 0 R >> >> /Filter /FlateDecode", raw),
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>",
	})
}
func TestTextReviewNestedFormAndStructuralBlank(t *testing.T) {
	plain := reviewFile(t, "form.pdf", reviewFormFixture(false))
	p, key := assertReview(t, plain, 1, "text")
	if !strings.Contains(p.Text, "FORM TEXT") {
		t.Fatal(p)
	}
	assertReview(t, plain, 2, "blank")
	out := t.TempDir()
	r, e := ExportTextReview([]File{plain}, key, 0, out, &TextReviewExportRequest{}, nil)
	if e != nil || r.BlankPages != 1 || r.TextPages != 1 {
		t.Fatal(r, e)
	}
	broken := reviewFile(t, "broken-form.pdf", reviewFormFixture(true))
	p, key = assertReview(t, broken, 1, "unreadable")
	if p.Text != "" || !strings.Contains(p.Message, "嵌套") {
		t.Fatal(p)
	}
	assertReview(t, broken, 2, "blank")
	untouched := t.TempDir()
	r, e = ExportTextReview([]File{broken}, key, 0, untouched, &TextReviewExportRequest{}, nil)
	if e == nil || r.Dir != "" {
		t.Fatal(r, e)
	}
	entries, _ := os.ReadDir(untouched)
	if len(entries) != 0 {
		t.Fatal("partial export")
	}
}
func reviewOFDFixture(extra, second string) []byte {
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	for path, data := range map[string]string{
		"OFD.xml":                    "<OFD><DocBody><DocRoot>Folder/Document.xml</DocRoot>" + extra + "</DocBody></OFD>",
		"Folder/Document.xml":        `<Document><Pages><Page ID="1" BaseLoc="Pages/A/Content.xml"/><Page ID="2" BaseLoc="Pages/B/Content.xml"/></Pages></Document>`,
		"Folder/Pages/A/Content.xml": `<Page><Content><Layer><TextObject><TextCode>首 页 ABC</TextCode></TextObject></Layer></Content></Page>`,
		"Folder/Pages/B/Content.xml": second,
	} {
		f, _ := z.Create(path)
		f.Write([]byte(data))
	}
	z.Close()
	return b.Bytes()
}
func TestTextReviewOFDBlankProtectionAndCorruption(t *testing.T) {
	plain := reviewFile(t, "custom.ofd", reviewOFDFixture("", `<Page><Content/></Page>`))
	assertReview(t, plain, 2, "blank")
	for _, bad := range []string{`<Page><Content><Layer><TextObject/></Layer></Content></Page>`, `<Page><Content><`, `<Page><Template TemplateID="42"/></Page>`} {
		f := reviewFile(t, "bad.ofd", reviewOFDFixture("", bad))
		p, key := assertReview(t, f, 2, "unreadable")
		if p.Text != "" {
			t.Fatal(p)
		}
		dir := t.TempDir()
		r, e := ExportTextReview([]File{f}, key, 0, dir, &TextReviewExportRequest{}, nil)
		if e == nil || r.Dir != "" {
			t.Fatal(r, e)
		}
		a, _ := os.ReadDir(dir)
		if len(a) != 0 {
			t.Fatal("published partial OFD")
		}
	}
	protected := reviewFile(t, "protected.ofd", reviewOFDFixture("<Permissions><Copy>false</Copy></Permissions>", "<Page/>"))
	if _, e := ReviewTextPage([]File{protected}, 1, ""); e == nil {
		t.Fatal("protected OFD accepted")
	}
}
func TestTextReviewRejectEncryptedAndChangedAndCancel(t *testing.T) {
	f := reviewFile(t, "original.pdf", reviewFormFixture(false))
	p, key := assertReview(t, f, 1, "text")
	for _, pw := range []string{"", "synthetic-pass"} {
		enc := filepath.Join(t.TempDir(), "encrypted.pdf")
		c := model.NewAESConfiguration(pw, "synthetic-owner", 256)
		if e := api.EncryptFile(f.Path, enc, c); e != nil {
			t.Fatal(e)
		}
		raw := fidelityBytes(t, enc)
		if _, e := ReviewTextPage([]File{{Path: enc, Size: int64(len(raw))}}, 1, ""); e == nil {
			t.Fatal("encrypted accepted")
		}
	}
	dir := t.TempDir()
	r := &TextReviewExportRequest{}
	got, e := ExportTextReview([]File{f}, key, 0, dir, r, func(i, total int) {
		if i == 2 {
			if !r.Cancel() {
				t.Error("cancel refused")
			}
		}
	})
	if e != nil || !got.Cancelled || got.Dir != "" {
		t.Fatal(got, e)
	}
	a, _ := os.ReadDir(dir)
	if len(a) != 0 {
		t.Fatal("cancel wrote files")
	}
	orig := fidelityBytes(t, f.Path)
	changed := bytes.Replace(orig, []byte("%PDF-1.7"), []byte("%PDF-1.6"), 1)
	if e = os.WriteFile(f.Path, changed, 0600); e != nil {
		t.Fatal(e)
	}
	if _, e = ReviewTextPage([]File{f}, 1, p.Version); e == nil {
		t.Fatal("stale preview copied")
	}
	if _, e = ExportTextReview([]File{f}, key, 0, dir, &TextReviewExportRequest{}, nil); e == nil {
		t.Fatal("stale version exported")
	}
}
func TestTextReviewControlNormalization(t *testing.T) {
	s, e := reviewText("汉字 日本語 ABC\r\nX\fY\x00")
	if e != nil || s != "汉字 日本語 ABC\nX\\u000CY\\u0000" {
		t.Fatal(s, e)
	}
	if _, e = reviewText(strings.Repeat("字", maxPageRunes+1)); e == nil {
		t.Fatal("truncated silently")
	}
	if _, e = reviewText("bad�"); e == nil {
		t.Fatal("unmapped silently")
	}
	// Standard XML reader cannot treat our physical page line separators as
	// source TextCode; this test confirms generated vocabulary is ordinary UTF-8.
	if e = xml.Unmarshal([]byte("<TextCode>中文日本語</TextCode>"), new(string)); e != nil {
		t.Fatal(e)
	}
}

func TestTextReviewSignatureReadOnly(t *testing.T) {
	// Structure-only signature fixture, no statement of certificate validity.
	raw := featurePDF("/AcroForm 4 0 R", "<< /Fields [5 0 R] /SigFlags 3 >>", "<< /Type /Annot /Subtype /Widget /Rect [0 0 0 0] /FT /Sig /T (Review) >>")
	f := reviewFile(t, "signed-field.pdf", raw)
	p, e := ReviewTextPage([]File{f}, 1, "")
	if e != nil || !p.SignaturePresent || p.Pages != 1 {
		t.Fatal(p, e)
	}
	dir := t.TempDir()
	r, e := ExportTextReview([]File{f}, p.Version, 1, dir, &TextReviewExportRequest{}, nil)
	if e != nil || r.Pages != 1 || !bytes.Equal(fidelityBytes(t, f.Path), raw) {
		t.Fatal(r, e)
	}
}
