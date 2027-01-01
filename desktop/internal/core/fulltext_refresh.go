package core

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
	"unicode/utf8"
)

// Old snapshots may have inferred ordinal positions from text streams. Rebuild
// them once the source can be read, even if its content digest is unchanged.
const currentPageMap = 1

func indexPathKey(path string) string {
	if runtime.GOOS == "windows" {
		return strings.ToLower(path)
	}
	return path
}

type indexSource struct {
	data      []byte
	digest    string
	info      os.FileInfo
	unchanged bool
}

// A returned source is a verified read, not a handle to mutable input.
// The watcher's read-only handle prevents edits/replacement while reading on
// Windows. In particular an equal-size, equal-time restored archive need not
// have the same words. Stream the digest when it can skip text extraction.
func readIndexSource(path string, old *indexDoc) (indexSource, error) {
	var src indexSource
	f, _, err := openWatchFile(path)
	if err != nil {
		return src, err
	}
	defer f.Close()
	src.info, err = f.Stat()
	if err != nil {
		return src, err
	}
	if old != nil && old.PageMapVersion == currentPageMap && old.ContentSHA256 != "" && old.Size == src.info.Size() {
		h := sha256.New()
		if _, err := io.Copy(h, f); err != nil {
			return src, err
		}
		src.digest = hex.EncodeToString(h.Sum(nil))
		src.unchanged = src.digest == old.ContentSHA256
		if !src.unchanged {
			if _, err = f.Seek(0, io.SeekStart); err != nil {
				return src, err
			}
		}
	}
	if !src.unchanged {
		src.data, err = io.ReadAll(f)
		if err != nil {
			return src, err
		}
		sum := sha256.Sum256(src.data)
		src.digest = hex.EncodeToString(sum[:])
	}
	current, err := os.Lstat(path)
	if err != nil {
		return src, err
	}
	if !os.SameFile(src.info, current) || current.Size() != src.info.Size() || !current.ModTime().Equal(src.info.ModTime()) || (!src.unchanged && int64(len(src.data)) != src.info.Size()) {
		return src, errors.New("文件在读取时已变化，请稍后重新索引")
	}
	return src, nil
}

func (ix *FulltextIndex) indexFiles(paths []string, step func(string), force bool) IndexResult {
	ix.mu.Lock()
	defer ix.mu.Unlock()
	res := ix.indexFilesLocked(paths, step)
	return ix.finishIndexLocked(res, force)
}

func (ix *FulltextIndex) indexFilesLocked(paths []string, step func(string)) (res IndexResult) {
	for i, path := range paths {
		if step != nil {
			step(fmt.Sprintf("建索引 %d / %d：%s", i+1, len(paths), filepath.Base(path)))
		}
		if !indexableExt(path) {
			res.Skipped++
			continue
		}
		abs, err := filepath.Abs(path)
		if err != nil {
			res.Failed++
			res.Errors = appendCapped(res.Errors, fmt.Sprintf("%s：%s", path, err))
			continue
		}
		key := indexPathKey(abs)
		old := ix.docs[key]
		src, err := readIndexSource(abs, old)
		if err != nil {
			res.Failed++
			msg := fmt.Sprintf("%s：未能核实文件：%s", abs, err)
			if old != nil {
				if confirmedAbsent(abs) {
					delete(ix.docs, key)
					res.Removed++
					msg += "；已移除旧索引"
				} else {
					msg += "；保留上次索引快照"
				}
			}
			res.Errors = appendCapped(res.Errors, msg)
			continue
		}
		if src.unchanged {
			res.Skipped++
			continue
		}
		pages, err := extractIndexPages(abs, src.data)
		if err == nil {
			total := 0
			for j, p := range pages {
				if r := []rune(p); len(r) > maxPageRunes {
					pages[j] = string(r[:maxPageRunes])
				}
				total += utf8.RuneCountInString(strings.TrimSpace(pages[j]))
			}
			if total == 0 {
				err = errors.New("没有可索引的文字层（单层文件或文字层无法解析）")
			}
		}
		if err != nil {
			res.Failed++
			msg := fmt.Sprintf("%s：%s", abs, err)
			if old != nil {
				delete(ix.docs, key)
				res.Removed++
				msg += "；已移除旧索引"
			}
			res.Errors = appendCapped(res.Errors, msg)
			continue
		}
		ix.docs[key] = &indexDoc{Path: abs, Name: filepath.Base(abs), Size: src.info.Size(), ModUnixNano: src.info.ModTime().UnixNano(), Pages: pages, IndexedAt: ix.now(), ContentSHA256: src.digest, PageMapVersion: currentPageMap}
		res.Indexed++
	}
	return res
}

func (ix *FulltextIndex) finishIndexLocked(res IndexResult, force bool) IndexResult {
	ix.dirty += res.Indexed + res.Removed
	res.Message = fmt.Sprintf("新索引 %d 个，跳过 %d 个，失败 %d 个", res.Indexed, res.Skipped, res.Failed)
	if res.Removed > 0 {
		res.Message += fmt.Sprintf("，移除失效索引 %d 个", res.Removed)
	}
	if ix.dirty > 0 && (force || ix.dirty >= 20 || time.Since(ix.lastPersist) >= 5*time.Second) {
		if err := ix.persistLocked(); err != nil {
			res.Failed++
			res.Message += "；本次索引未保存，重启前请重新索引"
			res.Errors = appendCapped(res.Errors, "索引保存失败："+err.Error())
		}
	}
	return res
}

// snapshotIndexRoot stores the identity from the open handle, not a path-only
// Lstat result. Windows may resolve the FileInfo's FileId lazily in SameFile;
// after a root replacement that would reopen the new directory for both infos.
// Close the handle before walking (no directory lock), and immediately confirm
// the path still names the ordinary directory we actually opened.
func snapshotIndexRoot(path string) (os.FileInfo, error) {
	entry, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !entry.IsDir() {
		return nil, errors.New("请选择可读取的普通文件夹")
	}
	dir, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	info, statErr := dir.Stat()
	closeErr := dir.Close()
	if statErr != nil {
		return nil, statErr
	}
	if closeErr != nil {
		return nil, closeErr
	}
	current, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() || !current.IsDir() || !os.SameFile(info, current) {
		return nil, errors.New("文件夹已被替换或无法核实身份")
	}
	return info, nil
}

// IndexDir inventories a readable root before changing the cache. An unmounted
// volume, unreadable subtree or unavailable root is not evidence of deletion.
func (ix *FulltextIndex) IndexDir(root string, step func(string)) (IndexResult, error) {
	if strings.TrimSpace(root) == "" {
		return IndexResult{}, errors.New("请选择要索引的文件夹")
	}
	abs, err := filepath.Abs(root)
	if err != nil {
		return IndexResult{}, err
	}
	rootInfo, err := snapshotIndexRoot(abs)
	if err != nil {
		return IndexResult{}, fmt.Errorf("文件夹无法读取，已保留上次索引：%w", err)
	}
	if !rootInfo.IsDir() {
		return IndexResult{}, errors.New("请选择可读取的普通文件夹，已保留上次索引")
	}
	ix.mu.Lock()
	defer ix.mu.Unlock()
	var paths []string
	seen := map[string]bool{}
	err = filepath.WalkDir(abs, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.Type().IsRegular() && indexableExt(path) {
			paths = append(paths, path)
			seen[indexPathKey(path)] = true
		}
		return nil
	})
	if err != nil {
		return IndexResult{}, fmt.Errorf("文件夹未能完整扫描，已保留上次索引：%w", err)
	}
	// Stage only the map of immutable document pointers. If a volume is replaced
	// during extraction, do not publish additions or removals against the wrong root.
	staged := &FulltextIndex{docs: maps.Clone(ix.docs), now: ix.now}
	res := staged.indexFilesLocked(paths, step)
	for key, doc := range staged.docs {
		if seen[key] {
			continue
		}
		rel, e := filepath.Rel(abs, doc.Path)
		if e != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			continue
		}
		fi, e := os.Lstat(doc.Path)
		if os.IsNotExist(e) || (e == nil && !fi.Mode().IsRegular()) {
			delete(staged.docs, key)
			res.Removed++
		}
	}
	if now, e := snapshotIndexRoot(abs); e != nil || !os.SameFile(rootInfo, now) {
		return IndexResult{}, errors.New("扫描期间文件夹已断开或更换，本次未更新索引")
	}
	ix.docs = staged.docs
	return ix.finishIndexLocked(res, true), nil
}

// Outside a successfully inventoried root, a missing parent may just be
// offline. Prune only if the file itself is confirmed absent or not regular.
func confirmedAbsent(path string) bool {
	info, err := os.Lstat(path)
	if err == nil {
		return !info.Mode().IsRegular()
	}
	if !os.IsNotExist(err) {
		return false
	}
	parent, err := os.Stat(filepath.Dir(path))
	return err == nil && parent.IsDir()
}

func (ix *FulltextIndex) Prune() (int, error) {
	ix.mu.Lock()
	defer ix.mu.Unlock()
	removed := 0
	for key, doc := range ix.docs {
		if confirmedAbsent(doc.Path) {
			delete(ix.docs, key)
			removed++
		}
	}
	ix.dirty += removed
	if ix.dirty > 0 {
		if err := ix.persistLocked(); err != nil {
			return removed, err
		}
	}
	return removed, nil
}

func (ix *FulltextIndex) Clear() error {
	ix.mu.Lock()
	defer ix.mu.Unlock()
	ix.docs = map[string]*indexDoc{}
	ix.dirty++
	return ix.persistLocked()
}
