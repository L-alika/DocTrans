package datadir

import (
	"errors"
	"io"
	"os"
	"path/filepath"
)

// Lease is held until the desktop exits. The lock file contains no identity
// or secret, is never truncated or unlinked, and a process death releases the
// OS lock. Other versions that do not take this lock are not coordinated.
type Lease struct {
	dir  string
	lock *os.File
}

func (l *Lease) Dir() string { return l.dir }
func (l *Lease) Close() error {
	if l == nil || l.lock == nil {
		return nil
	}
	e := l.lock.Close()
	l.lock = nil
	return e
}

// Open selects exactly one data directory, validates it and acquires a
// process-level nonblocking lock before any persistent application service
// opens. No fallback or copying from another directory is performed.
func Open(exe, override, installID string) (*Lease, error) {
	s, e := choose(exe, override, installID)
	if e != nil {
		return nil, e
	}
	if s.slotRoot != "" {
		if e = rejectSlotLocalData(s.slotRoot); e != nil {
			return nil, e
		}
	}
	info, e := checkedDir(s.dir)
	if e == errMissing && s.create {
		// Only the single portable child may be created automatically; its
		// executable parent was already inspected. Never create a missing
		// explicit path or an installed data directory.
		if _, e = checkedDir(filepath.Dir(s.dir)); e != nil {
			return nil, e
		}
		if e = os.Mkdir(s.dir, 0700); e != nil && !errors.Is(e, os.ErrExist) {
			return nil, errAccess
		}
		info, e = checkedDir(s.dir)
	}
	if e != nil {
		return nil, e
	}
	// A matching marker must already exist before any lock/probe write.
	if e = verifyBinding(s); e != nil {
		return nil, e
	}
	// Refuse collisions/reparse/hardlinks, never truncate an existing lock.
	if e = checkManaged(s.dir); e != nil {
		return nil, e
	}
	lockPath := filepath.Join(s.dir, lockName)
	st0, e := os.Lstat(lockPath)
	if e == nil {
		if !st0.Mode().IsRegular() || isReparse(lockPath, st0) || st0.Size() != 0 {
			return nil, errUnsafe
		}
	} else if !errors.Is(e, os.ErrNotExist) {
		return nil, errAccess
	}
	f, e := openGuarded(lockPath, true, true)
	if e != nil {
		return nil, e
	}
	lease := &Lease{dir: s.dir, lock: f}
	good := false
	defer func() {
		if !good {
			_ = lease.Close()
		}
	}()
	st, e := f.Stat()
	if e != nil {
		return nil, errAccess
	}
	if st.Size() != 0 {
		return nil, errUnsafe
	}
	if e = lockExclusive(f); e != nil {
		return nil, e
	}
	after, e := checkedDir(s.dir)
	if e != nil || !os.SameFile(info, after) {
		return nil, errUnsafe
	}
	if e = verifyBinding(s); e != nil {
		return nil, e
	}
	if e = checkManaged(s.dir); e != nil {
		return nil, e
	}
	if e = probe(s.dir); e != nil {
		return nil, e
	}
	after, e = checkedDir(s.dir)
	if e != nil || !os.SameFile(info, after) {
		return nil, errUnsafe
	}
	good = true
	return lease, nil
}

func verifyBinding(s selection) error {
	if s.installID != "" {
		return checkIdentity(s.dir, s.installID)
	}
	// This marker is reserved for an installer-managed root. A portable
	// executable accidentally pointed at it must not open it as a new or
	// unbound directory, even if it occupies the old sibling path.
	_, e := os.Lstat(filepath.Join(s.dir, IdentityName))
	if e == nil {
		return errLayout
	}
	if !errors.Is(e, os.ErrNotExist) {
		return errAccess
	}
	return nil
}

// Verify exact pre-existing marker bytes. This compares the same install
// identity as the authoritative Receipt.InstallID; it is only a binding
// witness, not a substitute for the launcher's trusted OS root/receipt check.
func checkIdentity(dir, id string) error {
	path := filepath.Join(dir, IdentityName)
	st, e := os.Lstat(path)
	if errors.Is(e, os.ErrNotExist) {
		return errIdentity
	}
	if e != nil {
		return errAccess
	}
	if !st.Mode().IsRegular() || isReparse(path, st) {
		return errUnsafe
	}
	if st.Size() != 33 {
		return errIdentity
	}
	f, e := openGuarded(path, false, false)
	if e != nil {
		return e
	}
	defer f.Close()
	b, e := io.ReadAll(io.LimitReader(f, 34))
	if e != nil {
		return errAccess
	}
	if string(b) != id+"\n" {
		return errIdentity
	}
	return nil
}

// Check application-owned top-level records and storage subdirectory roots,
// not arbitrary documents. No product records are read or modified by this
// preflight; deeper contents are still the services' responsibility.
func checkManaged(dir string) error {
	for _, name := range []string{"preferences.json", "tasks.json", "tasks-v1.json", "legacy-task-history.json", "watch.json", "fulltext-index.json", "conversion-presets.json", "conversion-presets.json.bak", "metadata-templates.json", "doc-metadata.json", "machine-id", "license.dat", "trial.json", "update.json", "license.dat.tmp", "trial.json.tmp", "update.json.tmp"} {
		path := filepath.Join(dir, name)
		info, e := os.Lstat(path)
		if errors.Is(e, os.ErrNotExist) {
			continue
		}
		if e != nil {
			return errAccess
		}
		if !info.Mode().IsRegular() || isReparse(path, info) {
			return errUnsafe
		}
		// These few paths may be written directly by the existing core. Do
		// not allow them to point to hardlinked or inaccessible files.
		write := name == "machine-id" || name == "license.dat.tmp" || name == "trial.json.tmp" || name == "update.json.tmp"
		f, e := openGuarded(path, false, write)
		if e != nil {
			return e
		}
		actual, e := f.Stat()
		closeErr := f.Close()
		if e != nil || closeErr != nil {
			return errAccess
		}
		if !os.SameFile(info, actual) {
			return errUnsafe
		}
	}
	for _, name := range []string{"webview", ".watch-inputs"} {
		path := filepath.Join(dir, name)
		_, e := os.Lstat(path)
		if errors.Is(e, os.ErrNotExist) {
			continue
		}
		if e != nil {
			return errAccess
		}
		if _, e = checkedDir(path); e != nil {
			return e
		}
	}
	return nil
}

// Test real creation, write, flush and cleanup; a writable directory flag
// alone is not sufficient (e.g. a quota exhausted or read-only volume).
// The only written byte is in a new private randomly named probe.
func probe(dir string) error {
	f, e := os.CreateTemp(dir, ".doctrans-write-check-*")
	if e != nil {
		return errAccess
	}
	opened, statErr := f.Stat()
	_, e = f.Write([]byte{1})
	if e == nil {
		e = f.Sync()
	}
	closeErr := f.Close()
	// If an external process replaced the probe, never delete its object.
	now, inspectErr := os.Lstat(f.Name())
	if statErr != nil || inspectErr != nil || !os.SameFile(opened, now) || !now.Mode().IsRegular() {
		return errAccess
	}
	removeErr := os.Remove(f.Name())
	if e != nil || closeErr != nil || removeErr != nil {
		return errAccess
	}
	return nil
}
