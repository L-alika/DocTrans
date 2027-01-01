package fixedwebview

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestResolve(t *testing.T) {
	for _, tc := range []struct {
		name     string
		required bool
		omit     string
		arm      bool
		want     string
	}{
		{"dev without directory", false, "dir", false, "system"},
		{"release without directory", true, "dir", false, "error"},
		{"dev partial never silently falls back", false, "resources.pak", false, "error"},
		{"release missing DLL", true, "msedge.dll", false, "error"},
		{"release missing locales", true, "locales/zh-CN.pak", false, "error"},
		{"release wrong architecture", true, "", true, "error"},
		{"complete private layout", true, "", false, "private"},
		{"developer with complete private runtime", false, "", false, "private"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app := filepath.Join(t.TempDir(), "文档 工具")
			dir := filepath.Join(app, "webview2")
			if tc.omit != "dir" {
				if err := os.MkdirAll(filepath.Join(dir, "locales"), 0700); err != nil {
					t.Fatal(err)
				}
				header := make([]byte, 80)
				copy(header, "MZ")
				binary.LittleEndian.PutUint32(header[60:], 64)
				copy(header[64:], "PE\x00\x00")
				binary.LittleEndian.PutUint16(header[68:], 0x8664)
				if tc.arm {
					binary.LittleEndian.PutUint16(header[68:], 0xaa64)
				}
				for _, n := range []string{"msedgewebview2.exe", "msedge.dll", "icudtl.dat", "resources.pak", "locales/zh-CN.pak"} {
					if n == tc.omit {
						continue
					}
					data := []byte("synthetic fixture")
					if n == "msedgewebview2.exe" || n == "msedge.dll" {
						data = header
					}
					if e := os.WriteFile(filepath.Join(dir, filepath.FromSlash(n)), data, 0600); e != nil {
						t.Fatal(e)
					}
				}
			}
			got, err := Resolve(filepath.Join(app, "DocTrans.exe"), tc.required)
			switch tc.want {
			case "system":
				if err != nil || got != "" {
					t.Fatalf("%q, %v", got, err)
				}
			case "private":
				if err != nil || got != dir {
					t.Fatalf("%q, %v", got, err)
				}
			case "error":
				if err == nil || got != "" || !strings.Contains(err.Error(), dir) {
					t.Fatalf("%q, %v", got, err)
				}
			}
		})
	}
}

func TestReleaseOverridesAndIndirectEntries(t *testing.T) {
	app := t.TempDir()
	exe := filepath.Join(app, "DocTrans.exe")
	for _, key := range []string{"WEBVIEW2_BROWSER_EXECUTABLE_FOLDER", "WEBVIEW2_USER_DATA_FOLDER", "WEBVIEW2_ADDITIONAL_BROWSER_ARGUMENTS"} {
		t.Run(key, func(t *testing.T) {
			t.Setenv(key, "synthetic")
			if got, err := Resolve(exe, true); got != "" || err == nil || !strings.Contains(err.Error(), key) {
				t.Fatalf("override not blocked: %q %v", got, err)
			}
		})
	}
	dir := filepath.Join(app, "webview2")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(app, filepath.Join(dir, "extra")); err != nil {
		t.Skip(err)
	}
	if _, err := Resolve(exe, false); err == nil || !strings.Contains(err.Error(), "链接") {
		t.Fatalf("unexpected link result: %v", err)
	}
}

func TestRejectPointer(t *testing.T) {
	p := filepath.Join(t.TempDir(), "resources.pak")
	if err := os.WriteFile(p, []byte("version https://git-lfs.github.com/spec/v1"), 0600); err != nil {
		t.Fatal(err)
	}
	if regular(p) == nil {
		t.Fatal("accepted a Git LFS pointer")
	}
}
