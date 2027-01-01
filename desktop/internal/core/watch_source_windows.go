//go:build windows

package core

import (
	"errors"
	"fmt"
	"golang.org/x/sys/windows"
	"os"
)

// Read only. Never open an original for writing, deletion or renaming.
// A held source handle defers archiving while another program is editing.
func openWatchFile(path string) (*os.File, string, error) {
	name, e := windows.UTF16PtrFromString(path)
	if e != nil {
		return nil, "", e
	}
	h, e := windows.CreateFile(name, windows.GENERIC_READ, windows.FILE_SHARE_READ, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_OPEN_REPARSE_POINT|windows.FILE_FLAG_SEQUENTIAL_SCAN, 0)
	if e != nil {
		return nil, "", e
	}
	var info windows.ByHandleFileInformation
	if e = windows.GetFileInformationByHandle(h, &info); e != nil {
		windows.CloseHandle(h)
		return nil, "", e
	}
	if info.FileAttributes&(windows.FILE_ATTRIBUTE_REPARSE_POINT|windows.FILE_ATTRIBUTE_DIRECTORY) != 0 {
		windows.CloseHandle(h)
		return nil, "", errors.New("不是普通文件")
	}
	id := fmt.Sprintf("%08x:%08x%08x", info.VolumeSerialNumber, info.FileIndexHigh, info.FileIndexLow)
	return os.NewFile(uintptr(h), path), id, nil
}
