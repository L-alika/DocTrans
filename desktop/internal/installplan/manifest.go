// Package installplan is a platform-neutral upgrade protocol. It does not
// install DocTrans, change the Registry, or release the installer hold.
package installplan

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

type File struct {
	Path string `json:"path"`
	Size int64  `json:"bytes"`
	SHA  string `json:"sha256"`
}

type Manifest struct {
	Schema  int      `json:"schema"`
	Version string   `json:"version"`
	Dirs    []string `json:"directories"`
	Files   []File   `json:"files"`
}

var versionPattern = regexp.MustCompile(`^(0|[1-9][0-9]{0,4})\.(0|[1-9][0-9]{0,4})\.(0|[1-9][0-9]{0,4})$`)
var idPattern = regexp.MustCompile(`^[a-f0-9]{32}$`)

// ValidIdentity checks only the canonical syntax of Receipt.InstallID and
// Receipt.Slot. It does not authenticate any receipt, file, or installation.
func ValidIdentity(id string) bool { return idPattern.MatchString(id) }

var digestPattern = regexp.MustCompile(`^[a-f0-9]{64}$`)
var segmentPattern = regexp.MustCompile(`^[A-Za-z0-9_.() -]{1,100}$`)
var devicePattern = regexp.MustCompile(`^(con|prn|aux|nul|com[1-9]|lpt[1-9])($|\.)`)
var privatePattern = regexp.MustCompile(`(^\.git$|^\.env($|\.)|^\.ssh$|^license-private|^license\.dat$|^trial\.json$|^machine-id$|^doctrans-go-data$|^uninstall\.exe$|^id_(rsa|dsa|ecdsa|ed25519)$|\.(key|pfx|p12|ppk|jks|kdbx|ovpn)$)`)

// This first protocol intentionally accepts stable Windows-compatible numeric
// releases only. Pre-release/channel transitions need a separate policy.
func releaseVersion(s string) ([3]int, bool) {
	var v [3]int
	if !versionPattern.MatchString(s) {
		return v, false
	}
	for i, p := range strings.Split(s, ".") {
		n, e := strconv.Atoi(p)
		if e != nil || n > 65535 {
			return v, false
		}
		v[i] = n
	}
	return v, true
}
func newer(a, b string) bool {
	x, ok := releaseVersion(a)
	y, ok2 := releaseVersion(b)
	if !ok || !ok2 {
		return false
	}
	for i := range x {
		if x[i] != y[i] {
			return x[i] > y[i]
		}
	}
	return false
}

func validPath(p string) bool {
	// Deliberately narrower than the full Windows namespace; the native
	// adapter still has to reject reparse points, aliasing, and path races.
	if p == "" || len(p) > 200 {
		return false
	}
	for _, s := range strings.Split(p, "/") {
		lower := strings.ToLower(s)
		base := strings.TrimRight(strings.SplitN(lower, ".", 2)[0], " ")
		if !segmentPattern.MatchString(s) || s == "." || s == ".." ||
			strings.HasSuffix(s, ".") || strings.HasSuffix(s, " ") ||
			strings.HasPrefix(s, " ") || devicePattern.MatchString(base) ||
			devicePattern.MatchString(lower) || privatePattern.MatchString(lower) {
			return false
		}
	}
	return true
}

func canonical(in Manifest) (Manifest, error) {
	_, versionOK := releaseVersion(in.Version)
	if in.Schema != 1 || !versionOK || len(in.Files) == 0 {
		return Manifest{}, errors.New("invalid install-slot manifest schema or version")
	}
	// Sorting and normalization must neither mutate caller slices nor erase
	// duplicates. Empty directories are explicit, and every parent is listed.
	m := Manifest{Schema: 1, Version: in.Version, Dirs: append([]string{}, in.Dirs...), Files: append([]File{}, in.Files...)}
	paths := map[string]string{}
	for _, p := range m.Dirs {
		if !validPath(p) || paths[strings.ToLower(p)] != "" {
			return Manifest{}, fmt.Errorf("unsafe or duplicate directory: %q", p)
		}
		paths[strings.ToLower(p)] = p
	}
	dirs := make(map[string]bool, len(m.Dirs))
	for _, d := range m.Dirs {
		dirs[d] = true
	}
	hasParent := func(p string) bool {
		i := strings.LastIndexByte(p, '/')
		return i < 0 || dirs[p[:i]]
	}
	for _, p := range m.Dirs {
		if !hasParent(p) {
			return Manifest{}, fmt.Errorf("missing exact parent directory for %q", p)
		}
	}
	required := map[string]bool{"DocTrans.exe": false, "README.md": false, "LICENSE.txt": false}
	var total int64
	for _, f := range m.Files {
		p := f.Path
		if !validPath(p) || paths[strings.ToLower(p)] != "" || !hasParent(p) ||
			!digestPattern.MatchString(f.SHA) || f.Size < 0 || f.Size > 1<<40 || total > 1<<42-f.Size {
			return Manifest{}, fmt.Errorf("invalid file inventory entry: %q", p)
		}
		paths[strings.ToLower(p)] = p
		total += f.Size
		if _, ok := required[p]; ok && f.Size > 0 {
			required[p] = true
		}
	}
	for p, ok := range required {
		if !ok {
			return Manifest{}, fmt.Errorf("missing nonempty mandatory file %s", p)
		}
	}
	sort.Strings(m.Dirs) // parents sort before children.
	sort.Slice(m.Files, func(i, j int) bool { return m.Files[i].Path < m.Files[j].Path })
	return m, nil
}

// Fingerprint binds the exact manifest, including the version, explicit
// empty directories, exact spelling, byte lengths and SHA-256 of all files.
// The expected fingerprint must come from a separate approved build receipt;
// computing it from an untrusted payload does not constitute approval.
func Fingerprint(in Manifest) (string, error) {
	m, e := canonical(in)
	if e != nil {
		return "", e
	}
	b, e := json.Marshal(m)
	if e != nil {
		return "", e
	}
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:]), nil
}
