package core

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// Deliberately malformed, physically unprotected synthetic PDFs merely declare
// encryption in their trailer. Test fail-closed document admission, not opening
// encrypted content or attempting credentials.
func TestFourthSharedDeclaredProtection(t *testing.T) {
	plain := scanDuplexFixture("ARCHIVE", 2, 0)
	mark := func(m string) []byte {
		return bytes.Replace(plain, []byte("trailer\n<<"), []byte("trailer\n<< "+m+" "), 1)
	}
	old := mark("/Encrypt << /Filter /Standard >>")
	x := bytes.LastIndex(plain, []byte("startxref\n"))
	prev, e := strconv.Atoi(strings.SplitN(string(plain[x+10:]), "\n", 2)[0])
	if e != nil {
		t.Fatal(e)
	}
	historical := append(bytes.Clone(old), []byte(fmt.Sprintf("xref\n0 1\n0000000000 65535 f \ntrailer\n<< /Size 8 /Root 1 0 R /Prev %d >>\nstartxref\n%d\n%%%%EOF\n", prev, len(old)))...)
	for _, c := range []struct {
		name string
		data []byte
	}{{"direct", old}, {"indirect", mark("/Encrypt 7 0 R")}, {"historical", historical}} {
		t.Run(c.name, func(t *testing.T) {
			q, paths, out := duplexTestPair(t, plain, c.data)
			files, _ := q.Inputs(1)
			if review, e := new(DuplexSessions).Inspect(q, 1); e == nil || review.Token != "" {
				t.Error("duplex accepted declared encryption", e)
			}
			num := numberedQueue(files[1])
			if n, e := num.PageNumberInfo(1); e == nil || n.Version != "" {
				t.Error("numbering preflight accepts declared protection", e)
			}
			// This test never invokes a rewrite on any encryption-marked document.
			if r, e := ComparePDF(files, 1, nil, nil); e == nil {
				t.Error("compare admitted uncertain/protected PDF", r.Rows)
			}
			ix, e := NewFulltextIndex(t.TempDir())
			if e != nil {
				t.Fatal(e)
			}
			rr, e := ix.IndexDir(filepath.Dir(paths[0]), nil)
			if e != nil || rr.Indexed != 1 || rr.Failed != 1 {
				t.Error("index accepted declared protection", rr, e)
			}
			qc, e := RunQc([]File{files[1]}, QcOptions{}, t.TempDir(), nil, nil)
			if e != nil {
				t.Fatal(e)
			}
			if qc.Pass != 0 {
				t.Error("QC fully passed declared protection", qc.Message)
			}
			if !bytes.Equal(fidelityBytes(t, paths[0]), plain) || !bytes.Equal(fidelityBytes(t, paths[1]), c.data) {
				t.Fatal("originals changed")
			}
			entries, _ := os.ReadDir(out)
			if len(entries) != 0 {
				t.Fatal("unexpected output")
			}
		})
	}
	// Merely mentioning Encrypt in a visible ordinary text run must not be
	// mistaken for a protected file. No malformed xref table involved.
	ordinary := scanDuplexFixture("Encrypt", 2, 0)
	q, paths, out := duplexTestPair(t, ordinary, plain)
	files, _ := q.Inputs(1)
	if r, e := new(DuplexSessions).Inspect(q, 1); e != nil || r.Token == "" {
		t.Fatal("benign text rejected", r, e)
	}
	if _, e := numberedQueue(files[0]).PageNumberInfo(1); e != nil {
		t.Fatal("numbering benign text rejected", e)
	}
	if r, e := ComparePDF(files, 1, nil, nil); e != nil || len(r.Rows) != 2 {
		t.Fatal(e, r)
	}
	ix, e := NewFulltextIndex(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	if r, e := ix.IndexDir(filepath.Dir(paths[0]), nil); e != nil || r.Indexed != 2 || ix.Search("Encrypt", 20).Total != 2 {
		t.Fatal(r, e)
	}
	if r, e := RunQc(files, QcOptions{}, out, nil, nil); e != nil || r.Fail != 0 {
		t.Fatal(r, e)
	}
}

func TestFourthDuplexNumberCompareIndexQuality(t *testing.T) {
	first, second := scanDuplexFixture("FRONT", 2, 0), scanDuplexFixture("BACK", 2, 90)
	q, paths, out := duplexTestPair(t, first, second)
	session := new(DuplexSessions)
	review, e := session.Inspect(q, 1)
	if e != nil {
		t.Fatal(e)
	}
	exported, e := session.Export(q, 1, review.Token, DuplexRequest{Front: 1, BackOrder: "same", Confirmed: true}, out)
	if e != nil || exported.Pages != 4 {
		t.Fatal(exported, e)
	}
	file := filepath.Join(exported.Dir, "duplex.pdf")
	merged, e := os.ReadFile(file)
	if e != nil {
		t.Fatal(e)
	}
	src := File{Path: file, Size: int64(len(merged))}
	num := numberedQueue(src)
	stamp, e := num.PageNumberInfo(1)
	if e != nil {
		t.Fatal(e)
	}
	numbered, e := num.NumberPages(1, stamp.Version, PageNumberOptions{First: 2, Last: 2, Start: 98765, FontSize: 10, Position: "center"}, out)
	if e != nil {
		t.Fatal(e)
	}
	npath := filepath.Join(numbered.Dir, numbered.FileName)
	b, e := os.ReadFile(npath)
	if e != nil {
		t.Fatal(e)
	}
	target := File{Path: npath, Size: int64(len(b))}
	ix, e := NewFulltextIndex(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	if r, e := ix.IndexDir(numbered.Dir, nil); e != nil || r.Indexed != 1 || ix.Stats().Pages != 4 {
		t.Fatal(r, e)
	}
	for i, term := range []string{"FRONT-01", "BACK-01", "FRONT-02", "BACK-02"} {
		hits := ix.Search(term, 10).Hits
		if len(hits) != 1 || hits[0].Page != i+1 {
			t.Fatal(term, hits)
		}
	}
	if r := ix.Search("98765", 10); r.Total != 1 || r.Hits[0].Page != 2 {
		t.Fatal(r)
	}
	comparison, e := ComparePDF([]File{src, target}, 1, nil, nil)
	if e != nil || len(comparison.Rows) != 4 {
		t.Fatal(e, comparison)
	}
	for i, r := range comparison.Rows {
		want := "same"
		if i == 1 {
			want = "different"
		}
		if r.Status != want || !r.Compared || ((i == 1) != (r.ChangedPixels > 0)) {
			t.Fatal(i, r)
		}
	}
	qc, e := RunQc([]File{src, target}, QcOptions{}, t.TempDir(), nil, nil)
	if e != nil || qc.Total != 2 || qc.Pass != 0 || qc.Warn+qc.Fail != 2 {
		t.Fatal(qc, e)
	}
	for _, r := range qc.Files {
		if c := exactQcCheck(r, "整页检测范围"); c == nil || c.Status != "PASS" || !strings.Contains(c.Measured, "4/4") {
			t.Fatal(r)
		}
	}
	if !bytes.Equal(first, fidelityBytes(t, paths[0])) || !bytes.Equal(second, fidelityBytes(t, paths[1])) || !bytes.Equal(merged, fidelityBytes(t, file)) {
		t.Fatal("original or earlier result bytes changed")
	}
	t.Log("real duplex→numbered copy→physical fulltext pages; visual difference only on page 2, QC covers 4/4 each without promising scan quality; source and earlier results byte-identical")
}
