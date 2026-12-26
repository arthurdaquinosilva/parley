package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/arthurdaquinosilva/parley/internal/demo"
	"github.com/arthurdaquinosilva/parley/internal/request"
	"github.com/arthurdaquinosilva/parley/internal/secret"
)

var update = flag.Bool("update", false, "write the golden files")

// result is what a run printed.
type result struct {
	code     int
	out, err string
}

// place gives a test a folder, a home and a state of its own.
func place(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	for _, n := range []string{"HOME", "XDG_CONFIG_HOME", "XDG_STATE_HOME"} {
		t.Setenv(n, filepath.Join(dir, strings.ToLower(n)))
	}
	for _, n := range []string{"http_proxy", "https_proxy", "HTTPS_PROXY", "all_proxy", "ALL_PROXY", "NO_COLOR"} {
		t.Setenv(n, "")
	}
	work := filepath.Join(dir, "work")
	if err := os.MkdirAll(work, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Chdir(work)
	// A plumb that measures nothing, and writes down what it is told.
	answer, err := os.ReadFile(filepath.Join(here, "../../internal/plumb/testdata/shop.json"))
	if err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(dir, "bin")
	if err := os.MkdirAll(bin, 0o700); err != nil {
		t.Fatal(err)
	}
	script := "#!/bin/sh\necho \"$@\" >> " + dir + "/plumb-args\ncat <<'END'\n" + string(answer) + "\nEND\n"
	if err := os.WriteFile(filepath.Join(bin, "plumb"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+":/usr/bin:/bin")
	return work
}

var here, _ = os.Getwd()

func parley(t *testing.T, change func(*app), args ...string) result {
	t.Helper()
	var out, errs bytes.Buffer
	a := &app{ctx: context.Background(), in: strings.NewReader(""), out: &out, err: &errs, store: &secret.Memory{},
		demoServer:   &demo.Server{Now: func() time.Time { return time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC) }},
		readPassword: func(string) (string, error) { return "", errors.New("no terminal") }}
	if change != nil {
		change(a)
	}
	code := a.run(args)
	return result{code, out.String(), errs.String()}
}

func terminal(a *app) { a.outTTY, a.errTTY = true, true }

func TestGolden(t *testing.T) {
	golden, err := filepath.Abs("testdata")
	if err != nil {
		t.Fatal(err)
	}
	place(t)
	for name, c := range map[string]struct {
		tty  bool
		args []string
	}{
		"json-tty":    {true, []string{"shop.example/users/7"}},
		"json-pipe":   {false, []string{"shop.example/users/7"}},
		"redirect":    {true, []string{"-L", "shop.example/old"}},
		"error":       {true, []string{"shop.example/broken"}},
		"head-pipe":   {false, []string{"-I", "shop.example/users/7"}},
		"error-pipe":  {false, []string{"shop.example/broken"}},
		"refused":     {true, []string{"refused.example"}},
		"binary":      {true, []string{"shop.example/logo.png"}},
		"events":      {true, []string{"shop.example/events"}},
		"html":        {true, []string{"shop.example"}},
		"body":        {true, []string{"--body", "shop.example/users"}},
		"sent":        {true, []string{"--sent", "POST", "shop.example/login", "user=ada", "password=$DEMO_PASSWORD"}},
		"whole":       {false, []string{"--json", "shop.example/users/7"}},
		"why":         {true, []string{"why", "shop.example/orders"}},
		"why-expired": {true, []string{"why", "expired.example"}},
		"curl":        {false, []string{"--curl", "POST", "shop.example/login", "user=ada", "password=$DEMO_PASSWORD"}},
		"run":         {false, []string{"run", "shop.http", "me"}},
		"run-which":   {false, []string{"run", "shop.http"}},
		"test":        {false, []string{"test", "shop.http"}},
		"production":  {false, []string{"test", "--env", "production", "shop.http"}},
		"history":     {false, []string{"history", "users"}},
		"diff":        {false, []string{"history", "diff", "1", "13"}},
		"help":        {false, []string{"--help"}},
	} {
		t.Run(name, func(t *testing.T) {
			r := parley(t, func(a *app) { a.outTTY, a.errTTY = c.tty, c.tty }, append(c.args[:len(c.args):len(c.args)], "--demo")...)
			got := fmt.Sprintf("$ parley %s\n%s\n--- stderr\n%s--- exit %d\n", strings.Join(c.args, " "), r.out, r.err, r.code)
			got = regexp.MustCompile(`\d\d\d\d-\d\d-\d\d \d\d:\d\d`).ReplaceAllString(got, "DATE TIME") // the local zone
			path := filepath.Join(golden, name+".golden")
			if *update {
				if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			want, _ := os.ReadFile(path)
			if got != string(want) {
				t.Errorf("got\n%s\nwant\n%s", got, want)
			}
		})
	}
}

func TestMistakes(t *testing.T) {
	place(t)
	for _, args := range [][]string{{"--nope", "a.dev"}, {"--junit", "x", "a.dev"}, {"--tab", "x"}, {"--json", "--body", "a.dev"}, {"--env"}, {"--body=1", "a.dev"},
		{"run"}, {"run", "none.http"}, {"test"}, {"test", "none.http"}, {"history", "show", "9"}, {"secret", "set"}, {"secret", "set", "a-b"}, {"completion", "tcsh"},
		{"config", "x"}, {"--config", "none", "a.dev"}, {"why", "-o", "x", "a.dev"}, {"a.dev", "x"}, {"curl"}, {"--theme", "pink", "a.dev"}, {"-O", "a.dev/"}, {"--save", "x", "a.dev"}, {"a.dev/$NOPE"}} {
		if r := parley(t, nil, args...); r.code != exitUsage || r.out != "" || !strings.HasPrefix(r.err, "parley: ") {
			t.Errorf("%q: %+v", args, r)
		}
	}
	if r := parley(t, nil, "--version"); r.code != 0 || r.out != "parley "+version+"\n" {
		t.Errorf("%+v", r)
	}
}

func TestOwnFlags(t *testing.T) {
	for in, want := range map[string]string{
		"--json GET a.dev x=1":           "send json|GET a.dev x=1",
		"GET a.dev x=1 --json":           "send json|GET a.dev x=1",
		"a.dev -H --json -m 5 --body":    "send body|a.dev -H --json -m 5",
		"a.dev -sH --json":               "send |a.dev -sH --json",
		"a.dev -- --json":                "send |a.dev -- --json",
		"--body curl a.dev --json {}":    "send body|curl a.dev --json {}",
		"why --json curl a.dev --json 1": "why json|curl a.dev --json 1",
		"--ui GET a.dev":                 "ui |GET a.dev",
		"--env dev":                      "ui env|",
		"test a.http --env=dev":          "test env|a.http",
		"GET test":                       "send |GET test",
		"--env test run a.http":          "run env|a.http",
		"--json why a.dev":               "why json|a.dev",
	} {
		o, err := parseArgs(strings.Fields(in))
		if err != nil {
			t.Errorf("%s: %v", in, err)
		}
		given := ""
		for n := range o.given {
			given += n
		}
		if got := o.sub + " " + given + "|" + strings.Join(o.args, " "); got != want {
			t.Errorf("%s: %q, want %q", in, got, want)
		}
	}
}

// What comes out of a pipe is what curl gives, byte for byte.
func TestLikeCurl(t *testing.T) {
	curl, err := exec.LookPath("curl")
	if err != nil {
		t.Skip("no curl")
	}
	place(t)
	bodies := map[string]string{"/json": "{\"a\": 1,\r\n \"b\":2}", "/esc": "a\x1b[31mb\x00\xff\n\n", "/empty": "", "/large": strings.Repeat("0123456789abcdef\n", 200_000), "/missing": "gone\n"}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/missing" {
			w.WriteHeader(404)
		}
		if r.Method == "POST" {
			io.Copy(w, r.Body)
			return
		}
		io.WriteString(w, bodies[r.URL.Path])
	}))
	defer srv.Close()
	for _, args := range [][]string{{"/json"}, {"/esc"}, {"/empty"}, {"/large"}, {"/missing"}, {"/x", "--data-binary", "a\nb\x01"}, {"/json", "-I"}} {
		args[0] = srv.URL + args[0]
		want, err := exec.Command(curl, append([]string{"-s"}, args...)...).Output()
		if err != nil {
			t.Fatal(err)
		}
		r := parley(t, nil, append([]string{"curl"}, args...)...)
		if args[len(args)-1] == "-I" { // the headers, in no order that matters
			lines := func(s string) string {
				l := strings.Split(strings.TrimSpace(strings.ReplaceAll(s, "\r", "")), "\n")
				slices.Sort(l)
				return strings.Join(slices.DeleteFunc(l, func(s string) bool { return strings.HasPrefix(s, "Date:") }), "\n")
			}
			r.out, want = lines(r.out), []byte(lines(string(want)))
		}
		if r.out != string(want) {
			t.Errorf("%q: %d bytes, curl has %d", args, len(r.out), len(want))
		}
	}
}

func TestExitCodes(t *testing.T) {
	place(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/500":
			w.WriteHeader(500)
		case "/302":
			w.Header().Set("Location", "/")
			w.WriteHeader(302)
		case "/cut":
			w.Header().Set("Content-Length", "100")
			io.WriteString(w, "half")
		}
	}))
	defer srv.Close()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	closed := l.Addr().String()
	l.Close()
	for url, want := range map[string]int{srv.URL: 0, srv.URL + "/302": 0, srv.URL + "/500": 1, srv.URL + "/cut": 2, closed: 2} {
		for _, flag := range []string{"--body", "--json"} {
			for _, tty := range []bool{false, true} {
				if r := parley(t, func(a *app) { a.outTTY, a.errTTY = tty, tty }, flag, url); r.code != want {
					t.Errorf("%s %s: exit %d, want %d (%s)", flag, url, r.code, want, r.err)
				}
			}
		}
	}
}

type broken struct{}

func (broken) Write([]byte) (int, error) { return 0, errors.New("the disk is full") }

func TestBrokenOutput(t *testing.T) {
	place(t)
	for _, tty := range []bool{true, false} {
		r := parley(t, func(a *app) { a.out, a.outTTY = broken{}, tty }, "--demo", "shop.example/users/7")
		if r.code != exitNoResponse || !strings.Contains(r.err, "the disk is full") {
			t.Errorf("%+v", r)
		}
	}
}

func TestDownload(t *testing.T) {
	dir := place(t)
	content := strings.Repeat("abcdefghij", 5000)
	ranges := true
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/none" {
			w.WriteHeader(404)
			io.WriteString(w, "no such file")
			return
		}
		if !ranges {
			io.WriteString(w, content)
			return
		}
		http.ServeContent(w, r, "f.bin", time.Time{}, strings.NewReader(content))
	}))
	defer srv.Close()
	check := func(name, want string) {
		t.Helper()
		if b, _ := os.ReadFile(filepath.Join(dir, name)); string(b) != want {
			t.Errorf("%s has %d bytes, want %d", name, len(b), len(want))
		}
	}
	write := func(name, s string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if r := parley(t, terminal, "-O", srv.URL+"/f.bin"); r.code != 0 || r.out != "" {
		t.Errorf("%+v", r)
	}
	check("f.bin", content)
	write("half", content[:12345])
	if r := parley(t, nil, "-C", "-", "-o", "half", srv.URL+"/f.bin"); r.code != 0 {
		t.Errorf("%+v", r)
	}
	check("half", content)
	if r := parley(t, nil, "-C", "-", "-o", "half", srv.URL+"/f.bin"); r.code != 0 || !strings.Contains(r.err, "complete already") {
		t.Errorf("%+v", r)
	}
	check("half", content)
	ranges = false
	write("half", "xx")
	if r := parley(t, nil, "-C", "-", "-o", "half", srv.URL+"/f.bin"); r.code != 0 || !strings.Contains(r.err, "starts again") {
		t.Errorf("%+v", r)
	}
	check("half", content)
	write("keep", "old")
	if r := parley(t, nil, "-o", "keep", srv.URL+"/none"); r.code != 1 || !strings.Contains(r.err, "no such file") || r.out != "" {
		t.Errorf("%+v", r)
	}
	check("keep", "old")
	if r := parley(t, nil, "-o", "no/such/dir", srv.URL+"/f.bin"); r.code != exitUsage {
		t.Errorf("%+v", r)
	}
	if r := parley(t, nil, "-o", "-", srv.URL+"/f.bin"); r.out != content {
		t.Errorf("-o -: %d bytes", len(r.out))
	}
}

func TestFiles(t *testing.T) {
	dir := place(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/fail" {
			w.WriteHeader(503)
		}
		fmt.Fprintf(w, `{"method": %q, "id": 5}`, r.Method)
	}))
	defer srv.Close()
	write := func(name, s string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("http-client.env.json", `{"dev": {"host": "`+srv.URL+`"}, "prod": {"host": "`+srv.URL+`"}}`)
	write("a.http", "# @name a\n# @expect json $.id == 5\nGET {{host}}\n###\n# @name w\nPOST {{host}}/{{a.response.body.$.id}}\n")
	write("b.http", "# @name f\n# @expect status 200\nGET {{host}}/fail\n###\nGET {{host}}/{{f.response.body.$.id}}\n")
	write("c.http", "GET 127.0.0.1:1/\n")

	if r := parley(t, nil, "test", "--env", "dev", "a.http"); r.code != 0 || !strings.Contains(r.out, "2 of 2 passed") {
		t.Errorf("%+v", r)
	}
	r := parley(t, nil, "test", "--env", "dev", "a.http", "b.http", "--junit", "out.xml")
	if r.code != 1 || !strings.Contains(r.out, "2 of 4 passed, 1 failed, 1 not sent") {
		t.Errorf("%+v", r)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "out.xml")); !strings.Contains(string(b), `tests="2" failures="1" errors="0" skipped="1"`) {
		t.Errorf("%s", b)
	}
	if r := parley(t, nil, "test", "c.http"); r.code != 2 {
		t.Errorf("%+v", r)
	}
	if r := parley(t, nil, "test", "a.http"); r.code != 3 || !strings.Contains(r.out, "choose an environment (dev, prod)") {
		t.Errorf("%+v", r)
	}
	// Production asks.
	if r := parley(t, nil, "run", "--env", "prod", "a.http", "w"); r.code != 3 || r.out != "" {
		t.Errorf("wrote to production: %+v", r)
	}
	ask := func(answer string) result {
		return parley(t, func(a *app) { a.inTTY, a.errTTY, a.in = true, true, strings.NewReader(answer) }, "run", "--env", "prod", "a.http", "w")
	}
	if r := ask("\n"); r.code != 3 || !strings.Contains(r.err, "This writes to production (prod). Send POST "+srv.URL+"/5? [y/N]") {
		t.Errorf("%+v", r)
	}
	if r := ask("y\n"); r.code != 0 || !strings.Contains(r.out, "POST") {
		t.Errorf("%+v", r)
	}
	if r := parley(t, nil, "run", "--env", "prod", "--yes", "a.http", "w"); r.code != 0 {
		t.Errorf("%+v", r)
	}
	// Saving, and sending what was saved.
	if r := parley(t, nil, "--save", "new.http:mine", "PUT", srv.URL, "a=1"); r.code != 0 {
		t.Errorf("%+v", r)
	}
	if r := parley(t, nil, "run", "new.http", "mine"); r.code != 0 || !strings.Contains(r.out, "PUT") {
		t.Errorf("%+v", r)
	}
	// The history has it, and sends it again.
	if r := parley(t, nil, "history", "PUT"); r.code != 0 || !strings.Contains(r.out, "PUT "+srv.URL) {
		t.Errorf("%+v", r)
	}
	if r := parley(t, nil, "history", "send", "1"); r.code != 0 || !strings.Contains(r.out, "PUT") {
		t.Errorf("%+v", r)
	}
	if r := parley(t, nil, "history", "--body", "show", "1"); r.out != `{"method": "PUT", "id": 5}` {
		t.Errorf("%+v", r)
	}
	before := parley(t, nil, "history").out
	parley(t, nil, "--no-history", srv.URL)
	if after := parley(t, nil, "history").out; after != before {
		t.Errorf("--no-history: %s", after)
	}
	if r := parley(t, nil, "history", "clear"); r.code != 0 || parley(t, nil, "history").out != "" {
		t.Errorf("%+v", r)
	}
}

func TestSecretCommand(t *testing.T) {
	place(t)
	store := &secret.Memory{}
	with := func(in string) func(*app) {
		return func(a *app) { a.store, a.in = store, strings.NewReader(in) }
	}
	if r := parley(t, with("s3cret\n"), "secret", "set", "MY_TOKEN"); r.code != 0 || strings.Contains(r.out+r.err, "s3cret") {
		t.Errorf("%+v", r)
	}
	if v, _ := store.Get("MY_TOKEN"); v != "s3cret" {
		t.Errorf("kept %q", v)
	}
	if r := parley(t, with(""), "secret", "check", "MY_TOKEN"); r.code != 0 || !strings.Contains(r.out, "from the keychain") || strings.Contains(r.out, "s3cret") {
		t.Errorf("%+v", r)
	}
	if r := parley(t, with(""), "secret", "delete", "MY_TOKEN"); r.code != 0 {
		t.Errorf("%+v", r)
	}
	if r := parley(t, with(""), "secret", "check", "MY_TOKEN"); r.code != exitUsage {
		t.Errorf("%+v", r)
	}
	store.Err = errors.New("no keychain here: use the environment or .env")
	if r := parley(t, with("x"), "secret", "set", "MY_TOKEN"); r.code != exitUsage || !strings.Contains(r.err, "no keychain here") {
		t.Errorf("%+v", r)
	}
}

// Known secrets go through every way out, and are in none of them.
func TestNoLeaks(t *testing.T) {
	dir := place(t)
	secrets := map[string]string{"env": "env-S3CRET-1", "dotenv": "dot-S3CRET-2", "keychain": "key-S3CRET-3", "literal": "lit-S3CRET-4", "url": "url-S3CRET-5",
		"query": "qry-S3CRET-6", "cookie": "cok-S3CRET-7", "field": "fld-S3CRET-8", "server": "srv-S3CRET-9", "private": "prv-S3CRET-10"}
	t.Setenv("API_TOKEN", secrets["env"])
	write := func(name, s string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(".env", "DB_PASSWORD="+secrets["dotenv"]+"\n")
	store := &secret.Memory{}
	if err := store.Set("ORDINARY", secrets["keychain"]); err != nil {
		t.Fatal(err)
	}
	var seen string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		seen = r.URL.String() + fmt.Sprint(r.Header) + string(b)
		if r.URL.Path == "/redirect" {
			w.Header().Set("Location", "/end?access_token="+secrets["server"])
			w.WriteHeader(302)
			return
		}
		w.Header().Set("Set-Cookie", "sid="+secrets["server"])
		w.Header().Set("X-Echo", r.Header.Get("Authorization")+r.Header.Get("X-Thing"))
		if r.URL.Path == "/login" {
			fmt.Fprintf(w, `{"id": 1, "token": %q}`, secrets["server"])
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(418)
		e, _ := json.Marshal(seen)
		fmt.Fprintf(w, `{"you_sent": %s}`, e)
	}))
	defer srv.Close()
	host := strings.TrimPrefix(srv.URL, "http://")
	write("http-client.private.env.json", `{"dev": {"api_key": "`+secrets["private"]+`"}}`)
	write("s.http", "# @name login\nPOST "+srv.URL+"/login\n\n{\"password\": \"{{$dotenv DB_PASSWORD}}\"}\n###\n# @expect header X-Echo == nothing\n# @expect body contains nothing\n"+
		"GET "+srv.URL+"/x?api_key={{api_key}}\nAuthorization: Bearer {{login.response.body.$.token}}\nX-Thing: {{api_key}}\n")

	requests := [][]string{
		{"POST", srv.URL + "/x?api_key=" + secrets["query"], "Authorization:Bearer $API_TOKEN", "X-Thing:$ORDINARY", "password=" + secrets["field"], "p=$DB_PASSWORD"},
		{"http://ada:" + secrets["url"] + "@" + host + "/x", "Cookie:sid=" + secrets["cookie"], "X-Api-Key:" + secrets["literal"]},
		{"-u", "ada:" + secrets["literal"], srv.URL + "/x", "-b", "sid=" + secrets["cookie"]},
		{"-L", srv.URL + "/redirect", "--oauth2-bearer", "$API_TOKEN"},
		{"http://ada:" + secrets["url"] + "@127.0.0.1:1/?token=" + secrets["query"], "Authorization:" + secrets["literal"]},
		{srv.URL + "/$API_TOKEN/$ORDINARY", "-F", "password=" + secrets["field"]},
		{"http://ada:" + secrets["url"] + "@" + host + "/a b", "Authorization:" + secrets["literal"]}, // a mistake
		{"Authorization:" + secrets["literal"], "x", "y"},                                             // another
	}
	var all strings.Builder
	keep := func(what string, r result, body bool) {
		all.WriteString("\n=== " + what + "\n" + r.err)
		if body {
			all.WriteString(r.out)
		}
	}
	set := func(tty bool) func(*app) {
		return func(a *app) { a.store, a.outTTY, a.errTTY = store, tty, tty }
	}
	sent := 0
	for i, r := range requests {
		for _, f := range []string{"--sent", "--json", "--body", "--curl", "--save=saved.http:n"} {
			seen = ""
			name := fmt.Sprint("request ", i, " ", f)
			keep(name, parley(t, set(true), append([]string{f}, r...)...), true)
			keep(name+" piped", parley(t, set(false), append([]string{f}, r...)...), f == "--json" || f == "--curl")
			if seen != "" {
				sent++
			}
		}
		keep(fmt.Sprint("why ", i), parley(t, set(true), append([]string{"why"}, r...)...), true)
		keep(fmt.Sprint("why --json ", i), parley(t, set(false), append([]string{"why", "--json"}, r...)...), true)
	}
	if sent < 15 {
		t.Fatalf("only %d were sent: the test tests nothing", sent)
	}
	keep("test", parley(t, set(false), "test", "--env", "dev", "s.http", "--junit", "out.xml"), true)
	keep("run", parley(t, set(true), "run", "--env", "dev", "--sent", "s.http", "2"), true)
	keep("history", parley(t, set(true), "history"), true)
	keep("history --json", parley(t, set(false), "history", "--json"), true)
	for i := range 12 {
		keep("history show", parley(t, set(true), "history", "show", fmt.Sprint(i+1)), true)
	}
	keep("doctor", parley(t, set(true), "doctor"), true)
	// A crash quotes nothing and hides the rest.
	crash := &app{ctx: context.Background(), out: io.Discard, err: io.Discard}
	if err := crash.open(); err != nil {
		t.Fatal(err)
	}
	crash.session.Vars.Lookup("API_TOKEN")
	path := writeCrash(errors.New(`bad header "`+secrets["literal"]+`" for `+secrets["env"]), []byte("goroutine 1\npanic("+secrets["env"]+")"), crash.mask())
	files := []string{"../plumb-args", "out.xml", "saved.http", path, historyPath()}
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil && f != "saved.http" {
			t.Fatal(err)
		}
		all.WriteString("\n=== " + f + "\n" + string(b))
	}
	if st, err := os.Stat(historyPath()); err != nil || st.Mode().Perm() != 0o600 {
		t.Errorf("the history file: %v %v", st, err)
	}
	section := ""
	for line := range strings.SplitSeq(all.String(), "\n") {
		if strings.HasPrefix(line, "===") {
			section = line
		}
		for from, s := range secrets {
			for _, form := range []string{s, base64.StdEncoding.EncodeToString([]byte("ada:" + s))} {
				if strings.Contains(line, form) {
					if len(line) > 300 {
						i := strings.Index(line, form)
						line = line[max(0, i-100):min(len(line), i+100)]
					}
					t.Errorf("%s leaks the %s secret: %s", section, from, line)
				}
			}
		}
	}
	// And --show-secrets shows them.
	if r := parley(t, set(true), append([]string{"--show-secrets", "--sent"}, requests[0]...)...); !strings.Contains(r.err, secrets["env"]) {
		t.Errorf("--show-secrets hides: %s", r.err)
	}
}

// Every flag and every one of curl's options is in the completions, the
// help, and the man page.
func TestDocumented(t *testing.T) {
	man, err := os.ReadFile("../../docs/parley.1")
	if err != nil {
		t.Fatal(err)
	}
	page := strings.NewReplacer(`\-`, "-", "Fl -", "--").Replace(string(man))
	var help bytes.Buffer
	usage(&help)
	scripts := map[string]string{"the help": help.String(), "the man page": page, "bash": completion(bashCompletion), "zsh": completion(zshCompletion), "fish": completion(fishCompletion)}
	for where, text := range scripts {
		if strings.Contains(text, "@") && where != "the man page" && where != "the help" && regexp.MustCompile(`@[A-Z]+@`).MatchString(text) {
			t.Errorf("%s has something left to fill in", where)
		}
		for _, f := range flags {
			if !strings.Contains(text, "--"+f.name) && !strings.Contains(text, "-l "+f.name) {
				t.Errorf("%s does not have --%s", where, f.name)
			}
		}
		for _, c := range commands {
			if !strings.Contains(text, c) {
				t.Errorf("%s does not have %s", where, c)
			}
		}
		if where == "the help" {
			continue
		}
		for _, o := range request.OptionNames() {
			if strings.HasPrefix(o, "--") && !strings.Contains(text, o) {
				t.Errorf("%s does not have curl's %s", where, o)
			}
		}
	}
	for shell, script := range map[string]string{"bash": bashCompletion, "zsh": zshCompletion, "fish": fishCompletion} {
		path, err := exec.LookPath(shell)
		if err != nil {
			continue
		}
		cmd := exec.Command(path, "-n")
		cmd.Stdin = strings.NewReader(completion(script))
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Errorf("%s: %v\n%s", shell, err, out)
		}
	}
}
