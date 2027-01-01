//go:build !windows

package datadir

import (
	"errors"
	"golang.org/x/sys/unix"
	"os"
	"syscall"
)

func localPath(p string) bool                   { return true }
func samePath(a, b string) bool                 { return a == b }
func isReparse(_ string, info os.FileInfo) bool { return info.Mode()&os.ModeSymlink != 0 }
func openGuarded(path string, create, write bool) (*os.File, error) {
	flags := os.O_RDONLY | unix.O_NOFOLLOW | unix.O_NONBLOCK
	if write {
		flags = os.O_RDWR | unix.O_NOFOLLOW | unix.O_NONBLOCK
	}
	if create {
		flags |= os.O_CREATE
	}
	f, e := os.OpenFile(path, flags, 0600)
	if e != nil {
		if errors.Is(e, syscall.ELOOP) {
			return nil, errUnsafe
		}
		return nil, errAccess
	}
	actual, e := f.Stat()
	now, e2 := os.Lstat(path)
	if e != nil || e2 != nil || !actual.Mode().IsRegular() || !os.SameFile(actual, now) || isReparse(path, now) {
		f.Close()
		return nil, errUnsafe
	}
	st, ok := actual.Sys().(*syscall.Stat_t)
	if !ok || st.Nlink != 1 {
		f.Close()
		return nil, errUnsafe
	}
	return f, nil
}
func lockExclusive(f *os.File) error {
	e := unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB)
	if errors.Is(e, unix.EWOULDBLOCK) || errors.Is(e, unix.EAGAIN) {
		return errBusy
	}
	if e != nil {
		return errAccess
	}
	return nil
}
