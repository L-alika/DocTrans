package core

import (
	"image"
	"image/color"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func sampleOcrPage(texts ...string) ocrPage {
	img := image.NewNRGBA(image.Rect(0, 0, 200, 100))
	for y := 0; y < 100; y++ {
		for x := 0; x < 200; x++ {
			img.SetNRGBA(x, y, color.NRGBA{255, 255, 255, 255})
		}
	}
	jpegData, _ := encodeJPEG(img)
	page := ocrPage{jpegData: jpegData, imgW: 200, imgH: 100,
		pageW: 200 * 72 / 300, pageH: 100 * 72 / 300}
	for i, text := range texts {
		y := float64(10 + i*30)
		page.items = append(page.items, OcrItem{
			Text: text,
			Box:  [][2]float64{{10, y}, {190, y}, {190, y + 20}, {10, y + 20}},
		})
	}
	return page
}

func writeDoubleLayerPDF(t *testing.T, dir, name string, pages ...ocrPage) string {
	t.Helper()
	data, err := buildDoubleLayerPDF(pages)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestFulltextDoubleLayerPdfSearch(t *testing.T) {
	dir := t.TempDir()
	pdf := writeDoubleLayerPDF(t, dir, "档案扫描件.pdf",
		sampleOcrPage("档案数字化加工规范", "第一章 总则"),
		sampleOcrPage("保管期限为永久的档案应当优先数字化", "数字化副本与原件具有同等效力"),
	)
	ix, err := NewFulltextIndex(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	res := ix.IndexFiles([]string{pdf}, nil)
	if res.Indexed != 1 || res.Failed != 0 {
		t.Fatalf("index=%+v", res)
	}
	// Chinese keyword hits with page number and context.
	got := ix.Search("保管期限", 10)
	if got.Total != 1 || len(got.Hits) != 1 {
		t.Fatalf("search=%+v", got)
	}
	hit := got.Hits[0]
	if hit.Page != 2 || hit.Name != "档案扫描件.pdf" {
		t.Fatalf("hit=%+v", hit)
	}
	runes := []rune(hit.Snippet)
	if string(runes[hit.MatchStart:hit.MatchStart+hit.MatchLength]) != "保管期限" {
		t.Fatalf("snippet match offset wrong: %q start=%d len=%d",
			hit.Snippet, hit.MatchStart, hit.MatchLength)
	}
	if !strings.Contains(hit.Snippet, "永久") {
		t.Fatalf("snippet lacks context: %q", hit.Snippet)
	}
	// Multi-term AND on the same page; quoted phrase.
	if got := ix.Search("数字化 永久", 10); got.Total != 1 || got.Hits[0].Page != 2 {
		t.Fatalf("AND search=%+v", got)
	}
	if got := ix.Search(`"数字化加工规范"`, 10); got.Total != 1 || got.Hits[0].Page != 1 {
		t.Fatalf("phrase search=%+v", got)
	}
	if got := ix.Search("不存在的词", 10); got.Total != 0 {
		t.Fatalf("phantom hit=%+v", got)
	}
	// Incremental: unchanged file is skipped.
	if res := ix.IndexFiles([]string{pdf}, nil); res.Skipped != 1 || res.Indexed != 0 {
		t.Fatalf("reindex=%+v", res)
	}
	// Index persists across restarts.
	ix2, err := NewFulltextIndex(ix.dir)
	if err != nil {
		t.Fatal(err)
	}
	if got := ix2.Search("总则", 10); got.Total != 1 {
		t.Fatalf("persisted search=%+v", got)
	}
	if stats := ix2.Stats(); stats.Docs != 1 || stats.Pages != 2 || stats.Chars == 0 {
		t.Fatalf("stats=%+v", stats)
	}
}

func TestFulltextOfdAndIncrementalPrune(t *testing.T) {
	dir := t.TempDir()
	page := sampleOcrPage("OFD双层文字层检索测试")
	ofdPages := ocrPagesToOfd([]ocrPage{page})
	data, err := buildOFD(ofdPages)
	if err != nil {
		t.Fatal(err)
	}
	ofdPath := filepath.Join(dir, "双层.ofd")
	os.WriteFile(ofdPath, data, 0600)

	// Single-layer OFD has no text layer: reported, not indexed.
	single := ocrPagesToOfd([]ocrPage{sampleOcrPage()})
	singleData, _ := buildOFD(single)
	singlePath := filepath.Join(dir, "单层.ofd")
	os.WriteFile(singlePath, singleData, 0600)

	ix, _ := NewFulltextIndex(t.TempDir())
	res, err := ix.IndexDir(dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	if res.Indexed != 1 || res.Failed != 1 {
		t.Fatalf("index dir=%+v", res)
	}
	if got := ix.Search("文字层检索", 10); got.Total != 1 || got.Hits[0].Page != 1 {
		t.Fatalf("ofd search=%+v", got)
	}
	// Changed file re-indexes; deleted file prunes on directory scan.
	page2 := sampleOcrPage("更新后的内容关键词")
	data2, _ := buildOFD(ocrPagesToOfd([]ocrPage{page2}))
	os.WriteFile(ofdPath, data2, 0600)
	later := time.Now().Add(time.Hour)
	os.Chtimes(ofdPath, later, later)
	res, _ = ix.IndexDir(dir, nil)
	if res.Indexed != 1 {
		t.Fatalf("changed reindex=%+v", res)
	}
	if got := ix.Search("更新后", 10); got.Total != 1 {
		t.Fatalf("updated search=%+v", got)
	}
	if got := ix.Search("文字层检索", 10); got.Total != 0 {
		t.Fatalf("stale text still searchable=%+v", got)
	}
	os.Remove(ofdPath)
	res, _ = ix.IndexDir(dir, nil)
	if res.Removed != 1 {
		t.Fatalf("prune on scan=%+v", res)
	}
	if got := ix.Search("更新后", 10); got.Total != 0 {
		t.Fatalf("deleted doc still searchable=%+v", got)
	}
	// Filename fallback.
	pdf := writeDoubleLayerPDF(t, dir, "全宗号J001目录.pdf",
		sampleOcrPage("正文内容"))
	ix.IndexFiles([]string{pdf}, nil)
	got := ix.Search("J001", 10)
	if got.Total != 1 || got.Hits[0].Page != 0 {
		t.Fatalf("filename search=%+v", got)
	}
}
