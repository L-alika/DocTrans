package core

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestTemplateCRUDAndValidation(t *testing.T) {
	dir := t.TempDir()
	templates, err := ArchiveTemplates(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(templates) != 1 || templates[0].ID != "builtin-archive" || len(templates[0].Fields) != 12 {
		t.Fatalf("builtin template = %+v", templates)
	}
	// Builtin cannot be deleted.
	if err := DeleteArchiveTemplate(dir, "builtin-archive"); err == nil {
		t.Error("builtin template deleted")
	}
	custom := MetaTemplate{Name: "照片档案", Fields: []MetaField{
		{Key: "title", Label: "题名", Type: "TEXT", Required: true, MaxLength: 10},
		{Key: "danghao", Label: "档号", Type: "TEXT", Required: true},
		{Key: "shootDate", Label: "拍摄日期", Type: "DATE"},
		{Key: "kind", Label: "类别", Type: "ENUM", Options: []string{"活动", "会议"}},
	}}
	saved, err := SaveArchiveTemplate(dir, custom)
	if err != nil {
		t.Fatal(err)
	}
	if saved.ID == "" || saved.Builtin {
		t.Fatalf("saved = %+v", saved)
	}
	saved.Name = "照片档案（改）"
	if _, err := SaveArchiveTemplate(dir, saved); err != nil {
		t.Fatal(err)
	}
	templates, _ = ArchiveTemplates(dir)
	if len(templates) != 2 || templates[1].Name != "照片档案（改）" {
		t.Fatalf("after update = %+v", templates)
	}
	// Persistence: files exist with the old names.
	for _, name := range []string{"metadata-templates.json"} {
		if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
			t.Errorf("missing %s", name)
		}
	}
	if err := DeleteArchiveTemplate(dir, saved.ID); err != nil {
		t.Fatal(err)
	}
	templates, _ = ArchiveTemplates(dir)
	if len(templates) != 1 {
		t.Fatalf("after delete = %d templates", len(templates))
	}
	// Invalid templates are rejected with reasons.
	bad := []MetaTemplate{
		{Name: "", Fields: custom.Fields},
		{Name: "x"},
		{Name: "x", Fields: []MetaField{{Key: "1bad", Label: "a", Type: "TEXT"}}},
		{Name: "x", Fields: []MetaField{
			{Key: "a", Label: "同名", Type: "TEXT"}, {Key: "b", Label: "同名", Type: "TEXT"}}},
		{Name: "x", Fields: []MetaField{{Key: "a", Label: "a", Type: "ENUM"}}},
		{Name: "x", Fields: []MetaField{{Key: "a", Label: "a", Type: "DATE", DefaultValue: "2024-02-31"}}},
	}
	for i, tpl := range bad {
		if _, err := SaveArchiveTemplate(dir, tpl); err == nil {
			t.Errorf("bad template %d accepted", i)
		}
	}
}

func TestFieldValidation(t *testing.T) {
	cases := []struct {
		field MetaField
		value string
		ok    bool
	}{
		{MetaField{Type: "DATE"}, "2026-12-30", true},
		{MetaField{Type: "DATE"}, "2026/12/30", true},
		{MetaField{Type: "DATE"}, "20261230", true},
		{MetaField{Type: "DATE"}, "2026-02-31", false},
		{MetaField{Type: "DATE"}, "30-12-2026", false},
		{MetaField{Type: "NUMBER"}, "12", true},
		{MetaField{Type: "NUMBER"}, "1.5", true},
		{MetaField{Type: "NUMBER"}, "NaN", false},
		{MetaField{Type: "NUMBER"}, "abc", false},
		{MetaField{Type: "ENUM", Options: []string{"永久"}}, "永久", true},
		{MetaField{Type: "ENUM", Options: []string{"永久"}}, "定期", false},
		{MetaField{Type: "TEXT", MaxLength: 3}, "档案馆", true},
		{MetaField{Type: "TEXT", MaxLength: 3}, "档案馆藏", false},
	}
	for _, c := range cases {
		if msg := checkMetaValue(c.field, c.value); (msg == "") != c.ok {
			t.Errorf("check %s %q = %q, ok want %v", c.field.Type, c.value, msg, c.ok)
		}
	}
}

func TestApplyMetadataExtractAndValidate(t *testing.T) {
	dir := t.TempDir()
	src := t.TempDir()
	var files []File
	for _, name := range []string{"J001-WS-2026-0001.pdf", "J001-WS-2026-0002.pdf", "散件.pdf"} {
		path := filepath.Join(src, name)
		if err := os.WriteFile(path, []byte("%PDF-fake"), 0600); err != nil {
			t.Fatal(err)
		}
		files = append(files, File{Path: path, Kind: "PDF", Size: 9})
	}
	result, err := ApplyMetadata(dir, "builtin-archive", files,
		map[string]string{"responsible": "办公室", "docDate": "2026-13-01"},
		"{quanzongHao}-{muluHao}-{anjuanHao}-{jianHao}", false)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("apply: %+v", result)
	if result.Applied != 3 {
		t.Fatalf("applied = %d", result.Applied)
	}
	if len(result.Skipped) != 1 || !strings.Contains(result.Skipped[0], "散件.pdf") {
		t.Errorf("skipped = %v", result.Skipped)
	}
	records, err := ArchiveRecords(dir, "builtin-archive")
	if err != nil {
		t.Fatal(err)
	}
	if len(records) != 3 {
		t.Fatalf("records = %d", len(records))
	}
	var first *MetaRecord
	for i := range records {
		if strings.HasSuffix(records[i].FileName, "0001.pdf") {
			first = &records[i]
		}
	}
	if first == nil || first.Values["quanzongHao"] != "J001" ||
		first.Values["jianHao"] != "0001" || first.Values["danghao"] != "J001-WS-2026-0001" ||
		first.Values["responsible"] != "办公室" || first.Values["retention"] != "定期30年" {
		t.Fatalf("first record = %+v", first)
	}
	// Issues: missing 题名 (required) on all, bad 成文日期 on all,
	// missing 档号 on the unmatched file.
	var required, badDate, missingDanghao int
	for _, issue := range result.Issues {
		switch {
		case issue.FieldKey == "title":
			required++
		case issue.FieldKey == "docDate":
			badDate++
		case issue.FieldKey == "danghao":
			missingDanghao++
		}
	}
	if required != 3 || badDate != 3 || missingDanghao != 1 {
		t.Errorf("issues title=%d date=%d danghao=%d (%+v)", required, badDate, missingDanghao, result.Issues)
	}
	// Overwrite=false keeps existing values; true replaces.
	if _, err := ApplyMetadata(dir, "builtin-archive", files[:1],
		map[string]string{"responsible": "档案室"}, "", false); err != nil {
		t.Fatal(err)
	}
	records, _ = ArchiveRecords(dir, "builtin-archive")
	for _, r := range records {
		if strings.HasSuffix(r.FileName, "0001.pdf") && r.Values["responsible"] != "办公室" {
			t.Errorf("overwrite=false replaced value: %+v", r.Values)
		}
	}
	if _, err := ApplyMetadata(dir, "builtin-archive", files[:1],
		map[string]string{"responsible": "档案室"}, "", true); err != nil {
		t.Fatal(err)
	}
	records, _ = ArchiveRecords(dir, "builtin-archive")
	for _, r := range records {
		if strings.HasSuffix(r.FileName, "0001.pdf") && r.Values["responsible"] != "档案室" {
			t.Errorf("overwrite=true kept old value: %+v", r.Values)
		}
	}
}

func seedCatalog(t *testing.T, dir string) []MetaRecord {
	t.Helper()
	rows := []struct {
		docID, fileName string
		values          map[string]string
	}{
		{"/data/a.pdf", "a.pdf", map[string]string{
			"title": "会议纪要, \"定稿\"", "danghao": "J001-WS·2026-Y-BGS-0001",
			"quanzongHao": "J001", "docDate": "2026-12-30", "retention": "永久",
			"securityLevel": "内部", "pageCount": "12", "remark": "=SUM(A1:A2) 不是公式"}},
		{"/data/b.pdf", "b.pdf", map[string]string{
			"title": "多行\n题名", "danghao": "J001-WS·2026-Y-BGS-0002",
			"retention": "定期10年", "remark": "  前后空格  "}},
	}
	for _, row := range rows {
		if _, _, err := SaveArchiveRecord(dir, row.docID, row.fileName,
			"builtin-archive", row.values); err != nil {
			t.Fatal(err)
		}
	}
	records, err := ArchiveRecords(dir, "builtin-archive")
	if err != nil {
		t.Fatal(err)
	}
	return records
}

func recordsEqual(t *testing.T, want, got []MetaRecord) {
	t.Helper()
	if len(want) != len(got) {
		t.Fatalf("record count %d != %d", len(got), len(want))
	}
	byID := map[string]MetaRecord{}
	for _, r := range got {
		byID[r.DocID] = r
	}
	for _, w := range want {
		g, ok := byID[w.DocID]
		if !ok {
			t.Errorf("missing record %s", w.DocID)
			continue
		}
		if g.FileName != w.FileName {
			t.Errorf("%s fileName %q != %q", w.DocID, g.FileName, w.FileName)
		}
		for k, v := range w.Values {
			// Import trims values (old behaviour); compare trimmed.
			if g.Values[k] != strings.TrimSpace(v) {
				t.Errorf("%s field %s = %q, want %q", w.DocID, k, g.Values[k], v)
			}
		}
		for k := range g.Values {
			if _, ok := w.Values[k]; !ok {
				t.Errorf("%s gained field %s=%q", w.DocID, k, g.Values[k])
			}
		}
	}
}

// TestCatalogRoundTrip proves export -> import into an empty store
// loses no field, for both CSV and XLSX.
func TestCatalogRoundTrip(t *testing.T) {
	for _, format := range []string{"csv", "xlsx"} {
		t.Run(format, func(t *testing.T) {
			srcDir, dstDir := t.TempDir(), t.TempDir()
			want := seedCatalog(t, srcDir)
			exported, err := ExportCatalog(srcDir, "builtin-archive", format, t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			catalogPath := filepath.Join(exported.Dir, "档案目录."+format)
			result, err := ImportCatalog(dstDir, "builtin-archive", catalogPath, nil)
			if err != nil {
				t.Fatal(err)
			}
			t.Logf("%s import: %+v", format, result)
			if result.Created != 2 || result.Matched != 0 {
				t.Errorf("import counts = %+v", result)
			}
			got, err := ArchiveRecords(dstDir, "builtin-archive")
			if err != nil {
				t.Fatal(err)
			}
			recordsEqual(t, want, got)
			// Re-import matches by 文档ID instead of duplicating.
			result, err = ImportCatalog(dstDir, "builtin-archive", catalogPath, nil)
			if err != nil {
				t.Fatal(err)
			}
			if result.Matched != 2 || result.Created != 0 {
				t.Errorf("re-import counts = %+v", result)
			}
			got, _ = ArchiveRecords(dstDir, "builtin-archive")
			if len(got) != 2 {
				t.Errorf("after re-import %d records", len(got))
			}
		})
	}
}

func TestImportCatalogRowIssuesAndAmbiguity(t *testing.T) {
	dir := t.TempDir()
	seedCatalog(t, dir)
	// Duplicate danghao on two records makes 档号 matching ambiguous.
	if _, _, err := SaveArchiveRecord(dir, "/data/c.pdf", "c.pdf", "builtin-archive",
		map[string]string{"title": "副本", "danghao": "J001-WS·2026-Y-BGS-0001"}); err != nil {
		t.Fatal(err)
	}
	csvText := "\uFEFF文件名,题名,档号,成文日期,保管期限,页数\r\n" +
		"a.pdf,改名题名,J001-WS·2026-Y-BGS-0001,2026-02-31,永久,3\r\n" + // ambiguous danghao + bad date
		"d.pdf,新文件,J001-WS·2026-Y-BGS-0009,2026-01-01,不存在,abc\r\n" + // enum+number errors, created
		",,J001-WS·2026-Y-BGS-0002,2026-01-02,定期30年,5\r\n" // matched by danghao
	path := filepath.Join(t.TempDir(), "import.csv")
	if err := os.WriteFile(path, []byte(csvText), 0600); err != nil {
		t.Fatal(err)
	}
	result, err := ImportCatalog(dir, "builtin-archive", path, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, issue := range result.Issues {
		t.Log("issue:", issue)
	}
	if result.Matched != 1 || result.Created != 1 {
		t.Errorf("counts = %+v", result)
	}
	joined := strings.Join(result.Issues, "\n")
	for _, want := range []string{"第2行", "歧义", "第3行", "不在枚举选项内", "不是数字", "档号重复"} {
		if !strings.Contains(joined, want) {
			t.Errorf("issues missing %q:\n%s", want, joined)
		}
	}
	records, _ := ArchiveRecords(dir, "builtin-archive")
	for _, r := range records {
		if r.DocID == "/data/a.pdf" && r.Values["title"] == "改名题名" {
			t.Error("ambiguous row was applied")
		}
		if r.FileName == "d.pdf" && r.Values["danghao"] != "J001-WS·2026-Y-BGS-0009" {
			t.Errorf("created record = %+v", r)
		}
		if r.DocID == "/data/b.pdf" && r.Values["pageCount"] != "5" {
			t.Errorf("danghao-matched record not updated: %+v", r.Values)
		}
	}
}

func TestArchiveNumberRuleAndFolders(t *testing.T) {
	rule := DefaultArchiveRule()
	rule.Segments[2].Value = "2026"
	preview, err := PreviewArchiveNumbers(rule, 3)
	if err != nil {
		t.Fatal(err)
	}
	wantNumbers := []string{
		"J001-WS·2026-Y-BGS-0001", "J001-WS·2026-Y-BGS-0002", "J001-WS·2026-Y-BGS-0003"}
	for i, want := range wantNumbers {
		if preview.Numbers[i] != want {
			t.Errorf("number %d = %s, want %s", i, preview.Numbers[i], want)
		}
	}
	wantPath := filepath.Join("J001", "WS", "2026", "Y", "BGS", "J001-WS·2026-Y-BGS-0001")
	if preview.Paths[0] != wantPath {
		t.Errorf("parts path = %s, want %s", preview.Paths[0], wantPath)
	}
	rule.Folder = "cumulative"
	preview, _ = PreviewArchiveNumbers(rule, 1)
	wantPath = filepath.Join("J001", "J001-WS", "J001-WS·2026", "J001-WS·2026-Y",
		"J001-WS·2026-Y-BGS", "J001-WS·2026-Y-BGS-0001")
	if preview.Paths[0] != wantPath {
		t.Errorf("cumulative path = %s, want %s", preview.Paths[0], wantPath)
	}
	// Create, then create again: existing kept, contents untouched.
	rule.Folder = "parts"
	parent := t.TempDir()
	result, err := CreateArchiveFolders(rule, 3, parent)
	if err != nil {
		t.Fatal(err)
	}
	if result.Done != 3 {
		t.Fatalf("created = %+v", result)
	}
	leaf := filepath.Join(parent, "J001", "WS", "2026", "Y", "BGS", "J001-WS·2026-Y-BGS-0002")
	marker := filepath.Join(leaf, "keep.txt")
	if err := os.WriteFile(marker, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	result, err = CreateArchiveFolders(rule, 3, parent)
	if err != nil {
		t.Fatal(err)
	}
	if result.Done != 3 || result.Failed != 0 {
		t.Fatalf("second create = %+v", result)
	}
	if data, err := os.ReadFile(marker); err != nil || string(data) != "keep" {
		t.Error("existing folder content was overwritten")
	}
	// A blocking file is reported, never removed.
	blocker := filepath.Join(parent, "J001", "WS", "2026", "Y", "BGS", "J001-WS·2026-Y-BGS-0004")
	if err := os.WriteFile(blocker, []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	rule.SeqStart = 4
	result, err = CreateArchiveFolders(rule, 1, parent)
	if err == nil && result.Failed != 1 {
		t.Errorf("blocking file not reported: %+v err=%v", result, err)
	}
	if data, _ := os.ReadFile(blocker); string(data) != "x" {
		t.Error("blocking file was removed")
	}
	// Invalid rules rejected.
	rule.Segments[0].Value = "../escape"
	if _, err := PreviewArchiveNumbers(rule, 1); err == nil {
		t.Error("path-escaping segment accepted")
	}
}
