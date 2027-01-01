package core

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Real end-to-end check, opt-in because it needs LibreOffice and the
// Python RapidOCR component with PP-OCR models:
//
//	DOCTRANS_OFD_E2E=1 DOCTRANS_OCR_PYTHON=... RAPIDOCR_MODEL_DIR=... \
//	DOCTRANS_OFD_SAMPLE=/path/sample.png DOCTRANS_OFFICE_SAMPLE=/path/a.docx \
//	DOCTRANS_OFD_OUT=/tmp/out go test ./internal/core/ -run TestOfdOfficeReal -v
func TestOfdOfficeReal(t *testing.T) {
	if os.Getenv("DOCTRANS_OFD_E2E") == "" {
		t.Skip("set DOCTRANS_OFD_E2E=1 to run real OFD/Office conversion")
	}
	sample := os.Getenv("DOCTRANS_OFD_SAMPLE")
	office := os.Getenv("DOCTRANS_OFFICE_SAMPLE")
	out := os.Getenv("DOCTRANS_OFD_OUT")
	if sample == "" || office == "" || out == "" {
		t.Fatal("DOCTRANS_OFD_SAMPLE, DOCTRANS_OFFICE_SAMPLE and DOCTRANS_OFD_OUT are required")
	}
	if err := os.MkdirAll(out, 0755); err != nil {
		t.Fatal(err)
	}
	engine, err := StartOcrEngine()
	if err != nil {
		t.Fatal(err)
	}
	defer engine.Close()
	step := func(s string) { t.Log(s) }
	noCancel := func() bool { return false }
	fileOf := func(path string) File {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		return File{Path: path, Size: info.Size()}
	}
	for _, mode := range []string{"single", "double"} {
		res, err := RunOfd([]File{fileOf(sample)}, OfdOptions{Mode: mode, DPI: 300, Deskew: true},
			out, engine, step, noCancel)
		if err != nil {
			t.Fatalf("RunOfd %s: %v", mode, err)
		}
		matches, _ := filepath.Glob(filepath.Join(res.Dir, "*.ofd"))
		t.Logf("OFD %s: %+v files=%v", mode, res, matches)
	}
	for _, output := range []string{"pdf", "ofd-single", "ofd-double"} {
		res, err := RunOffice([]File{fileOf(office)}, OfficeOptions{Output: output, Deskew: true},
			out, engine, step, noCancel)
		// A text-bearing Office sample must keep its native searchable text in PDF.
		// A scan-only Word document may still use OCR for a double-layer OFD.
		if output == "ofd-double" && os.Getenv("DOCTRANS_OFFICE_NATIVE_TEXT") == "1" {
			if err == nil || !strings.Contains(err.Error(), "已有文字层") {
				t.Fatalf("expected explicit refusal of lossy native text conversion: %+v, %v", res, err)
			}
			t.Logf("Office ofd-double safely rejected: %v", err)
			continue
		}
		if err != nil {
			t.Fatalf("RunOffice %s: %v", output, err)
		}
		if res.Done != 1 || res.Pages < 1 {
			t.Fatalf("empty office output %s: %+v", output, res)
		}
		matches, _ := filepath.Glob(filepath.Join(res.Dir, "*"))
		t.Logf("Office %s: %+v files=%v", output, res, matches)
	}
}
