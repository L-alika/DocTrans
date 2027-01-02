package core

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/image/bmp"
	"golang.org/x/image/tiff"
)

// ImageOptions controls one batch of the image processing center.
// Format is "keep", "jpeg", "png" or "tiff". Scale is a percentage
// (10-100, shrink only) and is ignored when MaxWidth/MaxHeight are set.
// DPI 0 keeps the encoder default; density is recorded for JPEG/PNG.
type ImageOptions struct {
	Format     string
	Quality    int
	Scale      int
	MaxWidth   int
	MaxHeight  int
	DPI        int
	Gray, Trim bool
	Enhance    bool
}

func (o ImageOptions) valid() error {
	switch o.Format {
	case "keep", "jpeg", "png", "tiff":
	default:
		return errors.New("输出格式无效")
	}
	if o.Quality < 0 || o.Quality > 100 {
		return errors.New("压缩质量需在 1-100 之间")
	}
	if o.Scale != 0 && (o.Scale < 10 || o.Scale > 100) {
		return errors.New("缩放比例需在 10%-100% 之间")
	}
	if o.MaxWidth < 0 || o.MaxHeight < 0 || o.MaxWidth > 16384 || o.MaxHeight > 16384 {
		return errors.New("最大宽高无效")
	}
	if o.DPI != 0 && (o.DPI < 72 || o.DPI > 600) {
		return errors.New("DPI 需在 72-600 之间")
	}
	return nil
}

func decodeImage(data []byte) (image.Image, string, error) {
	switch {
	case bytes.HasPrefix(data, []byte{0xff, 0xd8}):
		img, err := jpeg.Decode(bytes.NewReader(data))
		if err != nil {
			return nil, "", err
		}
		return applyOrientation(img, jpegOrientation(data)), "jpeg", nil
	case bytes.HasPrefix(data, []byte("\x89PNG\r\n\x1a\n")):
		img, err := png.Decode(bytes.NewReader(data))
		return img, "png", err
	case bytes.HasPrefix(data, []byte("BM")):
		img, err := bmp.Decode(bytes.NewReader(data))
		return img, "bmp", err
	case bytes.HasPrefix(data, []byte("II*\x00")), bytes.HasPrefix(data, []byte("MM\x00*")):
		bo, frames, err := tiffPageOffsets(data)
		if err != nil {
			return nil, "", err
		}
		if len(frames) != 1 {
			return nil, "", errors.New("多页 TIFF 不能按单张图片读取，原文件已保留")
		}
		orientation, err := tiffOrientation(data, bo, frames[0])
		if err != nil {
			return nil, "", err
		}
		img, err := tiff.Decode(bytes.NewReader(data))
		if err != nil {
			return nil, "", err
		}
		return applyOrientation(img, orientation), "tiff", nil
	}
	return nil, "", errors.New("不支持的图片格式（支持 JPG、PNG、BMP、TIFF）")
}

// jpegOrientation reads the EXIF orientation tag (1-8), or 1 when absent.
func jpegOrientation(data []byte) int {
	for i := 2; i < len(data) && data[i] == 0xff; {
		// JPEG permits padding a marker with additional 0xff bytes.
		for i < len(data) && data[i] == 0xff {
			i++
		}
		if i == len(data) {
			break
		}
		marker := data[i]
		i++
		if marker == 0xda || marker == 0xd9 {
			break
		}
		if marker == 0x01 || (0xd0 <= marker && marker <= 0xd7) {
			continue
		}
		if len(data)-i < 2 {
			break
		}
		size := int(binary.BigEndian.Uint16(data[i:]))
		if size < 2 || size > len(data)-i {
			break
		}
		seg := data[i+2 : i+size]
		if marker == 0xe1 && bytes.HasPrefix(seg, []byte("Exif\x00\x00")) {
			return exifOrientation(seg[6:])
		}
		i += size
	}
	return 1
}

func exifOrientation(tiffData []byte) int {
	if len(tiffData) < 8 {
		return 1
	}
	var bo binary.ByteOrder = binary.LittleEndian
	if bytes.HasPrefix(tiffData, []byte("MM\x00*")) {
		bo = binary.BigEndian
	} else if !bytes.HasPrefix(tiffData, []byte("II*\x00")) {
		return 1
	}
	ifd := int(bo.Uint32(tiffData[4:]))
	if ifd < 8 || ifd > len(tiffData)-2 {
		return 1
	}
	count := int(bo.Uint16(tiffData[ifd:]))
	for n := 0; n < count; n++ {
		entry := ifd + 2 + n*12
		if entry+12 > len(tiffData) {
			break
		}
		if bo.Uint16(tiffData[entry:]) == 0x0112 && bo.Uint16(tiffData[entry+2:]) == 3 && bo.Uint32(tiffData[entry+4:]) == 1 {
			if v := int(bo.Uint16(tiffData[entry+8:])); v >= 1 && v <= 8 {
				return v
			}
		}
	}
	return 1
}

func toNRGBA(src image.Image) *image.NRGBA {
	b := src.Bounds()
	dst := image.NewNRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	draw.Draw(dst, dst.Bounds(), src, b.Min, draw.Src)
	return dst
}

// JPEG has no alpha channel. Composite the private working image onto
// white paper before resizing or OCR, so hidden RGB cannot darken the page.
func onWhite(img *image.NRGBA) *image.NRGBA {
	for y := 0; y < img.Bounds().Dy(); y++ {
		row := img.Pix[y*img.Stride:][:img.Bounds().Dx()*4]
		for i := 0; i < len(row); i += 4 {
			a := int(row[i+3])
			if a == 255 {
				continue
			}
			for k := i; k < i+3; k++ {
				row[k] = uint8((int(row[k])*a + 255*(255-a) + 127) / 255)
			}
			row[i+3] = 255
		}
	}
	return img
}

// applyOrientation normalizes EXIF/TIFF orientation so later steps and the
// re-encoded output are upright without relying on viewer support.
func applyOrientation(src image.Image, orientation int) image.Image {
	if orientation <= 1 {
		return src
	}
	in := toNRGBA(src)
	w, h := in.Bounds().Dx(), in.Bounds().Dy()
	swap := orientation >= 5
	ow, oh := w, h
	if swap {
		ow, oh = h, w
	}
	out := image.NewNRGBA(image.Rect(0, 0, ow, oh))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			var dx, dy int
			switch orientation {
			case 2:
				dx, dy = w-1-x, y
			case 3:
				dx, dy = w-1-x, h-1-y
			case 4:
				dx, dy = x, h-1-y
			case 5:
				dx, dy = y, x
			case 6:
				dx, dy = h-1-y, x
			case 7:
				dx, dy = h-1-y, w-1-x
			case 8:
				dx, dy = y, w-1-x
			}
			out.SetNRGBA(dx, dy, in.NRGBAAt(x, y))
		}
	}
	return out
}

// trimWhite removes near-white borders, keeping a small margin.
// An all-white image is returned unchanged.
func trimWhite(in *image.NRGBA) *image.NRGBA {
	w, h := in.Bounds().Dx(), in.Bounds().Dy()
	minX, minY, maxX, maxY := w, h, -1, -1
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			c := in.NRGBAAt(x, y)
			if c.A > 16 && (c.R < 245 || c.G < 245 || c.B < 245) {
				if x < minX {
					minX = x
				}
				if y < minY {
					minY = y
				}
				if x > maxX {
					maxX = x
				}
				if y > maxY {
					maxY = y
				}
			}
		}
	}
	if maxX < 0 || (minX == 0 && minY == 0 && maxX == w-1 && maxY == h-1) {
		return in
	}
	const margin = 8
	minX = max(0, minX-margin)
	minY = max(0, minY-margin)
	maxX = min(w-1, maxX+margin)
	maxY = min(h-1, maxY+margin)
	out := image.NewNRGBA(image.Rect(0, 0, maxX-minX+1, maxY-minY+1))
	draw.Draw(out, out.Bounds(), in, image.Pt(minX, minY), draw.Src)
	return out
}

// enhance stretches contrast per channel using 1%/99% percentiles,
// which lifts faded scans without blowing out paper white.
func enhance(in *image.NRGBA) *image.NRGBA {
	var hist [3][256]int
	total := 0
	for i := 0; i+3 < len(in.Pix); i += 4 {
		if in.Pix[i+3] <= 16 {
			continue
		}
		for ch := 0; ch < 3; ch++ {
			hist[ch][in.Pix[i+ch]]++
		}
		total++
	}
	if total == 0 {
		return in
	}
	var lo, hi [3]int
	for ch := 0; ch < 3; ch++ {
		seen := 0
		lo[ch], hi[ch] = 0, 255
		for v := 0; v < 256; v++ {
			seen += hist[ch][v]
			if seen >= total/100 {
				lo[ch] = v
				break
			}
		}
		seen = 0
		for v := 255; v >= 0; v-- {
			seen += hist[ch][v]
			if seen >= total/100 {
				hi[ch] = v
				break
			}
		}
		if hi[ch]-lo[ch] < 32 {
			lo[ch], hi[ch] = 0, 255
		}
	}
	out := image.NewNRGBA(in.Bounds())
	copy(out.Pix, in.Pix)
	for i := 0; i+3 < len(out.Pix); i += 4 {
		for ch := 0; ch < 3; ch++ {
			v := (int(out.Pix[i+ch]) - lo[ch]) * 255 / (hi[ch] - lo[ch])
			out.Pix[i+ch] = uint8(min(255, max(0, v)))
		}
	}
	return out
}

func grayscale(in *image.NRGBA) *image.NRGBA {
	out := image.NewNRGBA(in.Bounds())
	for y := 0; y < in.Bounds().Dy(); y++ {
		for x := 0; x < in.Bounds().Dx(); x++ {
			c := in.NRGBAAt(x, y)
			g := uint8((299*int(c.R) + 587*int(c.G) + 114*int(c.B) + 500) / 1000)
			out.SetNRGBA(x, y, color.NRGBA{g, g, g, c.A})
		}
	}
	return out
}

// resize shrinks with bilinear sampling. It never enlarges.
func resize(in *image.NRGBA, opts ImageOptions) *image.NRGBA {
	w, h := in.Bounds().Dx(), in.Bounds().Dy()
	nw, nh := w, h
	if opts.MaxWidth > 0 || opts.MaxHeight > 0 {
		scale := 1.0
		if opts.MaxWidth > 0 && w > opts.MaxWidth {
			scale = min(scale, float64(opts.MaxWidth)/float64(w))
		}
		if opts.MaxHeight > 0 && h > opts.MaxHeight {
			scale = min(scale, float64(opts.MaxHeight)/float64(h))
		}
		nw = max(1, int(float64(w)*scale+0.5))
		nh = max(1, int(float64(h)*scale+0.5))
	} else if opts.Scale > 0 && opts.Scale < 100 {
		nw = max(1, w*opts.Scale/100)
		nh = max(1, h*opts.Scale/100)
	}
	if nw == w && nh == h {
		return in
	}
	out := image.NewNRGBA(image.Rect(0, 0, nw, nh))
	for y := 0; y < nh; y++ {
		sy := (float64(y)+0.5)*float64(h)/float64(nh) - 0.5
		y0 := max(0, int(sy))
		y1 := min(h-1, y0+1)
		fy := min(1, max(0, sy-float64(y0)))
		for x := 0; x < nw; x++ {
			sx := (float64(x)+0.5)*float64(w)/float64(nw) - 0.5
			x0 := max(0, int(sx))
			x1 := min(w-1, x0+1)
			fx := min(1, max(0, sx-float64(x0)))
			var c color.NRGBA
			px := [4]color.NRGBA{in.NRGBAAt(x0, y0), in.NRGBAAt(x1, y0), in.NRGBAAt(x0, y1), in.NRGBAAt(x1, y1)}
			weights := [4]float64{(1 - fx) * (1 - fy), fx * (1 - fy), (1 - fx) * fy, fx * fy}
			channels := [4]*uint8{&c.R, &c.G, &c.B, &c.A}
			for ch := 0; ch < 4; ch++ {
				sum := 0.0
				values := [4]uint8{px[0].R, px[1].R, px[2].R, px[3].R}
				if ch == 1 {
					values = [4]uint8{px[0].G, px[1].G, px[2].G, px[3].G}
				} else if ch == 2 {
					values = [4]uint8{px[0].B, px[1].B, px[2].B, px[3].B}
				} else if ch == 3 {
					values = [4]uint8{px[0].A, px[1].A, px[2].A, px[3].A}
				}
				for i := 0; i < 4; i++ {
					sum += float64(values[i]) * weights[i]
				}
				*channels[ch] = uint8(min(255, max(0, int(sum+0.5))))
			}
			out.SetNRGBA(x, y, c)
		}
	}
	return out
}

func encodeImage(img image.Image, format string, opts ImageOptions) ([]byte, string, error) {
	var buf bytes.Buffer
	quality := opts.Quality
	if quality == 0 {
		quality = 92
	}
	var err error
	switch format {
	case "jpeg":
		err = jpeg.Encode(&buf, img, &jpeg.Options{Quality: quality})
	case "png":
		err = png.Encode(&buf, img)
	case "tiff":
		err = tiff.Encode(&buf, img, &tiff.Options{Compression: tiff.Deflate})
	default:
		err = errors.New("输出格式无效")
	}
	if err != nil {
		return nil, "", err
	}
	data := buf.Bytes()
	if opts.DPI > 0 && (format == "jpeg" || format == "png") {
		data, err = setDensity(data, format, opts.DPI)
		if err != nil {
			return nil, "", err
		}
	}
	ext := format
	if format == "jpeg" {
		ext = "jpg"
	}
	return data, ext, nil
}

func processOne(file File, opts ImageOptions) ([]byte, string, error) {
	info, err := os.Lstat(file.Path)
	if err != nil || !info.Mode().IsRegular() || info.Size() != file.Size {
		return nil, "", errors.New("文件已变动或无法读取，请重新扫描")
	}
	data, err := os.ReadFile(file.Path)
	if err != nil {
		return nil, "", err
	}
	_, frames, err := tiffPageOffsets(data)
	if err != nil {
		return nil, "", err
	}
	if len(frames) > 1 {
		unchanged := (opts.Format == "keep" || opts.Format == "tiff") && !opts.Trim && !opts.Enhance && !opts.Gray && opts.MaxWidth == 0 && opts.MaxHeight == 0 && (opts.Scale == 0 || opts.Scale == 100) && opts.DPI == 0
		if !unchanged {
			return nil, "", fmt.Errorf("这是 %d 页 TIFF，此操作无法输出完整多页文件；请选择保留原格式且不做图像调整，或先拆分副本", len(frames))
		}
		if _, err := visitFrames(data, func(image.Image) error { return nil }); err != nil {
			return nil, "", err
		}
		return data, "tiff", nil
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err == nil && (cfg.Width <= 0 || cfg.Height <= 0 || int64(cfg.Width)*int64(cfg.Height) > 80000000) {
		return nil, "", errors.New("单张图片超过 8000 万像素或尺寸无效")
	}
	img, kind, err := decodeImage(data)
	if err != nil {
		return nil, "", err
	}
	b := img.Bounds()
	if b.Dx() <= 0 || b.Dy() <= 0 || int64(b.Dx())*int64(b.Dy()) > 80000000 {
		return nil, "", errors.New("单张图片超过 8000 万像素或尺寸无效")
	}
	work := toNRGBA(img)
	if opts.Trim {
		work = trimWhite(work)
	}
	if opts.Enhance {
		work = enhance(work)
	}
	if opts.Gray {
		work = grayscale(work)
	}
	format := opts.Format
	if format == "keep" {
		format = kind
		if format == "bmp" {
			format = "png"
		}
	}
	if format == "jpeg" {
		onWhite(work)
	}
	return encodeImage(resize(work, opts), format, opts)
}

// ProcessImages runs one batch into a fresh folder under parent.
// Originals are never modified; one bad file does not stop the batch.
// Cancelling removes the whole result folder, like image export.
func ProcessImages(files []File, opts ImageOptions, parent string, step func(string), cancelled func() bool) (Result, error) {
	if len(files) == 0 {
		return Result{}, errors.New("请添加图片")
	}
	if err := opts.valid(); err != nil {
		return Result{}, err
	}
	dir, err := os.MkdirTemp(parent, "DocTrans-")
	if err != nil {
		return Result{}, err
	}
	keep := false
	defer func() {
		if !keep {
			os.RemoveAll(dir)
		}
	}()
	used := map[string]bool{}
	var failures []string
	var result Result
	for i, file := range files {
		if cancelled != nil && cancelled() {
			return Result{}, errors.New("已取消，未保留本批次结果")
		}
		step(fmt.Sprintf("处理图片 %d / %d：%s", i+1, len(files), filepath.Base(file.Path)))
		data, ext, err := processOne(file, opts)
		if err != nil {
			result.Failed++
			if len(failures) < 5 {
				failures = append(failures, fmt.Sprintf("%s（%s）", filepath.Base(file.Path), err))
			}
			continue
		}
		base := strings.TrimSuffix(filepath.Base(file.Path), filepath.Ext(file.Path))
		if base == "" {
			base = "image"
		}
		name := base + "." + ext
		for n := 2; used[strings.ToLower(name)]; n++ {
			name = fmt.Sprintf("%s-%d.%s", base, n, ext)
		}
		used[strings.ToLower(name)] = true
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, data, 0600); err != nil {
			result.Failed++
			if len(failures) < 5 {
				failures = append(failures, fmt.Sprintf("%s（%s）", filepath.Base(file.Path), err))
			}
			continue
		}
		result.Done++
		result.Pages += productPageCount(data)
		result.Bytes += int64(len(data))
	}
	if result.Done == 0 {
		return Result{}, fmt.Errorf("没有图片处理成功：%s", strings.Join(failures, "；"))
	}
	result.Dir = dir

	result.Message = fmt.Sprintf("成功 %d 个文件，共 %d 页", result.Done, result.Pages)
	if result.Failed > 0 {
		result.Message += fmt.Sprintf("，失败 %d 张：%s", result.Failed, strings.Join(failures, "；"))
	}
	keep = true
	return result, nil
}
