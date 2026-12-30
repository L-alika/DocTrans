package core

import (
	"archive/zip"
	"bytes"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func unzipText(t *testing.T, data []byte, name string) string {
	t.Helper()
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range zr.File {
		if f.Name == name {
			rc, _ := f.Open()
			var buf bytes.Buffer
			buf.ReadFrom(rc)
			rc.Close()
			return buf.String()
		}
	}
	t.Fatalf("entry %s not found", name)
	return ""
}

func TestOfdSingleAndDoubleLayer(t *testing.T) {
	dir := t.TempDir()
	src := writeOcrPNG(t, dir, "scan.png", 1240, 1754)

	res, err := RunOfd([]File{src}, OfdOptions{Mode: "single", DPI: 300}, dir, nil,
		func(string) {}, func() bool { return false })
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(res.Dir, "scan.ofd"))
	if err != nil {
		t.Fatal(err)
	}
	if err := validateOFD(data, 1); err != nil {
		t.Fatal(err)
	}
	content := unzipText(t, data, "Doc_0/Pages/Page_0/Content.xml")
	if !strings.Contains(content, "ImageObject") || strings.Contains(content, "TextObject") {
		t.Fatalf("single-layer content wrong: %s", content)
	}
	// 1240px @300dpi = 104.987mm wide, 1754px = 148.505mm high.
	if !strings.Contains(content, `Boundary="0 0 104.987 148.505"`) {
		t.Fatalf("page size wrong: %s", content)
	}

	engine := &fakeEngine{items: []OcrItem{
		{Text: "档案数字化", Box: [][2]float64{{100, 200}, {700, 200}, {700, 260}, {100, 260}}, Confidence: conf(0.99)},
	}}
	res, err = RunOfd([]File{src}, OfdOptions{Mode: "double", DPI: 300}, dir, engine,
		func(string) {}, func() bool { return false })
	if err != nil {
		t.Fatal(err)
	}
	data, err = os.ReadFile(filepath.Join(res.Dir, "scan.ofd"))
	if err != nil {
		t.Fatal(err)
	}
	if err := validateOFD(data, 1); err != nil {
		t.Fatal(err)
	}
	content = unzipText(t, data, "Doc_0/Pages/Page_0/Content.xml")
	if !strings.Contains(content, ">档案数字化</ofd:TextCode>") {
		t.Fatalf("text layer missing: %s", content)
	}
	// Box x=100px -> 8.467mm, y=200px -> 16.933mm at 300dpi.
	if !strings.Contains(content, `Boundary="8.467 16.933`) {
		t.Fatalf("text boundary wrong: %s", content)
	}
	res2 := unzipText(t, data, "Doc_0/DocumentRes.xml")
	if !strings.Contains(res2, `Alpha="0"`) {
		t.Fatalf("transparent draw param missing: %s", res2)
	}
	pub := unzipText(t, data, "Doc_0/PublicRes.xml")
	if !strings.Contains(pub, "SimSun") {
		t.Fatalf("font declaration missing: %s", pub)
	}
}

func TestOfdTextLayout(t *testing.T) {
	item := OcrItem{Text: "档案AB", Box: [][2]float64{{0, 0}, {1000, 0}, {1000, 100}, {0, 100}}}
	x, y, w, h, size, deltas, ok := ofdTextLayout(item, 1000, 1000, 100, 100)
	if !ok || x != 0 || y != 0 || w != 100 || h != 10 {
		t.Fatalf("layout box wrong: %v %v %v %v", x, y, w, h)
	}
	if math.Abs(size-10/1.08) > 0.001 {
		t.Fatalf("font size wrong: %v", size)
	}
	if len(deltas) != 3 {
		t.Fatalf("deltas wrong: %v", deltas)
	}
	// Advances plus last glyph estimate should span the box width.
	total := deltas[0] + deltas[1] + deltas[2] + 0.5*size*(100/(3*size))
	if math.Abs(total-100) > 0.01 {
		t.Fatalf("deltas do not span box: %v total %v", deltas, total)
	}
	if _, _, _, _, _, _, ok := ofdTextLayout(OcrItem{Text: "x"}, 100, 100, 10, 10); ok {
		t.Fatal("boxless item should not lay out")
	}
}

func TestValidateOFDRejectsBroken(t *testing.T) {
	good, err := buildOFD([]ofdPage{{imgData: []byte{0xff, 0xd8}, imgFormat: "JPEG",
		imgW: 10, imgH: 10, pageWmm: 100, pageHmm: 100}})
	if err != nil {
		t.Fatal(err)
	}
	if err := validateOFD(good, 1); err != nil {
		t.Fatal(err)
	}
	if err := validateOFD(good, 2); err == nil {
		t.Fatal("page count mismatch not caught")
	}
	if err := validateOFD([]byte("not a zip"), 0); err == nil {
		t.Fatal("non-zip not caught")
	}
	// Tamper: point the image resource at a missing file.
	zr, _ := zip.NewReader(bytes.NewReader(good), int64(len(good)))
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, f := range zr.File {
		rc, _ := f.Open()
		var b bytes.Buffer
		b.ReadFrom(rc)
		rc.Close()
		content := b.Bytes()
		if f.Name == "Doc_0/DocumentRes.xml" {
			content = bytes.Replace(content, []byte("page_0.jpg"), []byte("missing.jpg"), 1)
		}
		w, _ := zw.Create(f.Name)
		w.Write(content)
	}
	zw.Close()
	if err := validateOFD(buf.Bytes(), 1); err == nil {
		t.Fatal("missing resource not caught")
	}
}

func TestOfdFailureIsolationAndCancel(t *testing.T) {
	dir := t.TempDir()
	good := writeOcrPNG(t, dir, "a.png", 100, 100)
	badPath := filepath.Join(dir, "b.png")
	os.WriteFile(badPath, []byte("not an image"), 0600)
	bad := File{Path: badPath, Size: 12}
	office := File{Path: filepath.Join(dir, "c.docx"), Size: 3}
	os.WriteFile(office.Path, []byte("zip"), 0600)

	res, err := RunOfd([]File{good, bad, office, good}, OfdOptions{Mode: "single"}, dir, nil,
		func(string) {}, func() bool { return false })
	if err != nil {
		t.Fatal(err)
	}
	if res.Done != 2 || res.Failed != 2 {
		t.Fatalf("isolation wrong: %+v", res)
	}
	entries, _ := os.ReadDir(res.Dir)
	if len(entries) != 2 {
		t.Fatalf("expected a.ofd and a-2.ofd, got %d entries", len(entries))
	}

	_, err = RunOfd([]File{good}, OfdOptions{Mode: "single"}, dir, nil,
		func(string) {}, func() bool { return true })
	if err == nil || !strings.Contains(err.Error(), "已取消") {
		t.Fatalf("cancel wrong: %v", err)
	}
	if _, err := RunOfd([]File{good}, OfdOptions{Mode: "double"}, dir, nil,
		func(string) {}, func() bool { return false }); err == nil {
		t.Fatal("double-layer without engine should fail")
	}
	if err := (OfdOptions{Mode: "triple"}).valid(); err == nil {
		t.Fatal("bad mode accepted")
	}
}

func TestOfficeMissingLibreOfficeMessage(t *testing.T) {
	t.Setenv("DOCTRANS_LIBREOFFICE", filepath.Join(t.TempDir(), "nope", "soffice"))
	t.Setenv("LIBREOFFICE_PATH", filepath.Join(t.TempDir(), "nope2", "soffice"))
	// PATH may still contain a real soffice on the build machine; only
	// assert the guidance text when discovery really fails.
	if _, err := findLibreOffice(); err != nil {
		if !strings.Contains(err.Error(), "LibreOffice") ||
			!strings.Contains(err.Error(), "DOCTRANS_LIBREOFFICE") {
			t.Fatalf("guidance missing: %v", err)
		}
		st := CheckOffice()
		if st.Ready || st.Message == "" {
			t.Fatalf("status wrong: %+v", st)
		}
	}
	if err := (OfficeOptions{Output: "docx"}).valid(); err == nil {
		t.Fatal("bad output accepted")
	}
	// Unsupported extension is a per-file failure, not a batch abort,
	// when LibreOffice exists.
	if _, err := findLibreOffice(); err == nil {
		dir := t.TempDir()
		p := filepath.Join(dir, "x.txt")
		os.WriteFile(p, []byte("hi"), 0600)
		_, err := RunOffice([]File{{Path: p, Size: 2}}, OfficeOptions{Output: "pdf"}, dir, nil,
			func(string) {}, func() bool { return false })
		if err == nil || !strings.Contains(err.Error(), "没有文件转换成功") {
			t.Fatalf("unsupported ext handling wrong: %v", err)
		}
	}
}
