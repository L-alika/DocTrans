package installplan

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"testing"
)

func hashBytes(b []byte) string { d := sha256.Sum256(b); return hex.EncodeToString(d[:]) }
func sampleManifest(version string, data map[string][]byte) Manifest {
	m := Manifest{Schema: 1, Version: version, Dirs: []string{"ocr", "ocr/empty"}}
	for p, b := range data {
		m.Files = append(m.Files, File{Path: p, Size: int64(len(b)), SHA: hashBytes(b)})
	}
	return m
}
func example() map[string][]byte {
	return map[string][]byte{
		"DocTrans.exe":    []byte("synthetic program, not executable"),
		"README.md":       []byte("release readme"),
		"LICENSE.txt":     []byte("synthetic notice"),
		"ocr/fixture.bin": []byte("synthetic runtime"),
	}
}

const rootID = "root-test-identity"
const owner = "0123456789abcdef0123456789abcdef"
const target = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
const previous = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"

func pin(t *testing.T, m Manifest) string {
	t.Helper()
	d, e := Fingerprint(m)
	if e != nil {
		t.Fatal(e)
	}
	return d
}
func TestManifestExactInventory(t *testing.T) {
	m := sampleManifest("2.0.0", example())
	h := pin(t, m)
	m.Dirs[0], m.Dirs[1] = m.Dirs[1], m.Dirs[0]
	m.Files[0], m.Files[1] = m.Files[1], m.Files[0]
	if pin(t, m) != h {
		t.Fatal("order changed digest")
	}
	m.Version = "2.0.1"
	if pin(t, m) == h {
		t.Fatal("version not bound")
	}
	m.Version = "2.0.0"
	m.Dirs = append(m.Dirs, "extra")
	if pin(t, m) == h {
		t.Fatal("extra empty dir not bound")
	}
}
func TestManifestUnsafeNames(t *testing.T) {
	for _, bad := range []string{"../outside", "/outside", "C:/escape", "foo\\bar", "DocTrans-Go-Data/license.dat", "ocr/CON", "ocr/LPT9 .file", "ocr/NUL.txt", "ocr/../data", "ocr//abc", "ocr/a.", "ocr/a ", "ocr/foo:ads", "ocr/SHORT~1", "ocr/license-private.json", "ocr/id_ed25519", "ocr/machine-id", "ocr/.git", "ocr/.env.local", "ocr/Uninstall.exe", "ocr/证书", "ocr/ " + strings.Repeat("x", 120)} {
		t.Run(bad, func(t *testing.T) {
			m := sampleManifest("2.0.0", example())
			m.Files = append(m.Files, File{Path: bad, SHA: hashBytes([]byte("x")), Size: 1})
			if _, e := Fingerprint(m); e == nil {
				t.Fatal("unsafe name accepted")
			}
		})
	}
	for _, bad := range []func(*Manifest){
		func(m *Manifest) { m.Dirs = append(m.Dirs, "OCR") },
		func(m *Manifest) { m.Dirs = []string{"ocr/empty"} },
		func(m *Manifest) {
			m.Files = append(m.Files, File{Path: "doctrans.EXE", SHA: hashBytes([]byte("x")), Size: 1})
		},
		func(m *Manifest) { m.Dirs = append(m.Dirs, "README.md") },
		func(m *Manifest) {
			m.Files = append(m.Files, File{Path: "OCR/replacement.bin", SHA: hashBytes([]byte("x")), Size: 1})
		},
		func(m *Manifest) { m.Files[0].Size = -1 },
		func(m *Manifest) { m.Files[0].SHA = "invalid" },
		func(m *Manifest) { m.Version = "99999.1.1" },
		func(m *Manifest) { m.Version = "2.0.0-rc.1" },
	} {
		m := sampleManifest("2.0.0", example())
		bad(&m)
		if _, e := Fingerprint(m); e == nil {
			t.Fatal("invalid inventory accepted", m)
		}
	}
}
func TestAuthorityRequiresUniqueOldSlotAndMonotonicVersion(t *testing.T) {
	m := sampleManifest("2.0.0", example())
	d := pin(t, m)
	for _, n := range []string{"2.0.0", "2.0.1", "3.0.0"} {
		old := Receipt{InstallID: owner, Slot: previous, Revision: 7, Version: n, ManifestSHA: strings.Repeat("0", 64)}
		s := Snapshot{RootID: rootID, Layout: Managed, Compatible: true, Active: &old, Occupied: []string{previous}}
		if _, e := Prepare(s, m, d, owner, target); e == nil {
			t.Fatal("downgrade/same-version repair not explicit", n)
		}
	}
	old := Receipt{InstallID: owner, Slot: previous, Revision: 7, Version: "1.9.0", ManifestSHA: strings.Repeat("0", 64)}
	for _, names := range [][]string{{strings.ToUpper(previous)}, {previous, strings.ToUpper(previous)}, {previous, previous}, nil} {
		s := Snapshot{RootID: rootID, Layout: Managed, Compatible: true, Active: &old, Occupied: names}
		if _, e := Prepare(s, m, d, owner, target); e == nil {
			t.Fatal("ambiguous prior slot", names)
		}
	}
}

func TestPrepareOnlyTrustedFreshOrMonotonicUpgrade(t *testing.T) {
	m := sampleManifest("2.0.0", example())
	d := pin(t, m)
	oldManifest := sampleManifest("1.9.0", example())
	old := Receipt{InstallID: owner, Slot: previous, Revision: 7, Version: "1.9.0", ManifestSHA: pin(t, oldManifest)}
	valid := Snapshot{RootID: rootID, Layout: Managed, Compatible: true, Active: &old, Occupied: []string{previous}}
	p, e := Prepare(valid, m, d, owner, target)
	if e != nil || p.Next().Revision != 8 {
		t.Fatal(p, e)
	}
	old.Revision = 12
	valid.Active.Version = "3.0.0"
	if p.expect.Active.Revision != 7 {
		t.Fatal("caller changed bound receipt")
	}
	for _, s := range []Snapshot{
		valid,
		{RootID: rootID, Layout: Fresh, Compatible: false},
		{RootID: rootID, Layout: Unmanaged, Compatible: true},
		{RootID: rootID, Layout: RecoveryRequired, Compatible: true},
		{RootID: rootID, Layout: Fresh, Compatible: true, Occupied: []string{strings.ToUpper(target)}},
		{RootID: rootID, Layout: Managed, Compatible: true, Active: &old},
		{RootID: rootID, Layout: Fresh, Compatible: true, Active: &old},
	} {
		if _, e := Prepare(s, m, d, owner, target); e == nil {
			t.Fatal("unsafe plan accepted", s)
		}
	}
	fresh := Snapshot{RootID: rootID, Layout: Fresh, Compatible: true}
	if _, e = Prepare(fresh, m, strings.Repeat("0", 64), owner, target); e == nil {
		t.Fatal("unapproved build accepted")
	}
	if _, e = Prepare(fresh, m, d, owner, "../old"); e == nil {
		t.Fatal("unsafe slot accepted")
	}
	p, e = Prepare(fresh, m, d, owner, target)
	if e != nil || p.Next().Revision != 1 {
		t.Fatal(p, e)
	}
	snap := p.Manifest()
	snap.Files[0].SHA = "tampered"
	m.Files[0].SHA = "tampered"
	if pin(t, p.Manifest()) != d {
		t.Fatal("mutable plan")
	}
}
