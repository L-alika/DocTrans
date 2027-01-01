package core

import (
	"bytes"
	"crypto/sha256"
	"image"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pdfcpu/pdfcpu/pkg/api"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
)

func mustReadScan(t *testing.T, p string) []byte {
	t.Helper()
	b, e := os.ReadFile(p)
	if e != nil {
		t.Fatal(e)
	}
	return b
}
func scanDirectoryEmpty(t *testing.T, d string) {
	t.Helper()
	entries, e := os.ReadDir(d)
	if e != nil || len(entries) != 0 {
		t.Fatalf("unexpected files: %+v %v", entries, e)
	}
}

func TestScanCompressionActualQualityAndGeometry(t *testing.T) {
	raw := scanLargeFixture(t)
	src := fixtureFile(t, t.TempDir(), "高分辨率扫描.pdf", raw)
	before := sha256.Sum256(raw)
	info, e := InspectScanCompression(src, nil, nil)
	if e != nil {
		t.Fatal(e)
	}
	if info.Pages != 2 || info.Images != 2 || info.SourceBytes != src.Size || info.MinDPI < 290 || info.MaxDPI < 350 {
		t.Fatalf("source placement DPI/summary not actual %+v", info)
	}
	t.Logf("preflight %+v original SHA-256=%x", info, before)
	exportStage12Vector(t, "scan-before-quality.pdf", raw)
	beforePlan, e := scanPlan(raw, nil, nil)
	if e != nil {
		t.Fatal(e)
	}
	previous := int64(1 << 62)
	for _, profile := range []string{"clear", "balanced", "compact"} {
		t.Run(profile, func(t *testing.T) {
			parent := t.TempDir()
			out, e := CompressScanPDF(src, info.Version, profile, parent, nil, nil)
			if e != nil {
				t.Fatal(e)
			}
			if !out.Saved || !out.MeasuredCandidate || out.OutputBytes >= out.SourceBytes || out.OutputBytes >= previous || out.Dir == "" || out.FileName != "scan-compressed.pdf" || out.Pages != 2 || out.ChangedImages < 1 || out.ChangedPages != out.ChangedImages {
				t.Fatalf("invalid compression result %+v", out)
			}
			previous = out.OutputBytes
			b := mustReadScan(t, filepath.Join(out.Dir, out.FileName))
			if int64(len(b)) != out.OutputBytes {
				t.Fatal("wrong actual size")
			}
			plan, e := scanPlan(b, nil, nil)
			if e != nil {
				t.Fatal(e)
			}
			if len(plan.pages) != 2 || plan.pages[0].image.space != "DeviceRGB" || plan.pages[1].image.space != "DeviceGray" || plan.pages[1].rotate != 90 || plan.pages[1].media != ([4]float64{10, 20, 610, 860}) || plan.pages[1].crop != ([4]float64{20, 30, 600, 850}) {
				t.Fatal("changed color/geometry")
			}
			changed := 0
			want, _ := scanCompressionProfile(profile)
			for i, p := range plan.pages {
				original := beforePlan.pages[i]
				if p.content != original.content || p.rawContent != original.rawContent || p.matrix != original.matrix || p.media != original.media || p.crop != original.crop || p.rotate != original.rotate {
					t.Fatal("page drawing or physical geometry changed")
				}
				if p.image.w > original.image.w || p.image.h > original.image.h || p.image.space != original.image.space {
					t.Fatal("image dimensions increased or color space changed")
				}
				oldDPI := math.Min(72*float64(original.image.w)/original.axisX, 72*float64(original.image.h)/original.axisY)
				newDPI := math.Min(72*float64(p.image.w)/p.axisX, 72*float64(p.image.h)/p.axisY)
				if p.image.hash == original.image.hash {
					if newDPI != oldDPI || p.image.w != original.image.w || p.image.h != original.image.h {
						t.Fatal("unchanged stream geometry altered")
					}
					continue
				}
				changed++
				if p.image.filter != "jpeg" || math.Abs(newDPI-min(oldDPI, float64(want.DPI))) > 1 {
					t.Fatalf("unexpected recompression geometry old=%v new=%v profile=%+v", oldDPI, newDPI, want)
				}
			}
			low, high := scanDpiRange(plan, false)
			if changed != out.ChangedImages || !scanNearly(out.AfterMinDPI, low, .00001) || !scanNearly(out.AfterMaxDPI, high, .00001) {
				t.Fatalf("receipt not matched by read-back %+v", out)
			}
			entries, e := os.ReadDir(parent)
			if e != nil || len(entries) != 1 || !entries[0].IsDir() {
				t.Fatal("temp left outside product", entries, e)
			}
			products, e := os.ReadDir(out.Dir)
			if e != nil || len(products) != 1 || products[0].Name() != out.FileName {
				t.Fatal("temp left in product", products, e)
			}
			if sha256.Sum256(mustReadScan(t, src.Path)) != before {
				t.Fatal("source changed")
			}
			exportStage12Vector(t, "scan-"+profile+".pdf", b)
			t.Logf("profile=%s actual %d -> %d bytes, saved %.2f%%, physical effective lower-axis DPI %.2f..%.2f, %d pages, SHA256=%x", profile, out.SourceBytes, out.OutputBytes, 100*float64(out.SourceBytes-out.OutputBytes)/float64(out.SourceBytes), low, high, out.Pages, sha256.Sum256(b))
		})
	}
}

func TestScanCompressionLowDPIAndNoLargerProducts(t *testing.T) {
	dir := t.TempDir()
	// A tiny, already compact image must not be needlessly re-encoded into
	// a larger product. A separate inefficient raw low-DPI image may shrink,
	// but its native pixel dimensions are never increased.
	small := scanFixtureJPEG(t, 180, 250, 50, true)
	src := fixtureFile(t, dir, "已经很小.pdf", scanFixturePDF(t, "", scanFixturePage{Image: small}))
	before := mustReadScan(t, src.Path)
	info, e := InspectScanCompression(src, nil, nil)
	if e != nil {
		t.Fatal(e)
	}
	parent := t.TempDir()
	r, e := CompressScanPDF(src, info.Version, "clear", parent, nil, nil)
	if e != nil || r.Saved || r.Dir != "" || !strings.Contains(r.Message, "未生成副本") {
		t.Fatalf("no-gain product retained %+v %v", r, e)
	}
	scanDirectoryEmpty(t, parent)
	if !bytes.Equal(before, mustReadScan(t, src.Path)) {
		t.Fatal("tiny source changed")
	}
	im := compressionArtwork(500, 700, true).(*image.Gray)
	lower := fixtureFile(t, dir, "低清原始灰度.pdf", scanFixturePDF(t, "", scanFixturePage{Image: &scanFixtureImage{W: 500, H: 700, Raw: im.Pix, Space: "DeviceGray"}}))
	lowBytes := mustReadScan(t, lower.Path)
	lo, e := InspectScanCompression(lower, nil, nil)
	if e != nil {
		t.Fatal(e)
	}
	out, e := CompressScanPDF(lower, lo.Version, "balanced", t.TempDir(), nil, nil)
	if e != nil || !out.Saved || !scanNearly(lo.MinDPI, out.AfterMinDPI, .00001) {
		t.Fatalf("uncompressed low DPI not appropriately handled: %+v %v", out, e)
	}
	d, e := scanPlan(mustReadScan(t, filepath.Join(out.Dir, out.FileName)), nil, nil)
	if e != nil || d.images[0].w != 500 || d.images[0].h != 700 || d.images[0].space != "DeviceGray" {
		t.Fatal("low DPI image was enlarged", e)
	}
	if !bytes.Equal(lowBytes, mustReadScan(t, lower.Path)) {
		t.Fatal("lower source changed")
	}
	t.Logf("already-compact file: %s; inefficient low-quality source %d -> %d; unchanged dimensions=%dx%d", r.Message, out.SourceBytes, out.OutputBytes, d.images[0].w, d.images[0].h)
}

func TestScanCompressionSharedResourceAndImageRotation(t *testing.T) {
	image := scanFixtureJPEG(t, 2400, 2400, 100, false)
	src := fixtureFile(t, t.TempDir(), "共享扫描图.pdf", scanFixturePDF(t, "", scanFixturePage{Image: image, Box: "0 0 300 300", Content: "q 0 300 -300 0 300 0 cm /Scan Do Q"},
		scanFixturePage{Image: image, Box: "0 0 600 600", Content: "q 600 0 0 600 0 0 cm /Scan Do Q"}))
	original := mustReadScan(t, src.Path)
	info, e := InspectScanCompression(src, nil, nil)
	if e != nil || info.Images != 1 || info.Pages != 2 {
		t.Fatalf("shared image not recognized %+v %v", info, e)
	}
	out, e := CompressScanPDF(src, info.Version, "balanced", t.TempDir(), nil, nil)
	if e != nil || !out.Saved || out.ChangedImages != 1 || out.ChangedPages != 2 {
		t.Fatalf("shared output %+v %v", out, e)
	}
	data := mustReadScan(t, filepath.Join(out.Dir, out.FileName))
	plan, e := scanPlan(data, nil, nil)
	if e != nil {
		t.Fatal(e)
	}
	if len(plan.images) != 1 || plan.images[0].w != 1667 || plan.images[0].h != 1667 || plan.pages[0].image != plan.pages[1].image || plan.pages[0].matrix != ([6]float64{0, 300, -300, 0, 300, 0}) {
		t.Fatal("shared image insufficiently sampled or image rotation changed")
	}
	if out.AfterMinDPI < 200 || out.AfterMaxDPI < 400 {
		t.Fatal("lower-resolution use was over-reduced")
	}
	if !bytes.Equal(original, mustReadScan(t, src.Path)) {
		t.Fatal("shared original changed")
	}
	t.Logf("shared resource one replacement for two pages; after lower-axis dpi range %.2f..%.2f", out.AfterMinDPI, out.AfterMaxDPI)
}

func TestScanCompressionRejectsUnsafeAndStale(t *testing.T) {
	input := scanFixtureJPEG(t, 600, 840, 95, false)
	base := scanFixturePage{Image: input}
	cases := map[string][]byte{
		"visible-text":           scanFixturePDF(t, "", scanFixturePage{Image: input, Content: "q 595.28 0 0 841.89 0 0 cm /Scan Do Q BT /F1 10 Tf (TEXT) Tj ET", Resources: "/Font << /F1 3 0 R >>"}),
		"hidden-ocr":             scanFixturePDF(t, "", scanFixturePage{Image: input, Content: "q 595.28 0 0 841.89 0 0 cm /Scan Do Q BT /F1 10 Tf 3 Tr (OCR TEXT) Tj ET", Resources: "/Font << /F1 3 0 R >>"}),
		"clip":                   scanFixturePDF(t, "", scanFixturePage{Image: input, Content: "q 0 0 595 800 re W n 595.28 0 0 841.89 0 0 cm /Scan Do Q"}),
		"multiple-draw":          scanFixturePDF(t, "", scanFixturePage{Image: input, Content: "q 595.28 0 0 841.89 0 0 cm /Scan Do /Scan Do Q"}),
		"unit":                   scanFixturePDF(t, "", scanFixturePage{Image: input, Extra: "/UserUnit 2"}),
		"form":                   scanFixturePDF(t, "/AcroForm << /Fields [] >>", base),
		"attachment":             scanFixturePDF(t, "/Names << /EmbeddedFiles << /Names [] >> >>", base),
		"layers":                 scanFixturePDF(t, "/OCProperties << /OCGs [] >>", base),
		"archive-color-standard": scanFixturePDF(t, "/OutputIntents []", base),
		"signature-perms":        scanFixturePDF(t, "/Perms << /DocMDP << >> >>", base),
		"mask":                   scanFixturePDF(t, "", scanFixturePage{Image: &scanFixtureImage{W: input.W, H: input.H, Raw: input.Raw, Space: input.Space, Filter: input.Filter, Extra: "/SMask 3 0 R"}}),
		"cmyk":                   scanFixturePDF(t, "", scanFixturePage{Image: &scanFixtureImage{W: input.W, H: input.H, Raw: input.Raw, Space: "DeviceCMYK", Filter: input.Filter}}),
		"giant":                  scanFixturePDF(t, "", scanFixturePage{Image: &scanFixtureImage{W: 8000, H: 8000, Raw: input.Raw, Space: input.Space, Filter: input.Filter}}),
	}
	// Include a real ICC APP2 marker even with DeviceRGB declared. It must not
	// silently disappear on recompression.
	icc := []byte{0xff, 0xe2, 0x00, 0x10}
	icc = append(icc, []byte("ICC_PROFILE\x00\x01\x01")...)
	jpegICC := append(bytes.Clone(input.Raw[:2]), icc...)
	jpegICC = append(jpegICC, input.Raw[2:]...)
	cases["jpeg-icc"] = scanFixturePDF(t, "", scanFixturePage{Image: &scanFixtureImage{W: input.W, H: input.H, Raw: jpegICC, Space: input.Space, Filter: input.Filter}})
	// Ciphered PDF with empty user password is still encrypted.
	var enc bytes.Buffer
	conf := model.NewDefaultConfiguration()
	conf.Offline = true
	conf.OwnerPW = "synthetic-owner"
	conf.UserPW = ""
	if e := api.Encrypt(bytes.NewReader(scanFixturePDF(t, "", base)), &enc, conf); e != nil {
		t.Fatal(e)
	}
	cases["encrypted-open"] = enc.Bytes()
	for name, data := range cases {
		t.Run(name, func(t *testing.T) {
			f := fixtureFile(t, t.TempDir(), name+".pdf", data)
			sha := sha256.Sum256(data)
			out := t.TempDir()
			info, e := InspectScanCompression(f, nil, nil)
			if e == nil || info.Version != "" {
				t.Fatalf("unsafe preflight accepted %s %+v", name, info)
			}
			_, version, e := scanReadSource(f)
			if e != nil {
				t.Fatal(e)
			}
			r, e := CompressScanPDF(f, version, "compact", out, nil, nil)
			if e == nil || r.Dir != "" || r.Saved {
				t.Fatalf("unsafe write accepted %s %+v", name, r)
			}
			scanDirectoryEmpty(t, out)
			if sha256.Sum256(mustReadScan(t, f.Path)) != sha {
				t.Fatal("protected original changed")
			}
			t.Log(e)
		})
	}
	// A corrupt content stream is distinct from a blank image.
	valid := scanFixturePDF(t, "", base)
	stream := flate([]byte("q 595.28 0 0 841.89 0 0 cm /Scan Do Q"))
	i := bytes.Index(valid, stream)
	if i < 0 {
		t.Fatal("content stream not found")
	}
	broken := bytes.Clone(valid)
	broken[i] = 0
	brokenFile := fixtureFile(t, t.TempDir(), "bad-page.pdf", broken)
	if _, e := InspectScanCompression(brokenFile, nil, nil); e == nil {
		t.Fatal("corrupt page accepted")
	}
	// A corrupt source image can look acceptable to a PDF structure parser;
	// its actual full decode must succeed before publishing anything.
	raw := bytes.Clone(flate(bytes.Repeat([]byte{100}, 600*840)))
	raw[len(raw)-1] ^= 255
	corrupt := fixtureFile(t, t.TempDir(), "bad-scan.pdf", scanFixturePDF(t, "", scanFixturePage{Image: &scanFixtureImage{W: 600, H: 840, Raw: raw, Filter: "FlateDecode", Space: "DeviceGray"}}))
	_, version, e := scanReadSource(corrupt)
	if e != nil {
		t.Fatal(e)
	}
	out := t.TempDir()
	r, e := CompressScanPDF(corrupt, version, "clear", out, nil, nil)
	if e == nil || r.Saved {
		t.Fatal("corrupt image yielded product")
	}
	scanDirectoryEmpty(t, out)
	f := fixtureFile(t, t.TempDir(), "replace.pdf", valid)
	info, e := InspectScanCompression(f, nil, nil)
	if e != nil {
		t.Fatal(e)
	}
	stat, e := os.Stat(f.Path)
	if e != nil {
		t.Fatal(e)
	}
	updated := bytes.Replace(valid, []byte("%PDF-1.7"), []byte("%PDF-1.6"), 1)
	if e = os.WriteFile(f.Path, updated, 0600); e != nil {
		t.Fatal(e)
	}
	if e = os.Chtimes(f.Path, stat.ModTime(), stat.ModTime()); e != nil {
		t.Fatal(e)
	}
	d := t.TempDir()
	if r, e := CompressScanPDF(f, info.Version, "clear", d, nil, nil); e == nil || !strings.Contains(e.Error(), "已改变") || r.Saved {
		t.Fatalf("stale inspection accepted %+v %v", r, e)
	}
	scanDirectoryEmpty(t, d)
	info, e = InspectScanCompression(f, nil, nil)
	if e != nil {
		t.Fatal(e)
	}
	halt := false
	r, e = CompressScanPDF(f, info.Version, "compact", d, func(s string) {
		if strings.Contains(s, "解码并压缩") {
			halt = true
		}
	}, func() bool { return halt })
	if e != ErrScanCompressionCancelled || r.Dir != "" || r.Saved {
		t.Fatalf("cancel leaked a result %+v %v", r, e)
	}
	scanDirectoryEmpty(t, d)
	if !bytes.Equal(updated, mustReadScan(t, f.Path)) {
		t.Fatal("replacement fixture changed unexpectedly")
	}
}

func TestScanCompressionFromImageAssembly(t *testing.T) {
	dir := t.TempDir()
	jpg := scanFixtureJPEG(t, 2000, 2800, 100, false)
	src := fixtureFile(t, dir, "本机合成扫描.jpg", jpg.Raw)
	rawSHA := sha256.Sum256(jpg.Raw)
	assembled, e := Convert([]File{src}, "images", t.TempDir(), func(string) {})
	if e != nil {
		t.Fatal(e)
	}
	p := filepath.Join(assembled.Dir, "images.pdf")
	data := mustReadScan(t, p)
	f := fixtureFile(t, t.TempDir(), "合成图片版面.pdf", data)
	info, e := InspectScanCompression(f, nil, nil)
	if e != nil {
		t.Fatalf("own simple JPG assembly not eligible: %v", e)
	}
	out, e := CompressScanPDF(f, info.Version, "compact", t.TempDir(), nil, nil)
	if e != nil || !out.Saved {
		t.Fatalf("own assembled PDF compression %+v %v", out, e)
	}
	if bytes.Equal(data, mustReadScan(t, filepath.Join(out.Dir, out.FileName))) || !bytes.Equal(data, mustReadScan(t, f.Path)) || sha256.Sum256(mustReadScan(t, src.Path)) != rawSHA {
		t.Fatal("originals not preserved")
	}
	t.Logf("actual Convert(images) then scan compression %d -> %d", out.SourceBytes, out.OutputBytes)
}

func TestScanCompressionResourceBounds(t *testing.T) {
	img := scanFixtureJPEG(t, 180, 250, 50, true)
	pages := make([]scanFixturePage, 201)
	for i := range pages {
		pages[i].Image = img
	}
	b := scanFixturePDF(t, "", pages...)
	f := fixtureFile(t, t.TempDir(), "too-many-pages.pdf", b)
	if _, e := InspectScanCompression(f, nil, nil); e == nil {
		t.Fatal("201 pages passed limit")
	}
	tooWide := &scanFixtureImage{W: 30000, H: 1, Raw: img.Raw, Space: img.Space, Filter: img.Filter}
	f = fixtureFile(t, t.TempDir(), "too-wide.pdf", scanFixturePDF(t, "", scanFixturePage{Image: tooWide}))
	if _, e := InspectScanCompression(f, nil, nil); e == nil {
		t.Fatal("too-wide image passed limit")
	}
	t.Log("201 pages and 30000-pixel side refused")
}

func TestScanCompressionStress(t *testing.T) {
	if os.Getenv("DOCTRANS_SCAN_STRESS") != "1" {
		t.Skip("opt-in synthetic 20-page resource sample")
	}
	im := scanFixtureJPEG(t, 1600, 2200, 100, false)
	pages := make([]scanFixturePage, 20)
	for i := range pages {
		c := *im
		pages[i].Image = &c
	}
	f := fixtureFile(t, t.TempDir(), "twenty-synthetic-pages.pdf", scanFixturePDF(t, "", pages...))
	data := mustReadScan(t, f.Path)
	info, e := InspectScanCompression(f, nil, nil)
	if e != nil || info.Pages != 20 || info.Images != 20 {
		t.Fatalf("preflight %+v %v", info, e)
	}
	out, e := CompressScanPDF(f, info.Version, "balanced", t.TempDir(), nil, nil)
	if e != nil || !out.Saved || out.ChangedPages != 20 || out.ChangedImages != 20 {
		t.Fatalf("stress result %+v %v", out, e)
	}
	if !bytes.Equal(data, mustReadScan(t, f.Path)) {
		t.Fatal("source changed")
	}
	t.Logf("20 pages/70.4M unique source pixels; result %+v", out)
}

// QA-only independently signed synthetic PDF. Do not point at user documents.
func TestScanCompressionSyntheticSignedEvidence(t *testing.T) {
	p := os.Getenv("DOCTRANS_SYNTHETIC_SIGNED_SCAN")
	if p == "" {
		t.Skip("opt-in independently signed synthetic image PDF")
	}
	raw := mustReadScan(t, p)
	h := sha256.Sum256(raw)
	f := File{Path: p, Size: int64(len(raw))}
	info, e := InspectScanCompression(f, nil, nil)
	if e == nil || info.Version != "" {
		t.Fatalf("signature not rejected: %+v", info)
	}
	_, version, e := scanReadSource(f)
	if e != nil {
		t.Fatal(e)
	}
	dir := t.TempDir()
	out, e := CompressScanPDF(f, version, "compact", dir, nil, nil)
	if e == nil || out.Saved {
		t.Fatalf("signed derivative produced %+v", out)
	}
	scanDirectoryEmpty(t, dir)
	if sha256.Sum256(mustReadScan(t, p)) != h {
		t.Fatal("signed original changed")
	}
	t.Logf("actual signed scan refused; SHA256=%x; %v", h, e)
}
