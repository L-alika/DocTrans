// Offline test harness for the actual Go scan queue and page-number API.
// The only accepted PDF path and output directory are the supplied synthetic
// fixture directory. No installed converter, external service, or user files.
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
		panic("expected fixture directory")
	}
	dir := os.Args[1]
	var r struct {
		Op, Version string
		Opts        core.PageNumberOptions
	}
	if e := json.NewDecoder(os.Stdin).Decode(&r); e != nil {
		panic(e)
	}
	q := core.NewQueue()
	defer q.Close()
	scanner := &core.Scanner{DataDir: dir}
	id, e := q.Submit("fixture.pdf", func(j *core.Job) { scanner.Scan(j, []string{filepath.Join(dir, "fixture.pdf")}) })
	if e != nil {
		panic(e)
	}
	for until := time.Now().Add(3 * time.Second); time.Now().Before(until); {
		if len(q.States()) > 0 && q.States()[0].Status == "done" {
			break
		}
		time.Sleep(time.Millisecond * 5)
	}
	var out any
	var err error
	switch r.Op {
	case "inspect":
		out, err = q.PageNumberInfo(id)
	case "submit":
		out, err = q.NumberPages(id, r.Version, r.Opts, dir)
	default:
		err = fmt.Errorf("unknown op")
	}
	o := map[string]any{"value": out}
	if err != nil {
		o["error"] = err.Error()
	}
	if e = json.NewEncoder(os.Stdout).Encode(o); e != nil {
		panic(e)
	}
}
