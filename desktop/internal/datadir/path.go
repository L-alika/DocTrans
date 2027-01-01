// Package datadir binds the application's persistent state to one local directory
// before any service loads it. It is not an installer, registration authority,
// migration mechanism or protection against an adversarial process replacing
// path components after the startup checks.
package datadir

import (
	"doctrans/desktop/internal/installplan"
	"errors"
	"os"
	"path/filepath"
	"strings"
)

const DataName = "DocTrans-Go-Data"
const lockName = ".doctrans-data.lock"

// IdentityName contains the launcher authority's Receipt.InstallID plus LF.
// Only the future trusted installer creates this marker. The app never does.
const IdentityName = ".doctrans-install-id"

var (
	errPath     = errors.New("请使用本机专用的绝对数据目录，不使用相对路径、盘符根目录、网络共享或含路径别名的地址")
	errLayout   = errors.New("检测到未确认的版本槽。请通过经核对的安装启动入口打开档通，不会在版本目录中新建数据")
	errBinding  = errors.New("版本槽必须使用安装根目录下已存在的 DocTrans-Go-Data；请核对启动器的数据目录配置")
	errIdentity = errors.New("版本槽的稳定数据身份缺失或不匹配。请使用经核对的安装启动入口修复；未创建替代数据库")
	errLegacy   = errors.New("检测到版本槽内还留有旧数据。请先备份并确认原目录，档通不会自动移动、覆盖或忽略这些数据")
	errMissing  = errors.New("指定的数据目录不存在；请先核对原数据位置。档通不会自动新建替代目录")
	errUnsafe   = errors.New("数据目录或受管理项含链接、重解析点、硬链接或异常类型，已停止启动")
	errAccess   = errors.New("无法安全读取或写入数据目录；请核对目录权限、磁盘空间和文件占用情况")
	errBusy     = errors.New("此数据目录正被其他档通进程使用。请返回已打开的窗口，或关闭旧版本后重试")
)

type selection struct {
	dir       string
	create    bool
	slotRoot  string
	installID string
}

func cleanAbsolute(p string) (string, error) {
	if p == "" || !filepath.IsAbs(p) || strings.ContainsRune(p, 0) || strings.HasPrefix(filepath.ToSlash(p), "//") {
		return "", errPath
	}
	for _, part := range strings.Split(filepath.ToSlash(p), "/") {
		if part == ".." {
			return "", errPath
		}
	}
	p = filepath.Clean(p)
	if !localPath(p) {
		return "", errPath
	}
	return p, nil
}

// Detect descendants of the reserved slot layout as well as the normal
// root executable position, to avoid treating a malformed nested slot
// launcher or a user-supplied directory in a disposable slot as portable.
func insideReservedSlot(p string) bool {
	for {
		parent := filepath.Dir(p)
		if parent == p {
			return false
		}
		if strings.EqualFold(filepath.Base(parent), "slots") && installplan.ValidIdentity(strings.ToLower(filepath.Base(p))) {
			return true
		}
		p = parent
	}
}
func choose(exe, override, installID string) (selection, error) {
	exe, e := cleanAbsolute(exe)
	if e != nil {
		return selection{}, e
	}
	exeDir := filepath.Dir(exe)
	if _, e = checkedDir(exeDir); e != nil {
		return selection{}, e
	}
	slots := filepath.Dir(exeDir)
	if strings.EqualFold(filepath.Base(slots), "slots") {
		// A reserved version-slot layout is never treated as a new portable
		// instance. The future authoritative launcher must explicitly pass
		// the stable existing path after resolving the active receipt.
		if !installplan.ValidIdentity(filepath.Base(exeDir)) {
			return selection{}, errLayout
		}
		if override == "" {
			return selection{}, errBinding
		}
		dir, e := cleanAbsolute(override)
		if e != nil {
			return selection{}, e
		}
		root := filepath.Dir(slots)
		if root == filepath.Dir(root) || !samePath(dir, filepath.Join(root, DataName)) {
			return selection{}, errBinding
		}
		if !installplan.ValidIdentity(installID) {
			return selection{}, errIdentity
		}
		return selection{dir: dir, slotRoot: root, installID: installID}, nil
	}
	if insideReservedSlot(exeDir) || installID != "" {
		return selection{}, errLayout
	}
	if override == "" {
		return selection{dir: filepath.Join(exeDir, DataName), create: true}, nil
	}
	dir, e := cleanAbsolute(override)
	if e != nil {
		return selection{}, e
	}
	// The chosen folder must be separate from the executable directory.
	// An ancestor would put user state among app/other-program files.
	rel, e := filepath.Rel(dir, exeDir)
	if insideReservedSlot(dir) || filepath.Dir(dir) == dir || e == nil && (rel == "." || rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))) {
		return selection{}, errPath
	}
	return selection{dir: dir}, nil
}

// Inspect from the volume root downward, never following a known link/reparse
// point on the way to the data directory. No writes to the ancestors.
func checkedDir(path string) (os.FileInfo, error) {
	var chain []string
	for {
		chain = append(chain, path)
		parent := filepath.Dir(path)
		if parent == path {
			break
		}
		path = parent
		if len(chain) > 512 {
			return nil, errPath
		}
	}
	var info os.FileInfo
	for i := len(chain) - 1; i >= 0; i-- {
		var e error
		info, e = os.Lstat(chain[i])
		if errors.Is(e, os.ErrNotExist) {
			return nil, errMissing
		}
		if e != nil {
			return nil, errAccess
		}
		if !info.IsDir() || isReparse(chain[i], info) {
			return nil, errUnsafe
		}
	}
	return info, nil
}

// Version-local data left by an older build is not silently ignored, including
// in an inactive slot. Only names reserved by installplan are inspected; no
// contents open, no recursive traversal. The installer adapter remains
// responsible for legacy layouts and installation/receipt identity.
func rejectSlotLocalData(root string) error {
	slots := filepath.Join(root, "slots")
	if _, e := checkedDir(slots); e != nil {
		return e
	}
	entries, e := os.ReadDir(slots)
	if e != nil {
		return errAccess
	}
	if len(entries) > 4096 {
		return errLayout
	}
	for _, v := range entries {
		if !installplan.ValidIdentity(v.Name()) {
			if installplan.ValidIdentity(strings.ToLower(v.Name())) {
				return errLayout
			}
			continue
		}
		slot := filepath.Join(slots, v.Name())
		if _, e = checkedDir(slot); e != nil {
			return e
		}
		_, e = os.Lstat(filepath.Join(slot, DataName))
		if e == nil {
			return errLegacy
		}
		if !errors.Is(e, os.ErrNotExist) {
			return errAccess
		}
	}
	return nil
}
