package core

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/pdfcpu/pdfcpu/pkg/api"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/types"
)

type Edit struct {
	Page int
	Turn int
}

func (q *Queue) document(id int) ([]byte, string, error) {
	items, err := q.Inputs(id)
	if err != nil || len(items) != 1 || !strings.EqualFold(filepath.Ext(items[0].Path), ".pdf") {
		return nil, "", errors.New("请单独选择一份 PDF")
	}
	file := items[0]
	const limit = 128 << 20
	if file.Size > limit {
		return nil, "", errors.New("页面管理暂支持 128 MB 以内的 PDF")
	}
	info, err := os.Lstat(file.Path)
	if err != nil || !info.Mode().IsRegular() || info.Size() != file.Size {
		return nil, "", errors.New("文件已变动，请重新扫描")
	}
	f, err := os.Open(file.Path)
	if err != nil {
		return nil, "", err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil || int64(len(data)) != file.Size {
		return nil, "", errors.New("无法完整读取 PDF")
	}
	return data, fmt.Sprintf("%x", sha256.Sum256(data)), nil
}

// Preview serves only a completed single-file scan through the embedded asset server.
func (q *Queue) Preview(w http.ResponseWriter, r *http.Request) {
	id, e := strconv.Atoi(strings.TrimPrefix(r.URL.Path, "/preview/"))
	if e != nil || !strings.HasPrefix(r.URL.Path, "/preview/") || r.Method != "GET" {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	data, version, e := q.document(id)
	if e != nil {
		http.Error(w, e.Error(), 400)
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("X-Document", version)
	w.Write(data)
}

func (q *Queue) Export(id int, version string, edits []Edit, parent string) (res Result, err error) {
	defer func() {
		if recover() != nil {
			res = Result{}
			err = errors.New("无法解析 PDF，请检查文档")
		}
	}()
	data, key, e := q.document(id)
	if e != nil {
		return Result{}, e
	}
	if version != key {
		return Result{}, errors.New("文件内容已变动，请重新预览")
	}
	conf := model.NewDefaultConfiguration()
	conf.Cmd = model.COLLECT
	ctx, e := readPDFForDerivation(bytes.NewReader(data), int64(len(data)), conf, pdfRewrite)
	if e != nil {
		return Result{}, e
	}
	// Same collection preparation as ReadValidateAndOptimize, but only
	// after protection and strict page-stream checks have succeeded.
	if conf.Optimize {
		if e = api.OptimizeContext(ctx); e != nil {
			return Result{}, e
		}
	}
	if e = pdfcpu.CacheFormFonts(ctx); e != nil {
		return Result{}, e
	}
	if len(edits) == 0 || len(edits) > ctx.PageCount {
		return Result{}, errors.New("请选择有效页面")
	}
	seen := map[int]bool{}
	order := make([]int, len(edits))
	turns := map[int]types.IntSet{}
	for i, p := range edits {
		if p.Page < 1 || p.Page > ctx.PageCount || seen[p.Page] || p.Turn < 0 || p.Turn > 270 || p.Turn%90 != 0 {
			return Result{}, errors.New("页码或旋转角度无效")
		}
		seen[p.Page] = true
		order[i] = p.Page
		if p.Turn != 0 {
			if turns[p.Turn] == nil {
				turns[p.Turn] = types.IntSet{}
			}
			turns[p.Turn][p.Page] = true
		}
	}
	for degree, pages := range turns {
		if e = pdfcpu.RotatePages(ctx, pages, degree); e != nil {
			return Result{}, e
		}
	}
	dst, e := pdfcpu.ExtractPages(ctx, order, false)
	if e != nil {
		return Result{}, e
	}
	dir, e := os.MkdirTemp(parent, "DocTrans-")
	if e != nil {
		return Result{}, e
	}
	// Only remove our new directory if it is still empty. Another program may
	// have put its own result there; a failed export must never erase it.
	defer func() {
		if res.Dir == "" {
			_ = os.Remove(dir)
		}
	}()
	size, e := publishPageProduct(dir, len(order), func(w io.Writer) error {
		return api.Write(dst, w, conf)
	})
	if e != nil {
		return Result{}, e
	}
	return Result{Dir: dir, Bytes: size, Pages: len(order)}, nil
}

// Write and validate a private same-directory file before its final name is
// visible. publishNew is the project-wide no-replace operation on each OS.
func publishPageProduct(dir string, expected int, write func(io.Writer) error) (int64, error) {
	f, err := os.CreateTemp(dir, ".doctrans-pages-*")
	if err != nil {
		return 0, err
	}
	tmp := f.Name()
	defer os.Remove(tmp)
	defer f.Close()
	if err = write(f); err != nil {
		return 0, err
	}
	if err = f.Sync(); err != nil {
		return 0, err
	}
	if err = f.Close(); err != nil {
		return 0, err
	}
	verified, err := checkPDFFile(tmp)
	if err != nil {
		return 0, fmt.Errorf("导出文件无法完整核验：%w", err)
	}
	if verified.PageCount != expected {
		return 0, errors.New("导出页数校验失败")
	}
	info, err := os.Stat(tmp)
	if err != nil {
		return 0, err
	}
	if err = publishNew(tmp, filepath.Join(dir, "pages.pdf")); err != nil {
		return 0, fmt.Errorf("未能保存 pages.pdf，未覆盖已有文件：%w", err)
	}
	return info.Size(), nil
}
