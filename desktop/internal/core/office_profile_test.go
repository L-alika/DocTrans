package core

import (
	"bytes"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestOfficeProfileURLSpecialCharacters(t *testing.T) {
	p := filepath.Join(t.TempDir(), "profile # 100% 中文")
	got, err := officeProfileURL(p)
	if err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(got)
	want := filepath.ToSlash(p)
	if runtime.GOOS == "windows" {
		want = "/" + strings.TrimPrefix(want, "/")
	}
	if err != nil || u.Scheme != "file" || u.Host != "" || u.Path != want || u.Fragment != "" || u.RawQuery != "" ||
		!strings.Contains(got, "%23") || !strings.Contains(got, "%25") || !strings.Contains(got, "%20") {
		t.Fatalf("file URL did not round trip: url=%s decoded=%+v want=%q err=%v", got, u, want, err)
	}
}

func TestOfficeProfileOutsideDestinationAndCleaned(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX child fixture; actual Windows portable component tested separately")
	}
	root := t.TempDir()
	temp := filepath.Join(root, "temp # % 中文")
	if e := os.Mkdir(temp, 0700); e != nil {
		t.Fatal(e)
	}
	t.Setenv("TMPDIR", temp)
	p := filepath.Join(root, "sample.docx")
	original := []byte("synthetic input witness")
	if e := os.WriteFile(p, original, 0600); e != nil {
		t.Fatal(e)
	}
	pdf := filepath.Join(root, "fixture.pdf")
	data := scanFixturePDF(t, "", scanFixturePage{Image: scanFixtureJPEG(t, 32, 40, 80, false)})
	if e := os.WriteFile(pdf, data, 0600); e != nil {
		t.Fatal(e)
	}
	log := filepath.Join(root, "launches.txt")
	t.Setenv("OFFICE_TEST_LOG", log)
	t.Setenv("OFFICE_TEST_PDF", pdf)
	component := filepath.Join(root, "component")
	if e := os.Mkdir(component, 0700); e != nil {
		t.Fatal(e)
	}
	exe := filepath.Join(component, "soffice")
	cwd, e := os.Getwd()
	if e != nil {
		t.Fatal(e)
	}
	if e = os.Chdir(root); e != nil {
		t.Fatal(e)
	}
	defer func() {
		if e := os.Chdir(cwd); e != nil {
			t.Error(e)
		}
	}()
	script := `#!/bin/sh
printf '%s\n' "$4" >> "$OFFICE_TEST_LOG"
[ "$5" = --convert-to ] && [ "$6" = pdf ] && [ "$7" = --outdir ] && [ -f "$9" ] || exit 4
case "$OFFICE_TEST_MODE" in
good|good-relative) /bin/cp "$OFFICE_TEST_PDF" "$8/sample.pdf";;
missing) printf 'component left no product\n' >&2; exit 0;;
bad) printf 'component failed to load file\n' >&2; exit 3;;
large) /usr/bin/head -c 150000 /dev/zero >&2; printf 'end\n'; exit 0;;
esac
`
	if e := os.WriteFile(exe, []byte(script), 0700); e != nil {
		t.Fatal(e)
	}
	seen := map[string]bool{}
	for _, test := range []struct{ mode, want string }{{"good", ""}, {"good-relative", ""}, {"missing", "component left no product"}, {"bad", "component failed to load file"}, {"large", "LibreOffice"}} {
		t.Setenv("OFFICE_TEST_MODE", test.mode)
		work := filepath.Join(root, strings.Repeat("x", 80), strings.Repeat("y", 80), test.mode+string(rune('A'+len(seen))))
		if e := os.MkdirAll(work, 0700); e != nil {
			t.Fatal(e)
		}
		callInput, callWork := p, work
		if test.mode == "good-relative" {
			var e error
			callInput, e = filepath.Rel(root, p)
			if e != nil {
				t.Fatal(e)
			}
			callWork, e = filepath.Rel(root, work)
			if e != nil {
				t.Fatal(e)
			}
		}
		result, e := officeToPdf(exe, File{Path: callInput, Size: int64(len(original))}, callWork)
		if test.want == "" {
			if e != nil || result != filepath.Join(callWork, "lo-out", "sample.pdf") {
				t.Fatal(result, e)
			}
			b, e := os.ReadFile(result)
			if e != nil || !bytes.Equal(b, data) {
				t.Fatal("output changed", e)
			}
		} else if result != "" || e == nil || !strings.Contains(e.Error(), test.want) || len([]rune(e.Error())) > 1000 {
			t.Fatal("unbounded/no actionable error or a false product", result, e)
		}
		b, e := os.ReadFile(log)
		if e != nil {
			t.Fatal(e)
		}
		lines := strings.Split(strings.TrimSpace(string(b)), "\n")
		line := lines[len(lines)-1]
		prefix := "-env:UserInstallation="
		if !strings.HasPrefix(line, prefix) {
			t.Fatal(line)
		}
		u, e := url.Parse(strings.TrimPrefix(line, prefix))
		if e != nil || u.Fragment != "" || filepath.Dir(u.Path) != temp || !strings.HasPrefix(filepath.Base(u.Path), "dtlo-") || seen[u.Path] {
			t.Fatal("not independent short profile", u, e)
		}
		seen[u.Path] = true
		if _, e = os.Stat(u.Path); !os.IsNotExist(e) {
			t.Fatal("profile remains after child", u.Path, e)
		}
		b, e = os.ReadFile(p)
		if e != nil || !bytes.Equal(b, original) {
			t.Fatal("source changed", e)
		}
	}
	if len(seen) != 5 {
		t.Fatal(seen)
	}
}

// A child which never responds must time out within the requested bound
// and explain how to diagnose the component, not blame the original.
func TestOfficeTimeoutAdvice(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX controlled child fixture; real Windows timeout separately observed")
	}
	root := t.TempDir()
	exe := filepath.Join(root, "soffice")
	if e := os.WriteFile(exe, []byte("#!/bin/sh\nexec /bin/sleep 10\n"), 0700); e != nil {
		t.Fatal(e)
	}
	profile := filepath.Join(root, "profile")
	start := time.Now()
	_, e := runLibreOffice(exe, profile, "pdf", root, filepath.Join(root, "synthetic.docx"), 100*time.Millisecond)
	if e == nil || !strings.Contains(e.Error(), "转换超时") || !strings.Contains(e.Error(), "组件自检") || !strings.Contains(e.Error(), "系统临时目录") || !strings.Contains(e.Error(), "文档可读") || strings.Contains(e.Error(), "损坏") || time.Since(start) > 3*time.Second {
		t.Fatalf("wrong/unbounded timeout diagnosis: %v (%s)", e, time.Since(start))
	}
}
