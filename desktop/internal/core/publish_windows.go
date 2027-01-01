//go:build windows

package core

import "golang.org/x/sys/windows"

// MoveFileEx without REPLACE_EXISTING publishes a completed, same-volume
// temporary file atomically even on Windows volumes without hard links.
func publishNew(src, dst string) error {
	a, err := windows.UTF16PtrFromString(src)
	if err != nil {
		return err
	}
	b, err := windows.UTF16PtrFromString(dst)
	if err != nil {
		return err
	}
	return windows.MoveFileEx(a, b, windows.MOVEFILE_WRITE_THROUGH)
}
