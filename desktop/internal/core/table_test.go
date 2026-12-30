package core

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func boxItem(text string, x, y, w, h float64) OcrItem {
	return OcrItem{Text: text, Box: [][2]float64{
		{x, y}, {x + w, y}, {x + w, y + h}, {x, y + h}}}
}

// A 3x3 table with a wide title, jittered row positions and a missing
// cell, like real OCR output.
func sampleTableItems() []OcrItem {
	return []OcrItem{
		boxItem("2026年档案移交清单", 150, 20, 700, 36), // wide title -> first column
		boxItem("档号", 50, 100, 80, 30),
		boxItem("题名", 350, 102, 80, 30),
		boxItem("页数", 700, 99, 80, 30),
		boxItem("J001-0001", 50, 160, 180, 30),
		boxItem("会议纪要", 350, 163, 160, 30),
		boxItem("12", 700, 160, 40, 30),
		boxItem("J001-0002", 50, 220, 180, 30),
		// 题名 missing on this row
		boxItem("8", 700, 221, 40, 30),
	}
}

func TestClusterTable(t *testing.T) {
	grid := clusterTable(sampleTableItems(), 1000)
	for _, row := range grid {
		t.Log(strings.Join(row, " | "))
	}
	want := [][]string{
		{"2026年档案移交清单", "", ""},
		{"档号", "题名", "页数"},
		{"J001-0001", "会议纪要", "12"},
		{"J001-0002", "", "8"},
	}
	if len(grid) != len(want) {
		t.Fatalf("rows = %d, want %d", len(grid), len(want))
	}
	for r := range want {
		if len(grid[r]) != len(want[r]) {
			t.Fatalf("row %d has %d cells, want %d", r, len(grid[r]), len(want[r]))
		}
		for c := range want[r] {
			if grid[r][c] != want[r][c] {
				t.Errorf("cell[%d][%d] = %q, want %q", r, c, grid[r][c], want[r][c])
			}
		}
	}
	if clusterTable(nil, 1000) != nil {
		t.Error("empty items should give nil grid")
	}
}

// TestRunTableWithFakeEngine exercises the full pipeline (page prep,
// clustering, XLSX/CSV export) with a stand-in OCR engine; the real
// PP-OCR engine was verified in stage 6 and is absent in this
// environment, which RunTable must report instead of faking.
func TestRunTableWithFakeEngine(t *testing.T) {
	dir := t.TempDir()
	file := writeOcrPNG(t, dir, "table.png", 1000, 400)
	engine := &fakeEngine{items: sampleTableItems()}
	for _, format := range []string{"xlsx", "csv"} {
		result, err := RunTable([]File{file}, TableOptions{Format: format},
			t.TempDir(), engine, func(string) {}, nil)
		if err != nil {
			t.Fatal(err)
		}
		if result.Done != 1 || len(result.Preview) != 1 ||
			result.Preview[0].Rows[2][1] != "会议纪要" {
			t.Fatalf("%s result = %+v", format, result)
		}
		out := filepath.Join(result.Dir, "table."+format)
		data, err := os.ReadFile(out)
		if err != nil {
			t.Fatal(err)
		}
		if format == "xlsx" {
			sheets, err := readXLSX(data)
			if err != nil {
				t.Fatal(err)
			}
			if sheets[0].Rows[1][0] != "档号" || sheets[0].Rows[3][2] != "8" {
				t.Errorf("xlsx round trip = %v", sheets[0].Rows)
			}
		} else if !strings.Contains(string(data), "会议纪要") {
			t.Errorf("csv missing content: %s", data)
		}
	}
	// Missing engine: clear message, no fake success.
	if _, err := RunTable([]File{file}, TableOptions{Format: "xlsx"},
		t.TempDir(), nil, func(string) {}, nil); err == nil ||
		!strings.Contains(err.Error(), "OCR") {
		t.Errorf("nil engine error = %v", err)
	}
	// One bad file does not stop the batch.
	bad := File{Path: filepath.Join(dir, "bad.png"), Size: 4}
	if err := os.WriteFile(bad.Path, []byte("junk"), 0600); err != nil {
		t.Fatal(err)
	}
	result, err := RunTable([]File{bad, file}, TableOptions{Format: "csv"},
		t.TempDir(), engine, func(string) {}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if result.Done != 1 || result.Failed != 1 {
		t.Errorf("isolation result = %+v", result)
	}
}

func TestXLSXRoundTripAndReaderShapes(t *testing.T) {
	sheets := []xlsxSheet{
		{Name: "档案目录", Rows: [][]string{
			{"文件名", "档号", "备注"},
			{"a.pdf", "0005", "=不是公式"},
			{"b.pdf", "0006", "  空格保留  "},
		}},
		{Name: "第二表/非法字符", Rows: [][]string{{"x"}}},
	}
	data, err := writeXLSX(sheets)
	if err != nil {
		t.Fatal(err)
	}
	got, err := readXLSX(data)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Name != "档案目录" || got[1].Name != "第二表_非法字符" {
		t.Fatalf("sheets = %+v", got)
	}
	if got[0].Rows[1][1] != "0005" || got[0].Rows[1][2] != "=不是公式" ||
		got[0].Rows[2][2] != "  空格保留  " {
		t.Errorf("cells = %v", got[0].Rows)
	}
	if _, err := readXLSX([]byte("not zip")); err == nil {
		t.Error("garbage accepted as xlsx")
	}
	// Excel serial dates: 46023 = 2026-01-01 in the 1900 system.
	if d := excelSerialDate(46023); d != "2026-01-01" {
		t.Errorf("serial 46023 = %s", d)
	}
	if d := excelSerialDate(61); d != "1900-03-01" {
		t.Errorf("serial 61 = %s (fake leap day handling)", d)
	}
}
