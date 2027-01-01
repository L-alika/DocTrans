package installplan

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"time"
)

// Source only opens exact, manifest-controlled paths. The real adapter must
// keep source and destination handles rooted in verified directories, reject
// aliases and external replacement, and not traverse any user-data directory.
type Source interface {
	Open(path string) (io.ReadCloser, error)
}

// Store supplies a root-scoped exclusive session, pinned to actual identity.
// Production Windows implementation is deliberately absent. Do NOT implement
// OpenExclusive with a process-local mutex alone or use a check-then-rename
// as a substitute for durable compare-and-commit.
type Store interface {
	OpenExclusive(context.Context) (Session, error)
}

type Session interface {
	Inspect(context.Context) (Snapshot, error)
	CreateSlotExclusive(context.Context, Receipt) (Stage, error)
	// CompareAndActivate must compare expected root/active receipt/ownership,
	// validate the sealed slot's same identity and exact contents, then
	// publish one authoritative generation. Either all visible entrypoints
	// refer to the old generation (or none), or all resolve to the new one.
	// A returned error may be an uncertain completion, so the caller reads
	// back the authoritative state. No old version/user data may be touched.
	CompareAndActivate(context.Context, Snapshot, Receipt, Stage) error
	Close() // release handles; no implicit cleanup or rollback.
}
type Stage interface {
	MakeDir(path string) error
	CreateFileExclusive(path string) (io.WriteCloser, error)
	// Seal must close/sync, independently enumerate and hash the entire slot,
	// enforce receipt ownership and prevent post-validation mutation. No
	// extra entries (including empty dirs, links, or alternate names).
	Seal(context.Context) (Manifest, error)
	Close() // abandon on failure; never delete an old or unowned slot.
}

type State string

const (
	NotCommitted  State = "not-committed"
	Committed     State = "committed"
	Indeterminate State = "indeterminate"
)

type Outcome struct {
	State State
	// The new version-slot ID is retained for explicit later reconciliation,
	// regardless of whether the new slot was fully populated or even created.
	Slot string
}

type contextReader struct {
	ctx context.Context
	r   io.Reader
}

func (r contextReader) Read(b []byte) (int, error) {
	if e := r.ctx.Err(); e != nil {
		return 0, e
	}
	return r.r.Read(b)
}

func copyEntry(ctx context.Context, src Source, dst Stage, f File) error {
	r, e := src.Open(f.Path)
	if e != nil {
		return e
	}
	defer r.Close()
	w, e := dst.CreateFileExclusive(f.Path)
	if e != nil {
		return e
	}
	h := sha256.New()
	n, copyErr := io.Copy(io.MultiWriter(w, h), io.LimitReader(contextReader{ctx, r}, f.Size+1))
	closeErr := w.Close()
	if copyErr != nil {
		return copyErr
	}
	if closeErr != nil {
		return closeErr
	}
	if n != f.Size || hex.EncodeToString(h.Sum(nil)) != f.SHA {
		return fmt.Errorf("byte count or SHA-256 mismatch: %q", f.Path)
	}
	return nil
}

func Execute(ctx context.Context, store Store, p *Plan, src Source) (Outcome, error) {
	if p == nil || store == nil || src == nil {
		return Outcome{State: NotCommitted}, errors.New("missing verified install plan")
	}
	result := Outcome{State: NotCommitted, Slot: p.next.Slot}
	if e := ctx.Err(); e != nil {
		return result, e
	}
	s, e := store.OpenExclusive(ctx)
	if e != nil {
		return result, e
	}
	defer s.Close()
	site, e := s.Inspect(ctx)
	if e != nil {
		return result, e
	}
	if !p.expect.sameAuthority(site) || !site.admits(p.next.Slot) {
		return result, errors.New("installation changed before staging; no new write")
	}
	stage, e := s.CreateSlotExclusive(ctx, p.next)
	if e != nil {
		return result, e
	}
	defer stage.Close()
	for _, d := range p.manifest.Dirs {
		if e = ctx.Err(); e != nil {
			return result, e
		}
		if e = stage.MakeDir(d); e != nil {
			return result, e
		}
	}
	for _, f := range p.manifest.Files {
		if e = ctx.Err(); e != nil {
			return result, e
		}
		if e = copyEntry(ctx, src, stage, f); e != nil {
			return result, e
		}
	}
	m, e := stage.Seal(ctx)
	if e != nil {
		return result, e
	}
	pin, e := Fingerprint(m)
	if e != nil || pin != p.next.ManifestSHA {
		return result, errors.New("sealed slot does not match the exact approved file inventory")
	}
	if e = ctx.Err(); e != nil {
		return result, e
	}
	// Once activation is attempted, cancellation/error cannot prove it did
	// not commit. Always reconcile under the same session, even if canceled.
	activationErr := s.CompareAndActivate(ctx, copySnapshot(p.expect), p.next, stage)
	receiptContext, cancelReceipt := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancelReceipt()
	now, readErr := s.Inspect(receiptContext)
	if readErr == nil && now.RootID == p.expect.RootID && now.Compatible && now.Layout == Managed &&
		equalReceipt(now.Active, &p.next) && now.uniqueSlot(p.next.Slot) {
		result.State = Committed
		return result, nil
	}
	if readErr == nil && p.expect.sameAuthority(now) {
		if activationErr == nil {
			activationErr = errors.New("adapter reported completion but the previous receipt is still active")
		}
		return result, activationErr
	}
	// Never roll back, retry commit or delete a slot on uncertainty. An
	// independently recovered owner must establish the active generation.
	result.State = Indeterminate
	return result, errors.Join(errors.New("activation outcome unconfirmed; inspect authoritative receipt before any retry"), activationErr, readErr)
}
