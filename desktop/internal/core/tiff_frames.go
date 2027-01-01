package core

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"io"

	"golang.org/x/image/tiff"
)

// Classic TIFF links independent page directories; x/image/tiff.Decode
// by itself decodes only the first directory. Invalid and layered TIFF
// files are never silently reduced to a preview.
func tiffPageOffsets(data []byte) (binary.ByteOrder, []uint32, error) {
	if len(data) < 4 {
		return nil, nil, nil
	}
	var bo binary.ByteOrder
	switch string(data[:4]) {
	case "II*\x00":
		bo = binary.LittleEndian
	case "MM\x00*":
		bo = binary.BigEndian
	case "II+\x00", "MM\x00+":
		return nil, nil, errors.New("暂不支持 BigTIFF，原文件已保留")
	default:
		return nil, nil, nil
	}
	bad := errors.New("TIFF 页目录不完整或循环，未生成输出")
	if len(data) < 8 {
		return nil, nil, bad
	}
	off := bo.Uint32(data[4:8])
	seen := map[uint32]bool{}
	var res []uint32
	for off != 0 {
		i := int64(off)
		if off < 8 || i+2 > int64(len(data)) || seen[off] || len(res) >= 10000 {
			return nil, nil, bad
		}
		seen[off] = true
		count := int64(bo.Uint16(data[i:]))
		end := i + 2 + 12*count
		if count == 0 || end+4 > int64(len(data)) {
			return nil, nil, bad
		}
		for j := i + 2; j < end; j += 12 {
			if bo.Uint16(data[j:]) == 330 {
				return nil, nil, errors.New("TIFF 含子图层，当前无法保证完整保留，未转换")
			}
		}
		res = append(res, off)
		off = bo.Uint32(data[end : end+4])
	}
	if len(res) == 0 {
		return nil, nil, bad
	}
	return bo, res, nil
}

// The caller passes an IFD already bounds-checked by tiffPageOffsets.
// Orientation is an inline SHORT local to each page, even within one scan.
func tiffOrientation(data []byte, bo binary.ByteOrder, offset uint32) (int, error) {
	ifd := data[offset:]
	orientation := 0
	for i := 0; i < int(bo.Uint16(ifd)); i++ {
		entry := ifd[2+i*12:]
		if bo.Uint16(entry) != 274 {
			continue
		}
		value := int(bo.Uint16(entry[8:]))
		if orientation != 0 || bo.Uint16(entry[2:]) != 3 || bo.Uint32(entry[4:]) != 1 || value < 1 || value > 8 {
			return 0, errors.New("TIFF 方向标记无效或重复，无法确认页面朝向，未转换")
		}
		orientation = value
	}
	if orientation == 0 {
		return 1, nil
	}
	return orientation, nil
}

type frameData struct {
	data []byte
	head [4]byte
}

func (f frameData) ReadAt(p []byte, off int64) (int, error) {
	n, e := bytes.NewReader(f.data).ReadAt(p, off)
	for j := max(off, int64(4)); j < min(off+int64(n), int64(8)); j++ {
		p[j-off] = f.head[j-4]
	}
	return n, e
}

func visitFrames(data []byte, fn func(image.Image) error) (int, error) {
	bo, offsets, e := tiffPageOffsets(data)
	if e != nil {
		return 0, e
	}
	if len(offsets) == 0 {
		img, _, e := decodeImage(data)
		if e != nil {
			return 0, e
		}
		return 1, fn(img)
	}
	var total int64
	for i, offset := range offsets {
		orientation, e := tiffOrientation(data, bo, offset)
		if e != nil {
			return 0, fmt.Errorf("第 %d 页：%w", i+1, e)
		}
		f := frameData{data: data}
		bo.PutUint32(f.head[:], offset)
		reader := func() *io.SectionReader { return io.NewSectionReader(f, 0, int64(len(data))) }
		cfg, e := tiff.DecodeConfig(reader())
		if e != nil {
			return 0, fmt.Errorf("TIFF 第 %d 页无法解析：%w", i+1, e)
		}
		w, h := int64(cfg.Width), int64(cfg.Height)
		if w <= 0 || h <= 0 || w > 80000000/h {
			return 0, fmt.Errorf("TIFF 第 %d 页尺寸过大", i+1)
		}
		total += w * h
		if total > 320000000 {
			return 0, errors.New("TIFF 总像素超过单次安全上限，请拆分副本后再处理")
		}
		img, e := tiff.Decode(reader())
		if e != nil {
			return 0, fmt.Errorf("TIFF 第 %d 页无法解码：%w", i+1, e)
		}
		if e = fn(applyOrientation(img, orientation)); e != nil {
			return 0, e
		}
	}
	return len(offsets), nil
}

func productPageCount(data []byte) int {
	_, p, e := tiffPageOffsets(data)
	if e == nil && len(p) > 0 {
		return len(p)
	}
	return 1
}
