package core

import (
	"bytes"
	"compress/zlib"
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func jointNestedFixture(broken bool) []byte {
	// Two real PDF pages, one with text inside a Form and one with regular
	// text. The corruption case is an ordinary truncated compressed Form.
	s := func(dict string, raw []byte) string {
		return fmt.Sprintf("<< %s /Length %d >>\nstream\n%s\nendstream", dict, len(raw), raw)
	}
	var z bytes.Buffer
	w := zlib.NewWriter(&z)
	w.Write([]byte("BT /F 12 Tf 10 35 Td (FORM TEXT) Tj ET"))
	w.Close()
	stream := z.Bytes()
	if broken {
		stream = stream[:len(stream)-4]
	}
	objects := []string{
		"<< /Type /Catalog /Pages 2 0 R >>", "<< /Type /Pages /Kids [3 0 R 4 0 R] /Count 2 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /Contents 5 0 R /Resources << /XObject << /Fm 6 0 R >> >> >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /Contents 8 0 R /Resources << /Font << /F 7 0 R >> >> >>",
		s("", []byte("q /Fm Do Q")),
		s("/Type /XObject /Subtype /Form /BBox [0 0 100 100] /Resources << /Font << /F 7 0 R >> >> /Filter /FlateDecode", stream),
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>", s("", []byte("BT /F 12 Tf 10 35 Td (PLAIN TEXT) Tj ET")),
	}
	var out bytes.Buffer
	out.WriteString("%PDF-1.5\n")
	offsets := []int{0}
	for i, o := range objects {
		offsets = append(offsets, out.Len())
		fmt.Fprintf(&out, "%d 0 obj\n%s\nendobj\n", i+1, o)
	}
	x := out.Len()
	fmt.Fprintf(&out, "xref\n0 %d\n0000000000 65535 f \n", len(offsets))
	for _, i := range offsets[1:] {
		fmt.Fprintf(&out, "%010d 00000 n \n", i)
	}
	fmt.Fprintf(&out, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(offsets), x)
	return out.Bytes()
}
func TestFifthNestedStreamAcrossActualEntryPoints(t *testing.T) {
	normal, bad := jointNestedFixture(false), jointNestedFixture(true)
	q, paths, _ := duplexTestPair(t, normal, bad)
	out := t.TempDir()
	files, _ := q.Inputs(1)
	corrupted := numberedQueue(files[1])
	if info, e := corrupted.PageNumberInfo(1); e == nil || info.Version != "" {
		t.Error("number preview ignored damaged nested stream")
	}
	for _, op := range []string{"merge", "split", "optimize"} {
		args := []File{files[1]}
		if op == "merge" {
			args = files
		}
		r, e := Convert(args, op, out, func(string) {})
		if e == nil || r.Dir != "" {
			t.Error("damaged nested stream published", op, e, r)
		}
	}
	p := httptest.NewRecorder()
	corrupted.Preview(p, httptest.NewRequest("GET", "/preview/1", nil))
	r, e := corrupted.Export(1, p.Header().Get("X-Document"), []Edit{{1, 0}, {2, 0}}, out)
	if e == nil || r.Dir != "" {
		t.Error("page export published damaged Form", e, r)
	}
	qc, e := RunQc([]File{files[1]}, QcOptions{}, t.TempDir(), nil, nil)
	if e != nil {
		t.Fatal(e)
	}
	if c := exactQcCheck(qc.Files[0], "整页检测范围"); c == nil || c.Status == "PASS" {
		t.Error("QC marks corrupted nested content as measured", c)
	}
	if row := exactQcCheck(qc.Files[0], "第1页 空白页"); row != nil {
		t.Error("unreadable Form is reported as blank test", row)
	}
	compared, e := ComparePDF(files, 1, nil, nil)
	if e == nil && (len(compared.Rows) != 2 || compared.Rows[0].Compared || compared.Rows[0].Status == "same") {
		t.Error("visual comparison of malformed Form claims inspected/equal", compared.Rows)
	}
	ix, e := NewFulltextIndex(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	if r, e := ix.IndexDir(filepath.Dir(paths[0]), nil); e != nil || r.Indexed != 1 || r.Failed != 1 {
		t.Error("partial nested text indexed", r, e)
	}
	if rows := ix.Search("PLAIN TEXT", 10); rows.Total != 1 {
		t.Error("partial document text returned", rows)
	}
	// Legal Form remains searchable and readable; do not reject every PDF
	// containing a Form or any normal document with blank positions.
	if got, e := numberedQueue(files[0]).PageNumberInfo(1); e != nil || got.Pages != 2 {
		t.Error("legal form rejected", e, got)
	}
	if hits := ix.Search("FORM TEXT", 10); hits.Total != 1 || hits.Hits[0].Page != 1 {
		t.Error("legitimate nested text missing", hits)
	}
	view, e := ReviewTextPage([]File{files[1]}, 1, "")
	if e != nil || view.Status != "unreadable" || view.Text != "" {
		t.Fatal("damaged nested Form exposed partial page", view, e)
	}
	later, e := ReviewTextPage([]File{files[1]}, 2, view.Version)
	if e != nil || later.Status != "text" {
		t.Fatal("valid later page inaccessible", later, e)
	}
	exportParent := t.TempDir()
	if result, e := ExportTextReview([]File{files[1]}, view.Version, 0, exportParent, &TextReviewExportRequest{}, nil); e == nil || result.Dir != "" {
		t.Fatal("partial text export", e, result)
	}
	if entries, _ := os.ReadDir(exportParent); len(entries) != 0 {
		t.Fatal("partial text export files", entries)
	}
	if !bytes.Equal(normal, fidelityBytes(t, paths[0])) || !bytes.Equal(bad, fidelityBytes(t, paths[1])) {
		t.Fatal("originals changed")
	}
	if entries, _ := os.ReadDir(out); len(entries) != 0 {
		t.Errorf("unvalidated derivative count %d", len(entries))
	}
}
