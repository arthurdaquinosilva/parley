package plumb

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestTarget(t *testing.T) {
	for in, want := range map[string]string{
		"https://ada:s3cret@a.dev:8443/x/y;sid=1?token=s3cret#f": "https://a.dev:8443/x/y",
		"http://a.dev": "http://a.dev/",
		"ftp://a.dev":  "",
	} {
		if got, err := Target(in); got != want || (err != nil) != (want == "") {
			t.Errorf("%s: %q %v", in, got, err)
		}
	}
}

// The answers are saved from plumb 0.3.0's demo.
func TestParse(t *testing.T) {
	for name, want := range map[string]struct {
		status Status
		broken string
	}{"shop": {Fine, ""}, "hotel": {Broken, "TLS"}, "missing": {Broken, "DNS"}, "firewall": {Broken, "TCP"}} {
		b, err := os.ReadFile(filepath.Join("testdata", name+".json"))
		if err != nil {
			t.Fatal(err)
		}
		r, err := Parse(b)
		if err != nil || r.Status != want.status || len(r.Layers) != 6 || r.Summary == "" {
			t.Errorf("%s: %+v %v", name, r, err)
			continue
		}
		broken := ""
		for _, l := range r.Layers {
			if l.Status == Broken {
				broken = l.Name
				break
			}
		}
		if broken != want.broken {
			t.Errorf("%s: %q is broken", name, broken)
		}
	}
	for _, bad := range []string{"", "{}", "[]", `{"verdict":{"Layers":[]}}`} {
		if _, err := Parse([]byte(bad)); err == nil {
			t.Errorf("%q: no error", bad)
		}
	}
}

func TestWhy(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	if _, err := Why(context.Background(), "https://a.dev"); !errors.Is(err, ErrMissing) {
		t.Errorf("without plumb: %v", err)
	}
	answer, err := filepath.Abs("testdata/firewall.json")
	if err != nil {
		t.Fatal(err)
	}
	script := "#!/bin/sh\necho \"$@\" > " + dir + "/args\n/bin/cat " + answer + "\nexit 1\n"
	if err := os.WriteFile(filepath.Join(dir, "plumb"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	r, err := Why(context.Background(), "https://ada:s3cret@a.dev/x?token=s3cret")
	if err != nil || r.Status != Broken {
		t.Errorf("%+v %v", r, err)
	}
	args, _ := os.ReadFile(filepath.Join(dir, "args"))
	if strings.TrimSpace(string(args)) != "why --json https://a.dev/x" {
		t.Errorf("plumb was told %q", args)
	}
	if err := os.WriteFile(filepath.Join(dir, "plumb"), []byte("#!/bin/sh\necho 'plumb: no' >&2\nexit 2\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := Why(context.Background(), "https://a.dev/"); err == nil || !strings.Contains(err.Error(), "plumb: no") {
		t.Errorf("%v", err)
	}
}

func FuzzParse(f *testing.F) {
	f.Add([]byte(`{"verdict":{"Status":3,"Summary":"\u001b[31m","Layers":[{"Status":9}]}}`))
	f.Fuzz(func(t *testing.T, b []byte) {
		if r, err := Parse(b); err == nil && strings.Contains(r.Summary, "\x1b") {
			t.Fatal("not clean")
		}
	})
}
