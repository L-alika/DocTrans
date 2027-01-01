//go:build !windows

package core

import "os"

// The temporary file is always in the destination directory. If hard
// links aren't supported, fail rather than falling back to a racy rename.
func publishNew(src, dst string) error { return os.Link(src, dst) }
