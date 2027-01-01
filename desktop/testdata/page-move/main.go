// Test adapter for the frontend page-organizer acceptance. This is not linked
// into the desktop app. Native directory picking is replaced by a test folder;
// the scanner, queue, preview handler, version check and PDF writer are real.
package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"time"

	"doctrans/desktop/internal/core"
)

type request struct {
	Operation string
	Version   string
	Edits     []core.Edit
}
type reply struct {
	Version string
	Data    []byte
	Result  core.Result
	Error   string
}

func run() (reply, error) {
	if len(os.Args) != 3 {
		return reply{}, errors.New("expected synthetic input and isolated result root")
	}
	var r request
	if err := json.NewDecoder(os.Stdin).Decode(&r); err != nil {
		return reply{}, err
	}
	q := core.NewQueue()
	defer q.Close()
	s := new(core.Scanner)
	id, err := q.Submit("合成页面夹具", func(j *core.Job) { s.Scan(j, []string{os.Args[1]}) })
	if err != nil {
		return reply{}, err
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		items, err := q.Inputs(id)
		if err == nil && len(items) == 1 {
			break
		}
		if time.Now().After(deadline) {
			return reply{}, errors.New("synthetic PDF scan did not finish")
		}
		time.Sleep(2 * time.Millisecond)
	}
	switch r.Operation {
	case "preview":
		w := httptest.NewRecorder()
		q.Preview(w, httptest.NewRequest("GET", fmt.Sprintf("/preview/%d", id), nil))
		if w.Code != 200 {
			return reply{}, fmt.Errorf("preview failed: %d", w.Code)
		}
		return reply{Version: w.Header().Get("X-Document"), Data: w.Body.Bytes()}, nil
	case "export":
		if !filepath.IsAbs(os.Args[2]) {
			return reply{}, errors.New("expected absolute synthetic output directory")
		}
		result, err := q.Export(id, r.Version, r.Edits, os.Args[2])
		return reply{Result: result}, err
	default:
		return reply{}, errors.New("unknown test operation")
	}
}
func main() {
	v, err := run()
	if err != nil {
		v.Error = err.Error()
	}
	if err := json.NewEncoder(os.Stdout).Encode(v); err != nil {
		os.Exit(1)
	}
}
