package core

import (
	"bytes"
	"fmt"
	"image"
	_ "image/jpeg"
	_ "image/png"

	_ "golang.org/x/image/bmp"
	_ "golang.org/x/image/tiff"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

type File struct {
	snapshotPath string // immutable watch input (not accepted from or exposed to the UI)
	Path         string
	Kind         string
	Size         int64
	Detail       string
}
type entry struct {
	size, stamp int64
	detail      string
}
type Scanner struct {
	mu      sync.Mutex
	cache   map[string]entry
	DataDir string
}

var kinds = map[string]string{
	".pdf": "PDF", ".ofd": "OFD",
	".doc": "Office", ".docx": "Office", ".xls": "Office", ".xlsx": "Office", ".ppt": "Office", ".pptx": "Office",
	".odt": "Office", ".ods": "Office", ".odp": "Office", ".rtf": "Office",
	".jpg": "图片", ".jpeg": "图片", ".png": "图片", ".tif": "图片", ".tiff": "图片", ".bmp": "图片", ".webp": "图片",
}

func inspect(path, ext string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	switch ext {
	case ".jpg", ".jpeg", ".png", ".bmp", ".tif", ".tiff":
		c, _, err := image.DecodeConfig(io.LimitReader(f, 2<<20))
		if err != nil {
			return "图像头待检查", nil
		}
		return fmt.Sprintf("%d × %d", c.Width, c.Height), nil
	case ".pdf":
		var buf [1024]byte
		n, _ := f.Read(buf[:])
		if !bytes.Contains(buf[:n], []byte("%PDF-")) {
			return "PDF 文件头待检查", nil
		}
	}
	return strings.ToUpper(ext[1:]), nil
}
func (s *Scanner) Clear() { s.mu.Lock(); s.cache = nil; s.mu.Unlock() }
func (s *Scanner) read(path string, info fs.FileInfo) (File, bool, error) {
	ext := strings.ToLower(filepath.Ext(path))
	item := File{Path: path, Kind: kinds[ext], Size: info.Size()}
	stamp := info.ModTime().UnixNano()
	s.mu.Lock()
	old, ok := s.cache[path]
	s.mu.Unlock()
	if ok && old.size == item.Size && old.stamp == stamp {
		item.Detail = old.detail
		return item, true, nil
	}
	detail, err := inspect(path, ext)
	if err != nil {
		return item, false, err
	}
	item.Detail = detail
	s.mu.Lock()
	if s.cache == nil || len(s.cache) >= 8192 {
		s.cache = make(map[string]entry)
	}
	s.cache[path] = entry{item.Size, stamp, detail}
	s.mu.Unlock()
	return item, false, nil
}

// WalkDir does not follow symbolic links. Check cancellation between entries.
func (s *Scanner) Scan(j *Job, roots []string) {
	seen := map[string]bool{}
	for _, root := range roots {
		err := filepath.WalkDir(filepath.Clean(root), func(path string, d fs.DirEntry, walkErr error) error {
			if !j.ready() {
				return fs.SkipAll
			}
			if walkErr != nil {
				j.skip(path, true)
				return nil
			}
			if d.IsDir() {
				if strings.EqualFold(path, s.DataDir) {
					return fs.SkipDir
				}
				return nil
			}
			key := strings.ToLower(path)
			if !d.Type().IsRegular() || seen[key] || kinds[strings.ToLower(filepath.Ext(path))] == "" {
				j.skip(path, false)
				return nil
			}
			info, err := d.Info()
			if err != nil || info.Size() == 0 {
				j.skip(path, err != nil)
				return nil
			}
			seen[key] = true
			f, hit, err := s.read(path, info)
			if err != nil {
				j.skip(path, true)
				return nil
			}
			j.mu.Lock()
			j.files = append(j.files, f)
			j.state.Count++
			j.state.Bytes += f.Size
			j.state.ByKind[f.Kind]++
			if hit {
				j.state.Hits++
			}
			j.mu.Unlock()
			return nil
		})
		if err != nil {
			j.skip(root, true)
		}
		if !j.ready() {
			return
		}
	}
}
