// Synthetic-only Go bridge for the built Vue desktop browser acceptance.
// Reuses the actual Scanner, queue, session asset handler and export code.
// Not linked into or shipped with DocTrans.
package main

import (
	"doctrans/desktop/internal/core"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"time"
)

type request struct {
	ID      int
	Token   string
	Request core.DuplexRequest
}

func main() {
	if len(os.Args) != 3 {
		panic("expected synthetic fixture root and production frontend dist")
	}
	dir, dist := os.Args[1], os.Args[2]
	marker, e := os.ReadFile(filepath.Join(dir, "synthetic-only"))
	if e != nil || string(marker) != "duplex-fixtures" {
		panic("only synthetic fixture root allowed")
	}
	out := filepath.Join(dir, "exports")
	if e = os.Mkdir(out, 0700); e != nil {
		panic(e)
	}
	q := core.NewQueue()
	defer q.Close()
	s := new(core.Scanner)
	sets := [][]string{{"front.pdf", "back-reverse.pdf"}, {"front-equal.pdf", "back-same.pdf"}, {"front.pdf", "back-short.pdf"}, {"front.pdf", "signed.pdf"}, {"front.pdf", "encrypted.pdf"}}
	for _, names := range sets {
		paths := []string{filepath.Join(dir, names[0]), filepath.Join(dir, names[1])}
		id, e := q.Submit("合成扫描", func(j *core.Job) { s.Scan(j, paths) })
		if e != nil {
			panic(e)
		}
		deadline := time.Now().Add(5 * time.Second)
		for {
			v, e := q.Inputs(id)
			if e == nil && len(v) == 2 {
				break
			}
			if time.Now().After(deadline) {
				panic("synthetic scan failed")
			}
			time.Sleep(time.Millisecond)
		}
	}
	d := new(core.DuplexSessions)
	mux := http.NewServeMux()
	respond := func(w http.ResponseWriter, value any, err error) {
		w.Header().Set("Content-Type", "application/json")
		problem := ""
		if err != nil {
			problem = err.Error()
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"value": value, "error": problem})
	}
	mux.HandleFunc("/bridge/tasks", func(w http.ResponseWriter, r *http.Request) { respond(w, q.States(), nil) })
	mux.HandleFunc("/bridge/page", func(w http.ResponseWriter, r *http.Request) {
		id, _ := strconv.Atoi(r.URL.Query().Get("id"))
		respond(w, q.Page(id, 0), nil)
	})
	mux.HandleFunc("/bridge/command", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" {
			http.NotFound(w, r)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 4096)
		var in request
		if e := json.NewDecoder(r.Body).Decode(&in); e != nil {
			respond(w, nil, e)
			return
		}
		switch r.URL.Query().Get("op") {
		case "inspect":
			v, e := d.Inspect(q, in.ID)
			respond(w, v, e)
		case "export":
			v, e := d.Export(q, in.ID, in.Token, in.Request, out)
			respond(w, v, e)
		case "close":
			d.Close(in.Token)
			respond(w, nil, nil)
		default:
			respond(w, nil, errors.New("unknown synthetic command"))
		}
	})
	mux.Handle("/", http.FileServer(http.Dir(dist)))
	listener, e := net.Listen("tcp", "127.0.0.1:0")
	if e != nil {
		panic(e)
	}
	fmt.Println("http://" + listener.Addr().String())
	if e = http.Serve(listener, d.AssetHandler(q, mux)); e != nil {
		panic(e)
	}
}
