package core

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

const catalogGuardTemplate = "builtin-archive"

func catalogGuardSave(t *testing.T, dir, tpl, id, name, number, title string) MetaRecord {
	t.Helper()
	rec, _, err := SaveArchiveRecord(dir, id, name, tpl, map[string]string{"danghao": number, "title": title})
	if err != nil {
		t.Fatal(err)
	}
	return rec
}

func catalogGuardRows(t *testing.T, dir string) map[string]MetaRecord {
	t.Helper()
	records, err := ArchiveRecords(dir, "")
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]MetaRecord{}
	for _, rec := range records {
		out[rec.DocID] = rec
	}
	return out
}

func catalogGuardRun(t *testing.T, dir string, batch []File, rows ...[]string) ImportResult {
	t.Helper()
	rows = append([][]string{{"文档ID", "文件名", "档号", "题名"}}, rows...)
	p := filepath.Join(t.TempDir(), "合成目录.csv")
	original := catalogCSV(rows)
	if err := os.WriteFile(p, original, 0600); err != nil {
		t.Fatal(err)
	}
	out, err := ImportCatalog(dir, catalogGuardTemplate, p, batch)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(p); err != nil || !bytes.Equal(got, original) {
		t.Fatal("导入改变了源目录文件", err)
	}
	return out
}

func catalogGuardIssue(t *testing.T, res ImportResult, fragments ...string) {
	t.Helper()
	for _, issue := range res.Issues {
		ok := true
		for _, f := range fragments {
			if !strings.Contains(issue, f) {
				ok = false
			}
		}
		if ok {
			return
		}
	}
	t.Errorf("需要同一条提示包含 %v，实际：%v", fragments, res.Issues)
}

func TestCatalogImportGuardOtherTemplate(t *testing.T) {
	for _, via := range []string{"文档ID", "档号", "文件名"} {
		t.Run(via, func(t *testing.T) {
			dir := t.TempDir()
			other, err := SaveArchiveTemplate(dir, MetaTemplate{Name: "照片",
				Fields: []MetaField{{Key: "danghao", Label: "档号", Type: "TEXT"}, {Key: "title", Label: "题名", Type: "TEXT"}}})
			if err != nil {
				t.Fatal(err)
			}
			foreign := catalogGuardSave(t, dir, other.ID, "photo-id", "照片.pdf", "PH-001", "原始记录")
			before := catalogGuardRows(t, dir)
			ids := map[string][]string{
				"文档ID": {foreign.DocID, "", "", "错误标题"}, "档号": {"", "", "PH-001", "错误标题"},
				"文件名": {"", foreign.FileName, "", "错误标题"},
			}
			result := catalogGuardRun(t, dir, nil, ids[via])
			if result.Matched != 0 || result.Created != 0 {
				t.Errorf("跨模板不能计为导入：%+v", result)
			}
			catalogGuardIssue(t, result, "第2行", "模板", "跳过")
			if got := catalogGuardRows(t, dir); !reflect.DeepEqual(got, before) {
				t.Fatalf("跨模板数据被改写：%+v", got)
			}
		})
	}
}

func TestCatalogImportGuardConflictingIdentity(t *testing.T) {
	dir := t.TempDir()
	catalogGuardSave(t, dir, catalogGuardTemplate, "doc-A", "A.pdf", "001", "A 原件")
	catalogGuardSave(t, dir, catalogGuardTemplate, "doc-B", "B.pdf", "002", "B 原件")
	before := catalogGuardRows(t, dir)
	res := catalogGuardRun(t, dir, nil,
		[]string{"doc-C", "C.pdf", "001", "未知ID不得降级匹配"},
		[]string{"doc-A", "A.pdf", "002", "档号属于B"},
		[]string{"", "B.pdf", "001", "两个弱标识矛盾"})
	if res.Matched+res.Created != 0 {
		t.Errorf("冲突行被接受：%+v", res)
	}
	for _, row := range []string{"第2行", "第3行", "第4行"} {
		catalogGuardIssue(t, res, row, "冲突", "跳过")
	}
	if got := catalogGuardRows(t, dir); !reflect.DeepEqual(got, before) {
		t.Fatalf("冲突行污染数据库：%+v", got)
	}
}

func TestCatalogImportGuardMixedAndRepeated(t *testing.T) {
	dir := t.TempDir()
	catalogGuardSave(t, dir, catalogGuardTemplate, "doc-A", "A.pdf", "001", "原件A")
	unchanged := catalogGuardSave(t, dir, catalogGuardTemplate, "doc-B", "B.pdf", "002", "原件B")
	rows := [][]string{{"", "A.pdf", "001", "按同档号更新"}, {"doc-A", "A.pdf", "001", "重复行不能覆盖"},
		{"doc-C", "C.pdf", "003", "独立新件"}, {"doc-C", "C.pdf", "003", "不能覆盖刚导入的记录"}}
	res := catalogGuardRun(t, dir, nil, rows...)
	if res.Matched != 1 || res.Created != 1 {
		t.Errorf("合法条数不对：%+v", res)
	}
	catalogGuardIssue(t, res, "第3行", "第2行", "跳过")
	catalogGuardIssue(t, res, "第5行", "第4行", "跳过")
	snapshot := catalogGuardRows(t, dir)
	if len(snapshot) != 3 || snapshot["doc-A"].Values["title"] != "按同档号更新" || snapshot["doc-C"].Values["title"] != "独立新件" || !reflect.DeepEqual(snapshot["doc-B"], unchanged) {
		t.Fatalf("混合批次改错文件：%+v", snapshot)
	}
	p := filepath.Join(dir, "doc-metadata.json")
	data, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	// An old mtime is a deterministic no-write witness; don't sleep for clock granularity.
	old := time.Unix(1700000000, 0)
	if err := os.Chtimes(p, old, old); err != nil {
		t.Fatal(err)
	}
	again := catalogGuardRun(t, dir, nil, rows...)
	if again.Matched != 2 || again.Created != 0 {
		t.Errorf("重导结果错误：%+v", again)
	}
	after, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	st, err := os.Stat(p)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(data, after) || !st.ModTime().Equal(old) || !reflect.DeepEqual(catalogGuardRows(t, dir), snapshot) {
		t.Error("重导应是无落盘的幂等操作")
	}
}

func TestCatalogImportGuardAliasChangesAndBatchNames(t *testing.T) {
	dir := t.TempDir()
	a := filepath.Join(t.TempDir(), "同名.pdf")
	b := filepath.Join(t.TempDir(), "同名.pdf")
	catalogGuardSave(t, dir, catalogGuardTemplate, a, "原名.pdf", "OLD", "原件")
	res := catalogGuardRun(t, dir, []File{{Path: a}, {Path: b}, {Path: a}},
		[]string{a, "改名.pdf", "NEW", "显式ID改名改号"},
		[]string{"", "另件.pdf", "OLD", "旧档号已释放"},
		[]string{"", "原名.pdf", "OTHER", "旧记录名已释放"},
		[]string{b, "同名.pdf", "B", "显式ID绑定第二个同名文件"},
		[]string{"", "同名.pdf", "", "不能任选一个"})
	if res.Matched != 2 || res.Created != 2 {
		t.Errorf("索引更新/批次匹配计数有误：%+v", res)
	}
	catalogGuardIssue(t, res, "第6行", "歧义", "跳过")
	m := catalogGuardRows(t, dir)
	if len(m) != 4 || m[a].Values["danghao"] != "NEW" || m[b].Values["title"] != "显式ID绑定第二个同名文件" || m["file:另件.pdf"].Values["danghao"] != "OLD" || m["file:原名.pdf"].Values["danghao"] != "OTHER" {
		t.Errorf("索引陈旧或误挂：%+v", m)
	}
}

func TestCatalogImportGuardSynthesizedIDCollision(t *testing.T) {
	dir := t.TempDir()
	rec := catalogGuardSave(t, dir, catalogGuardTemplate, "danghao:OLD", "更名.pdf", "NEW", "应保留")
	res := catalogGuardRun(t, dir, nil, []string{"", "", "OLD", "不可占用历史ID"})
	if res.Matched+res.Created != 0 {
		t.Errorf("占用旧标识：%+v", res)
	}
	catalogGuardIssue(t, res, "第2行", "冲突", "跳过")
	if got := catalogGuardRows(t, dir); len(got) != 1 || !reflect.DeepEqual(got[rec.DocID], rec) {
		t.Errorf("合成ID意外命中旧记录：%+v", got)
	}
}

func TestCatalogImportGuardRenumberNeedsID(t *testing.T) {
	dir := t.TempDir()
	catalogGuardSave(t, dir, catalogGuardTemplate, "doc-A", "A.pdf", "001", "原件")
	catalogGuardSave(t, dir, catalogGuardTemplate, "doc-B", "B.pdf", "", "新案")
	got := catalogGuardRun(t, dir, nil,
		[]string{"", "A.pdf", "999", "只凭同名不能改旧档号"},
		[]string{"doc-A", "A.pdf", "002", "核对文档ID后可以改号"},
		[]string{"", "B.pdf", "003", "对既有空档号正常补录"})
	catalogGuardIssue(t, got, "第2行", "冲突", "文档ID", "跳过")
	rows := catalogGuardRows(t, dir)
	if got.Matched != 2 || got.Created != 0 || rows["doc-A"].Values["danghao"] != "002" || rows["doc-A"].Values["title"] != "核对文档ID后可以改号" || rows["doc-B"].Values["danghao"] != "003" {
		t.Fatalf("安全改号或补录失败：%+v %+v", got, rows)
	}
}

func TestCatalogImportGuardAmbiguousHeaders(t *testing.T) {
	for _, cols := range [][]string{{"文档ID", "docId", "题名"}, {"档号", "danghao", "题名"}, {"文件名", "文件名", "题名"}, {"题名", "title", "档号"}} {
		t.Run(strings.Join(cols, "-"), func(t *testing.T) {
			dir := t.TempDir()
			catalogGuardSave(t, dir, catalogGuardTemplate, "doc-A", "A.pdf", "001", "原件")
			before := catalogGuardRows(t, dir)
			p := filepath.Join(t.TempDir(), "重复表头.csv")
			if err := os.WriteFile(p, catalogCSV([][]string{cols, {"doc-A", "doc-B", "模棱两可"}}), 0600); err != nil {
				t.Fatal(err)
			}
			if _, err := ImportCatalog(dir, catalogGuardTemplate, p, nil); err == nil || !strings.Contains(err.Error(), "表头") {
				t.Errorf("重复语义列应在读写数据前报告表头有误：%v", err)
			}
			if !reflect.DeepEqual(catalogGuardRows(t, dir), before) {
				t.Error("有歧义的表头改动了旧记录")
			}
		})
	}
}

func TestCatalogImportGuardExportedSpreadsheet(t *testing.T) {
	srcDir, destDir := t.TempDir(), t.TempDir()
	// Same basename, real synthetic source files in distinct directories.
	ids := []string{filepath.Join(t.TempDir(), "同名.txt"), filepath.Join(t.TempDir(), "同名.txt")}
	for i, id := range ids {
		number := []string{"001", "002"}[i]
		payload := []byte("synthetic source " + number + "\n")
		if err := os.WriteFile(id, payload, 0600); err != nil {
			t.Fatal(err)
		}
		catalogGuardSave(t, srcDir, catalogGuardTemplate, id, "同名.txt", number, "档案 "+number)
	}
	orig, err := ExportCatalog(srcDir, catalogGuardTemplate, "xlsx", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(orig.Dir, "档案目录.xlsx")
	input, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	other, err := SaveArchiveTemplate(destDir, MetaTemplate{Name: "其他模板", Fields: []MetaField{{Key: "danghao", Label: "档号", Type: "TEXT"}, {Key: "title", Label: "题名", Type: "TEXT"}}})
	if err != nil {
		t.Fatal(err)
	}
	foreign := catalogGuardSave(t, destDir, other.ID, ids[0], "同名.txt", "001", "本地其他模板的旧题名")
	for round := 0; round < 2; round++ {
		got, err := ImportCatalog(destDir, catalogGuardTemplate, p, nil)
		if err != nil {
			t.Fatal(err)
		}
		if got.Matched != round || got.Created != 1-round {
			t.Errorf("第 %d 次导入: %+v", round+1, got)
		}
		joined := strings.Join(got.Issues, "\n")
		if !strings.Contains(joined, "其他模板") || !strings.Contains(joined, "跳过") {
			t.Errorf("无逐行跨模板提示: %+v", got)
		}
		m := catalogGuardRows(t, destDir)
		if len(m) != 2 || !reflect.DeepEqual(m[ids[0]], foreign) || m[ids[1]].Values["danghao"] != "002" {
			t.Fatalf("不同目录、同名的档案发生混并：%+v", m)
		}
	}
	if b, err := os.ReadFile(p); err != nil || !bytes.Equal(input, b) {
		t.Fatal("Excel 源文件被改动", err)
	}
	for i, id := range ids {
		if b, err := os.ReadFile(id); err != nil || string(b) != "synthetic source "+[]string{"001", "002"}[i]+"\n" {
			t.Fatal("文档原件发生改变", id, err)
		}
	}
}
