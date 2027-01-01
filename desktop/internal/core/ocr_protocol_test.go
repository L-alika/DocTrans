package core

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type protocolTestWriter struct{ bytes.Buffer }

func (*protocolTestWriter) Close() error { return nil }

func protocolTestEngine(response []byte) *residentEngine {
	return &residentEngine{stdin: &protocolTestWriter{}, stdout: bufio.NewReader(bytes.NewReader(response))}
}

func protocolReply(id, jsonText string) []byte {
	return []byte(fmt.Sprintf(`{"id":%q,"ok":true,"pages":[[{"text":%s,"text_region":[[1,1],[90,1],[90,12],[1,12]],"confidence":0.99}]]}`+"\n", id, jsonText))
}

func TestOCRProtocolRejectsCorruptTextBeforePublishing(t *testing.T) {
	// GBK bytes for "保" in an otherwise valid JSON line reproduce the
	// Windows default-encoding failure. Go json.Unmarshal alone accepts
	// them by silently replacing each invalid byte with U+FFFD.
	gbk := `"` + string([]byte{0xb1, 0xa3}) + ` Test 1"`
	src := writeOcrPNG(t, t.TempDir(), "原件.png", 100, 30)
	original, err := os.ReadFile(src.Path)
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name   string
		raw    []byte
		reason string
	}{
		{"non-utf8", protocolReply("1", gbk), "UTF-8"},
		{"broken-json", []byte("{bad json}\n"), "无效"},
		{"unpaired-surrogate", protocolReply("1", `"\uD800 Test 1"`), "替换字符"},
		{"replacement-character", protocolReply("1", `"� Test 1"`), "替换字符"},
		{"wrong-reply", protocolReply("2", `"保管期限 Test 2"`), "编号"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			for _, format := range []string{"ofd", "pdf"} {
				t.Run(format, func(t *testing.T) {
					out := t.TempDir()
					e := protocolTestEngine(c.raw)
					var res Result
					var err error
					if format == "ofd" {
						res, err = RunOfd([]File{src}, OfdOptions{Mode: "double", DPI: 300}, out, e, func(string) {}, nil)
					} else {
						res, err = RunOcr([]File{src}, OcrOptions{DPI: 300}, out, e, func(string) {}, nil)
					}
					if err == nil || !strings.Contains(err.Error(), c.reason) || res.Done != 0 {
						t.Fatalf("invalid protocol produced success or misleading error: %+v, %v", res, err)
					}
					entries, err := os.ReadDir(out)
					if err != nil || len(entries) != 0 {
						t.Fatal("invalid output left a product", entries, err)
					}
					got, err := os.ReadFile(src.Path)
					if err != nil || !bytes.Equal(got, original) {
						t.Fatal("original changed", err)
					}
				})
			}
		})
	}
}

func TestOCRProtocolPreservesUnicodeAndPlainEnglish(t *testing.T) {
	cases := []struct{ name, encoded, want string }{
		{"UTF8-literal", `"保管期限 Test 1"`, "保管期限 Test 1"},
		{"UTF8-escaped", `"\u4FDD\u7BA1\u671F\u9650 \uD83D\uDE00 Test 2"`, "保管期限 😀 Test 2"},
		{"ASCII", `"Archive Test 3"`, "Archive Test 3"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			engine := protocolTestEngine(protocolReply("1", c.encoded))
			got, err := engine.Recognize("档案 Test.png")
			if err != nil || len(got) != 1 || got[0].Text != c.want || len(got[0].Box) != 4 {
				t.Fatalf("text lost: %+v, %v", got, err)
			}
			if !bytes.Contains(engine.stdin.(*protocolTestWriter).Bytes(), []byte("档案 Test.png")) {
				t.Fatal("source path encoding changed")
			}
		})
	}
}

// Opt-in real portable-engine acceptance: no global environment changes or
// program installation. The supplied file must be the generated Stage12
// two-page bilingual scan; independently read the resulting OFD/PDF too.
func TestOCRProtocolRealMultiPage(t *testing.T) {
	if os.Getenv("DOCTRANS_OCR_PROTOCOL_E2E") != "1" {
		t.Skip("set DOCTRANS_OCR_PROTOCOL_E2E=1 for real bilingual fixture")
	}
	path := os.Getenv("DOCTRANS_OCR_PROTOCOL_SAMPLE")
	out := os.Getenv("DOCTRANS_OCR_PROTOCOL_OUT")
	if path == "" || out == "" {
		t.Fatal("synthetic input and isolated output required")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(raw)
	if fmt.Sprintf("%x", sum) != "c6f5d2ece503637eb8a5bdc247d79e83d5d9c979af4e618efa19d97327279682" {
		t.Fatal("not the known generated bilingual fixture")
	}
	if err := os.MkdirAll(out, 0700); err != nil {
		t.Fatal(err)
	}
	engine, err := StartOcrEngine()
	if err != nil {
		t.Fatal(err)
	}
	defer engine.Close()
	src := File{Path: path, Size: int64(len(raw))}
	step := func(s string) { t.Log(s) }
	res, err := RunOfd([]File{src}, OfdOptions{Mode: "double", DPI: 300}, out, engine, step, nil)
	if err != nil || res.Done != 1 || res.Pages != 2 {
		t.Fatal(res, err)
	}
	base := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
	ofd, err := os.ReadFile(filepath.Join(res.Dir, base+".ofd"))
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		content := unzipText(t, ofd, fmt.Sprintf("Doc_0/Pages/Page_%d/Content.xml", i))
		text := strings.Join(xmlElemTexts([]byte(content), "TextCode"), " ")
		if !strings.Contains(text, "保管期限") || !strings.Contains(text, fmt.Sprintf("Test %d", i+1)) || strings.ContainsRune(text, '�') {
			t.Errorf("page %d OCR text did not survive transport: %q", i+1, text)
		}
		t.Logf("OFD page %d: %s", i+1, text)
	}
	pdfRes, err := RunOcr([]File{src}, OcrOptions{DPI: 300}, out, engine, step, nil)
	if err != nil || pdfRes.Done != 1 || pdfRes.Pages != 2 {
		t.Fatal(pdfRes, err)
	}
	pdf, err := os.ReadFile(filepath.Join(pdfRes.Dir, base+".pdf"))
	if err != nil {
		t.Fatal(err)
	}
	after, err := os.ReadFile(path)
	if err != nil || sha256.Sum256(after) != sum {
		t.Fatal("original changed", err)
	}
	t.Logf("sourceSHA256=%x OFD=%s SHA256=%x PDF=%s SHA256=%x", sum, res.Dir, sha256.Sum256(ofd), pdfRes.Dir, sha256.Sum256(pdf))
}
