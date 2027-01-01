// Test-only native adapter for the Vue browser test. All I/O is restricted to
// the harness's newly created temporary directory. No real file picker,
// installed Office/OCR engine, desktop user data, or web service is involved.
package main

import (
	"doctrans/desktop/internal/core"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"time"
)

type request struct {
	Op, Action, Revision string
	Preset               core.ConversionPreset
	ID                   int
	Spec                 core.BatchSpec
}

func run(dir string, q request) (any, error) {
	switch q.Op {
	case "init":
		for i, n := range []string{"上午原件.png", "下午原件.png"} {
			p := filepath.Join(dir, n)
			f, e := os.OpenFile(p, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
			if e != nil {
				return nil, e
			}
			img := image.NewRGBA(image.Rect(0, 0, 120+i*20, 80))
			for y := 0; y < 80; y++ {
				for x := 0; x < img.Bounds().Dx(); x++ {
					img.Set(x, y, color.RGBA{uint8(x), uint8(y), 19, 255})
				}
			}
			e = png.Encode(f, img)
			c := f.Close()
			if e != nil || c != nil {
				return nil, errors.Join(e, c)
			}
		}
		return true, nil
	case "read":
		return core.ConversionPresets(dir)
	case "change":
		return core.ChangeConversionPreset(dir, q.Action, q.Revision, q.Preset)
	case "submit":
		if q.Spec.Op != "process" || (q.ID != 1 && q.ID != 2) {
			return nil, errors.New("fixture accepts only explicit image processing")
		}
		c, e := core.NewTaskCenter(dir)
		if e != nil {
			return nil, e
		}
		defer c.SuspendAll()
		n := []string{"上午原件.png", "下午原件.png"}[q.ID-1]
		p := filepath.Join(dir, n)
		st, e := os.Stat(p)
		if e != nil {
			return nil, e
		}
		t, e := c.Create(n, q.Spec, []core.File{{Path: p, Kind: "图片", Size: st.Size()}}, dir, false, "manual")
		if e != nil {
			return nil, e
		}
		if e = c.Start(t.ID); e != nil {
			return nil, e
		}
		for end := time.Now().Add(10 * time.Second); time.Now().Before(end); {
			t, _ = c.Get(t.ID)
			if t.Status == "done" {
				return t, nil
			}
			if t.Status == "failed" {
				return nil, fmt.Errorf("task failed: %s", t.Message)
			}
			time.Sleep(10 * time.Millisecond)
		}
		return nil, errors.New("fixture task timed out")
	default:
		return nil, errors.New("unknown operation")
	}
}
func main() {
	if len(os.Args) != 2 {
		panic("expected synthetic data directory")
	}
	var q request
	d := json.NewDecoder(os.Stdin)
	d.DisallowUnknownFields()
	if e := d.Decode(&q); e != nil {
		panic(e)
	}
	r, e := run(os.Args[1], q)
	o := map[string]any{"value": r}
	if e != nil {
		o["error"] = e.Error()
	}
	if e := json.NewEncoder(os.Stdout).Encode(o); e != nil {
		panic(e)
	}
}
