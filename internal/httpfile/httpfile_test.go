package httpfile

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/arthurdaquinosilva/parley/internal/exchange"
	"github.com/arthurdaquinosilva/parley/internal/request"
	"github.com/arthurdaquinosilva/parley/internal/secret"
)

const sample = `@base = {{host}}/v1
@who = ada

### Log in
# @name login
# @expect status 200
# @expect json $.token exists
POST {{base}}/login HTTP/1.1
Content-Type: application/json

{
  "user": "{{who}}",
  "password": "{{password}}"
}

> {% client.global.set("x", 1) %}

### Me
// @name me
# @timeout 5
# @no-redirect
GET {{base}}/me
    ?full=1
    &q=a b
# a comment
Authorization: Bearer {{login.response.body.$.token}}
X-Id: {{login.response.body.$.id}}

###
DELETE {{host}}/users/{{login.response.body.$.id}}
Authorization: Basic {{who}} {{$processEnv PW}}
###
# @name form
POST {{host}}/form
Content-Type: application/x-www-form-urlencoded

a=1
&b=2
### By curl
# @name curled
curl {{host}}/x -H 'X-Token: {{password}}' \
  -d '{"n": {{login.response.body.$.id}}, "s": "it is {{who}}"}'
###
api.dev/plain
`

func runner(t *testing.T, text string) (*Runner, *[]string) {
	t.Helper()
	f, err := Parse("dir/a.http", text)
	if err != nil {
		t.Fatal(err)
	}
	var sent []string
	mask := &secret.Mask{}
	r := &Runner{File: f, Mask: mask,
		Env:  &Environment{Name: "dev", Vars: map[string]string{"host": "http://localhost:1", "password": `s3cr"et`}, Private: map[string]bool{"password": true}},
		Vars: &secret.Vars{Mask: mask, Environ: func(n string) (string, bool) { return "pw-value", n == "PW" }},
		Now:  func() time.Time { return time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC) },
		Open: func(n string) (io.ReadCloser, error) {
			return io.NopCloser(strings.NewReader("<" + n + " {{who}}>")), nil
		},
	}
	r.Send = func(_ context.Context, q request.Request, env request.Env) (*exchange.Exchange, []byte, error) {
		u, err := q.FullURL(env)
		if err != nil {
			return nil, nil, err
		}
		b, err := q.Payload(env)
		if err != nil {
			return nil, nil, err
		}
		line := q.Method + " " + u
		for _, h := range q.Headers {
			v, err := h.Value.Expand(env.Lookup)
			if err != nil {
				return nil, nil, err
			}
			line += "|" + h.Name + ": " + v
		}
		if q.User != "" {
			v, _ := q.User.Expand(env.Lookup)
			line += "|user " + v
		}
		sent = append(sent, line+"|"+string(b))
		return &exchange.Exchange{Hops: []exchange.Hop{{Status: 200, Headers: []exchange.Header{{Name: "X-Next", Value: "7"}}}}}, []byte(`{"token": "t0k3n-value", "id": 12345}`), nil
	}
	return r, &sent
}

func TestRun(t *testing.T) {
	r, sent := runner(t, sample)
	if n := len(r.File.Requests); n != 6 {
		t.Fatalf("%d requests", n)
	}
	if w := r.File.Warnings; len(w) != 1 || !strings.Contains(w[0], "dir/a.http:16: the script is not run") {
		t.Errorf("warnings: %q", w)
	}
	var before []string
	r.Before = func(q, by *Request) { before = append(before, q.Label()+" for "+by.Label()) }
	run := func(name string) *Result {
		t.Helper()
		q, err := r.File.Find(name)
		if err != nil {
			t.Fatal(err)
		}
		res, err := r.Run(context.Background(), q)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		return res
	}
	me := run("me") // sends login first, and once
	for _, name := range []string{"3", "form", "curled", "6"} {
		run(name)
	}
	want := []string{
		"POST http://localhost:1/v1/login|Content-Type: application/json|{\n  \"user\": \"ada\",\n  \"password\": \"s3cr\"et\"\n}",
		"GET http://localhost:1/v1/me?full=1&q=a%20b|Authorization: Bearer t0k3n-value|X-Id: 12345|",
		"DELETE http://localhost:1/users/12345|user ada:pw-value|",
		"POST http://localhost:1/form|Content-Type: application/x-www-form-urlencoded|a=1&b=2",
		`POST http://localhost:1/x|X-Token: s3cr"et|Content-Type: application/json|{"n": 12345, "s": "it is ada"}`,
		"GET https://api.dev/plain|",
	}
	if !slices.Equal(*sent, want) {
		t.Errorf("sent\n%s\nwant\n%s", strings.Join(*sent, "\n"), strings.Join(want, "\n"))
	}
	if !slices.Equal(before, []string{"login for me"}) {
		t.Errorf("before: %q", before)
	}
	if me.Request.Follow || me.Request.Timeout != 5*time.Second {
		t.Errorf("%+v", me.Request)
	}
	// Secrets are names in the request, and known to the mask.
	if c := me.Request.Curl(); !strings.Contains(c, `Bearer ${login_token}`) || strings.Contains(c, "t0k3n") {
		t.Error(c)
	}
	if s := r.Mask.Text(`t0k3n-value s3cr"et pw-value 12345`); s != strings.Repeat(secret.Hidden+" ", 3)+"12345" {
		t.Error(s)
	}
}

func TestExpectations(t *testing.T) {
	r, _ := runner(t, sample)
	q, _ := r.File.Find("login")
	if len(q.Expect) != 2 || q.Expect[1].Line != 7 || q.Line != 8 {
		t.Errorf("%+v", q)
	}
}

func TestSystem(t *testing.T) {
	r, sent := runner(t, "a.dev/{{$timestamp}}/{{$timestamp -1 d}}/{{$isoTimestamp}}/{{$datetime rfc1123}}/{{$randomInt 5 6}}/{{$env.PW}}/{{$uuid}}\n")
	r.File.Requests[0].URL = strings.ReplaceAll(r.File.Requests[0].URL, "{{$datetime rfc1123}}", "x")
	if _, err := r.Run(context.Background(), r.File.Requests[0]); err != nil {
		t.Fatal(err)
	}
	if got := (*sent)[0]; !strings.HasPrefix(got, "GET https://a.dev/1798192800/1798106400/2026-12-25T10:00:00Z/x/5/pw-value/") || len(got) != len("GET https://a.dev/1798192800/1798106400/2026-12-25T10:00:00Z/x/5/pw-value/")+37 {
		t.Error(got)
	}
}

func TestBodies(t *testing.T) {
	r, sent := runner(t, "POST a.dev\n\n< ./f.bin\n###\nPOST a.dev\n\n<@ f.txt\n###\nPOST a.dev\nContent-Type: multipart/form-data; boundary=B\n\n--B\nContent-Disposition: form-data; name=\"a\"\n\n< /abs/f\n--B--\n@who = ada\n")
	r.File.Vars["who"] = "ada"
	for _, q := range r.File.Requests {
		if _, err := r.Run(context.Background(), q); err != nil {
			t.Fatal(err)
		}
	}
	want := []string{"POST https://a.dev|<dir/f.bin {{who}}>", "POST https://a.dev|<dir/f.txt ada>",
		"POST https://a.dev|Content-Type: multipart/form-data; boundary=B|--B\r\nContent-Disposition: form-data; name=\"a\"\r\n\r\n</abs/f {{who}}>\r\n--B--\r\n@who = ada\r\n"}
	if !slices.Equal(*sent, want) {
		t.Errorf("%q\nwant %q", *sent, want)
	}
}

func TestProduction(t *testing.T) {
	r, sent := runner(t, "GET a.dev\n###\nDELETE a.dev/1?token={{password}}\n")
	r.Env.Production = true
	get, del := r.File.Requests[0], r.File.Requests[1]
	if _, err := r.Run(context.Background(), get); err != nil {
		t.Error(err)
	}
	if _, err := r.Run(context.Background(), del); !errors.Is(err, ErrProduction) || len(*sent) != 1 {
		t.Errorf("sent without asking: %v", err)
	}
	no := errors.New("no")
	r.Confirm = func(_ *Request, method, url string) error {
		if method != "DELETE" || strings.Contains(url, "s3cr") {
			t.Errorf("asked about %s %s", method, url)
		}
		return no
	}
	if _, err := r.Run(context.Background(), del); err != no || len(*sent) != 1 {
		t.Errorf("sent after a no: %v", err)
	}
	r.Confirm = func(*Request, string, string) error { return nil }
	if _, err := r.Run(context.Background(), del); err != nil || len(*sent) != 2 {
		t.Errorf("%v", err)
	}
}

func TestErrors(t *testing.T) {
	for text, want := range map[string]string{
		"GET a.dev\nnot a header\n":               "f.http:2: expected a header",
		"# @name two words\nGET a.dev":            "f.http:1: @name",
		"# @expect statsu 200\nGET a.dev":         "f.http:1: @expect: expected status",
		"# @name a\nGET a\n###\n# @name a\nGET b": "f.http:5: the name a is taken by the request on line 2",
		"@bad\nGET a.dev":                         "f.http:1: a variable",
		"# @timeout soon\nGET a.dev":              "f.http:1: @timeout",
		"# @prompt x\nGET a.dev":                  "@prompt is not supported",
	} {
		if _, err := Parse("f.http", text); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: %v", text, err)
		}
	}
	for text, want := range map[string]string{
		"GET a.dev/{{nope}}":                           "dir/a.http:1: {{nope}} is not set in the environment dev",
		"@a={{b}}\n@b={{a}}\nGET {{a}}":                "defined by itself",
		"GET a.dev/{{x.response.body.$.a}}":            "no request has # @name x",
		"# @name x\nGET a.dev/{{x.response.body.$.a}}": "x needs its own response",
		"# @name x\nGET a.dev/{{y.response.body.$.a}}\n###\n# @name y\nGET a.dev/{{x.response.body.$.a}}": "y needs its own response: y needs x needs y",
		"GET a.dev/{{y.response.body.$.zz}}\n###\n# @name y\nGET a.dev":                                   `$ has no "zz"`,
		"GET a.dev/{{y.response.headers.ETag}}\n###\n# @name y\nGET a.dev":                                "no header ETag",
		"GET a.dev/{{$nope}}":                  "{{$nope}} is not supported",
		"GET a.dev\nAuthorization: Digest a b": "Basic and Bearer",
		"curl a.dev --ntlm":                    "--ntlm is not supported",
	} {
		r, _ := runner(t, text)
		_, err := r.Run(context.Background(), r.File.Requests[0])
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: %v", text, err)
		}
	}
	r, _ := runner(t, "GET a.dev/{{h}}")
	r.Env, r.Envs = nil, []*Environment{{Name: "dev"}, {Name: "production"}}
	if _, err := r.Run(context.Background(), r.File.Requests[0]); err == nil || !strings.Contains(err.Error(), "choose an environment (dev, production)") {
		t.Error(err)
	}
	if _, err := r.File.Find("x"); err == nil {
		t.Error("found x")
	}
}

func TestEnvironments(t *testing.T) {
	dir := t.TempDir()
	write := func(name, text string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(EnvFile, `{"$shared": {"v": "1", "host": "x"}, "dev": {"host": "localhost", "port": 8080, "ssl": {"a": 1}}, "prod-eu": {"host": "a.dev"}, "live": {"$production": false}, "qa": {"$production": true}}`)
	write(PrivateEnvFile, `{"dev": {"token": "s3cret"}, "prod-eu": {"token": "x"}}`)
	sub := filepath.Join(dir, "api", "v1")
	if err := os.MkdirAll(sub, 0o700); err != nil {
		t.Fatal(err)
	}
	envs, _, err := LoadEnvironments(sub)
	if err != nil || names(envs) != "dev, live, prod-eu, qa" {
		t.Fatalf("%s %v", names(envs), err)
	}
	dev, err := Pick(envs, "dev")
	if err != nil || dev.Vars["port"] != "8080" || dev.Vars["v"] != "1" || dev.Vars["host"] != "localhost" || !dev.Private["token"] || dev.Private["host"] || dev.Production {
		t.Errorf("%+v %v", dev, err)
	}
	for name, want := range map[string]bool{"live": false, "prod-eu": true, "qa": true} {
		if e, _ := Pick(envs, name); e.Production != want {
			t.Errorf("%s: production %v", name, e.Production)
		}
	}
	if _, err := Pick(envs, "nope"); err == nil {
		t.Error("nope")
	}
	write(PrivateEnvFile, `{"dev": {"token": s3cret}}`)
	if _, _, err := LoadEnvironments(dir); err == nil || strings.Contains(err.Error(), "s3cret") {
		t.Errorf("%v", err)
	}
}

func TestSave(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a", "api.http")
	env := request.Env{Lookup: func(n string) (string, bool) { return "v-" + n, true }, Open: func(n string) (io.ReadCloser, error) { return io.NopCloser(strings.NewReader(n)), nil }}
	commands := []string{
		`POST a.dev/login user=ada password=$PW age:=36 q=="a b"`,
		`curl -L "a.dev/?x=1" -H "Authorization: Bearer $TOKEN" -H 'X-A: $5'`,
		`curl a.dev -u ada:$PW -m 5 -k --http2`,
		`curl a.dev -d a=1`,
		`curl a.dev --data-binary @f.bin`,
		`curl a.dev -T f.bin`,
		`curl a.dev -x p.dev:80 -F a=1 -F f=@x --retry 3`,
		`curl a.dev -d a=1 -d b=2 --data-urlencode "c=$PW"`,
		`curl a.dev -A '' -d $'<x\n### y'`,
		`GET $BASE/x`,
	}
	for i, c := range commands {
		r, err := request.Parse(c)
		if err != nil {
			t.Fatal(err)
		}
		name := "r" + string(rune('a'+i))
		if err := Save(path, name, r); err != nil {
			if strings.Contains(c, "###") {
				continue
			}
			t.Errorf("%s: %v", c, err)
			continue
		}
		f, err := Load(path)
		if err != nil {
			t.Fatalf("%s: %v", c, err)
		}
		q, err := f.Find(name)
		if err != nil {
			t.Fatal(err)
		}
		run := &Runner{File: f, Mask: &secret.Mask{}, Vars: &secret.Vars{Mask: &secret.Mask{}, Environ: env.Lookup}}
		got, err := run.Build(context.Background(), q)
		if err != nil {
			t.Errorf("%s: %v", c, err)
			continue
		}
		u1, e1 := r.FullURL(env)
		u2, e2 := got.FullURL(env)
		b1, e3 := r.Payload(env)
		b2, e4 := got.Payload(env)
		if err := errors.Join(e1, e2, e3, e4); err != nil {
			t.Errorf("%s: %v", c, err)
		}
		squeeze := func(b []byte) string { return strings.NewReplacer("\n", "", " ", "").Replace(string(b)) }
		if u1 != u2 || squeeze(b1) != squeeze(b2) || r.Method != got.Method || r.User != got.User || r.Follow != got.Follow || r.Timeout != got.Timeout ||
			r.Insecure != got.Insecure || r.HTTP != got.HTTP || r.Proxy != got.Proxy || r.Body.Upload != "" && u2 == "" || len(r.Body.Form) != len(got.Body.Form) {
			t.Errorf("%s\n  sent %s %s\n saved %s %s", c, u1, b1, u2, b2)
		}
		for _, h := range r.Headers {
			if v, ok := got.Header(h.Name); !h.Remove && (!ok || v != h.Value) {
				t.Errorf("%s: header %s is %q", c, h.Name, v)
			}
		}
	}
	b, _ := os.ReadFile(path)
	if strings.Contains(string(b), "v-PW") || !strings.Contains(string(b), "{{$processEnv PW}}") {
		t.Errorf("%s", b)
	}
	r, _ := request.Parse("a.dev")
	if err := Save(path, "ra", r); err == nil {
		t.Error("took a name twice")
	}
	r, _ = request.Parse("a.dev Authorization:s3cret")
	if err := Save(path, "leak", r); err == nil || strings.Contains(err.Error(), "s3cret") {
		t.Errorf("saved a secret: %v", err)
	}
	if after, _ := os.ReadFile(path); string(after) != string(b) {
		t.Error("the file changed")
	}
}

func TestList(t *testing.T) {
	dir := t.TempDir()
	for _, p := range []string{"a.http", "x/b.rest", "node_modules/c.http", ".hidden/d.http", "x/e.txt"} {
		p = filepath.Join(dir, p)
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if got, err := List(dir); err != nil || !slices.Equal(got, []string{filepath.Join(dir, "a.http"), filepath.Join(dir, "x/b.rest")}) {
		t.Errorf("%q %v", got, err)
	}
}

func FuzzFile(f *testing.F) {
	f.Add(sample)
	f.Add("curl {{who}} -d '{{who}}'\n###\nPOST {{x}}\n\n< a\n<@ b\n")
	f.Fuzz(func(t *testing.T, text string) {
		if strings.Contains(text, "$random") || strings.Contains(text, "uid") {
			return
		}
		file, err := Parse("a.http", text)
		if err != nil {
			return
		}
		r := &Runner{File: file, Mask: &secret.Mask{}, Vars: &secret.Vars{Mask: &secret.Mask{}},
			Open: func(string) (io.ReadCloser, error) { return io.NopCloser(strings.NewReader("{{who}}")), nil },
			Send: func(context.Context, request.Request, request.Env) (*exchange.Exchange, []byte, error) {
				return &exchange.Exchange{Hops: []exchange.Hop{{Status: 200}}}, []byte(`{"token":"x","id":1}`), nil
			}}
		for _, q := range file.Requests {
			if req, err := r.Build(context.Background(), q); err == nil {
				_ = req.Curl()
				_, _ = Format("x", req)
			}
		}
	})
}
