package core

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"unicode/utf8"
)

const reviewInputLimit = 128 << 20
const reviewPageLimit = 1000
const reviewOutputLimit = 16 << 20

// Page text is extracted read-only from the selected bytes, never from the
// persistent search index. A failed or incomplete page is not a blank one.
type TextReviewPage struct {
	Version, Format       string
	Page, Pages           int
	Status, Message, Text string // text | blank | no-text | unreadable
	SignaturePresent      bool   // presence only, not a signature validity check.
}
type TextReviewResult struct {
	Dir, FileName                             string
	Pages, TextPages, BlankPages, NoTextPages int
	Cancelled                                 bool
}

type textReviewSource interface {
	pages() int
	signed() bool
	page(int) (TextReviewPage, error)
	close()
}

func reviewSnapshot(file File) ([]byte, string, error) {
	if !indexableExt(file.Path) || file.Size <= 0 || file.Size > reviewInputLimit {
		return nil, "", errors.New("请选择一份 128 MB 以内的 PDF 或 OFD")
	}
	f, _, err := openWatchFile(file.Path)
	if err != nil {
		return nil, "", errors.New("文件无法读取或正在编辑，请重新选择")
	}
	defer f.Close()
	before, err := f.Stat()
	if err != nil || !before.Mode().IsRegular() || before.Size() != file.Size {
		return nil, "", errors.New("文件大小或状态发生变化，请重新扫描")
	}
	data, err := io.ReadAll(io.LimitReader(f, file.Size+1))
	if err != nil {
		return nil, "", errors.New("文件未完整读取")
	}
	after, e := f.Stat()
	current, ce := os.Lstat(file.Path)
	if e != nil || ce != nil || !current.Mode().IsRegular() || !os.SameFile(before, current) || current.Size() != before.Size() || after.Size() != before.Size() || int64(len(data)) != before.Size() || !before.ModTime().Equal(after.ModTime()) || !before.ModTime().Equal(current.ModTime()) {
		return nil, "", errors.New("读取时文件已经变化，请重新选择")
	}
	h := sha256.New()
	h.Write([]byte("DocTrans-text-review-v1\x00"))
	p := sha256.Sum256([]byte(file.Path))
	d := sha256.Sum256(data)
	h.Write(p[:])
	h.Write(d[:])
	return data, fmt.Sprintf("%x", h.Sum(nil)), nil
}
func prepareReview(files []File, expected string) (textReviewSource, string, string, error) {
	if len(files) != 1 {
		return nil, "", "", errors.New("请单独选择一份 PDF 或 OFD")
	}
	data, version, e := reviewSnapshot(files[0])
	if e != nil {
		return nil, "", "", e
	}
	if expected != "" && expected != version {
		return nil, "", "", errors.New("文字预览后源文件已变化，请关闭后重新选择")
	}
	var d textReviewSource
	kind := strings.ToUpper(strings.TrimPrefix(filepath.Ext(files[0].Path), "."))
	switch kind {
	case "PDF":
		d, e = openTextReviewPDF(data)
	case "OFD":
		d, e = openTextReviewOFD(data)
	default:
		e = errors.New("仅支持 PDF 或 OFD")
	}
	if e != nil {
		return nil, "", "", e
	}
	if d.pages() < 1 || d.pages() > reviewPageLimit {
		d.close()
		return nil, "", "", fmt.Errorf("文字层查看暂支持 1 至 %d 页的文档", reviewPageLimit)
	}
	return d, version, kind, nil
}
func reviewPage(d textReviewSource, page int, version, kind string) (TextReviewPage, error) {
	if page < 1 || page > d.pages() {
		return TextReviewPage{}, errors.New("页码超出实际文档范围")
	}
	p, e := d.page(page)
	if e != nil {
		p = TextReviewPage{Status: "unreadable", Message: e.Error()}
	}
	p.Version = version
	p.Format = kind
	p.Page = page
	p.Pages = d.pages()
	p.SignaturePresent = d.signed()
	return p, nil
}

// Keep physical page boundaries independent of embedded control characters.
// Preserve printable Unicode including CJK, line breaks and tabs; make other
// control characters explicit rather than silently dropping them.
func reviewText(raw string) (string, error) {
	if !utf8.ValidString(raw) || strings.ContainsRune(raw, utf8.RuneError) {
		return "", errors.New("文字层包含无法可靠映射的字符，请人工核对原文")
	}
	raw = strings.ReplaceAll(strings.ReplaceAll(raw, "\r\n", "\n"), "\r", "\n")
	var b strings.Builder
	n := 0
	for _, r := range raw {
		n++
		if n > maxPageRunes {
			return "", errors.New("单页文字量超过安全上限；未截断导出")
		}
		if (r < 32 && r != '\n' && r != '\t') || r == 127 {
			fmt.Fprintf(&b, "\\u%04X", r)
		} else {
			b.WriteRune(r)
		}
	}
	return b.String(), nil
}

func ReviewTextPage(files []File, page int, expected string) (v TextReviewPage, err error) {
	defer func() {
		if recover() != nil {
			v = TextReviewPage{}
			err = errors.New("文档解析失败；没有修改原件")
		}
	}()
	if expected == "" && page != 1 {
		return v, errors.New("请先核对第一页")
	}
	d, version, kind, e := prepareReview(files, expected)
	if e != nil {
		return v, e
	}
	defer d.close()
	return reviewPage(d, page, version, kind)
}
func (q *Queue) ReviewTextPage(id, page int, version string) (TextReviewPage, error) {
	files, e := q.Inputs(id)
	if e != nil {
		return TextReviewPage{}, e
	}
	return ReviewTextPage(files, page, version)
}

// A cancellation accepted before publication leaves no product. Once the
// exclusive publish has happened, cancellation must not claim it was undone.
type TextReviewExportRequest struct {
	mu                   sync.Mutex
	cancelled, published bool
}

func (r *TextReviewExportRequest) Cancel() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.published {
		return false
	}
	r.cancelled = true
	return true
}
func (r *TextReviewExportRequest) stopped() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.cancelled
}
func (r *TextReviewExportRequest) publish(tmp, dest string) (bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.cancelled {
		return false, nil
	}
	if r.published {
		return false, errors.New("该导出请求已完成")
	}
	if e := publishNew(tmp, dest); e != nil {
		return false, e
	}
	r.published = true
	return true, nil
}
func ExportTextReview(files []File, version string, page int, parent string, request *TextReviewExportRequest, progress func(int, int)) (out TextReviewResult, err error) {
	defer func() {
		if recover() != nil {
			out = TextReviewResult{}
			err = errors.New("文字导出失败；未发布部分文件")
		}
	}()
	if request == nil || version == "" || page < 0 {
		return out, errors.New("请先查看文档并明确选择导出页")
	}
	cancelled := TextReviewResult{Cancelled: true}
	if request.stopped() {
		return cancelled, nil
	}
	d, key, kind, e := prepareReview(files, version)
	if e != nil {
		return out, e
	}
	defer d.close()
	first, last := 1, d.pages()
	if page > 0 {
		if page > d.pages() {
			return out, errors.New("页码超出实际文档范围")
		}
		first, last = page, page
	}
	var buffer bytes.Buffer
	fmt.Fprintf(&buffer, "DocTrans 文字层摘录（UTF-8，未经 OCR 重识别或文字校对）\n原文件类型：%s；物理页数：%d\n警告：可能含透明、隐藏或被遮盖的文字；阅读顺序、字词不保证正确。请勿直接视为脱敏内容。\n\n", kind, d.pages())
	for n := first; n <= last; n++ {
		if request.stopped() {
			return cancelled, nil
		}
		if progress != nil {
			progress(n-first+1, last-first+1)
		}
		p, e := reviewPage(d, n, key, kind)
		if e != nil {
			return TextReviewResult{}, e
		}
		if p.Status == "unreadable" {
			return TextReviewResult{}, fmt.Errorf("第 %d 页无法完整提取：%s。未生成 TXT。可单独查看其他页", n, p.Message)
		}
		if n > first {
			buffer.WriteString("\f\n")
		}
		fmt.Fprintf(&buffer, "=== 第 %d 页 / 共 %d 页（物理页序） ===\n", n, d.pages())
		switch p.Status {
		case "text":
			out.TextPages++
			buffer.WriteString(p.Text)
			buffer.WriteByte('\n')
		case "blank":
			out.BlankPages++
			buffer.WriteString("[结构空白：未发现页面内容]\n")
		case "no-text":
			out.NoTextPages++
			buffer.WriteString("[没有提取到文字层；不表示页面视觉空白]\n")
		default:
			return TextReviewResult{}, errors.New("未知页面结果，未发布")
		}
		if buffer.Len() > reviewOutputLimit {
			return TextReviewResult{}, errors.New("本次 TXT 内容超过 16 MiB；请按单页导出；未写入部分文件")
		}
	}
	if request.stopped() {
		return cancelled, nil
	}
	tmp, e := stageProduct(parent, bytes.NewReader(buffer.Bytes()))
	if e != nil {
		return TextReviewResult{}, e
	}
	defer os.Remove(tmp)
	if request.stopped() {
		return cancelled, nil
	}
	dir, e := os.MkdirTemp(parent, "DocTrans-")
	if e != nil {
		return TextReviewResult{}, e
	}
	keep := false
	defer func() {
		if !keep {
			os.Remove(dir)
		}
	}()
	name := "text-layer.txt"
	if page > 0 {
		name = fmt.Sprintf("page-%04d.txt", page)
	}
	ok, e := request.publish(tmp, filepath.Join(dir, name))
	if e != nil {
		return TextReviewResult{}, e
	}
	if !ok {
		return cancelled, nil
	}
	keep = true
	out.Dir = dir
	out.FileName = name
	out.Pages = last - first + 1
	return out, nil
}
func (q *Queue) ExportTextReview(id int, version string, page int, parent string, request *TextReviewExportRequest, progress func(int, int)) (TextReviewResult, error) {
	files, e := q.Inputs(id)
	if e != nil {
		return TextReviewResult{}, e
	}
	return ExportTextReview(files, version, page, parent, request, progress)
}
