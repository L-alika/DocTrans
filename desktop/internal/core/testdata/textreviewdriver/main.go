// Offline test adapter limited to two named synthetic files in a temp dir.
// Runs the actual Go scan queue, text reader and TXT exporter.
package main

import (
	"doctrans/desktop/internal/core"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

func main() {
	if len(os.Args) != 2 {
		panic("expected synthetic fixture directory")
	}
	var req struct {
		Op, Kind, Version string
		Page              int
	}
	if err := json.NewDecoder(os.Stdin).Decode(&req); err != nil {
		panic(err)
	}
	dir := os.Args[1]
	var filename string
	switch req.Kind {
	case "PDF":
		filename = "fixture.pdf"
	case "OFD":
		filename = "fixture.ofd"
	default:
		panic("unknown source")
	}
	q := core.NewQueue()
	defer q.Close()
	scanner := &core.Scanner{DataDir: dir}
	id, e := q.Submit(filename, func(j *core.Job) { scanner.Scan(j, []string{filepath.Join(dir, filename)}) })
	if e != nil {
		panic(e)
	}
	for until := time.Now().Add(5 * time.Second); time.Now().Before(until); {
		if states := q.States(); len(states) > 0 && states[0].Status == "done" {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	var value any
	switch req.Op {
	case "read", "copy":
		value, e = q.ReviewTextPage(id, req.Page, req.Version)
	case "export":
		value, e = q.ExportTextReview(id, req.Version, req.Page, dir, &core.TextReviewExportRequest{}, nil)
	default:
		e = fmt.Errorf("unknown operation")
	}
	resp := map[string]any{"value": value}
	if e != nil {
		resp["error"] = e.Error()
	}
	if e = json.NewEncoder(os.Stdout).Encode(resp); e != nil {
		panic(e)
	}
}
