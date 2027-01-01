// Package fixedwebview resolves the application's private x64 Windows runtime.
// Wails still performs the native WebView2 loader/version check for this folder.
package fixedwebview

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

func regular(path string) error {
	s, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !s.Mode().IsRegular() || s.Size() == 0 {
		return fmt.Errorf("%s：不是非空的普通文件", filepath.Base(path))
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	var head [64]byte
	n, err := f.Read(head[:])
	if err != nil || bytes.Contains(head[:n], []byte("git-lfs")) {
		return errors.New("资源未完整解包")
	}
	return nil
}

func win64(path string) bool {
	f, e := os.Open(path)
	if e != nil {
		return false
	}
	defer f.Close()
	var h [64]byte
	if _, e = io.ReadFull(f, h[:]); e != nil || string(h[:2]) != "MZ" {
		return false
	}
	var pe [6]byte
	_, e = f.ReadAt(pe[:], int64(binary.LittleEndian.Uint32(h[60:])))
	return e == nil && string(pe[:4]) == "PE\x00\x00" && binary.LittleEndian.Uint16(pe[4:]) == 0x8664
}

// Resolve returns "" (system runtime) only for developer builds with no
// private directory. A partial local runtime is never silently ignored.
func Resolve(exe string, required bool) (string, error) {
	if !filepath.IsAbs(exe) {
		return "", errors.New("无法确定程序的绝对路径")
	}
	dir := filepath.Join(filepath.Dir(exe), "webview2")
	failure := func(detail string) (string, error) {
		return "", fmt.Errorf("无法使用随程序提供的离线界面组件：%s。\n位置：%s\n请用完整的档通安装包修复；不需要另装浏览器。", detail, dir)
	}
	if required {
		for _, key := range []string{"WEBVIEW2_BROWSER_EXECUTABLE_FOLDER", "WEBVIEW2_USER_DATA_FOLDER", "WEBVIEW2_ADDITIONAL_BROWSER_ARGUMENTS"} {
			if os.Getenv(key) != "" {
				return failure("外部设置 " + key + " 会改变离线界面配置，请联系管理员")
			}
		}
		if err := checkPlatform(exe); err != nil {
			return failure(err.Error())
		}
	}
	st, err := os.Lstat(dir)
	if errors.Is(err, os.ErrNotExist) && !required {
		return "", nil
	}
	if err != nil || !st.IsDir() {
		return failure("未找到 webview2 文件夹")
	}
	// Catch nested links too, even if another locale is valid.
	if err := filepath.WalkDir(dir, func(name string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !entry.IsDir() && !entry.Type().IsRegular() {
			return errors.New("不支持链接或特殊文件")
		}
		return nil
	}); err != nil {
		return failure("组件目录含链接、特殊文件或无法读取的项目")
	}
	for _, name := range []string{"msedgewebview2.exe", "msedge.dll", "icudtl.dat", "resources.pak"} {
		p := filepath.Join(dir, name)
		if e := regular(p); e != nil {
			return failure("缺少或无法读取 " + name)
		}
		if (name == "msedgewebview2.exe" || name == "msedge.dll") && !win64(p) {
			return failure(name + " 不是有效的 Windows x64 组件")
		}
	}
	locales := filepath.Join(dir, "locales")
	ls, e := os.Lstat(locales)
	if e == nil && ls.IsDir() {
		items, e := os.ReadDir(locales)
		if e == nil {
			for _, item := range items {
				if strings.EqualFold(filepath.Ext(item.Name()), ".pak") && regular(filepath.Join(locales, item.Name())) == nil {
					return dir, nil
				}
			}
		}
	}
	return failure("缺少 locales 语言资源")
}
