package core

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

func digestHandle(f *os.File) (string, error) {
	if _, e := f.Seek(0, io.SeekStart); e != nil {
		return "", e
	}
	h := sha256.New()
	if _, e := io.Copy(h, f); e != nil {
		return "", e
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func watchSnapshot(dataDir string, entry File, stamp int64) (path, hash, id string, err error) {
	src, id, err := openWatchFile(entry.Path)
	if err != nil {
		return "", "", "", err
	}
	defer src.Close()
	stat, err := src.Stat()
	if err != nil || stat.Size() != entry.Size || stat.ModTime().UnixNano() != stamp {
		return "", "", "", errors.New("源文件仍在变化，留待下一次稳定扫描")
	}
	root := filepath.Join(dataDir, ".watch-inputs")
	if err = os.MkdirAll(root, 0700); err != nil {
		return "", "", "", err
	}
	info, err := os.Lstat(root)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return "", "", "", errors.New("工作快照目录不可用")
	}
	dir, err := os.MkdirTemp(root, "source-")
	if err != nil {
		return "", "", "", err
	}
	path = filepath.Join(dir, filepath.Base(entry.Path))
	snapshotFile := path
	done := false
	defer func() {
		if !done {
			_ = os.Remove(snapshotFile)
			_ = os.Remove(dir)
		}
	}()
	out, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return "", "", "", err
	}
	h := sha256.New()
	n, e := io.Copy(io.MultiWriter(out, h), src)
	if e == nil {
		e = out.Sync()
	}
	ce := out.Close()
	if e == nil {
		e = ce
	}
	if e != nil || n != entry.Size {
		return "", "", "", errors.New("源文件仍在变化或快照未完成，原件未改动")
	}
	hash = hex.EncodeToString(h.Sum(nil))
	hash2, e := digestHandle(src)
	disk, e2 := hashFile(path)
	if e != nil || e2 != nil || hash2 != hash || disk != hash {
		return "", "", "", errors.New("源文件与快照不一致，留待重新扫描")
	}
	done = true
	return path, hash, id, nil
}

func releaseWatchSnapshot(dataDir, path string) {
	if path == "" {
		return
	}
	root := filepath.Join(dataDir, ".watch-inputs")
	rel, e := filepath.Rel(root, path)
	if e != nil {
		return
	}
	parts := strings.Split(rel, string(filepath.Separator))
	if len(parts) != 2 || !strings.HasPrefix(parts[0], "source-") || parts[1] == "" {
		return
	}
	dir := filepath.Dir(path)
	for _, p := range []string{root, dir} {
		f, e := os.Lstat(p)
		if e != nil || !f.IsDir() || f.Mode()&os.ModeSymlink != 0 {
			return
		}
	}
	_ = os.Remove(path)
	_ = os.Remove(dir) // only if empty; never recursively remove
}

func archiveVerified(rule *WatchRule, entry *WatchEntry) (string, error) {
	if entry.Hash == "" || entry.SourceID == "" || entry.OutputSHA256 == "" {
		return "", errors.New("缺少完整的输入或产物校验记录，已保留原件")
	}
	product, _, e := openWatchFile(entry.OutputPath)
	if e != nil {
		return "", errors.New("产物不可核对，已保留原件")
	}
	defer product.Close()
	productHash, e := digestHandle(product)
	if e != nil || productHash != entry.OutputSHA256 {
		return "", errors.New("产物已变更，已保留原件")
	}
	src, id, e := openWatchFile(entry.Path)
	if e != nil {
		return "", fmt.Errorf("原件正在使用或已变化，未归档：%w", e)
	}
	defer src.Close()
	stat, e := src.Stat()
	if e != nil || id != entry.SourceID || stat.Size() != entry.Size || stat.ModTime().UnixNano() != entry.ModUnixNano {
		return "", errors.New("原件在转换后已被替换，未归档")
	}
	sourceHash, e := digestHandle(src)
	if e != nil || sourceHash != entry.Hash {
		return "", errors.New("原件内容在转换后已变化，未归档")
	}
	if _, e = src.Seek(0, io.SeekStart); e != nil {
		return "", e
	}
	if e = os.MkdirAll(rule.ProcessedDir, 0700); e != nil {
		return "", e
	}
	tmp, e := stageProduct(rule.ProcessedDir, src)
	if e != nil {
		return "", e
	}
	defer os.Remove(tmp)
	copyHash, e := hashFile(tmp)
	if e != nil || copyHash != entry.Hash {
		return "", errors.New("归档副本校验失败，已保留原件")
	}
	dst, e := publishAvailable(tmp, filepath.Join(rule.ProcessedDir, filepath.Base(entry.Path)))
	if e != nil {
		return "", e
	}
	archived, _, e := openWatchFile(dst)
	if e != nil {
		return "", errors.New("归档副本无法复核，已保留原件")
	}
	defer archived.Close()
	finalHash, e := digestHandle(archived)
	if e != nil || finalHash != entry.Hash {
		return "", errors.New("归档副本内容变化，已保留原件")
	}
	// Originals never leave the source directory, including on cross-volume archives.
	return dst, nil
}
