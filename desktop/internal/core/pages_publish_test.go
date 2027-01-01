package core

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
)

func TestPageProductPublishedOnlyAfterComplete(t *testing.T) {
	dir := t.TempDir()
	final := filepath.Join(dir, "pages.pdf")
	data := featurePDF("")
	size, err := publishPageProduct(dir, 1, func(w io.Writer) error {
		mid := len(data) / 2
		if _, err := w.Write(data[:mid]); err != nil {
			return err
		}
		if _, err := os.Stat(final); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("partial data exposed under final name: %v", err)
		}
		_, err := w.Write(data[mid:])
		return err
	})
	actual, readErr := os.ReadFile(final)
	if err != nil || readErr != nil || size != int64(len(data)) || !bytes.Equal(actual, data) {
		t.Fatal("invalid publication", size, err, readErr)
	}
	files, err := os.ReadDir(dir)
	if err != nil || len(files) != 1 || files[0].Name() != "pages.pdf" {
		t.Fatal("unexpected temporary file", files, err)
	}
}

func TestPageProductFailureDoesNotPublish(t *testing.T) {
	for _, tc := range []struct {
		name  string
		count int
		write func(io.Writer) error
	}{
		{"interrupted", 1, func(w io.Writer) error {
			if _, e := w.Write([]byte("%PDF-")); e != nil {
				return e
			}
			return io.ErrShortWrite
		}},
		{"truncated", 1, func(w io.Writer) error { _, err := w.Write([]byte("%PDF-1.7")); return err }},
		{"wrongPageCount", 2, func(w io.Writer) error { _, err := w.Write(featurePDF("")); return err }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			if _, err := publishPageProduct(dir, tc.count, tc.write); err == nil {
				t.Fatal("incomplete export accepted")
			}
			items, err := os.ReadDir(dir)
			if err != nil || len(items) != 0 {
				t.Fatal("temporary or final product left", items, err)
			}
		})
	}
}

func TestPageProductLeavesExistingDestination(t *testing.T) {
	dir := t.TempDir()
	final := filepath.Join(dir, "pages.pdf")
	const other = "independent file"
	_, err := publishPageProduct(dir, 1, func(w io.Writer) error {
		if err := os.WriteFile(final, []byte(other), 0600); err != nil {
			return err
		}
		_, err := w.Write(featurePDF(""))
		return err
	})
	if !errors.Is(err, os.ErrExist) {
		t.Fatal("expected named conflict", err)
	}
	data, err := os.ReadFile(final)
	if err != nil || string(data) != other {
		t.Fatal("destination changed", err)
	}
	files, err := os.ReadDir(dir)
	if err != nil || len(files) != 1 || files[0].Name() != "pages.pdf" {
		t.Fatal("unexpected temporary file", files, err)
	}
}
