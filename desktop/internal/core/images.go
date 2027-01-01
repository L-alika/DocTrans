package core

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"image"
	"os"
	"path/filepath"
	"sync"
)

// Images owns one export. Only files created by this batch are removed on cancellation.
type Images struct {
	mu          sync.Mutex
	dir, format string
	dpi, total  int
	paths       []string
}

func (q *Queue) StartImages(id int, version, format string, dpi, total int, parent string) (*Images, error) {
	if (format != "png" && format != "jpeg") || (dpi != 96 && dpi != 150 && dpi != 300) || total < 1 {
		return nil, errors.New("图片参数无效")
	}
	data, v, e := q.document(id)
	if e != nil {
		return nil, e
	}
	if v != version {
		return nil, errors.New("原件已变更，请重新预览")
	}
	// A raster image is a visible derivative, not an authenticated PDF.
	// Keep the existing signed visual-copy policy but never export
	// encrypted or unverified page streams.
	ctx, e := checkPDFImageSource(data)
	if e != nil {
		return nil, e
	}
	if total > ctx.PageCount {
		return nil, errors.New("导出页数超过原件页数")
	}
	dir, e := os.MkdirTemp(parent, "DocTrans-")
	if e != nil {
		return nil, e
	}
	return &Images{dir: dir, format: format, dpi: dpi, total: total}, nil
}

// Canvas encoders default to 96 DPI. Record the requested density without re-encoding pixels.
func setDensity(data []byte, format string, dpi int) ([]byte, error) {
	be := binary.BigEndian
	bad := errors.New("图片数据无效")
	if format == "jpeg" {
		if len(data) < 20 || !bytes.HasPrefix(data, []byte{255, 216}) || !bytes.HasSuffix(data, []byte{255, 217}) {
			return nil, bad
		}
		if !bytes.HasPrefix(data[2:], []byte("\xff\xe0\x00\x10JFIF\x00")) {
			data = append([]byte("\xff\xd8\xff\xe0\x00\x10JFIF\x00\x01\x01\x01\x00\x00\x00\x00\x00\x00"), data[2:]...)
		}
		data[13] = 1
		be.PutUint16(data[14:], uint16(dpi))
		be.PutUint16(data[16:], uint16(dpi))
		return data, nil
	}
	if len(data) < 45 || !bytes.HasPrefix(data, []byte("\x89PNG\r\n\x1a\n")) || !bytes.HasSuffix(data, []byte("IEND\xaeB\x60\x82")) {
		return nil, bad
	}
	chunk := make([]byte, 21)
	be.PutUint32(chunk, 9)
	copy(chunk[4:], "pHYs")
	ppm := uint32(float64(dpi)/0.0254 + 0.5)
	be.PutUint32(chunk[8:], ppm)
	be.PutUint32(chunk[12:], ppm)
	chunk[16] = 1
	be.PutUint32(chunk[17:], crc32.ChecksumIEEE(chunk[4:17]))
	for i := 8; i+12 <= len(data); {
		n := int(be.Uint32(data[i:]))
		if n > len(data)-i-12 {
			return nil, bad
		}
		switch string(data[i+4 : i+8]) {
		case "pHYs":
			if n != 9 {
				return nil, bad
			}
			copy(data[i:], chunk)
			return data, nil
		case "IDAT":
			data = append(data, chunk...)
			copy(data[i+len(chunk):], data[i:])
			copy(data[i:], chunk)
			return data, nil
		}
		i += 12 + n
	}
	return nil, bad
}

func (b *Images) Write(seq int, data []byte) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.dir == "" || seq != len(b.paths)+1 || seq > b.total {
		return errors.New("图片导出顺序无效")
	}
	cfg, kind, e := image.DecodeConfig(bytes.NewReader(data))
	if e != nil || kind != b.format || cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > 16384 || cfg.Height > 16384 || cfg.Width*cfg.Height > 24000000 {
		return errors.New("图片格式或尺寸无效")
	}
	data, e = setDensity(data, kind, b.dpi)
	if e != nil {
		return e
	}
	ext := kind
	if kind == "jpeg" {
		ext = "jpg"
	}
	path := filepath.Join(b.dir, fmt.Sprintf("page-%06d.%s", seq, ext))
	f, e := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if e != nil {
		return e
	}
	_, e = f.Write(data)
	closeErr := f.Close()
	if e != nil || closeErr != nil {
		os.Remove(path)
	}
	if e != nil {
		return e
	}
	if closeErr != nil {
		return closeErr
	}
	b.paths = append(b.paths, path)
	return nil
}
func (b *Images) Finish(commit bool) (string, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	dir := b.dir
	b.dir = ""
	if dir == "" {
		return "", errors.New("任务已结束")
	}
	if commit && len(b.paths) == b.total {
		return dir, nil
	}
	for _, path := range b.paths {
		os.Remove(path)
	}
	if e := os.Remove(dir); e != nil {
		return "", fmt.Errorf("请检查未清理的目录 %s：%w", dir, e)
	}
	if commit {
		return "", errors.New("导出未完成")
	}
	return "", nil
}
