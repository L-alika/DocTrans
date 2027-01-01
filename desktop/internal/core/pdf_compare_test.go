package core

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"
	"strings"
	"testing"
)

type compareFixturePage struct{ Box, Extra, Content, Stamp string }

func compareFixturePDF(t *testing.T, pages ...compareFixturePage) []byte {
	t.Helper()
	// Independent PDF writer, no renderer or conversion helper creates
	// the expected pages. Typeface is a standard PDF font.
	objects := [][]byte{[]byte("<< /Type /Catalog /Pages 2 0 R >>"), nil, []byte("<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>"), []byte("<< /Type /ExtGState /ca 0 /CA 0 >>")}
	var kids []string
	for _, p := range pages {
		if p.Box == "" {
			p.Box = "0 0 240 336"
		}
		pageID := len(objects) + 1
		contentID := pageID + 1
		kids = append(kids, fmt.Sprintf("%d 0 R", pageID))
		annots := ""
		if p.Stamp != "" {
			annots = fmt.Sprintf("/Annots [%d 0 R]", pageID+2)
		}
		objects = append(objects, []byte(fmt.Sprintf("<< /Type /Page /Parent 2 0 R /MediaBox [%s] %s /Resources << /Font << /F1 3 0 R >> /ExtGState << /Clear 4 0 R >> >> /Contents %d 0 R %s >>", p.Box, p.Extra, contentID, annots)), streamObject("", []byte(p.Content)))
		if p.Stamp != "" {
			// Explicit visible stamp appearance (not an assumed semantic annotation).
			objects = append(objects, []byte(fmt.Sprintf("<< /Type /Annot /Subtype /Stamp /Rect [48 48 128 104] /F 4 /AP << /N %d 0 R >> >>", pageID+3)), streamObject("/Type /XObject /Subtype /Form /FormType 1 /BBox [0 0 80 56] /Resources << >>", []byte(p.Stamp)))
		}
	}
	objects[1] = []byte(fmt.Sprintf("<< /Type /Pages /Count %d /Kids [%s] >>", len(pages), strings.Join(kids, " ")))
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
func comparisonFixtures(t *testing.T, dir string) []File {
	t.Helper()
	body := "0 g 30 100 80 30 re f BT /F1 18 Tf 30 250 Td (Archive sample 123) Tj ET\n"
	hidden := func(s string) string { return body + "BT 3 Tr /F1 12 Tf 30 10 Td (" + s + ") Tj ET\n" }
	a := []compareFixturePage{
		{Content: body}, {Content: body}, {Content: hidden("Original invisible text")},
		{Box: "0 0 240 240"}, {}, {Extra: "/CropBox [0 0 200 300]", Content: body},
		{Content: body}, {}, // #8 fully transparent content will be introduced on candidate
	}
	b := []compareFixturePage{
		{Content: body}, {Content: body, Stamp: "1 0 0 rg 0 0 80 56 re f\n"}, {Content: hidden("Modified invisible text")},
		{Box: "0 0 240 240", Extra: "/Rotate 180"}, {Box: "0 0 288 336"}, {Extra: "/CropBox [20 0 220 300]", Content: body},
		{Extra: "/UserUnit 2", Content: body}, {Content: "/Clear gs 0 g 0 0 240 336 re f"}, {Content: body},
	}
	return []File{fixtureFile(t, dir, "基准.pdf", compareFixturePDF(t, a...)), fixtureFile(t, dir, "待核对.pdf", compareFixturePDF(t, b...))}
}

func decodeComparePNG(t *testing.T, encoded string) image.Image {
	t.Helper()
	data, e := base64.StdEncoding.DecodeString(encoded)
	if e != nil {
		t.Fatal(e)
	}
	img, e := png.Decode(bytes.NewReader(data))
	if e != nil {
		t.Fatal(e)
	}
	if max(img.Bounds().Dx(), img.Bounds().Dy()) > comparePreviewEdge {
		t.Fatal("preview exceeded dimensions")
	}
	return img
}
func TestComparePDFActualAppearanceAndGeometry(t *testing.T) {
	dir := t.TempDir()
	files := comparisonFixtures(t, dir)
	before := map[string][32]byte{}
	for _, f := range files {
		b, e := os.ReadFile(f.Path)
		if e != nil {
			t.Fatal(e)
		}
		before[f.Path] = sha256.Sum256(b)
	}
	r, e := ComparePDF(files, 1, nil, nil)
	if e != nil {
		t.Fatal(e)
	}
	if r.BasePages != 8 || r.CandidatePages != 9 || r.TotalPositions != 9 || r.End != 9 || r.NextStart != 0 || len(r.Rows) != 9 || r.BaseName != "基准.pdf" || r.CandidateName != "待核对.pdf" {
		t.Fatalf("bad report %+v", r)
	}
	want := []string{"same", "different", "same", "geometry", "geometry", "geometry", "limited", "same", "candidate-only"}
	for i, s := range want {
		q := r.Rows[i]
		t.Run(fmt.Sprintf("Page%d_%s", i+1, s), func(t *testing.T) {
			t.Logf("%+v", q)
			if q.Position != i+1 || q.Status != s {
				t.Errorf("want %s got %+v", s, q)
			}
		})
	}
	if r.Rows[0].ChangedPixels != 0 || r.Rows[2].ChangedPixels != 0 || !r.Rows[2].Compared || !r.Rows[7].Compared || r.Rows[7].ChangedPixels != 0 {
		t.Fatal("invisible content should not change visible samples")
	}
	if r.Rows[1].ChangedPixels <= 0 || !r.Rows[1].Limited || !r.Rows[1].Compared {
		t.Fatalf("stamp or scope missing: %+v", r.Rows[1])
	}
	if !r.Rows[3].GeometryChanged || r.Rows[3].ChangedPixels != 0 || r.Rows[3].Candidate.Rotation != 180 {
		t.Fatalf("rotation metadata lost %+v", r.Rows[3])
	}
	g := r.Rows[4]
	if !g.GeometryChanged || g.DPI != 144 || g.ChangedPixels != 64512 || g.ComparedPixels != 387072 {
		t.Fatalf("same physical sample grid/union wrong: %+v", g)
	}
	if !r.Rows[5].GeometryChanged || r.Rows[5].Base.WidthPt != r.Rows[5].Candidate.WidthPt {
		t.Fatal("shifted crop not found")
	}
	if r.Rows[6].Compared || !r.Rows[6].Limited || r.Rows[8].Compared {
		t.Fatal("unsupported and missing pages represented as compared")
	}
	p, e := PDFComparisonPage(files, r.Version, 2, nil)
	if e != nil {
		t.Fatal(e)
	}
	if p.Version != r.Version || p.Row.Status != "different" || p.Row.ChangedPixels != r.Rows[1].ChangedPixels || len(p.BasePNG)+len(p.CandidatePNG)+len(p.DifferencePNG) > comparePreviewPayload {
		t.Fatalf("preview metadata mismatch")
	}
	decodeComparePNG(t, p.BasePNG)
	decodeComparePNG(t, p.CandidatePNG)
	diff := decodeComparePNG(t, p.DifferencePNG)
	count := 0
	for y := 0; y < diff.Bounds().Dy(); y++ {
		for x := 0; x < diff.Bounds().Dx(); x++ {
			red, g, bl, _ := diff.At(x, y).RGBA()
			if red>>8 == 220 && g>>8 == 25 && bl>>8 == 68 {
				count++
			}
		}
	}
	if count == 0 {
		t.Fatal("stamp change absent from visible heatmap")
	}
	missing, e := PDFComparisonPage(files, r.Version, 9, nil)
	if e != nil || missing.BasePNG != "" || missing.CandidatePNG == "" || missing.DifferencePNG != "" || missing.Row.Compared {
		t.Errorf("missing-page preview wrongly paired: %v", e)
	}
	reversed, e := ComparePDF([]File{files[1], files[0]}, 9, nil, nil)
	if e != nil || reversed.Rows[0].Status != "base-only" || reversed.Version == r.Version {
		t.Fatalf("basis/order not preserved: %v %+v", e, reversed)
	}
	for _, f := range files {
		b, e := os.ReadFile(f.Path)
		if e != nil || before[f.Path] != sha256.Sum256(b) {
			t.Fatal("source modified")
		}
	}
	entries, e := os.ReadDir(dir)
	if e != nil || len(entries) != 2 {
		t.Fatal("unexpected extra files")
	}
}

func TestComparePDFRejectStaleAndCancelled(t *testing.T) {
	dir := t.TempDir()
	files := comparisonFixtures(t, dir)
	r, e := ComparePDF(files, 1, nil, nil)
	if e != nil {
		t.Fatal(e)
	}
	// Same-size, same-mtime replacement still invalidates the ordered byte version.
	old, e := os.ReadFile(files[1].Path)
	if e != nil {
		t.Fatal(e)
	}
	stat, e := os.Stat(files[1].Path)
	if e != nil {
		t.Fatal(e)
	}
	edited := bytes.Replace(old, []byte("Archive sample 123"), []byte("Archive sample 987"), 1)
	if len(edited) != len(old) || bytes.Equal(old, edited) {
		t.Fatal("invalid test substitution")
	}
	if e = os.WriteFile(files[1].Path, edited, 0600); e != nil {
		t.Fatal(e)
	}
	if e = os.Chtimes(files[1].Path, stat.ModTime(), stat.ModTime()); e != nil {
		t.Fatal(e)
	}
	if p, e := PDFComparisonPage(files, r.Version, 2, nil); e == nil || !strings.Contains(e.Error(), "已改变") || p.BasePNG != "" {
		t.Fatal("stale preview accepted", e)
	}
	if continued, e := ComparePDFSegment(files, 2, r.Version, nil, nil); e == nil || continued.Version != "" {
		t.Fatal("stale continuation accepted", e)
	}
	if p, e := PDFComparisonPage([]File{files[1], files[0]}, r.Version, 2, nil); e == nil || p.BasePNG != "" {
		t.Fatal("swapped stale preview accepted")
	}
	if _, e := ComparePDF(files, 0, nil, nil); e == nil {
		t.Fatal("bad range")
	}
	if _, e := ComparePDF(files, 10, nil, nil); e == nil {
		t.Fatal("out of range")
	}
	if _, e := ComparePDF(files[:1], 1, nil, nil); e == nil {
		t.Fatal("wrong source count")
	}
	stop := false
	report, e := ComparePDF(files, 1, func(_, _ int) { stop = true }, func() bool { return stop })
	if e != ErrPDFCompareCancelled || len(report.Rows) != 0 || report.Version != "" {
		t.Fatalf("cancel leaked partial report: %v", e)
	}
	request, e := NewPDFCompareRequest("abcdefabcdefabcdefabcdefabcdefab")
	if e != nil || request.Cancel("bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb") || request.Cancelled() || !request.Cancel("abcdefabcdefabcdefabcdefabcdefab") || !request.Cancelled() {
		t.Fatal("token cancellation isolation", e)
	}
	fresh, e := NewPDFCompareRequest("bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb")
	if e != nil || fresh.Cancelled() {
		t.Fatal("cancel leaked into a new request")
	}
	if _, e = NewPDFCompareRequest("bad"); e == nil {
		t.Fatal("invalid cancellation token accepted")
	}
}

func TestComparePDFBoundedSegmentsAndBadInputs(t *testing.T) {
	d := t.TempDir()
	pages := make([]compareFixturePage, 102)
	for i := range pages {
		pages[i] = compareFixturePage{Box: "0 0 72 72", Content: "0 g 12 18 22 12 re f"}
	}
	doc := compareFixturePDF(t, pages...)
	a, b := fixtureFile(t, d, "a.pdf", doc), fixtureFile(t, d, "b.pdf", doc)
	r, e := ComparePDF([]File{a, b}, 1, nil, nil)
	if e != nil || r.Start != 1 || r.End != 100 || r.NextStart != 101 || len(r.Rows) != 100 {
		t.Fatalf("bad first segment %+v %v", r, e)
	}
	r2, e := ComparePDFSegment([]File{a, b}, 101, r.Version, nil, nil)
	if e != nil || r2.Start != 101 || r2.End != 102 || r2.NextStart != 0 || r2.Version != r.Version || len(r2.Rows) != 2 || r2.Rows[1].Position != 102 {
		t.Fatal("bad continuation", e)
	}
	corrupt := fixtureFile(t, d, "坏.pdf", []byte("%PDF-1.7\nbroken"))
	if _, e = ComparePDF([]File{a, corrupt}, 1, nil, nil); e == nil || strings.Contains(e.Error(), d) {
		t.Fatalf("malformed document not rejected or path leaked: %v", e)
	}
	huge := a
	huge.Size = compareInputLimit
	if _, e = ComparePDF([]File{huge, b}, 1, nil, nil); e == nil || !strings.Contains(e.Error(), "128 MiB") {
		t.Fatal("oversized pair accepted", e)
	}
	if _, e = PDFComparisonPage([]File{a, b}, "", 1, nil); e == nil {
		t.Fatal("unbound preview")
	}
	// Downscaled heat map must retain a single exact changed pixel.
	i := image.NewNRGBA(image.Rect(0, 0, 100, 100))
	j := image.NewNRGBA(i.Rect)
	for x := 0; x < len(i.Pix); x++ {
		i.Pix[x] = 255
		j.Pix[x] = 255
	}
	j.SetNRGBA(99, 99, color.NRGBA{0, 255, 255, 255})
	diff, count, e := compareRGB(i, j, nil)
	if e != nil || diff != 1 || count != 10000 {
		t.Fatal("pixel compare")
	}
	overlay, e := contrastPreview(i, j, .4, nil)
	if e != nil || overlay.NRGBAAt(39, 39) != (color.NRGBA{220, 25, 68, 255}) {
		t.Fatal("small mark lost during downscaled preview")
	}
}

func TestComparePDFPixelBudget(t *testing.T) {
	if os.Getenv("DOCTRANS_SYNTHETIC_COMPARE_STRESS") != "1" {
		t.Skip("opt-in 84 positions, 1400px-square pair stress")
	}
	d := t.TempDir()
	pages := make([]compareFixturePage, 84)
	for i := range pages {
		pages[i] = compareFixturePage{Box: "0 0 700 700", Content: "0 g 140 140 140 140 re f"}
	}
	doc := compareFixturePDF(t, pages...)
	a, b := fixtureFile(t, d, "a.pdf", doc), fixtureFile(t, d, "b.pdf", doc)
	r, e := ComparePDF([]File{a, b}, 1, nil, nil)
	if e != nil || r.End != 81 || r.NextStart != 82 || len(r.Rows) != 81 || !strings.Contains(r.StopReason, "像素预算") {
		t.Fatalf("unbounded/inaccurate segment: %+v %v", r, e)
	}
	t.Logf("position coverage %d/%d; next=%d; reason=%s", r.End, r.TotalPositions, r.NextStart, r.StopReason)
	next, e := ComparePDFSegment([]File{a, b}, r.NextStart, r.Version, nil, nil)
	if e != nil || next.End != 84 || next.NextStart != 0 || next.Rows[0].Position != 82 {
		t.Fatal("continuation after pixel budget failed", e)
	}
}

func TestComparePDFDamagedContentNotEqual(t *testing.T) {
	dir := t.TempDir()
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
	left := fixtureFile(t, dir, "坏一.pdf", bad)
	right := fixtureFile(t, dir, "坏二.pdf", bad)
	r, e := ComparePDF([]File{left, right}, 1, nil, nil)
	if e != nil {
		t.Fatal(e)
	}
	if len(r.Rows) != 3 || r.Rows[0].Status != "same" || r.Rows[2].Status != "same" || r.Rows[1].Status != "error" || r.Rows[1].Compared || !strings.Contains(r.Rows[1].Note, "页面内容流") {
		t.Fatalf("corrupted middle page was skipped or treated as same: %+v", r.Rows)
	}
	preview, e := PDFComparisonPage([]File{left, right}, r.Version, 2, nil)
	if e != nil || preview.Row.Status != "error" || preview.BasePNG != "" || preview.CandidatePNG != "" || preview.DifferencePNG != "" {
		t.Fatalf("corrupt page yielded preview: %v %+v", e, preview)
	}
	for _, f := range []File{left, right} {
		b, e := os.ReadFile(f.Path)
		if e != nil || !bytes.Equal(b, bad) {
			t.Fatal("source changed")
		}
	}
}

func TestComparePDFHugeSourceRasterNotRendered(t *testing.T) {
	// A valid, highly compressed one-bit 100MP image. Its tiny encoded
	// stream and output viewport would otherwise hide enormous decode work.
	raw := bytes.Repeat([]byte{255}, 10000*10000/8)
	img := streamObject("/Type /XObject /Subtype /Image /Width 10000 /Height 10000 /ColorSpace /DeviceGray /BitsPerComponent 1 /Filter /FlateDecode", flate(raw))
	content := streamObject("", []byte("q 100 0 0 100 0 0 cm /Im0 Do Q"))
	objects := [][]byte{
		[]byte("<< /Type /Catalog /Pages 2 0 R >>"),
		[]byte("<< /Type /Pages /Count 2 /Kids [3 0 R 6 0 R] >>"),
		[]byte("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /Resources << /XObject << /Im0 4 0 R >> >> /Contents 5 0 R >>"),
		img, content, []byte("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /Resources << >> >>"),
	}
	var out bytes.Buffer
	out.WriteString("%PDF-1.7\n")
	offsets := []int{0}
	for i, o := range objects {
		offsets = append(offsets, out.Len())
		fmt.Fprintf(&out, "%d 0 obj\n%s\nendobj\n", i+1, o)
	}
	x := out.Len()
	fmt.Fprintf(&out, "xref\n0 %d\n0000000000 65535 f \n", len(offsets))
	for _, n := range offsets[1:] {
		fmt.Fprintf(&out, "%010d 00000 n \n", n)
	}
	fmt.Fprintf(&out, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(offsets), x)
	d := t.TempDir()
	files := []File{fixtureFile(t, d, "像素过大-a.pdf", out.Bytes()), fixtureFile(t, d, "像素过大-b.pdf", out.Bytes())}
	r, e := ComparePDF(files, 1, nil, nil)
	if e != nil {
		t.Fatal(e)
	}
	if len(r.Rows) != 2 || r.Rows[0].Status != "limited" || r.Rows[0].Compared || !strings.Contains(r.Rows[0].Note, "8000 万") || r.Rows[1].Status != "same" {
		t.Fatalf("decoded giant source image or stopped next page: %+v", r.Rows)
	}
	p, e := PDFComparisonPage(files, r.Version, 1, nil)
	if e != nil || p.BasePNG != "" || p.DifferencePNG != "" || p.Row.Compared {
		t.Fatal("unsafe huge page preview", e)
	}
	t.Logf("%s; next page %s, original bytes=%d", r.Rows[0].Note, r.Rows[1].Status, out.Len())
}
