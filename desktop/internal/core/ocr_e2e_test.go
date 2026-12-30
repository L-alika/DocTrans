package core

import (
	"os"
	"path/filepath"
	"testing"
)

// Real-engine end-to-end check, opt-in because it needs the Python
// RapidOCR component and PP-OCR models:
//
//	DOCTRANS_OCR_E2E=1 DOCTRANS_OCR_PYTHON=... RAPIDOCR_MODEL_DIR=... \
//	DOCTRANS_OCR_SAMPLE=/path/sample.png DOCTRANS_OCR_OUT=/tmp/out \
//	go test ./internal/core/ -run TestOcrRealEngine -v
func TestOcrRealEngine(t *testing.T) {
	if os.Getenv("DOCTRANS_OCR_E2E") == "" {
		t.Skip("set DOCTRANS_OCR_E2E=1 to run the real OCR engine")
	}
	sample := os.Getenv("DOCTRANS_OCR_SAMPLE")
	out := os.Getenv("DOCTRANS_OCR_OUT")
	if sample == "" || out == "" {
		t.Fatal("DOCTRANS_OCR_SAMPLE and DOCTRANS_OCR_OUT are required")
	}
	info, err := os.Stat(sample)
	if err != nil {
		t.Fatal(err)
	}
	engine, err := StartOcrEngine()
	if err != nil {
		t.Fatal(err)
	}
	defer engine.Close()
	if err := os.MkdirAll(out, 0755); err != nil {
		t.Fatal(err)
	}
	result, err := RunOcr([]File{{Path: sample, Size: info.Size()}},
		OcrOptions{DPI: 300, Deskew: true}, out, engine,
		func(step string) { t.Log(step) }, func() bool { return false })
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("result: %+v", result)
	matches, _ := filepath.Glob(filepath.Join(result.Dir, "*.pdf"))
	if len(matches) != 1 {
		t.Fatalf("expected one PDF, got %v", matches)
	}
	t.Logf("pdf: %s", matches[0])
}
