package core

import (
	"bytes"
	"crypto/sha256"
	"doctrans/desktop/internal/datadir"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Data-directory slot selection must preserve the real new whole-batch
// product records and their evidence, not just a populated directory.
func TestSixthStableSlotDeliveryPersistence(t *testing.T) {
	root := t.TempDir()
	mkdir := func(p string) string {
		t.Helper()
		if e := os.MkdirAll(p, 0700); e != nil {
			t.Fatal(e)
		}
		return p
	}
	put := func(p string, b []byte) {
		t.Helper()
		if e := os.WriteFile(p, b, 0600); e != nil {
			t.Fatal(e)
		}
	}
	slot := func(id string) string {
		p := filepath.Join(mkdir(filepath.Join(root, "slots", id)), "DocTrans.exe")
		put(p, []byte("synthetic executable, never run"))
		return p
	}
	a, b := slot(strings.Repeat("a", 32)), slot(strings.Repeat("b", 32))
	data := mkdir(filepath.Join(root, datadir.DataName))
	id := strings.Repeat("c", 32)
	put(filepath.Join(data, datadir.IdentityName), []byte(id+"\n"))
	l, e := datadir.Open(a, data, id)
	if e != nil {
		t.Fatal(e)
	}
	c, e := NewTaskCenter(l.Dir())
	if e != nil {
		l.Close()
		t.Fatal(e)
	}
	one := deliveryTestPDF(t, mkdir(filepath.Join(root, "source")), "原件一.pdf", 2)
	two := deliveryTestPDF(t, filepath.Join(root, "source"), "原件二.pdf", 1)
	h1, h2 := sha256.Sum256(mustReadScan(t, one.Path)), sha256.Sum256(mustReadScan(t, two.Path))
	job := deliveryTestRun(t, c, mkdir(filepath.Join(root, "products")), "merge", one, two)
	if job.WholeOutcome != "produced" || len(job.Products) != 1 || job.Products[0].Pages != 3 {
		t.Fatal(job)
	}
	review := deliveryTestReview(t, c, job.ID)
	if review.Inputs != 2 || review.Products != 1 || review.Matching != 1 {
		t.Fatal(review)
	}
	product := job.Products[0]
	productBytes := mustReadScan(t, product.Path)
	first := deliveryTestExport(t, c, job.ID, review, mkdir(filepath.Join(root, "receipts")), false)
	firstBytes := mustReadScan(t, first.Path)
	c.Close()
	l.Close()
	store := mustReadScan(t, filepath.Join(data, "tasks.json"))
	if bad, e := datadir.Open(b, data, strings.Repeat("d", 32)); e == nil || bad != nil {
		if bad != nil {
			bad.Close()
		}
		t.Fatal("wrong identity accepted")
	}
	if !bytes.Equal(store, mustReadScan(t, filepath.Join(data, "tasks.json"))) {
		t.Fatal("failed identity attempt modified task store")
	}
	l2, e := datadir.Open(b, data, id)
	if e != nil {
		t.Fatal(e)
	}
	defer l2.Close()
	c2, e := NewTaskCenter(l2.Dir())
	if e != nil {
		t.Fatal(e)
	}
	defer c2.Close()
	restored, ok := c2.Get(job.ID)
	if !ok || restored.WholeOutcome != "produced" || len(restored.Products) != 1 || restored.Products[0].SHA256 != product.SHA256 || restored.Products[0].Path != product.Path {
		t.Fatal("stable slot lost new persisted product evidence", restored)
	}
	second := deliveryTestReview(t, c2, job.ID)
	if second.Inputs != 2 || second.Products != 1 || second.Matching != 1 || second.Unresolved != 0 || second.Version != review.Version {
		t.Fatal("same task and bytes must remain verifiable after slot change", review, second)
	}
	next := deliveryTestExport(t, c2, job.ID, second, filepath.Join(root, "receipts"), false)
	if next.Path == first.Path || !bytes.Equal(firstBytes, mustReadScan(t, first.Path)) {
		t.Fatal("existing evidence overwritten")
	}
	if !bytes.Equal(productBytes, mustReadScan(t, product.Path)) || product.SHA256 != fmt.Sprintf("%x", sha256.Sum256(productBytes)) || sha256.Sum256(mustReadScan(t, one.Path)) != h1 || sha256.Sum256(mustReadScan(t, two.Path)) != h2 {
		t.Fatal("original or product altered")
	}
	for _, exe := range []string{a, b} {
		if _, e := os.Stat(filepath.Join(filepath.Dir(exe), datadir.DataName)); !os.IsNotExist(e) {
			t.Fatal("created false empty slot-local data", e)
		}
	}
	exportStage12Vector(t, "stable-slot-before.csv", firstBytes)
	exportStage12Vector(t, "stable-slot-after.csv", mustReadScan(t, next.Path))
	exportStage12Vector(t, "stable-slot-merge.pdf", productBytes)
	t.Log("real 2 input/3 page merge, persisted single SHA product and receipt survive explicit same stable data identity across two synthetic version slots; wrong identity fails closed, same review version, original/result/old CSV unchanged, no false slot-local store")
}
