package core

import (
	"bytes"
	"crypto/sha256"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestFifthScanCompressionRealConsumers(t *testing.T) {
	raw := scanLargeFixture(t)
	src := fixtureFile(t, t.TempDir(), "两页扫描.pdf", raw)
	info, e := InspectScanCompression(src, nil, nil)
	if e != nil {
		t.Fatal(e)
	}
	parent := t.TempDir()
	r, e := CompressScanPDF(src, info.Version, "compact", parent, nil, nil)
	if e != nil || !r.Saved || r.Pages != 2 || r.OutputBytes >= r.SourceBytes || r.ChangedImages != 2 {
		t.Fatal(r, e)
	}
	p := filepath.Join(r.Dir, r.FileName)
	b, e := os.ReadFile(p)
	if e != nil {
		t.Fatal(e)
	}
	out := File{Path: p, Size: int64(len(b))}
	// A lossy copy can have unchanged page geometry while visibly differing
	// from the source. The regular visual tool must not call it lossless.
	report, e := ComparePDF([]File{src, out}, 1, nil, nil)
	if e != nil || len(report.Rows) != 2 {
		t.Fatal(report, e)
	}
	for _, row := range report.Rows {
		if !row.Compared || row.GeometryChanged || row.Status != "different" || row.ChangedPixels == 0 {
			t.Fatal("lossy output misclassified", row)
		}
	}
	// The complete document is still readable as a local preview.
	q := numberedQueue(out)
	w := httptest.NewRecorder()
	q.Preview(w, httptest.NewRequest("GET", "/preview/1", nil))
	if w.Code != 200 || !bytes.Equal(w.Body.Bytes(), b) || w.Header().Get("X-Document") == "" {
		t.Fatal("preview mismatch", w.Code)
	}
	qc, e := RunQc([]File{src, out}, QcOptions{}, t.TempDir(), nil, nil)
	if e != nil || qc.Total != 2 {
		t.Fatal(qc, e)
	}
	for _, f := range qc.Files {
		c := exactQcCheck(f, "整页检测范围")
		if c == nil || c.Status != "PASS" || !strings.Contains(c.Measured, "2/2") {
			t.Fatal("quality scan incomplete", c)
		}
	}
	orig, comp := exactQcCheck(qc.Files[0], "第1页 分辨率"), exactQcCheck(qc.Files[1], "第1页 分辨率")
	if orig == nil || comp == nil || orig.Measured == comp.Measured {
		t.Fatal("placement DPI loss not reflected", orig, comp)
	}
	if !bytes.Equal(raw, fidelityBytes(t, src.Path)) || !bytes.Equal(b, fidelityBytes(t, out.Path)) {
		t.Fatal("source or accepted derivative modified")
	}
	t.Logf("real compact %d -> %d bytes; actual visual change both pages, unchanged geometry; read-only preview exact; QC original vs copy DPI %s / %s; source SHA256=%x", src.Size, out.Size, orig.Measured, comp.Measured, sha256.Sum256(raw))
	for _, f := range []File{src, out} {
		page, e := ReviewTextPage([]File{f}, 1, "")
		if e != nil || page.Status != "no-text" || page.Text != "" {
			t.Fatal("image-only misclassified by text view", page, e)
		}
	}
	// Known synthetic input with searchable OCR is not eligible, even if its
	// visual drawing is an ordinary displayed scan.
	withText, e := buildDoubleLayerPDF([]ocrPage{sampleOcrPage("原始文字 HIDDEN")})
	if e != nil {
		t.Fatal(e)
	}
	searchable := fixtureFile(t, t.TempDir(), "含文字层.pdf", withText)
	if info, e := InspectScanCompression(searchable, nil, nil); e == nil || info.Version != "" {
		t.Fatal("searchable input admitted to lossy scan-only profile", info, e)
	}
	d := os.Getenv("DOCTRANS_SYNTHETIC_GUARD_ROOT")
	if d != "" {
		for _, name := range []string{"owner-restricted.pdf", "password-protected.pdf", "indirect-encrypted.pdf", "signed.pdf", "broken-stream.pdf"} {
			fp := filepath.Join(d, name)
			p0, e := os.ReadFile(fp)
			if e != nil {
				t.Fatal(e)
			}
			f := File{Path: fp, Size: int64(len(p0))}
			if v, e := InspectScanCompression(f, nil, nil); e == nil || v.Version != "" || (strings.Contains(name, "encrypted") || strings.Contains(name, "protected") || strings.Contains(name, "restricted")) && !strings.Contains(e.Error(), "加密") {
				t.Fatal("ineligible protected/damaged input admitted or ambiguous rejection", name, v, e)
			}
			if strings.Contains(name, "encrypted") || strings.Contains(name, "protected") || strings.Contains(name, "restricted") {
				if v, e := ReviewTextPage([]File{f}, 1, ""); e == nil || v.Version != "" || !strings.Contains(e.Error(), "加密") {
					t.Fatal("protected source text review admitted/unexplained", name, v, e)
				}
			}
			if !bytes.Equal(p0, fidelityBytes(t, fp)) {
				t.Fatal("changed", name)
			}
			t.Logf("preflight refused %s hash %x", name, sha256.Sum256(p0))
		}
	}
}
