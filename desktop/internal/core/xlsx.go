package core

// Minimal XLSX (OOXML spreadsheet) read/write with no new dependency,
// matching what the old Java version produced with POI for catalog and
// table export: string cells, bold header row, borders, frozen first
// row, column widths fitted to content. The reader handles the shapes
// Excel/WPS/POI produce for plain catalogs: shared strings, inline
// strings, cached formula values, numbers and date-formatted serials.

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

type xlsxSheet struct {
	Name string
	Rows [][]string
}

func xmlText(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r == '&':
			b.WriteString("&amp;")
		case r == '<':
			b.WriteString("&lt;")
		case r == '>':
			b.WriteString("&gt;")
		case r == '"':
			b.WriteString("&quot;")
		case r < 0x20 && r != '\t' && r != '\n' && r != '\r':
			// XML 1.0 forbids these control characters; drop them.
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

func colName(col int) string { // 0-based
	name := ""
	for col >= 0 {
		name = string(rune('A'+col%26)) + name
		col = col/26 - 1
	}
	return name
}

func colIndex(ref string) int {
	col := 0
	for _, r := range ref {
		if r >= 'A' && r <= 'Z' {
			col = col*26 + int(r-'A') + 1
		} else if r >= 'a' && r <= 'z' {
			col = col*26 + int(r-'a') + 1
		} else {
			break
		}
	}
	return col - 1
}

// uniqueSheetName keeps Excel's rules: at most 31 runes, none of
// \ / ? * [ ] :, no duplicates (case-insensitive).
func uniqueSheetName(name string, used map[string]bool) string {
	name = strings.Map(func(r rune) rune {
		if strings.ContainsRune(`\/?*[]:`, r) {
			return '_'
		}
		return r
	}, strings.TrimSpace(name))
	if name == "" {
		name = "Sheet"
	}
	if utf8.RuneCountInString(name) > 31 {
		name = string([]rune(name)[:31])
	}
	base := name
	for n := 2; used[strings.ToLower(name)]; n++ {
		suffix := fmt.Sprintf("-%d", n)
		trimmed := base
		if utf8.RuneCountInString(trimmed)+len(suffix) > 31 {
			trimmed = string([]rune(trimmed)[:31-len(suffix)])
		}
		name = trimmed + suffix
	}
	used[strings.ToLower(name)] = true
	return name
}

func displayWidth(s string) int {
	w := 0
	for _, r := range s {
		if r > 0x2e7f {
			w += 2
		} else {
			w++
		}
	}
	return w
}

// writeXLSX renders sheets as an .xlsx file. Every cell is a string
// cell, so values like "=1+1" or "0005" survive verbatim and are never
// executed as formulas (same choice as the old POI export).
func writeXLSX(sheets []xlsxSheet) ([]byte, error) {
	if len(sheets) == 0 {
		return nil, errors.New("没有可导出的数据表")
	}
	used := map[string]bool{}
	names := make([]string, len(sheets))
	for i, s := range sheets {
		names[i] = uniqueSheetName(s.Name, used)
	}
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	write := func(name, body string) error {
		w, err := zw.Create(name)
		if err != nil {
			return err
		}
		_, err = io.WriteString(w, body)
		return err
	}
	var overrides, sheetTags, relTags strings.Builder
	for i, name := range names {
		fmt.Fprintf(&overrides, `<Override PartName="/xl/worksheets/sheet%d.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.worksheet+xml"/>`, i+1)
		fmt.Fprintf(&sheetTags, `<sheet name="%s" sheetId="%d" r:id="rId%d"/>`, xmlText(name), i+1, i+1)
		fmt.Fprintf(&relTags, `<Relationship Id="rId%d" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/worksheet" Target="worksheets/sheet%d.xml"/>`, i+1, i+1)
	}
	stylesRel := len(names) + 1
	fmt.Fprintf(&relTags, `<Relationship Id="rId%d" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/styles" Target="styles.xml"/>`, stylesRel)
	parts := []struct{ name, body string }{
		{"[Content_Types].xml", `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` +
			`<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types">` +
			`<Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/>` +
			`<Default Extension="xml" ContentType="application/xml"/>` +
			`<Override PartName="/xl/workbook.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.sheet.main+xml"/>` +
			`<Override PartName="/xl/styles.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.styles+xml"/>` +
			overrides.String() + `</Types>`},
		{"_rels/.rels", `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` +
			`<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">` +
			`<Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="xl/workbook.xml"/></Relationships>`},
		{"xl/workbook.xml", `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` +
			`<workbook xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main" ` +
			`xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships"><sheets>` +
			sheetTags.String() + `</sheets></workbook>`},
		{"xl/_rels/workbook.xml.rels", `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` +
			`<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">` +
			relTags.String() + `</Relationships>`},
		// Style 1: bold + border (header). Style 2: border only.
		{"xl/styles.xml", `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` +
			`<styleSheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main">` +
			`<fonts count="2"><font><sz val="11"/><name val="Calibri"/></font>` +
			`<font><b/><sz val="11"/><name val="Calibri"/></font></fonts>` +
			`<fills count="2"><fill><patternFill patternType="none"/></fill>` +
			`<fill><patternFill patternType="gray125"/></fill></fills>` +
			`<borders count="2"><border/><border>` +
			`<left style="thin"><color auto="1"/></left><right style="thin"><color auto="1"/></right>` +
			`<top style="thin"><color auto="1"/></top><bottom style="thin"><color auto="1"/></bottom>` +
			`</border></borders>` +
			`<cellStyleXfs count="1"><xf numFmtId="0" fontId="0" fillId="0" borderId="0"/></cellStyleXfs>` +
			`<cellXfs count="3">` +
			`<xf numFmtId="0" fontId="0" fillId="0" borderId="0" xfId="0"/>` +
			`<xf numFmtId="0" fontId="1" fillId="0" borderId="1" xfId="0" applyFont="1" applyBorder="1"/>` +
			`<xf numFmtId="0" fontId="0" fillId="0" borderId="1" xfId="0" applyBorder="1"/>` +
			`</cellXfs></styleSheet>`},
	}
	for _, p := range parts {
		if err := write(p.name, p.body); err != nil {
			return nil, err
		}
	}
	for i, sheet := range sheets {
		if err := write(fmt.Sprintf("xl/worksheets/sheet%d.xml", i+1), sheetXML(sheet.Rows)); err != nil {
			return nil, err
		}
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func sheetXML(rows [][]string) string {
	cols := 0
	widths := []int{}
	for _, row := range rows {
		if len(row) > cols {
			cols = len(row)
		}
		for c, v := range row {
			for len(widths) <= c {
				widths = append(widths, 8)
			}
			if w := displayWidth(v) + 2; w > widths[c] {
				widths[c] = min(w, 60)
			}
		}
	}
	var b strings.Builder
	b.WriteString(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` +
		`<worksheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main">`)
	if len(rows) > 1 {
		b.WriteString(`<sheetViews><sheetView workbookViewId="0">` +
			`<pane ySplit="1" topLeftCell="A2" activePane="bottomLeft" state="frozen"/>` +
			`<selection pane="bottomLeft" activeCell="A2" sqref="A2"/></sheetView></sheetViews>`)
	}
	if cols > 0 {
		b.WriteString("<cols>")
		for c := 0; c < cols; c++ {
			fmt.Fprintf(&b, `<col min="%d" max="%d" width="%d" customWidth="1"/>`, c+1, c+1, widths[c])
		}
		b.WriteString("</cols>")
	}
	b.WriteString("<sheetData>")
	for r, row := range rows {
		fmt.Fprintf(&b, `<row r="%d">`, r+1)
		style := 2
		if r == 0 {
			style = 1
		}
		for c := 0; c < cols; c++ {
			v := ""
			if c < len(row) {
				v = row[c]
			}
			ref := fmt.Sprintf("%s%d", colName(c), r+1)
			if v == "" {
				fmt.Fprintf(&b, `<c r="%s" s="%d"/>`, ref, style)
			} else {
				preserve := ""
				if v != strings.TrimSpace(v) {
					preserve = ` xml:space="preserve"`
				}
				fmt.Fprintf(&b, `<c r="%s" s="%d" t="inlineStr"><is><t%s>%s</t></is></c>`,
					ref, style, preserve, xmlText(v))
			}
		}
		b.WriteString("</row>")
	}
	b.WriteString("</sheetData></worksheet>")
	return b.String()
}

// ---- reading ----

type xmlWorkbook struct {
	Sheets []struct {
		Name string `xml:"name,attr"`
		RID  string `xml:"http://schemas.openxmlformats.org/officeDocument/2006/relationships id,attr"`
	} `xml:"sheets>sheet"`
}

type xmlRels struct {
	Rels []struct {
		ID     string `xml:"Id,attr"`
		Target string `xml:"Target,attr"`
	} `xml:"Relationship"`
}

type xmlSharedStrings struct {
	Items []struct {
		Texts []string `xml:"t"`
		Runs  []struct {
			Text string `xml:"t"`
		} `xml:"r"`
	} `xml:"si"`
}

type xmlStyles struct {
	NumFmts []struct {
		ID   int    `xml:"numFmtId,attr"`
		Code string `xml:"formatCode,attr"`
	} `xml:"numFmts>numFmt"`
	CellXfs []struct {
		NumFmtID int `xml:"numFmtId,attr"`
	} `xml:"cellXfs>xf"`
}

type xmlSheet struct {
	Rows []struct {
		Cells []struct {
			Ref    string `xml:"r,attr"`
			Type   string `xml:"t,attr"`
			Style  int    `xml:"s,attr"`
			Value  string `xml:"v"`
			Inline *struct {
				Texts []string `xml:"t"`
				Runs  []struct {
					Text string `xml:"t"`
				} `xml:"r"`
			} `xml:"is"`
		} `xml:"c"`
	} `xml:"sheetData>row"`
}

// readXLSX returns every sheet as string rows. Date-formatted numeric
// cells become yyyy-MM-dd (or with time when the serial has a fraction),
// matching POI's DataFormatter behaviour the old import relied on.
func readXLSX(data []byte) ([]xlsxSheet, error) {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, errors.New("不是有效的 Excel 文件（.xlsx）")
	}
	parts := map[string][]byte{}
	for _, f := range zr.File {
		if f.UncompressedSize64 > 256<<20 {
			return nil, errors.New("Excel 文件内容过大")
		}
		rc, err := f.Open()
		if err != nil {
			return nil, err
		}
		body, err := io.ReadAll(io.LimitReader(rc, 256<<20))
		rc.Close()
		if err != nil {
			return nil, err
		}
		parts[strings.TrimPrefix(f.Name, "/")] = body
	}
	var shared []string
	if body, ok := parts["xl/sharedStrings.xml"]; ok {
		var ss xmlSharedStrings
		if xml.Unmarshal(body, &ss) == nil {
			for _, item := range ss.Items {
				text := strings.Join(item.Texts, "")
				for _, run := range item.Runs {
					text += run.Text
				}
				shared = append(shared, text)
			}
		}
	}
	dateStyle := map[int]bool{}
	if body, ok := parts["xl/styles.xml"]; ok {
		var st xmlStyles
		if xml.Unmarshal(body, &st) == nil {
			custom := map[int]string{}
			for _, nf := range st.NumFmts {
				custom[nf.ID] = nf.Code
			}
			for i, xf := range st.CellXfs {
				if isDateFormat(xf.NumFmtID, custom[xf.NumFmtID]) {
					dateStyle[i] = true
				}
			}
		}
	}
	// Resolve sheet order/names through workbook.xml + rels; fall back
	// to worksheet part names in numeric order.
	type sheetRef struct{ name, part string }
	var refs []sheetRef
	if body, ok := parts["xl/workbook.xml"]; ok {
		var wb xmlWorkbook
		targets := map[string]string{}
		if relBody, ok := parts["xl/_rels/workbook.xml.rels"]; ok {
			var rels xmlRels
			if xml.Unmarshal(relBody, &rels) == nil {
				for _, r := range rels.Rels {
					target := strings.TrimPrefix(r.Target, "/")
					if !strings.HasPrefix(target, "xl/") {
						target = "xl/" + target
					}
					targets[r.ID] = target
				}
			}
		}
		if xml.Unmarshal(body, &wb) == nil {
			for _, s := range wb.Sheets {
				if part, ok := targets[s.RID]; ok {
					refs = append(refs, sheetRef{s.Name, part})
				}
			}
		}
	}
	if len(refs) == 0 {
		var names []string
		for name := range parts {
			if strings.HasPrefix(name, "xl/worksheets/") && strings.HasSuffix(name, ".xml") {
				names = append(names, name)
			}
		}
		sort.Strings(names)
		for i, name := range names {
			refs = append(refs, sheetRef{fmt.Sprintf("Sheet%d", i+1), name})
		}
	}
	if len(refs) == 0 {
		return nil, errors.New("Excel 文件中没有工作表")
	}
	var sheets []xlsxSheet
	for _, ref := range refs {
		body, ok := parts[ref.part]
		if !ok {
			continue
		}
		var sh xmlSheet
		if err := xml.Unmarshal(body, &sh); err != nil {
			return nil, fmt.Errorf("工作表 %s 无法解析：%w", ref.name, err)
		}
		sheet := xlsxSheet{Name: ref.name}
		for _, row := range sh.Rows {
			var cells []string
			for _, cell := range row.Cells {
				col := colIndex(cell.Ref)
				if col < 0 {
					col = len(cells)
				}
				for len(cells) <= col {
					cells = append(cells, "")
				}
				cells[col] = cellText(cell.Type, cell.Value, cell.Inline, shared, dateStyle[cell.Style])
			}
			sheet.Rows = append(sheet.Rows, cells)
		}
		sheets = append(sheets, sheet)
	}
	if len(sheets) == 0 {
		return nil, errors.New("Excel 文件中没有可读的工作表")
	}
	return sheets, nil
}

func cellText(typ, value string, inline *struct {
	Texts []string `xml:"t"`
	Runs  []struct {
		Text string `xml:"t"`
	} `xml:"r"`
}, shared []string, isDate bool) string {
	switch typ {
	case "s":
		if n, err := strconv.Atoi(strings.TrimSpace(value)); err == nil && n >= 0 && n < len(shared) {
			return shared[n]
		}
		return ""
	case "inlineStr":
		if inline == nil {
			return ""
		}
		text := strings.Join(inline.Texts, "")
		for _, run := range inline.Runs {
			text += run.Text
		}
		return text
	case "str", "e":
		return value
	case "b":
		if value == "1" {
			return "TRUE"
		}
		return "FALSE"
	default: // numeric (including cached formula results)
		v := strings.TrimSpace(value)
		if v == "" {
			return ""
		}
		f, err := strconv.ParseFloat(v, 64)
		if err != nil {
			return v
		}
		if isDate {
			return excelSerialDate(f)
		}
		if f == math.Trunc(f) && math.Abs(f) < 1e15 {
			return strconv.FormatInt(int64(f), 10)
		}
		return strconv.FormatFloat(f, 'f', -1, 64)
	}
}

func isDateFormat(id int, code string) bool {
	switch {
	case id >= 14 && id <= 22, id >= 27 && id <= 36, id >= 45 && id <= 47, id == 50, id == 57:
		return true
	}
	if code == "" {
		return false
	}
	// Strip quoted literals and bracketed sections before sniffing.
	var cleaned strings.Builder
	inQuote, inBracket := false, false
	for _, r := range strings.ToLower(code) {
		switch {
		case r == '"':
			inQuote = !inQuote
		case !inQuote && r == '[':
			inBracket = true
		case !inQuote && r == ']':
			inBracket = false
		case !inQuote && !inBracket:
			cleaned.WriteRune(r)
		}
	}
	c := cleaned.String()
	return strings.ContainsAny(c, "ymd") && (strings.Contains(c, "y") || strings.Contains(c, "d"))
}

// excelSerialDate converts an Excel 1900-system serial (with its
// fictitious 1900-02-29) to a date string.
func excelSerialDate(serial float64) string {
	days := int(math.Floor(serial))
	frac := serial - float64(days)
	base := time.Date(1899, 12, 31, 0, 0, 0, 0, time.UTC)
	if days > 59 { // skip the fake leap day
		days--
	}
	t := base.AddDate(0, 0, days)
	if frac > 0.00001 {
		seconds := int(math.Round(frac * 86400))
		t = t.Add(time.Duration(seconds) * time.Second)
		return t.Format("2006-01-02 15:04:05")
	}
	return t.Format("2006-01-02")
}
