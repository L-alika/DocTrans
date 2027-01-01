// Local browser QA adapter for synthetic component directory only.
// No actual Wails native shell, user data, install or download.
package main

import (
	"bufio"
	"context"
	"doctrans/desktop/internal/core"
	"encoding/json"
	"os"
	"path/filepath"
)

func main() {
	base, mode := os.Args[1], os.Args[2]
	os.Setenv("DOCTRANS_OCR_PYTHON", filepath.Join(base, "ocr", "python", "python.exe"))
	os.Setenv("DOCTRANS_OCR_SERVICE", filepath.Join(base, "ocr", "rapidocr_service.py"))
	os.Setenv("RAPIDOCR_MODEL_DIR", filepath.Join(base, "ocr", "models"))
	os.Setenv("DOCTRANS_LIBREOFFICE", filepath.Join(base, "libreoffice", "program", "soffice.exe"))
	os.Setenv("LIBREOFFICE_PATH", "")
	var result any
	switch mode {
	case "office":
		result = core.CheckOffice()
	case "ocr":
		result = core.CheckOcr()
	default:
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		go func() {
			scanner := bufio.NewScanner(os.Stdin)
			if scanner.Scan() && scanner.Text() == "cancel" {
				cancel()
			}
		}()
		result = core.DiagnoseRuntime(ctx, filepath.Join(base, "DocTrans.exe"), false, mode == "full")
	}
	if err := json.NewEncoder(os.Stdout).Encode(result); err != nil {
		panic(err)
	}
}
