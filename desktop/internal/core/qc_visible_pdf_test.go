package core

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type qcFixturePage struct {
	Content, Extra string
	OnlyLogo       bool
	MediaBox       string
}

// All generated PDF content is synthetic. Keep an independent writer,
// so a conversion bug in buildDoubleLayerPDF cannot manufacture expected results.
func qcVisibleFixture(t *testing.T, pages ...qcFixturePage) []byte {
	t.Helper()
	scan, e := encodeJPEG(sharpTextImage(1000, 1400))
	if e != nil {
		t.Fatal(e)
	}
	logo, e := encodeJPEG(sharpTextImage(100, 120))
	if e != nil {
		t.Fatal(e)
	}
	objects := [][]byte{[]byte("<< /Type /Catalog /Pages 2 0 R >>"), nil,
		[]byte("<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>"),
		streamObject("/Type /XObject /Subtype /Image /Width 1000 /Height 1400 /ColorSpace /DeviceRGB /BitsPerComponent 8 /Filter /DCTDecode", scan),
		streamObject("/Type /XObject /Subtype /Image /Width 100 /Height 120 /ColorSpace /DeviceRGB /BitsPerComponent 8 /Filter /DCTDecode", logo),
		[]byte("<< /Type /ExtGState /ca 0 /CA 0 >>")}
	var ids []string
	for _, p := range pages {
		n := len(objects) + 1
		ids = append(ids, fmt.Sprintf("%d 0 R", n))
		resources := "/Scan 4 0 R /Logo 5 0 R"
		if p.OnlyLogo {
			resources = "/Logo 5 0 R"
		}
		box := p.MediaBox
		if box == "" {
			box = "0 0 240 336"
		}
		objects = append(objects, []byte(fmt.Sprintf("<< /Type /Page /Parent 2 0 R /MediaBox [%s] %s /Resources << /Font << /F1 3 0 R >> /XObject << %s >> /ExtGState << /Clear 6 0 R >> >> /Contents %d 0 R >>", box, p.Extra, resources, n+1)), streamObject("", []byte(p.Content)))
	}
	objects[1] = []byte(fmt.Sprintf("<< /Type /Pages /Count %d /Kids [%s] >>", len(pages), strings.Join(ids, " ")))
	var out bytes.Buffer
	out.WriteString("%PDF-1.7\n")
	offsets := []int{0}
	for i, o := range objects {
		offsets = append(offsets, out.Len())
		fmt.Fprintf(&out, "%d 0 obj\n%s\nendobj\n", i+1, o)
	}
	off := out.Len()
	fmt.Fprintf(&out, "xref\n0 %d\n0000000000 65535 f \n", len(offsets))
	for _, n := range offsets[1:] {
		fmt.Fprintf(&out, "%010d 00000 n \n", n)
	}
	fmt.Fprintf(&out, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(offsets), off)
	return out.Bytes()
}

const qcSharpScan = "q 240 0 0 336 0 0 cm /Scan Do Q\n"
const qcCoverWhite = "1 g 0 0 240 336 re f\n"

func qcTextLayout() string {
	var out strings.Builder
	for y := 36; y < 300; y += 20 {
		fmt.Fprintf(&out, "BT /F1 13 Tf 22 %d Td (Document sample 12345) Tj ET\n", y)
	}
	return out.String()
}

func qcVisibleInputs(t *testing.T, dir string) []File {
	t.Helper()
	pages := []qcFixturePage{
		{Content: qcSharpScan}, // normal 300 placement DPI
		{},                     // actual empty page
		{Content: qcTextLayout() + "q 24 0 0 28.8 204 302 cm /Logo Do Q\n"},                // vector text + small picture
		{Content: qcSharpScan + qcCoverWhite},                                              // embedded nonblank but actually invisible
		{Content: qcTextLayout()},                                                          // vector only
		{Content: qcSharpScan, Extra: "/Rotate 90 /CropBox [12 16 228 320]"},               // rotated/cropped scan
		{Content: "q 240 0 0 336 240 0 cm /Scan Do Q\n"},                                   // drawn wholly off page
		{Content: "/Clear gs 0 g 0 0 240 336 re f\n"},                                      // transparent black rectangle: actually blank
		{Content: qcSharpScan, Extra: "/UserUnit 2"},                                       // nonstandard physical coordinate size
		{Content: "q 100 0 0 100 0 0 cm /Logo Do Q q 120 0 0 168 120 168 cm /Scan Do Q\n"}, // multiple scans/mixed
		{Content: qcSharpScan + "BT 3 Tr /F1 10 Tf 14 20 Td (Invisible OCR text) Tj ET\n"},
	}
	data := qcVisibleFixture(t, pages...)
	p := fixtureFile(t, dir, "合成-整页.pdf", data)
	pure := fixtureFile(t, dir, "合成-原生.pdf", qcVisibleFixture(t, qcFixturePage{Content: qcTextLayout()}))
	malformed := fixtureFile(t, dir, "合成-损坏.pdf", []byte("%PDF-1.7\nnot a document"))
	return []File{p, pure, malformed}
}
func exactQcCheck(r QcFileResult, name string) *QcCheck {
	for i := range r.Checks {
		if r.Checks[i].Name == name {
			return &r.Checks[i]
		}
	}
	return nil
}

func TestQcVisiblePDFIntegrity(t *testing.T) {
	files := qcVisibleInputs(t, t.TempDir())
	sums := map[string][32]byte{}
	for _, f := range files {
		b, e := os.ReadFile(f.Path)
		if e != nil {
			t.Fatal(e)
		}
		sums[f.Path] = sha256.Sum256(b)
	}
	report, e := RunQc(files, QcOptions{}, t.TempDir(), func(string) {}, nil)
	if e != nil {
		t.Fatal(e)
	}
	r := report.Files[0]
	if r.Pages != 11 {
		t.Fatalf("wrong page count: %+v", r)
	}
	t.Logf("visible report:\n%+v", r.Checks)
	tests := []struct{ Name, Status, Measure string }{
		{"第1页 分辨率", "PASS", "300 DPI"},
		{"第2页 空白页", "FAIL", "0.000%"},
		{"第3页 空白页", "PASS", "非白占比"},
		{"第3页 扫描质量", "WARN", "无法自动判定"},
		{"第4页 空白页", "FAIL", "0.000%"},
		{"第5页 空白页", "PASS", "非白占比"},
		{"第5页 扫描质量", "WARN", "不适用"},
		{"第6页 分辨率", "PASS", "300 DPI"},
		{"第7页 空白页", "FAIL", "0.000%"},
		{"第8页 空白页", "FAIL", "0.000%"},
		{"第9页 扫描质量", "WARN", "无法自动判定"},
		{"第10页 扫描质量", "WARN", "无法自动判定"},
		{"第11页 分辨率", "PASS", "300 DPI"},
		{"整页检测范围", "PASS", "11/11"},
	}
	for _, c := range tests {
		t.Run(c.Name, func(t *testing.T) {
			got := exactQcCheck(r, c.Name)
			if got == nil || got.Status != c.Status || !strings.Contains(got.Measured, c.Measure) {
				t.Errorf("got %+v want %+v", got, c)
			}
		})
	}
	for _, c := range r.Checks {
		if (strings.HasPrefix(c.Name, "第3页 ") || strings.HasPrefix(c.Name, "第5页 ") || strings.HasPrefix(c.Name, "第9页 ") || strings.HasPrefix(c.Name, "第10页 ")) && strings.Contains(c.Name, "模糊") && c.Status == "FAIL" {
			t.Errorf("unsupported blur judged as failure: %+v", c)
		}
	}
	if report.Files[1].Status != "WARN" || report.Files[2].Status != "FAIL" || report.Total != 3 {
		t.Errorf("file isolation: %+v", report)
	}
	csv, e := os.ReadFile(filepath.Join(report.Dir, "质检报告.csv"))
	if e != nil || !bytes.Contains(csv, []byte("11/11")) || !bytes.Contains(csv, []byte("第4页 空白页")) {
		t.Errorf("CSV coverage absent: %v", e)
	}
	for _, f := range files {
		b, e := os.ReadFile(f.Path)
		if e != nil || sha256.Sum256(b) != sums[f.Path] {
			t.Errorf("changed source %s", f.Path)
		}
	}
}
func TestQcVisiblePDFLimitAndCancellation(t *testing.T) {
	f := qcVisibleInputs(t, t.TempDir())[0]
	report, e := RunQc([]File{f}, QcOptions{MaxPages: 1}, t.TempDir(), func(string) {}, nil)
	if e != nil {
		t.Fatal(e)
	}
	r := report.Files[0]
	coverage := exactQcCheck(r, "整页检测范围")
	if coverage == nil || coverage.Status != "WARN" || !strings.Contains(coverage.Measured, "1/11") || r.Status == "PASS" || exactQcCheck(r, "第2页 空白页") != nil {
		t.Errorf("incorrect coverage %+v", r)
	}
	out := t.TempDir()
	checks := 0
	_, e = RunQc([]File{f}, QcOptions{}, out, func(string) {}, func() bool { checks++; return checks >= 4 })
	if e == nil {
		t.Error("cancelled QC reported success")
	}
	if entries, e := os.ReadDir(out); e != nil || len(entries) != 0 {
		t.Errorf("cancel left reports %+v %v", entries, e)
	}
}

func TestQcVisiblePDFSmallLogoClipLowDPIAndOddSize(t *testing.T) {
	d := t.TempDir()
	src := fixtureFile(t, d, "布局边界.pdf", qcVisibleFixture(t,
		qcFixturePage{Content: qcTextLayout() + "q 24 0 0 28.8 204 302 cm /Logo Do Q", OnlyLogo: true},
		qcFixturePage{Content: "q 240 0 0 336 0 0 cm /Logo Do Q", OnlyLogo: true},
		qcFixturePage{Content: "q 30 40 180 250 re W n " + qcSharpScan + "Q"},
		qcFixturePage{Content: qcSharpScan, MediaBox: "0 0 240 18000"},
		qcFixturePage{Content: qcSharpScan}))
	report, e := RunQc([]File{src}, QcOptions{}, t.TempDir(), nil, nil)
	if e != nil {
		t.Fatal(e)
	}
	r := report.Files[0]
	cases := []struct{ name, status, want string }{
		{"第1页 扫描质量", "WARN", "无法自动判定"},
		{"第1页 空白页", "PASS", "非白占比"},
		{"第2页 分辨率", "FAIL", "26 DPI"},
		{"第3页 扫描质量", "WARN", "无法自动判定"},
		{"第4页 整页检测", "WARN", "未检测"},
		{"第5页 分辨率", "PASS", "300 DPI"},
		{"整页检测范围", "WARN", "4/5"},
	}
	for _, x := range cases {
		t.Run(x.name, func(t *testing.T) {
			got := exactQcCheck(r, x.name)
			if got == nil || got.Status != x.status || !strings.Contains(got.Measured, x.want) {
				t.Fatalf("got %+v want %+v; all: %+v", got, x, r.Checks)
			}
		})
	}
	if q := exactQcCheck(r, "第3页 扫描质量"); q == nil || !strings.Contains(q.Message, "裁剪") {
		t.Errorf("clipping not explained: %+v", q)
	}
	// Source size cap is an explicit incomplete report, not a false PASS or destructive retry.
	huge := filepath.Join(d, "大文件.pdf")
	file, e := os.Create(huge)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = file.WriteString("%PDF-1.7"); e != nil {
		t.Fatal(e)
	}
	if e = file.Truncate(qcMaxInputBytes + 1); e != nil {
		t.Fatal(e)
	}
	if e = file.Close(); e != nil {
		t.Fatal(e)
	}
	report, e = RunQc([]File{{Path: huge, Size: qcMaxInputBytes + 1}}, QcOptions{}, t.TempDir(), nil, nil)
	if e != nil || report.Warn != 1 || report.Files[0].Checks[0].Measured != "未检测" {
		t.Fatalf("oversize read returned %v %+v", e, report)
	}
	stat, e := os.Stat(huge)
	if e != nil || stat.Size() != qcMaxInputBytes+1 {
		t.Fatalf("oversize original changed: %v", e)
	}
}

func TestQcVisiblePDFSampleBudget(t *testing.T) {
	if os.Getenv("DOCTRANS_SYNTHETIC_QC_STRESS") != "1" {
		t.Skip("synthetic 225-page bounded-sample performance test; opt in")
	}
	p := make([]qcFixturePage, 225)
	for i := range p {
		p[i] = qcFixturePage{Content: "0 g 100 100 40 40 re f", MediaBox: "0 0 240 240"}
	}
	f := fixtureFile(t, t.TempDir(), "225页-纯合成.pdf", qcVisibleFixture(t, p...))
	b, _ := os.ReadFile(f.Path)
	report, e := RunQc([]File{f}, QcOptions{MaxPages: 300}, t.TempDir(), nil, nil)
	if e != nil {
		t.Fatal(e)
	}
	r := report.Files[0]
	q := exactQcCheck(r, "整页检测范围")
	if q == nil || q.Status != "WARN" || !strings.Contains(q.Measured, "222/225") || !strings.Contains(q.Message, "223–225") {
		t.Fatalf("budget/coverage got %+v", q)
	}
	if q := exactQcCheck(r, "第223页 空白页"); q != nil {
		t.Fatalf("over-budget page judged %+v", q)
	}
	actual, e := os.ReadFile(f.Path)
	if e != nil || sha256.Sum256(actual) != sha256.Sum256(b) {
		t.Fatal("source changed")
	}
	t.Logf("bounded visual sampling: %s %s", q.Measured, q.Message)
}
