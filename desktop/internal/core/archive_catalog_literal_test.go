package core

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func literalImport(t *testing.T, dir, tpl string, data []byte, ext string) ImportResult {
	t.Helper()
	p := filepath.Join(t.TempDir(), "合成目录."+ext)
	if err := os.WriteFile(p, data, 0600); err != nil {
		t.Fatal(err)
	}
	r, err := ImportCatalog(dir, tpl, p, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(p); err != nil || !bytes.Equal(got, data) {
		t.Fatal("目录源文件不应被改", err)
	}
	return r
}
func literalSeed(t *testing.T, dir string, records []MetaRecord) {
	t.Helper()
	b, err := json.Marshal(records)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(dir, "doc-metadata.json"), b, 0600); err != nil {
		t.Fatal(err)
	}
}
func externalCSV(t *testing.T, rows [][]string) []byte {
	t.Helper()
	var b bytes.Buffer
	w := csv.NewWriter(&b)
	if err := w.WriteAll(rows); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}
func rawCSVRows(t *testing.T, data []byte) [][]string {
	t.Helper()
	rd := csv.NewReader(bytes.NewReader(bytes.TrimPrefix(data, []byte("\uFEFF"))))
	rd.FieldsPerRecord = -1
	rows, err := rd.ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	return rows
}

func TestCatalogLiteralOriginals(t *testing.T) {
	const tpl = "builtin-archive"
	samples := []string{"正常文字", "'原文", "'-记号", "''-字面", "-号", "+号", "=说明", "@经办", "  -前导空白", "\t+前导制表", "\r首个回车", "\r\n首个换行", "尾部空白  ", "\\r字面", "'\\r与\r\n"}
	for _, format := range []string{"csv", "xlsx"} {
		t.Run(format, func(t *testing.T) {
			src, dst := t.TempDir(), t.TempDir()
			var want []MetaRecord
			for i, str := range samples {
				suffix := string(rune('A' + i))
				id := "id-" + suffix
				if i == 2 {
					id = "+离线ID"
				}
				name := "文档" + suffix + ".txt"
				if i == 2 {
					name = "-案卷.txt"
				}
				want = append(want, MetaRecord{DocID: id, FileName: name, TemplateID: tpl, Values: map[string]string{"title": str, "danghao": "NO-" + suffix}})
			}
			literalSeed(t, src, want)
			out, err := ExportCatalog(src, tpl, format, t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			b, err := os.ReadFile(filepath.Join(out.Dir, "档案目录."+format))
			if err != nil {
				t.Fatal(err)
			}
			if format == "csv" {
				rows := rawCSVRows(t, b)
				found := false
				for _, h := range rows[0] {
					found = found || strings.HasPrefix(h, "DocTrans 文本保护 v2")
				}
				if !found {
					t.Error("有保护文本的 CSV 缺少显式格式")
				}
				for _, row := range rows {
					for _, cell := range row {
						if s := strings.TrimLeft(cell, " \t\r\n"); s != "" && strings.ContainsRune("=+-@", rune(s[0])) {
							t.Errorf("导出单元格未保护：%q", cell)
						}
					}
				}
			}
			r := literalImport(t, dst, tpl, b, format)
			if r.Created != len(want) {
				t.Fatal(r)
			}
			got := catalogGuardRows(t, dst)
			for _, v := range want {
				g := got[v.DocID]
				if g.FileName != v.FileName || !reflect.DeepEqual(g.Values, v.Values) {
					t.Errorf("原文丢失: id=%s name=%q want=%q title=%q want=%q", v.DocID, g.FileName, v.FileName, g.Values["title"], v.Values["title"])
				}
			}
		})
	}
}

func TestCatalogLiteralExternal(t *testing.T) {
	head := []string{"文档ID", "文件名", "档号", "题名"}
	rows := [][]string{head, {"ext-A", "'-外部.txt", "001", "'-原文"}, {"ext-B", "+外部.txt", "002", "\t @ 原有文字 "}}
	for _, fmt := range []string{"csv", "xlsx"} {
		t.Run(fmt, func(t *testing.T) {
			var b []byte
			var err error
			if fmt == "csv" {
				b = externalCSV(t, rows)
			} else {
				b, err = writeXLSX([]xlsxSheet{{Name: "外部", Rows: rows}})
				if err != nil {
					t.Fatal(err)
				}
			}
			dir := t.TempDir()
			res := literalImport(t, dir, "builtin-archive", b, fmt)
			if res.Created != 2 {
				t.Fatal(res)
			}
			got := catalogGuardRows(t, dir)
			for _, row := range rows[1:] {
				if got[row[0]].FileName != row[1] || got[row[0]].Values["title"] != row[3] {
					t.Errorf("无标记或原生表格被猜转义：%+v", got[row[0]])
				}
			}
		})
	}
	plain := rawCSVRows(t, catalogCSV([][]string{head, {"id", "文档.txt", "001", "普通"}}))
	if len(plain[0]) != len(head) {
		t.Error("普通 CSV 多出不必要的格式列")
	}
}

func TestCatalogLiteralResaveAndRedaction(t *testing.T) {
	h := []string{"文档ID", "文件名", "档号", "题名"}
	body := rawCSVRows(t, catalogCSV([][]string{h, {"doc", "-报告.txt", "001", "-内容"}}))
	if len(body[0]) != len(h)+1 {
		t.Fatal("缺少末列的显式格式声明")
	}
	if strings.Contains(body[1][4], "内容") || strings.Contains(body[1][4], "报告") {
		t.Fatal("保护列不得保存原文字段")
	}
	// A spreadsheet editor changes one cell, moves columns, and saves again.
	body[1][3] = "'-修改后的字面"
	for _, r := range body {
		r[0], r[3] = r[3], r[0]
	}
	dir := t.TempDir()
	res := literalImport(t, dir, "builtin-archive", externalCSV(t, body), "csv")
	got := catalogGuardRows(t, dir)["doc"]
	if got.FileName != "-报告.txt" || got.Values["title"] != "'-修改后的字面" {
		t.Fatalf("编辑或调序后错误地剥掉文字: %+v", got)
	}
	catalogGuardIssue(t, res, "第2行", "已编辑")
	// Third-party export strips the marker. Every surviving cell stays literal.
	for i := range body {
		body[i] = body[i][:4]
	}
	dst := t.TempDir()
	literalImport(t, dst, "builtin-archive", externalCSV(t, body), "csv")
	got = catalogGuardRows(t, dst)["doc"]
	if got.FileName != "'-报告.txt" || got.Values["title"] != "'-修改后的字面" {
		t.Errorf("丢失标记后误还原：%+v", got)
	}
}

func TestCatalogLiteralCustomHeaderAndGuard(t *testing.T) {
	const marker = "DocTrans 文本保护 v2"
	dir := t.TempDir()
	tpl, err := SaveArchiveTemplate(dir, MetaTemplate{Name: "自定义", Fields: []MetaField{{Key: "mine", Label: marker, Type: "TEXT"}, {Key: "sign", Label: "-自定义", Type: "TEXT"}}})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err = SaveArchiveRecord(dir, "A", "A.txt", tpl.ID, map[string]string{"mine": "DTCSV2", "sign": "'-abc"}); err != nil {
		t.Fatal(err)
	}
	out, err := ExportCatalog(dir, tpl.ID, "csv", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(out.Dir, "档案目录.csv"))
	if err != nil {
		t.Fatal(err)
	}
	round := t.TempDir()
	if _, err = SaveArchiveTemplate(round, tpl); err != nil {
		t.Fatal(err)
	}
	literalImport(t, round, tpl.ID, b, "csv")
	if m := catalogGuardRows(t, round)["A"].Values; m["mine"] != "DTCSV2" || m["sign"] != "'-abc" {
		t.Errorf("格式标识与业务字段冲突：%v", m)
	}
	// A plain third-party field with the same label and ordinary contents is not special.
	plain := [][]string{{"文档ID", marker}, {"B", "自定义字段原文"}}
	literalImport(t, round, tpl.ID, externalCSV(t, plain), "csv")
	if got := catalogGuardRows(t, round)["B"].Values["mine"]; got != "自定义字段原文" {
		t.Errorf("同名业务列丢失：%q", got)
	}
	// An ambiguous external marker must not silently consume a custom field.
	p := filepath.Join(t.TempDir(), "manual.csv")
	if err = os.WriteFile(p, externalCSV(t, [][]string{{"文档ID", marker}, {"C", "DTCSV2"}}), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = ImportCatalog(round, tpl.ID, p, nil); err == nil || !strings.Contains(err.Error(), "冲突") {
		t.Errorf("歧义格式应明确拒绝：%v", err)
	}
	if _, ok := catalogGuardRows(t, round)["C"]; ok {
		t.Error("含糊标记不应写入记录")
	}
}

func TestCatalogLiteralXMLUnsupported(t *testing.T) {
	dir := t.TempDir()
	literalSeed(t, dir, []MetaRecord{{DocID: "a", FileName: "a.txt", TemplateID: "builtin-archive", Values: map[string]string{"title": "\x01控制符"}}})
	outDir := t.TempDir()
	if _, err := ExportCatalog(dir, "builtin-archive", "xlsx", outDir); err == nil || !strings.Contains(err.Error(), "CSV") {
		t.Fatalf("不支持的 XML 字符不能静默丢弃：%v", err)
	}
	if items, err := os.ReadDir(outDir); err != nil || len(items) != 0 {
		t.Fatalf("不应留半成品：%v %v", items, err)
	}
	res, err := ExportCatalog(dir, "builtin-archive", "csv", outDir)
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(res.Dir, "档案目录.csv"))
	if err != nil {
		t.Fatal(err)
	}
	dst := t.TempDir()
	literalImport(t, dst, "builtin-archive", data, "csv")
	if got := catalogGuardRows(t, dst)["a"].Values["title"]; got != "\x01控制符" {
		t.Errorf("CSV 丢失控制符：%q", got)
	}
}

func TestCatalogLiteralReservedNameWithoutSpecialText(t *testing.T) {
	const label = "DocTrans 文本保护 v2"
	a, b := t.TempDir(), t.TempDir()
	tpl, err := SaveArchiveTemplate(a, MetaTemplate{Name: "普通文字", Fields: []MetaField{{Key: "mine", Label: label, Type: "TEXT"}}})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err = SaveArchiveRecord(a, "doc", "test.txt", tpl.ID, map[string]string{"mine": "DTCSV2"}); err != nil {
		t.Fatal(err)
	}
	if _, err = SaveArchiveTemplate(b, tpl); err != nil {
		t.Fatal(err)
	}
	out, err := ExportCatalog(a, tpl.ID, "csv", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(out.Dir, "档案目录.csv"))
	if err != nil {
		t.Fatal(err)
	}
	if got := literalImport(t, b, tpl.ID, data, "csv"); got.Created != 1 {
		t.Fatal(got)
	}
	if got := catalogGuardRows(t, b)["doc"].Values["mine"]; got != "DTCSV2" {
		t.Errorf("真实普通自定义值被当标记: %q", got)
	}
}
