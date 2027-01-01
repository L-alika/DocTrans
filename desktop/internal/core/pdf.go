package core

import (
	"errors"
	"fmt"
	"image"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/pdfcpu/pdfcpu/pkg/api"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/types"
)

func init() { api.DisableConfigDir() }

type Result struct {
	Dir, Message string
	Pages        int
	Bytes        int64
	Done, Failed int
	Products     []BatchProduct `json:",omitempty"`
	NoGain       bool           `json:",omitempty"`
}

func checkImage(path string) error {
	f, e := os.Open(path)
	if e != nil {
		return e
	}
	defer f.Close()
	c, format, e := image.DecodeConfig(f)
	if e != nil || (format != "png" && format != "jpeg") {
		return errors.New("无效的 PNG 或 JPEG")
	}
	if c.Width <= 0 || c.Height <= 0 || int64(c.Width)*int64(c.Height) > 80000000 {
		return errors.New("单张图片超过 8000 万像素或尺寸无效")
	}
	return nil
}

// Rewriting a PDF changes its signed byte ranges. Inspect parsed objects
// rather than searching streams for strings that can occur in visible text.
// SigFlags is optional, and certification signatures may use catalog Perms.
func checkPDFRewrite(ctx *model.Context) error {
	if ctx.Encrypt != nil || ctx.E != nil {
		return pdfEncrypted
	}
	protected := errors.New("PDF 含签名、签名域或仅允许追加修改。为避免破坏签名，已停止并保留原件")
	if ctx.SignatureExist || ctx.AppendOnly {
		return protected
	}
	if obj, ok := ctx.RootDict.Find("Perms"); ok {
		perms, err := ctx.DereferenceDict(obj)
		if err != nil {
			return err
		}
		for _, key := range []string{"DocMDP", "UR", "UR3"} {
			if _, present := perms.Find(key); present {
				return protected
			}
		}
	}
	for _, entry := range ctx.Table {
		if entry == nil || entry.Free {
			continue
		}
		d, ok := entry.Object.(types.Dict)
		if !ok {
			continue
		}
		if _, ok := d.Find("ByteRange"); ok {
			if _, ok := d.Find("Contents"); ok {
				return protected
			}
		}
		for _, key := range []string{"FT", "Type"} {
			obj, ok := d.Find(key)
			if !ok {
				continue
			}
			value, err := ctx.Dereference(obj)
			if err != nil {
				return err
			}
			if name, ok := value.(types.Name); ok && (name == "Sig" || name == "DocTimeStamp") {
				return protected
			}
		}
	}
	return nil
}

// pdfcpu's file APIs reopen inputs after preflight. Give them exactly the
// bytes we inspected, even if another program replaces the original. Keep
// the basename for split filenames and merge bookmarks, isolating duplicates.
func checkedPDFCopy(path string, file File) (int, error) {
	src, _, err := openWatchFile(file.Path)
	if err != nil {
		return 0, err
	}
	defer src.Close()
	dst, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return 0, err
	}
	// Only clean up a path we created. On success the caller owns the copy.
	keep := false
	defer func() {
		if !keep {
			os.Remove(path)
		}
	}()
	n, err := io.Copy(dst, io.LimitReader(src, file.Size+1))
	closeErr := dst.Close()
	if err != nil {
		return 0, err
	}
	if closeErr != nil {
		return 0, closeErr
	}
	if n != file.Size {
		return 0, errors.New("文件已变动，请重新扫描")
	}
	ctx, err := checkPDFFile(path)
	if err != nil {
		return 0, err
	}
	keep = true
	return ctx.PageCount, nil
}

// Convert uses a private output directory. Never pass a source path as the destination.
func Convert(files []File, op, parent string, step func(string)) (result Result, err error) {
	defer func() {
		if recover() != nil {
			result = Result{}
			err = errors.New("解析文档失败，请检查文件是否损坏")
		}
	}()
	switch op {
	case "images":
		if len(files) == 0 {
			return Result{}, errors.New("请添加图片")
		}
	case "merge":
		if len(files) < 2 {
			return Result{}, errors.New("请选择至少两个 PDF")
		}
	case "split", "optimize":
		if len(files) != 1 {
			return Result{}, errors.New("请选择一个 PDF")
		}
	default:
		return Result{}, errors.New("未知操作")
	}
	paths := make([]string, len(files))
	expected := 0
	for i, f := range files {
		step(fmt.Sprintf("检查文件 %d / %d", i+1, len(files)))
		paths[i] = f.Path
		info, e := os.Lstat(f.Path)
		if e != nil || !info.Mode().IsRegular() || info.Size() != f.Size {
			return Result{}, fmt.Errorf("%s 已变动或无法读取，请重新扫描", filepath.Base(f.Path))
		}
		ext := strings.ToLower(filepath.Ext(f.Path))
		if op == "images" {
			if ext != ".png" && ext != ".jpg" && ext != ".jpeg" {
				return Result{}, errors.New("图片转 PDF 仅支持 JPG、PNG，请单独添加图片")
			}
			if e := checkImage(f.Path); e != nil {
				return Result{}, fmt.Errorf("%s：%w", filepath.Base(f.Path), e)
			}
			expected++
		} else {
			if ext != ".pdf" {
				return Result{}, errors.New("此操作仅支持 PDF，请单独添加 PDF")
			}
			tmp, e := os.MkdirTemp("", "DocTrans-pdf-")
			if e != nil {
				return Result{}, e
			}
			defer os.Remove(tmp)
			path := filepath.Join(tmp, filepath.Base(f.Path))
			n, e := checkedPDFCopy(path, f)
			if e != nil {
				return Result{}, fmt.Errorf("%s：%w", filepath.Base(f.Path), e)
			}
			defer os.Remove(path)
			paths[i] = path
			expected += n
		}
	}
	dir, e := os.MkdirTemp(parent, "DocTrans-")
	if e != nil {
		return Result{}, e
	}
	keep := false
	defer func() {
		if !keep {
			os.RemoveAll(dir)
		}
	}()
	out := filepath.Join(dir, op+".pdf")
	step("正在生成 PDF…")
	switch op {
	case "images":
		imp := pdfcpu.DefaultImportConfig()
		e = api.ImportImagesFile(paths, out, imp, nil)
	case "merge":
		e = api.MergeCreateFile(paths, out, false, nil)
	case "split":
		e = api.SplitFile(paths[0], dir, 1, nil)
	case "optimize":
		e = api.OptimizeFile(paths[0], out, nil)
	}
	if e != nil {
		return Result{}, e
	}
	entries, e := os.ReadDir(dir)
	if e != nil {
		return Result{}, e
	}
	if len(entries) == 0 || (op == "split" && len(entries) != expected) {
		return Result{}, errors.New("输出文件数不符")
	}
	for i, item := range entries {
		step(fmt.Sprintf("校验结果 %d / %d", i+1, len(entries)))
		path := filepath.Join(dir, item.Name())
		product, e := verifiedBatchPDFProduct(path)
		if e != nil {
			return Result{}, fmt.Errorf("输出 PDF 无法完整核验，已停止：%w", e)
		}
		if product.Pages < 1 || (op == "split" && product.Pages != 1) {
			return Result{}, errors.New("输出文件无法通过页数校验")
		}
		result.Pages += product.Pages
		result.Bytes += product.Bytes
		result.Products = append(result.Products, product)
	}
	if result.Pages != expected {
		return Result{}, errors.New("输出页数与输入不符")
	}
	if op == "optimize" {
		if result.Bytes >= files[0].Size {
			return Result{Message: "优化后文件没有变小，已保留原件，不生成副本", NoGain: true}, nil
		}
		result.Message = fmt.Sprintf("已节省 %.1f%%", 100*float64(files[0].Size-result.Bytes)/float64(files[0].Size))
	}
	result.Dir = dir
	keep = true
	return result, nil
}
