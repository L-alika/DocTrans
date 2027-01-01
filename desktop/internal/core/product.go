package core

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// stageProduct never exposes a partial product under its final name.
func stageProduct(dir string, r io.Reader) (string, error) {
	f, e := os.CreateTemp(dir, ".doctrans-product-*")
	if e != nil {
		return "", e
	}
	name := f.Name()
	if _, e = io.Copy(f, r); e == nil {
		e = f.Sync()
	}
	closeErr := f.Close()
	if e == nil {
		e = closeErr
	}
	if e != nil {
		_ = os.Remove(name)
		return "", e
	}
	return name, nil
}

func publishAvailable(tmp, preferred string) (string, error) {
	ext := filepath.Ext(preferred)
	base := strings.TrimSuffix(preferred, ext)
	for n := 1; n <= 10000; n++ {
		dst := preferred
		if n > 1 {
			dst = fmt.Sprintf("%s-%d%s", base, n, ext)
		}
		if e := publishNew(tmp, dst); e == nil {
			return dst, nil
		} else if !errors.Is(e, os.ErrExist) {
			return "", e
		}
	}
	return "", errors.New("同名文件过多，请选择其他输出目录")
}

// Metadata files that intentionally replace an earlier *owned* version
// use their own persistence methods. Products are never overwritten.
func writeFileAtomic(path string, data []byte) error {
	tmp, e := stageProduct(filepath.Dir(path), bytes.NewReader(data))
	if e != nil {
		return e
	}
	defer os.Remove(tmp)
	return publishNew(tmp, path)
}
