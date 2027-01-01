package core

// Table recognition: OCR line boxes clustered into a grid, ported
// from the old Java TableClusterer, then exported as XLSX (one sheet
// per page, bold header, borders, frozen first row, fitted widths)
// or CSV. It reuses the stage-6 OCR engine and page preparation.
//
// What it can and cannot do, same as the old version: rows cluster by
// vertical overlap, columns by horizontal overlap of the boxes, so
// borderless tables work when columns are separated by whitespace.
// Merged cells land in the first column/row with the rest empty,
// multi-line cell text becomes multiple rows, cross-page tables stay
// separate sheets, vertical text is unsupported, and severe skew
// (>~3°) breaks row clustering — run QC/deskew first. There is no
// ruling-line detection.

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

type tableItem struct {
	text                   string
	minX, minY, maxX, maxY float64
}

func (it tableItem) width() float64  { return max(1, it.maxX-it.minX) }
func (it tableItem) height() float64 { return max(1, it.maxY-it.minY) }
func (it tableItem) centerY() float64 {
	return (it.minY + it.maxY) / 2
}

// clusterTable turns OCR items of one page into a grid of strings.
func clusterTable(items []OcrItem, pageWidth float64) [][]string {
	var sorted []tableItem
	for _, it := range items {
		text := strings.TrimSpace(it.Text)
		if text == "" || len(it.Box) == 0 {
			continue
		}
		box := tableItem{text: text, minX: it.Box[0][0], minY: it.Box[0][1],
			maxX: it.Box[0][0], maxY: it.Box[0][1]}
		for _, p := range it.Box[1:] {
			box.minX = min(box.minX, p[0])
			box.minY = min(box.minY, p[1])
			box.maxX = max(box.maxX, p[0])
			box.maxY = max(box.maxY, p[1])
		}
		sorted = append(sorted, box)
	}
	if len(sorted) == 0 {
		return nil
	}
	// Columns: merge x-intervals overlapping by more than 30% of the
	// narrower width. Over-wide title lines (>60% of page) do not
	// form columns, or they would merge everything into one.
	wideThreshold := pageWidth * 0.6
	if pageWidth <= 0 {
		wideThreshold = 1e18
	}
	byX := append([]tableItem(nil), sorted...)
	sort.Slice(byX, func(i, j int) bool { return byX[i].minX < byX[j].minX })
	type span struct{ lo, hi float64 }
	var columns []span
	for _, it := range byX {
		if it.width() > wideThreshold {
			continue
		}
		merged := false
		for i := range columns {
			overlap := min(columns[i].hi, it.maxX) - max(columns[i].lo, it.minX)
			smaller := min(columns[i].hi-columns[i].lo, it.width())
			if overlap > smaller*0.3 {
				columns[i].lo = min(columns[i].lo, it.minX)
				columns[i].hi = max(columns[i].hi, it.maxX)
				merged = true
				break
			}
		}
		if !merged {
			columns = append(columns, span{it.minX, it.maxX})
		}
	}
	if len(columns) == 0 {
		columns = []span{{0, max(1, pageWidth)}}
	}
	sort.Slice(columns, func(i, j int) bool { return columns[i].lo < columns[j].lo })
	mergedCols := columns[:1]
	for _, col := range columns[1:] {
		last := &mergedCols[len(mergedCols)-1]
		overlap := min(last.hi, col.hi) - max(last.lo, col.lo)
		smaller := min(last.hi-last.lo, col.hi-col.lo)
		if overlap > smaller*0.3 {
			last.hi = max(last.hi, col.hi)
			continue
		}
		mergedCols = append(mergedCols, col)
	}
	columns = mergedCols

	// Rows: by centre-y; join the current row when y-intervals overlap
	// by more than half the smaller height, or centres are closer
	// than 0.6 average line heights.
	sort.Slice(sorted, func(i, j int) bool {
		if sorted[i].centerY() != sorted[j].centerY() {
			return sorted[i].centerY() < sorted[j].centerY()
		}
		return sorted[i].minX < sorted[j].minX
	})
	var rows [][]tableItem
	var rowSpans []span
	for _, it := range sorted {
		placed := false
		if len(rows) > 0 {
			s := &rowSpans[len(rowSpans)-1]
			overlap := min(s.hi, it.maxY) - max(s.lo, it.minY)
			smallerH := min(s.hi-s.lo, it.height())
			centerDist := abs(it.centerY() - (s.lo+s.hi)/2)
			avgH := ((s.hi - s.lo) + it.height()) / 2
			if overlap > smallerH*0.5 || centerDist < avgH*0.6 {
				rows[len(rows)-1] = append(rows[len(rows)-1], it)
				s.lo = min(s.lo, it.minY)
				s.hi = max(s.hi, it.maxY)
				placed = true
			}
		}
		if !placed {
			rows = append(rows, []tableItem{it})
			rowSpans = append(rowSpans, span{it.minY, it.maxY})
		}
	}

	// Fill cells: best column overlap wins; wide titles go to column 1.
	var grid [][]string
	for _, row := range rows {
		cells := make([][]tableItem, len(columns))
		for _, it := range row {
			if it.width() > wideThreshold {
				cells[0] = append(cells[0], it)
				continue
			}
			best, bestOverlap := 0, -1e18
			for i, col := range columns {
				overlap := min(col.hi, it.maxX) - max(col.lo, it.minX)
				if overlap > bestOverlap {
					bestOverlap, best = overlap, i
				}
			}
			cells[best] = append(cells[best], it)
		}
		outRow := make([]string, len(columns))
		for i, cell := range cells {
			sort.Slice(cell, func(a, b int) bool { return cell[a].minX < cell[b].minX })
			var texts []string
			for _, it := range cell {
				texts = append(texts, it.text)
			}
			outRow[i] = strings.Join(texts, " ")
		}
		grid = append(grid, outRow)
	}
	return grid
}

func abs(v float64) float64 {
	if v < 0 {
		return -v
	}
	return v
}

// TableOptions: Format "xlsx" or "csv"; Deskew as in OCR.
type TableOptions struct {
	Format string
	Deskew bool
}

// TableSheet is a preview of one recognized page.
type TableSheet struct {
	Name string
	Rows [][]string
}

// TableResult is the batch result plus a capped preview of the first
// successful file, so the UI can show what was recognized.
type TableResult struct {
	Dir     string
	Message string
	Pages   int
	Bytes   int64
	Done    int
	Failed  int
	Preview []TableSheet
}

// RunTable recognizes tables in images/scanned PDFs and writes one
// XLSX/CSV per input into a fresh folder. A missing OCR component is
// reported clearly; one bad file does not stop the batch; cancelling
// removes the folder. Originals are never modified.
func RunTable(files []File, opts TableOptions, parent string, engine OcrEngine,
	step func(string), cancelled func() bool) (TableResult, error) {
	if len(files) == 0 {
		return TableResult{}, errors.New("请添加图片或 PDF")
	}
	if opts.Format != "xlsx" && opts.Format != "csv" {
		return TableResult{}, errors.New("表格导出格式需为 Excel 或 CSV")
	}
	if engine == nil {
		return TableResult{}, errors.New(CheckOcr().Message)
	}
	dir, err := os.MkdirTemp(parent, "DocTrans-")
	if err != nil {
		return TableResult{}, err
	}
	keep := false
	defer func() {
		if !keep {
			os.RemoveAll(dir)
		}
	}()
	used := map[string]bool{}
	var failures []string
	var result TableResult
	ocrOpts := OcrOptions{DPI: 300, Deskew: opts.Deskew}
	for i, file := range files {
		if cancelled != nil && cancelled() {
			return TableResult{}, errors.New("已取消，未保留本批次结果")
		}
		step(fmt.Sprintf("表格识别 %d / %d：%s", i+1, len(files), filepath.Base(file.Path)))
		var pages []ocrPage
		var err error
		if strings.EqualFold(filepath.Ext(file.Path), ".pdf") {
			pages, err = recognizePDF(engine, file, ocrOpts, dir, false, step, cancelled)
		} else {
			pages, err = ocrImageFile(engine, file, ocrOpts, dir)
		}
		var data []byte
		var sheets []xlsxSheet
		if err == nil {
			base := strings.TrimSuffix(filepath.Base(file.Path), filepath.Ext(file.Path))
			for p, page := range pages {
				grid := clusterTable(page.items, float64(page.imgW))
				if len(grid) == 0 {
					grid = [][]string{{""}}
				}
				sheets = append(sheets, xlsxSheet{
					Name: fmt.Sprintf("%s-p%d", base, p+1), Rows: grid})
			}
			if opts.Format == "xlsx" {
				data, err = writeXLSX(sheets)
			} else {
				data = tableCSV(sheets)
			}
		}
		if err == nil {
			name := uniqueName(used, file.Path, "."+opts.Format, "table")
			err = os.WriteFile(filepath.Join(dir, name), data, 0600)
			if err == nil {
				result.Done++
				result.Pages += len(pages)
				result.Bytes += int64(len(data))
				if result.Preview == nil {
					result.Preview = previewSheets(sheets)
				}
				continue
			}
		}
		if cancelled != nil && cancelled() {
			return TableResult{}, errors.New("已取消，未保留本批次结果")
		}
		result.Failed++
		if len(failures) < 5 {
			failures = append(failures, fmt.Sprintf("%s（%s）", filepath.Base(file.Path), err))
		}
	}
	if result.Done == 0 {
		return TableResult{}, fmt.Errorf("没有文件识别成功：%s", strings.Join(failures, "；"))
	}
	result.Dir = dir
	result.Message = fmt.Sprintf("成功 %d 个文件、%d 页表格", result.Done, result.Pages)
	if result.Failed > 0 {
		result.Message += fmt.Sprintf("，失败 %d 个：%s", result.Failed, strings.Join(failures, "；"))
	}
	keep = true
	return result, nil
}

func tableCSV(sheets []xlsxSheet) []byte {
	var b strings.Builder
	b.WriteString("\uFEFF")
	for _, sheet := range sheets {
		if len(sheets) > 1 {
			b.WriteString("# " + sheet.Name + "\r\n")
		}
		for _, row := range sheet.Rows {
			for i, cell := range row {
				if i > 0 {
					b.WriteByte(',')
				}
				b.WriteString(csvCell(cell))
			}
			b.WriteString("\r\n")
		}
	}
	return []byte(b.String())
}

// previewSheets caps the preview so a huge table cannot flood the UI.
func previewSheets(sheets []xlsxSheet) []TableSheet {
	var out []TableSheet
	for _, sheet := range sheets {
		if len(out) >= 5 {
			break
		}
		rows := sheet.Rows
		if len(rows) > 50 {
			rows = rows[:50]
		}
		out = append(out, TableSheet{Name: sheet.Name, Rows: rows})
	}
	return out
}
