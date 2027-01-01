package core

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestMalformedPageIsNotSimplyBlankForQC(t *testing.T) {
	data, e := buildDoubleLayerPDF([]ocrPage{sampleOcrPage("FIRST"), sampleOcrPage("MIDDLE"), sampleOcrPage("LAST")})
	if e != nil {
		t.Fatal(e)
	}
	p := bytes.Index(data, []byte("\n8 0 obj"))
	if p < 0 {
		t.Fatal("fixture lacks content stream")
	}
	n := bytes.Index(data[p:], []byte("stream\n"))
	if n < 0 {
		t.Fatal("fixture lacks stream")
	}
	bad := bytes.Clone(data)
	bad[p+n+len("stream\n")] = 0
	f := fixtureFile(t, t.TempDir(), "partial.pdf", bad)
	r, e := RunQc([]File{f}, QcOptions{}, t.TempDir(), nil, nil)
	if e != nil {
		t.Fatal(e)
	}
	report := r.Files[0]
	t.Logf("%+v", report.Checks)
	// No false claim that the corrupt page was tested for blankness.
	if exactQcCheck(report, "第2页 空白页") != nil {
		t.Error("unreadable page reported as visually inspected")
	}
	cov := exactQcCheck(report, "整页检测范围")
	if !(report.Status == "FAIL" && (cov == nil || !strings.Contains(cov.Measured, "3/3"))) {
		t.Errorf("corrupt page must not count as covered: %+v", report)
	}
	q := numberedQueue(f)
	if _, e := q.PageNumberInfo(1); e == nil {
		t.Error("invalid content accepted for numbering")
	}
	_, key, e := numberInput(q, 1)
	if e != nil {
		t.Fatal(e)
	}
	dest := t.TempDir()
	if r, e := q.NumberPages(1, key, PageNumberOptions{1, 3, 1, 12, "center"}, dest); e == nil || r.Dir != "" {
		t.Error("invalid content published", r, e)
	}
	entries, e := os.ReadDir(dest)
	if e != nil || len(entries) != 0 {
		t.Error("unvalidated result exists", entries, e)
	}
	if !bytes.Equal(fidelityBytes(t, f.Path), bad) {
		t.Fatal("source changed")
	}
}

func TestNumberedCopySearchAndQualityStayBoundToActualPages(t *testing.T) {
	// Physical page 2 really is empty, the other two are ordinary searchable content.
	raw := qcVisibleFixture(t, qcFixturePage{Content: qcTextLayout() + "BT /F1 12 Tf 42 45 Td (ALPHA_RECORD) Tj ET"}, qcFixturePage{}, qcFixturePage{Content: qcTextLayout() + "BT /F1 12 Tf 42 45 Td (BRAVO_RECORD) Tj ET"})
	f := fixtureFile(t, t.TempDir(), "before.pdf", raw)
	q := numberedQueue(f)
	report, e := RunQc([]File{f}, QcOptions{}, t.TempDir(), nil, nil)
	if e != nil {
		t.Fatal(e)
	}
	if c := exactQcCheck(report.Files[0], "第2页 空白页"); c == nil || c.Status != "FAIL" || !strings.Contains(c.Measured, "0.000%") {
		t.Fatal("original blank not identified", c)
	}
	info, e := q.PageNumberInfo(1)
	if e != nil {
		t.Fatal(e)
	}
	out, e := q.NumberPages(1, info.Version, PageNumberOptions{1, 3, 9871, 18, "center"}, t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	path := filepath.Join(out.Dir, out.FileName)
	content, e := os.ReadFile(path)
	if e != nil {
		t.Fatal(e)
	}
	ix, e := NewFulltextIndex(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	scan, e := ix.IndexDir(out.Dir, nil)
	if e != nil || scan.Indexed != 1 || scan.Failed != 0 || ix.Stats().Pages != 3 {
		t.Fatal(scan, e, ix.Stats())
	}
	for _, v := range []struct {
		q string
		p int
	}{{"ALPHA_RECORD", 1}, {"9872", 2}, {"BRAVO_RECORD", 3}, {"9873", 3}} {
		result := ix.Search(v.q, 10)
		if result.Total != 1 || result.Hits[0].Page != v.p || result.Hits[0].PageUnverified {
			t.Fatal(v, result)
		}
	}
	report, e = RunQc([]File{{Path: path, Size: int64(len(content))}}, QcOptions{}, t.TempDir(), nil, nil)
	if e != nil {
		t.Fatal(e)
	}
	marked := report.Files[0]
	t.Logf("numbered page with originally blank body: %+v", exactQcCheck(marked, "第2页 空白页"))
	// A footer adds real ink. The visual-only QC must NOT claim it certified a
	// document's original body, DPI, or completeness after numbering.
	c := exactQcCheck(marked, "第2页 扫描质量")
	if c == nil || c.Status != "WARN" || marked.Status == "PASS" {
		t.Fatal("numbered copy implied real scan quality", marked)
	}
	if !bytes.Equal(raw, fidelityBytes(t, f.Path)) {
		t.Fatal("source changed")
	}
}
