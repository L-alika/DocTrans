//go:build !windows

package core

import (
	"errors"
	"os"
)

func openWatchFile(path string) (*os.File, string, error) {
	info, e := os.Lstat(path)
	if e != nil {
		return nil, "", e
	}
	if !info.Mode().IsRegular() {
		return nil, "", errors.New("不是普通文件")
	}
	f, e := os.Open(path)
	if e != nil {
		return nil, "", e
	}
	opened, e := f.Stat()
	if e != nil || !os.SameFile(info, opened) {
		f.Close()
		return nil, "", errors.New("源文件已变化")
	}
	return f, "copy-only", nil
}
