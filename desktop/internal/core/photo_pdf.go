package core

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"io"
	"math"
	"os"

	"github.com/pdfcpu/pdfcpu/pkg/api"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/types"
)

// photoPDF builds one private PDF before publishing any part of the batch.
// Validate and embed the same bytes, opening just one source at a time.
type photoPDF struct {
	ctx   *model.Context
	root  *types.IndirectRef
	pages types.Dict
}

func newPhotoPDF() (*photoPDF, error) {
	conf := model.NewDefaultConfiguration()
	conf.Cmd, conf.Offline = model.IMPORTIMAGES, true
	ctx, e := pdfcpu.CreateContextWithXRefTable(conf, pdfcpu.DefaultImportConfig().PageDim)
	if e != nil {
		return nil, e
	}
	root, e := ctx.Pages()
	if e != nil {
		return nil, e
	}
	pages, e := ctx.DereferenceDict(*root)
	if e != nil {
		return nil, e
	}
	return &photoPDF{ctx: ctx, root: root, pages: pages}, nil
}

// PDF image coordinates start at the bottom left. Use the page matrix for
// both rotations and reflections, leaving the original JPEG samples in the
// DCT stream. In particular, a mirrored image cannot be fixed with /Rotate.
func photoPlacement(w, h, orientation int) (pw, ph int, m [6]int) {
	switch orientation {
	case 2:
		return w, h, [6]int{-w, 0, 0, h, w, 0}
	case 3:
		return w, h, [6]int{-w, 0, 0, -h, w, h}
	case 4:
		return w, h, [6]int{w, 0, 0, -h, 0, h}
	case 5:
		return h, w, [6]int{0, -w, -h, 0, h, w}
	case 6:
		return h, w, [6]int{0, -w, h, 0, 0, w}
	case 7:
		return h, w, [6]int{0, w, h, 0, 0, 0}
	case 8:
		return h, w, [6]int{0, w, -h, 0, h, 0}
	default:
		return w, h, [6]int{w, 0, 0, h, 0, 0}
	}
}

func (b *photoPDF) add(file File) error {
	changed := errors.New("图片已变化或未能完整读取，请重新扫描")
	h, _, e := openWatchFile(file.Path)
	if e != nil {
		return e
	}
	defer h.Close()
	st, e := h.Stat()
	if e != nil {
		return e
	}
	if !st.Mode().IsRegular() || st.Size() != file.Size || file.Size < 1 || file.Size == math.MaxInt64 {
		return changed
	}

	// A decoder may read ahead while inspecting the header. Replay those
	// exact bytes, then continue on the same handle, rather than reopening
	// a possibly replaced original between preflight and conversion.
	r := &io.LimitedReader{R: h, N: file.Size + 1}
	var prefix bytes.Buffer
	cfg, kind, e := image.DecodeConfig(io.TeeReader(r, &prefix))
	if e != nil || (kind != "jpeg" && kind != "png") {
		return errors.New("无效的 PNG 或 JPEG")
	}
	if cfg.Width <= 0 || cfg.Height <= 0 || int64(cfg.Width) > 80000000/int64(cfg.Height) {
		return errors.New("单张图片超过 8000 万像素或尺寸无效")
	}
	ref, w, height, e := model.CreateImageResource(b.ctx.XRefTable, io.MultiReader(&prefix, r), false, false)
	if e != nil {
		return fmt.Errorf("图片内容无法完整读取：%w", e)
	}
	end, e := h.Stat()
	if e != nil {
		return e
	}
	named, e := os.Lstat(file.Path)
	if e != nil || r.N != 1 || !named.Mode().IsRegular() || !os.SameFile(st, named) || end.Size() != file.Size || !end.ModTime().Equal(st.ModTime()) || w != cfg.Width || height != cfg.Height {
		return changed
	}
	orientation := 1
	if kind == "jpeg" {
		// pdfcpu intentionally embeds JPEG without decoding it. A valid
		// header is not evidence that the scans are complete. Decode the
		// exact captured stream, then keep it verbatim (no second encoding).
		sd, _, e := b.ctx.DereferenceStreamDict(*ref)
		if e != nil {
			return e
		}
		if sd == nil {
			return errors.New("无法核验 JPEG 图像内容")
		}
		if _, e = jpeg.Decode(bytes.NewReader(sd.Raw)); e != nil {
			return fmt.Errorf("JPEG 图像不完整或不能解码：%w", e)
		}
		orientation = jpegOrientation(sd.Raw)
	}
	pw, ph, m := photoPlacement(w, height, orientation)
	page := types.Dict{
		"Type": types.Name("Page"), "Parent": *b.root, "MediaBox": types.NewIntegerArray(0, 0, pw, ph),
		"Resources": types.Dict{"XObject": types.Dict{"Im0": *ref}},
	}
	cmd := fmt.Sprintf("q %d %d %d %d %d %d cm /Im0 Do Q", m[0], m[1], m[2], m[3], m[4], m[5])
	if e = b.ctx.AppendContent(page, []byte(cmd)); e != nil {
		return e
	}
	pageRef, e := b.ctx.IndRefForNewObject(page)
	if e != nil {
		return e
	}
	if e = b.ctx.SetValid(*pageRef); e != nil {
		return e
	}
	if e = model.AppendPageTree(pageRef, 1, b.pages); e != nil {
		return e
	}
	b.ctx.PageCount++
	return nil
}

func (b *photoPDF) write(out string) error {
	f, e := os.OpenFile(out, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if e != nil {
		return e
	}
	writeErr := api.WriteContext(b.ctx, f)
	closeErr := f.Close()
	if writeErr != nil {
		return writeErr
	}
	return closeErr
}
