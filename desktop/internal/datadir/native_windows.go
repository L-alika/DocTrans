package datadir

import (
	"errors"
	"golang.org/x/sys/windows"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

var shortAlias = regexp.MustCompile(`(?i)^[^./\\]{1,6}~[0-9]+(\.[^.]{1,3})?$`)

func localPath(p string) bool {
	volume := filepath.VolumeName(p)
	if len(volume) != 2 || volume[1] != ':' {
		return false
	}
	root, e := windows.UTF16PtrFromString(volume + "\\")
	if e != nil {
		return false
	}
	// DRIVE_REMOVABLE=2, DRIVE_FIXED=3. No network shares/mapped drives,
	// optical media, unknown roots or transient RAM volumes.
	kind := windows.GetDriveType(root)
	if kind != 2 && kind != 3 {
		return false
	}
	for _, part := range strings.Split(filepath.ToSlash(p[len(volume):]), "/") {
		if part == "" {
			continue
		}
		if strings.HasSuffix(part, ".") || strings.HasSuffix(part, " ") || strings.ContainsAny(part, "<>:\"|?*") || shortAlias.MatchString(part) {
			return false
		}
	}
	return true
}
func samePath(a, b string) bool { return strings.EqualFold(a, b) }
func isReparse(path string, info os.FileInfo) bool {
	if info.Mode()&os.ModeSymlink != 0 {
		return true
	}
	p, e := windows.UTF16PtrFromString(path)
	if e != nil {
		return true
	}
	attrs, e := windows.GetFileAttributes(p)
	return e != nil || attrs&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0
}
func openGuarded(path string, create, write bool) (*os.File, error) {
	p, e := windows.UTF16PtrFromString(path)
	if e != nil {
		return nil, errPath
	}
	access := uint32(windows.GENERIC_READ)
	if write {
		access |= windows.GENERIC_WRITE
	}
	disposition := uint32(windows.OPEN_EXISTING)
	if create {
		disposition = windows.OPEN_ALWAYS
	}
	// No DELETE sharing: a newly held lock cannot be renamed or replaced
	// by another cooperating Windows process while active. OPEN_REPARSE_POINT
	// keeps us from following a junction/symlink at the final component.
	h, e := windows.CreateFile(p, access, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil, disposition, windows.FILE_ATTRIBUTE_NORMAL|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if e != nil {
		return nil, errAccess
	}
	f := os.NewFile(uintptr(h), path)
	var record windows.ByHandleFileInformation
	kind, e := windows.GetFileType(h)
	e2 := windows.GetFileInformationByHandle(h, &record)
	actual, e3 := f.Stat()
	now, e4 := os.Lstat(path)
	if e != nil || e2 != nil || e3 != nil || e4 != nil || kind != windows.FILE_TYPE_DISK || record.FileAttributes&(windows.FILE_ATTRIBUTE_REPARSE_POINT|windows.FILE_ATTRIBUTE_DIRECTORY) != 0 || record.NumberOfLinks != 1 || !actual.Mode().IsRegular() || !os.SameFile(actual, now) {
		f.Close()
		return nil, errUnsafe
	}
	return f, nil
}
func lockExclusive(f *os.File) error {
	var ov windows.Overlapped
	e := windows.LockFileEx(windows.Handle(f.Fd()), windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY, 0, 1, 0, &ov)
	if errors.Is(e, windows.ERROR_LOCK_VIOLATION) {
		return errBusy
	}
	if e != nil {
		return errAccess
	}
	return nil
}
