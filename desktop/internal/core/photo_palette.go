package core

import (
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"

	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/types"
)

// pdfcpu's paletted path expands to premultiplied RGBA and applies the
// opacity again as a soft mask. At 50% green that yields 191 instead of
// 255 on white. Opaque and binary-transparency palettes do not have this
// problem. Keep their normal path, and all ordinary JPEG/PNG encoding.
func photoImageResource(ctx *model.Context, cfg image.Config, src io.Reader) (*types.IndirectRef, int, int, error) {
	palette, ok := cfg.ColorModel.(color.Palette)
	if ok {
		for _, c := range palette {
			_, _, _, a := c.RGBA()
			if a > 0 && a < 0xffff {
				return indexedPhotoResource(ctx, src)
			}
		}
	}
	return model.CreateImageResource(ctx.XRefTable, src, false, false)
}

func indexedPhotoResource(ctx *model.Context, src io.Reader) (*types.IndirectRef, int, int, error) {
	decoded, e := png.Decode(src)
	if e != nil {
		return nil, 0, 0, e
	}
	// Match ordinary photo intake: retain the existing policy for bytes
	// after a complete image; still ensure the entire checked file was read.
	if _, e = io.Copy(io.Discard, src); e != nil {
		return nil, 0, 0, e
	}
	im, ok := decoded.(*image.Paletted)
	if !ok || len(im.Palette) == 0 || len(im.Palette) > 256 {
		return nil, 0, 0, errors.New("无法核实 PNG 调色板")
	}
	w, h := im.Bounds().Dx(), im.Bounds().Dy()
	// png.Decode returns one tightly packed 8-bit lookup index per pixel,
	// including for 1-, 2-, or 4-bit indexed sources.
	if w < 1 || h < 1 || w > 80000000/h || im.Stride != w || len(im.Pix) != w*h {
		return nil, 0, 0, errors.New("PNG 索引图像尺寸无效")
	}
	lookup := make([]byte, 3*len(im.Palette))
	var alpha [256]uint8
	for i, v := range im.Palette {
		c := color.NRGBAModel.Convert(v).(color.NRGBA)
		lookup[3*i], lookup[3*i+1], lookup[3*i+2], alpha[i] = c.R, c.G, c.B, c.A
	}
	mask := make([]byte, len(im.Pix))
	for i, index := range im.Pix {
		if int(index) >= len(im.Palette) {
			return nil, 0, 0, errors.New("PNG 调色板索引无效")
		}
		mask[i] = alpha[index]
	}
	imageStream := func(samples []byte, space types.Object) (*types.StreamDict, error) {
		s, e := ctx.NewStreamDictForBuf(samples)
		if e != nil {
			return nil, e
		}
		s.InsertName("Type", "XObject")
		s.InsertName("Subtype", "Image")
		s.InsertInt("Width", w)
		s.InsertInt("Height", h)
		s.InsertInt("BitsPerComponent", 8)
		s.Dict["ColorSpace"] = space
		if e = s.Encode(); e != nil {
			return nil, e
		}
		s.Content = nil // only encoded streams live in the document
		return s, nil
	}
	soft, e := imageStream(mask, types.Name(model.DeviceGrayCS))
	if e != nil {
		return nil, 0, 0, e
	}
	softRef, e := ctx.IndRefForNewObject(*soft)
	if e != nil {
		return nil, 0, 0, e
	}
	// A standard Indexed color space stores the original straight colors
	// just once. The separate gray mask supplies alpha exactly once.
	space := types.Array{types.Name("Indexed"), types.Name(model.DeviceRGBCS), types.Integer(len(im.Palette) - 1), types.HexLiteral(hex.EncodeToString(lookup))}
	sd, e := imageStream(im.Pix, space)
	if e != nil {
		return nil, 0, 0, e
	}
	sd.Dict["SMask"] = *softRef
	ref, e := ctx.IndRefForNewObject(*sd)
	if e != nil {
		return nil, 0, 0, fmt.Errorf("嵌入 PNG 调色板：%w", e)
	}
	return ref, w, h, nil
}
