package core

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func refreshFixture(t *testing.T, term string) []byte {
	t.Helper()
	data, err := buildOFD(ocrPagesToOfd([]ocrPage{sampleOcrPage(term)}))
	if err != nil {
		t.Fatal(err)
	}
	return data
}
func refreshWrite(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
}
func refreshSearch(t *testing.T, ix *FulltextIndex, term string, want int) {
	t.Helper()
	if got := ix.Search(term, 100); got.Total != want {
		t.Fatalf("%q matches %d; want %d (%+v)", term, got.Total, want, got.Hits)
	}
}
func refreshNew(t *testing.T, d string) *FulltextIndex {
	t.Helper()
	ix, err := NewFulltextIndex(d)
	if err != nil {
		t.Fatal(err)
	}
	return ix
}

func TestFulltextRefreshChangedUnsearchable(t *testing.T) {
	for _, kind := range []string{"damaged", "image-only", "deferred-image-only"} {
		t.Run(kind, func(t *testing.T) {
			a, b, cache := t.TempDir(), t.TempDir(), t.TempDir()
			pa, pb := filepath.Join(a, "同名档案.ofd"), filepath.Join(b, "同名档案.ofd")
			refreshWrite(t, pa, refreshFixture(t, "甲馆聘任书"))
			stable := refreshFixture(t, "乙馆保管期限")
			refreshWrite(t, pb, stable)
			ix := refreshNew(t, cache)
			if r := ix.IndexFiles([]string{pa, pb}, nil); r.Indexed != 2 {
				t.Fatal(r)
			}
			replacement := refreshFixture(t, "")
			if kind == "damaged" {
				replacement = []byte("已替换，非OFD")
			}
			refreshWrite(t, pa, replacement)
			var r IndexResult
			if strings.HasPrefix(kind, "deferred") {
				r = ix.IndexFilesDeferred([]string{pa})
				if err := ix.Flush(); err != nil {
					t.Fatal(err)
				}
			} else {
				var err error
				r, err = ix.IndexDir(a, nil)
				if err != nil {
					t.Fatal(err)
				}
			}
			if r.Failed != 1 || r.Removed != 1 {
				t.Errorf("changed document invalidation: %+v", r)
			}
			for _, store := range []*FulltextIndex{ix, refreshNew(t, cache)} {
				refreshSearch(t, store, "甲馆聘任书", 0)
				refreshSearch(t, store, "乙馆保管期限", 1)
				refreshSearch(t, store, "同名档案", 1)
			}
			for p, want := range map[string][]byte{pa: replacement, pb: stable} {
				got, err := os.ReadFile(p)
				if err != nil || sha256.Sum256(got) != sha256.Sum256(want) {
					t.Fatalf("source changed: %s", p)
				}
			}
		})
	}
}
func TestFulltextRefreshUnavailableRootIsNotDeletion(t *testing.T) {
	parent, cache := t.TempDir(), t.TempDir()
	a, b := filepath.Join(parent, "甲馆"), filepath.Join(parent, "甲馆备")
	for _, p := range []string{a, b} {
		if err := os.Mkdir(p, 0700); err != nil {
			t.Fatal(err)
		}
	}
	pa, pb := filepath.Join(a, "同名.ofd"), filepath.Join(b, "同名.ofd")
	refreshWrite(t, pa, refreshFixture(t, "合同续期"))
	refreshWrite(t, pb, refreshFixture(t, "合同归档"))
	ix := refreshNew(t, cache)
	if r := ix.IndexFiles([]string{pa, pb}, nil); r.Indexed != 2 {
		t.Fatal(r)
	}
	indexPath := filepath.Join(cache, "fulltext-index.json")
	before, err := os.ReadFile(indexPath)
	if err != nil {
		t.Fatal(err)
	}
	offline := filepath.Join(parent, "离线模拟")
	if err := os.Rename(a, offline); err != nil {
		t.Fatal(err)
	}
	if _, err := ix.IndexDir(a, nil); err == nil {
		t.Error("unavailable root reported as successfully scanned")
	}
	if n, err := ix.Prune(); err != nil || n != 0 {
		t.Errorf("offline prune=(%d,%v)", n, err)
	}
	after, err := os.ReadFile(indexPath)
	if err != nil || !bytes.Equal(before, after) {
		t.Error("offline scan changed the saved index")
	}
	refreshSearch(t, ix, "合同", 2)
	refreshSearch(t, refreshNew(t, cache), "合同", 2)
	if err := os.Rename(offline, a); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(pa); err != nil {
		t.Fatal(err)
	}
	r, err := ix.IndexDir(a, nil)
	if err != nil || r.Removed != 1 {
		t.Fatalf("confirmed deletion=(%+v, %v)", r, err)
	}
	refreshSearch(t, ix, "续期", 0)
	refreshSearch(t, refreshNew(t, cache), "归档", 1)
}
func TestFulltextRefreshEqualSizeAndTimeReplacement(t *testing.T) {
	root, cache := t.TempDir(), t.TempDir()
	path := filepath.Join(root, "版本.pdf")
	makePDF := func(term string) []byte {
		raw, err := buildDoubleLayerPDF([]ocrPage{sampleOcrPage(term)})
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	one, two := makePDF("甲项资料"), makePDF("乙项资料")
	n := max(len(one), len(two))
	one = append(one, bytes.Repeat([]byte(" "), n-len(one))...)
	two = append(two, bytes.Repeat([]byte(" "), n-len(two))...)
	stamp := time.Unix(1700000000, 0)
	put := func(b []byte) {
		refreshWrite(t, path, b)
		if err := os.Chtimes(path, stamp, stamp); err != nil {
			t.Fatal(err)
		}
	}
	put(one)
	ix := refreshNew(t, cache)
	if r, err := ix.IndexDir(root, nil); err != nil || r.Indexed != 1 {
		t.Fatalf("first: %+v %v", r, err)
	}
	if r, err := ix.IndexDir(root, nil); err != nil || r.Skipped != 1 {
		t.Fatalf("unchanged: %+v %v", r, err)
	}
	put(two)
	r, err := ix.IndexDir(root, nil)
	if err != nil || r.Indexed != 1 {
		t.Errorf("replacement: %+v %v", r, err)
	}
	refreshSearch(t, ix, "甲项资料", 0)
	refreshSearch(t, refreshNew(t, cache), "乙项资料", 1)
	got, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(got, two) {
		t.Fatal("source modified")
	}
}

func TestFulltextRefreshRootReplacedDuringScan(t *testing.T) {
	base, cache := t.TempDir(), t.TempDir()
	root := filepath.Join(base, "在用")
	if err := os.Mkdir(root, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "目录.ofd")
	refreshWrite(t, path, refreshFixture(t, "真实档号"))
	ix := refreshNew(t, cache)
	if r, err := ix.IndexDir(root, nil); err != nil || r.Indexed != 1 {
		t.Fatal(r, err)
	}
	ixPath := filepath.Join(cache, "fulltext-index.json")
	before, err := os.ReadFile(ixPath)
	if err != nil {
		t.Fatal(err)
	}
	_, err = ix.IndexDir(root, func(string) {
		if err := os.Rename(root, filepath.Join(base, "已断开")); err != nil {
			t.Fatal(err)
		}
		if err := os.Mkdir(root, 0700); err != nil {
			t.Fatal(err)
		}
		refreshWrite(t, path, refreshFixture(t, "另一卷档号"))
	})
	if err == nil {
		t.Fatal("incomplete root replacement claimed success")
	}
	after, err := os.ReadFile(ixPath)
	if err != nil || !bytes.Equal(before, after) {
		t.Fatal("root replacement changed cache")
	}
	refreshSearch(t, ix, "真实档号", 1)
	refreshSearch(t, ix, "另一卷档号", 0)
}

func TestFulltextRefreshIncompleteWalk(t *testing.T) {
	root, cache := t.TempDir(), t.TempDir()
	sub := filepath.Join(root, "受限文件夹")
	if err := os.Mkdir(sub, 0700); err != nil {
		t.Fatal(err)
	}
	refreshWrite(t, filepath.Join(sub, "清单.ofd"), refreshFixture(t, "设备清查"))
	ix := refreshNew(t, cache)
	if r, err := ix.IndexDir(root, nil); err != nil || r.Indexed != 1 {
		t.Fatal(r, err)
	}
	if err := os.Chmod(sub, 0); err != nil {
		t.Skip("no permission control", err)
	}
	defer os.Chmod(sub, 0700)
	if _, err := os.ReadDir(sub); err == nil {
		t.Skip("test account can read mode 000")
	}
	if _, err := ix.IndexDir(root, nil); err == nil {
		t.Fatal("partial directory was reported as complete")
	}
	refreshSearch(t, ix, "设备清查", 1)
	refreshSearch(t, refreshNew(t, cache), "设备清查", 1)
}

func TestFulltextRefreshPersistsAfterSaveFailure(t *testing.T) {
	root, cache := t.TempDir(), t.TempDir()
	path := filepath.Join(root, "A.ofd")
	refreshWrite(t, path, refreshFixture(t, "备查材料"))
	ix := refreshNew(t, cache)
	if r, err := ix.IndexDir(root, nil); err != nil || r.Indexed != 1 {
		t.Fatal(r, err)
	}
	refreshWrite(t, path, []byte("invalid OFD"))
	indexPath := filepath.Join(cache, "fulltext-index.json")
	previous := filepath.Join(cache, "backup.json")
	if err := os.Rename(indexPath, previous); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(indexPath, 0700); err != nil {
		t.Fatal(err)
	}
	r, err := ix.IndexDir(root, nil)
	if err != nil || r.Removed != 1 || !strings.Contains(r.Message, "未保存") {
		t.Fatal(r, err)
	}
	refreshSearch(t, ix, "备查材料", 0)
	if err := os.Remove(indexPath); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(previous, indexPath); err != nil {
		t.Fatal(err)
	}
	if err := ix.Flush(); err != nil {
		t.Fatal(err)
	}
	refreshSearch(t, refreshNew(t, cache), "备查材料", 0)
}

func TestFulltextRefreshLegacyIndexVerifiedOnRescan(t *testing.T) {
	cache, root := t.TempDir(), t.TempDir()
	path := filepath.Join(root, "收文.ofd")
	live := refreshFixture(t, "新卷宗")
	refreshWrite(t, path, live)
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	// Production v1 shape with the actual byte count and timestamp but stale text.
	legacy := map[string]any{"Version": 1, "Docs": []any{map[string]any{"Path": path, "Name": "收文.ofd", "Size": fi.Size(), "ModUnixNano": fi.ModTime().UnixNano(), "Pages": []string{"旧卷宗"}, "IndexedAt": "2025-01-01"}}}
	raw, err := json.Marshal(legacy)
	if err != nil {
		t.Fatal(err)
	}
	refreshWrite(t, filepath.Join(cache, "fulltext-index.json"), raw)
	ix := refreshNew(t, cache)
	refreshSearch(t, ix, "旧卷宗", 1)
	if r, err := ix.IndexDir(root, nil); err != nil || r.Indexed != 1 {
		t.Fatal(r, err)
	}
	refreshSearch(t, refreshNew(t, cache), "旧卷宗", 0)
	refreshSearch(t, refreshNew(t, cache), "新卷宗", 1)
	if r, err := ix.IndexDir(root, nil); err != nil || r.Skipped != 1 {
		t.Fatal(r, err)
	}
	if b, e := os.ReadFile(path); e != nil || !bytes.Equal(b, live) {
		t.Fatal("source changed")
	}
}

func TestFulltextRefreshPruneOnlineVsOffline(t *testing.T) {
	cache, base := t.TempDir(), t.TempDir()
	online := filepath.Join(base, "在用")
	offline := filepath.Join(base, "离线")
	for _, d := range []string{online, offline} {
		if err := os.Mkdir(d, 0700); err != nil {
			t.Fatal(err)
		}
		refreshWrite(t, filepath.Join(d, "合同.ofd"), refreshFixture(t, "合同索引"))
	}
	ix := refreshNew(t, cache)
	if r, e := ix.IndexDir(base, nil); e != nil || r.Indexed != 2 {
		t.Fatal(r, e)
	}
	if err := os.Remove(filepath.Join(online, "合同.ofd")); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(offline, filepath.Join(base, "临时名称")); err != nil {
		t.Fatal(err)
	}
	if n, e := ix.Prune(); e != nil || n != 1 {
		t.Fatal(n, e)
	}
	got := refreshNew(t, cache).Search("合同索引", 100)
	if got.Total != 1 || filepath.Dir(got.Hits[0].Path) != offline {
		t.Fatal(got)
	}
}

func TestFulltextRefreshRootReplacementRetainsAllOldEvidence(t *testing.T) {
	for _, mode := range []string{"recreated", "offline"} {
		t.Run(mode, func(t *testing.T) {
			base, cache := t.TempDir(), t.TempDir()
			root := filepath.Join(base, "root")
			if err := os.Mkdir(root, 0700); err != nil {
				t.Fatal(err)
			}
			a, b := filepath.Join(root, "a.ofd"), filepath.Join(root, "b.ofd")
			oldA, oldB, newA := refreshFixture(t, "rootoldalpha"), refreshFixture(t, "rootoldbeta"), refreshFixture(t, "rootnewgamma")
			refreshWrite(t, a, oldA)
			refreshWrite(t, b, oldB)
			ix := refreshNew(t, cache)
			if r, err := ix.IndexDir(root, nil); err != nil || r.Indexed != 2 {
				t.Fatal(r, err)
			}
			cachePath := filepath.Join(cache, "fulltext-index.json")
			before, err := os.ReadFile(cachePath)
			if err != nil {
				t.Fatal(err)
			}
			detached := filepath.Join(base, "detached")
			swapped := false
			_, err = ix.IndexDir(root, func(string) {
				if swapped {
					return
				}
				swapped = true
				if e := os.Rename(root, detached); e != nil {
					t.Fatal(e)
				}
				if mode == "recreated" {
					if e := os.Mkdir(root, 0700); e != nil {
						t.Fatal(e)
					}
					refreshWrite(t, a, newA)
				}
			})
			if err == nil || !swapped {
				t.Fatal("invalidated root claimed success")
			}
			after, err := os.ReadFile(cachePath)
			if err != nil || !bytes.Equal(before, after) {
				t.Fatal("invalidated root modified cache", err)
			}
			for _, fixture := range []struct {
				path  string
				bytes []byte
			}{
				{filepath.Join(detached, "a.ofd"), oldA}, {filepath.Join(detached, "b.ofd"), oldB},
			} {
				got, e := os.ReadFile(fixture.path)
				if e != nil || !bytes.Equal(got, fixture.bytes) {
					t.Fatal("original changed", e)
				}
			}
			refreshSearch(t, ix, "rootoldalpha", 1)
			refreshSearch(t, ix, "rootoldbeta", 1)
			refreshSearch(t, ix, "rootnewgamma", 0)
			reopen := refreshNew(t, cache)
			refreshSearch(t, reopen, "rootoldalpha", 1)
			refreshSearch(t, reopen, "rootoldbeta", 1)
			if mode == "recreated" {
				got, e := os.ReadFile(a)
				if e != nil || !bytes.Equal(got, newA) {
					t.Fatal("new original changed", e)
				}
				if r, e := ix.IndexDir(root, nil); e != nil || r.Indexed != 1 || r.Removed != 1 {
					t.Fatal("explicit valid refresh", r, e)
				}
				refreshSearch(t, ix, "rootoldalpha", 0)
				refreshSearch(t, ix, "rootoldbeta", 0)
				refreshSearch(t, ix, "rootnewgamma", 1)
				refreshSearch(t, refreshNew(t, cache), "rootnewgamma", 1)
			} else {
				if e := os.Rename(detached, root); e != nil {
					t.Fatal(e)
				}
				if r, e := ix.IndexDir(root, nil); e != nil || r.Failed != 0 || r.Skipped != 2 {
					t.Fatal("reconnected root", r, e)
				}
				refreshSearch(t, ix, "rootoldalpha", 1)
				refreshSearch(t, ix, "rootoldbeta", 1)
			}
		})
	}
}
