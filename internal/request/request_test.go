package request

import (
	"bytes"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func env(vars ...string) Env {
	return Env{
		Lookup: func(name string) (string, bool) {
			for i := 0; i < len(vars); i += 2 {
				if vars[i] == name {
					return vars[i+1], true
				}
			}
			return "", false
		},
		Open: func(name string) (io.ReadCloser, error) {
			return io.NopCloser(strings.NewReader("a\r\nb \xff\n")), nil
		},
	}
}

// show is what would be sent, in short: the method and URL, the headers,
// and the body.
func show(t *testing.T, r Request, e Env) string {
	t.Helper()
	u, err := r.FullURL(e)
	if err != nil {
		return "error: " + err.Error()
	}
	lines := []string{r.Method + " " + u}
	for _, h := range r.Headers {
		v, err := h.Value.Expand(e.Lookup)
		if err != nil {
			return "error: " + err.Error()
		}
		if h.Remove {
			lines = append(lines, "-"+h.Name)
		} else {
			lines = append(lines, h.Name+": "+v)
		}
	}
	body, err := r.Payload(e)
	if err != nil {
		return "error: " + err.Error()
	}
	if body != nil {
		lines = append(lines, string(body))
	}
	return strings.Join(lines, "\n")
}

const (
	formCT = "\nContent-Type: application/x-www-form-urlencoded\n"
	jsonCT = "\nContent-Type: application/json\n"
	jsonHs = "\nContent-Type: application/json\nAccept: application/json\n"
)

func TestParse(t *testing.T) {
	e := env("TOKEN", "abc", "PW", "xy", "N", "36", "HOST", "localhost:1", "HOME", "/home/ada")
	for _, c := range []struct{ in, want string }{
		// From http-term.
		{"curl -X GET https://someendpoint.com/users/", "GET https://someendpoint.com/users/"},
		{"GET api.dev/users", "GET https://api.dev/users"},
		{"get localhost:3000/x", "GET http://localhost:3000/x"},
		{"DELETE :8000/users/1", "DELETE http://localhost:8000/users/1"},
		{"api.dev", "GET https://api.dev"},
		{`curl api.dev/users -d '{"name": "ada"}'`, "POST https://api.dev/users" + jsonCT + `{"name": "ada"}`},
		{"curl api.dev -d a=1 -d b=2", "POST https://api.dev" + formCT + "a=1&b=2"},
		{"curl -G api.dev/search -d q=x", "GET https://api.dev/search?q=x"},
		{"curl -I api.dev", "HEAD https://api.dev"},
		{"curl api.dev \\\n  -H 'Authorization: Bearer $TOKEN'", "GET https://api.dev\nAuthorization: Bearer abc"},
		{"POST http://localhost:8000/login username='arthur' password='1234'",
			"POST http://localhost:8000/login" + jsonHs + `{"username":"arthur","password":"1234"}`},
		{":8000/login user=ada", "POST http://localhost:8000/login" + jsonHs + `{"user":"ada"}`},
		{`PUT api.dev/u age:=33 admin:=true tags:='["a"]' note=a:b=c page==2 X-Token:abc`,
			"PUT https://api.dev/u?page=2\nX-Token: abc" + jsonHs + `{"age":33,"admin":true,"tags":["a"],"note":"a:b=c"}`},
		{"api.dev/search q=='hello world'", "GET https://api.dev/search?q=hello+world"},
		{"POST a.dev password=$PW", "POST https://a.dev" + jsonHs + `{"password":"xy"}`},

		// The method.
		{"PURGE a.dev/x", "PURGE https://a.dev/x"},
		{"curl -X patch a.dev", "patch https://a.dev"}, // as curl: not in capitals
		{"GET a.dev a=1", "GET https://a.dev" + jsonHs + `{"a":"1"}`},
		{"curl -T f a.dev", "PUT https://a.dev/f"},
		{"curl -T dir/f a.dev/up/", "PUT https://a.dev/up/f"},
		{"curl -T f a.dev/up/?x=1", "PUT https://a.dev/up/?x=1"},
		{"curl -T - a.dev", "PUT https://a.dev"},
		{"curl -d '' a.dev", "POST https://a.dev" + formCT},

		// The URL.
		{"curl a.dev/a/../b/./c?x=/../y", "GET https://a.dev/b/c?x=/../y"},
		{"curl --path-as-is a.dev/a/../b", "GET https://a.dev/a/../b"},
		{"a.dev/a/../b", "GET https://a.dev/a/../b"},
		{"curl -g 'a.dev/{x}[1]'", "GET https://a.dev/{x}[1]"},
		{"curl 'a.dev/?f[]=1'", "GET https://a.dev/?f[]=1"},
		{"curl '[::1]:80/x'", "GET http://[::1]:80/x"},
		{"a.dev/?next=http://b.dev", "GET https://a.dev/?next=http://b.dev"},
		{"ada:pw@localhost/x", "GET http://ada:pw@localhost/x"},
		{":/x", "GET http://localhost/x"},
		{"GET $HOST/x", "GET http://localhost:1/x"},
		{"GET a.dev/x?k=1#frag q==2", "GET https://a.dev/x?k=1&q=2"},
		{"GET a.dev?a=1&b=2", "GET https://a.dev?a=1&b=2"},

		// Data, as the real curl sends it.
		{`curl a.dev --json '{"a":1}' --json '{"b":2}'`, "POST https://a.dev" + jsonHs + `{"a":1}{"b":2}`},
		{`curl a.dev --json '{"a":1}' -d x=1`, "POST https://a.dev" + jsonHs + `{"a":1}&x=1`},
		{"curl a.dev --json x -H 'content-type: a/b'", "POST https://a.dev\ncontent-type: a/b\nAccept: application/json\nx"},
		{"curl a.dev --data-urlencode 'a b=c d&é~' --data-urlencode '=x=y' --data-urlencode n@f",
			"POST https://a.dev" + formCT + "a b=c+d%26%C3%A9~&x%3Dy&n=a%0D%0Ab+%FF%0A"},
		{"curl a.dev -d @f", "POST https://a.dev" + formCT + "ab \xff"},
		{"curl a.dev --data-binary @f", "POST https://a.dev" + formCT + "a\r\nb \xff\n"},
		{"curl a.dev --data-raw @f", "POST https://a.dev" + formCT + "@f"},
		{"curl a.dev/?k=1 --url-query 'q=a b' --url-query +raw=x -d z", "POST https://a.dev/?k=1&q=a+b&raw=x" + formCT + "z"},

		// Headers.
		{"curl a.dev -A '' -H Accept: -H 'X-E;' -H 'X-S:  a '", "GET https://a.dev\n-Accept\nX-E: \nX-S: a\n-User-Agent"},
		{"curl a.dev -A one -H 'User-Agent: two' -e ref -r 0-5", "GET https://a.dev\nUser-Agent: two\nReferer: ref\nRange: bytes=0-5"},

		// Variables: everywhere but in what a shell leaves alone in a body.
		{`curl a.dev -H 'A: \$TOKEN costs $5'`, "GET https://a.dev\nA: $TOKEN costs $5"},
		{`curl a.dev -d '{"query":"q($id: ID!)"}'`, "POST https://a.dev" + jsonCT + `{"query":"q($id: ID!)"}`},
		{`curl a.dev -d "{\"t\":\"${TOKEN}\"}"`, "POST https://a.dev" + jsonCT + `{"t":"abc"}`},
		{`POST a.dev age:=$N '$ref=x'`, "POST https://a.dev" + jsonHs + `{"age":36,"$ref":"x"}`},
		{"a.dev X:$NOPE", `error: $NOPE is not set (to send it as it is, write \$NOPE)`},
		{"a.dev n:=$TOKEN", "error: with the variables filled in, a name:=value field is not JSON"},

		// Quoting.
		{`curl a.dev --data-raw $'a\tb\'\u00e9\x41\101!'`, "POST https://a.dev" + formCT + "a\tb'éAA!"},
		{`curl a.dev -H "A: b\"c\\d\e"`, `GET https://a.dev` + "\n" + `A: b"c\d\e`},
		{"curl \\\r\n a.dev", "GET https://a.dev"},
		{"POST a.dev a=1 a=2 b=", "POST https://a.dev" + jsonHs + `{"a":"2","b":""}`},
	} {
		r, err := Parse(c.in)
		if err != nil {
			t.Errorf("%s: %v", c.in, err)
			continue
		}
		if got := show(t, r, e); got != c.want {
			t.Errorf("%s\n got %q\nwant %q", c.in, got, c.want)
		}
		// The same request, as curl.
		again, err := Parse(r.Curl())
		if err != nil {
			t.Errorf("%s: as curl, %s: %v", c.in, r.Curl(), err)
			continue
		}
		got, want := show(t, again, e), show(t, r, e)
		if !strings.HasPrefix(want, "error") && sorted(got) != sorted(want) {
			t.Errorf("%s: as curl, %s\n got %q\nwant %q", c.in, r.Curl(), got, want)
		}
	}
}

// sorted makes the order of the headers not matter.
func sorted(s string) string {
	lines := strings.Split(s, "\n")
	for i := range lines {
		for j := i; j > 0 && lines[j] < lines[j-1]; j-- {
			lines[j], lines[j-1] = lines[j-1], lines[j]
		}
	}
	return strings.Join(lines, "\n")
}

func TestOptions(t *testing.T) {
	r, err := Parse("curl -sSLkf -XPUT --header='Accept: text/plain' -H 'X-Id: 7' -u ada:pw -m 5 --connect-timeout 0.5 " +
		"--retry 3 --retry-delay 2 -4 --http2 --compressed --tlsv1.2 --tls-max 1.3 --cacert ~/ca.pem -b a=1 -b jar -c jar " +
		"--socks5-hostname localhost:9 --resolve a.dev:443:127.0.0.1 --no-buffer --max-redirs -1 -o out -C - api.dev")
	if err != nil {
		t.Fatal(err)
	}
	for what, ok := range map[string]bool{
		"method":    r.Method == "PUT",
		"follow":    r.Follow && r.MaxRedirects == -1,
		"insecure":  r.Insecure,
		"headers":   len(r.Headers) == 2 && r.Headers[0] == Header{Name: "Accept", Value: "text/plain"} && r.Headers[1].Value == "7",
		"user":      r.User == "ada:pw",
		"timeouts":  r.Timeout == 5*time.Second && r.ConnectTimeout == time.Second/2,
		"retry":     r.Retry == Retry{Max: 3, Delay: 2 * time.Second},
		"versions":  r.IP == 4 && r.HTTP == HTTP2 && r.MinTLS == TLS12 && r.MaxTLS == TLS13,
		"files":     r.CACert == "${HOME}/ca.pem" && r.Output == "out" && r.Resume,
		"cookies":   len(r.Cookies) == 2 && r.CookieJar == "jar",
		"proxy":     r.Proxy == "socks5h://localhost:9",
		"resolve":   len(r.Resolve) == 1,
		"encodings": r.Compressed,
	} {
		if !ok {
			t.Errorf("%s: %+v", what, r)
		}
	}
	const want = `curl -X PUT https://api.dev -H 'Accept: text/plain' -H 'X-Id: 7' -u ada:pw -b a=1 -b jar -c jar -L --max-redirs -1 ` +
		`--compressed --http2 -4 --resolve a.dev:443:127.0.0.1 -x socks5h://localhost:9 -k --cacert "${HOME}/ca.pem" --tlsv1.2 --tls-max 1.3 ` +
		`-m 5 --connect-timeout 0.5 --retry 3 --retry-delay 2 -o out -C -`
	if got := r.Curl(); got != want {
		t.Errorf("as curl:\n got %s\nwant %s", got, want)
	}
	for in, want := range map[string]Netrc{
		"-n": NetrcRequired, "--netrc-optional": NetrcOptional, "--netrc-file f": NetrcRequired,
		"--netrc-optional --netrc-file f": NetrcOptional, "--netrc-file f --netrc-optional": NetrcOptional, "--no-netrc": NetrcOff,
	} {
		if r, err := Parse("curl a.dev " + in); err != nil || r.Netrc != want {
			t.Errorf("%s: %v %v", in, r.Netrc, err)
		}
	}
	if r, err := Parse("curl a.dev --http2 --no-http2 -x ''"); err != nil || r.HTTP != HTTPAny || r.NoProxy == nil || *r.NoProxy != "*" {
		t.Errorf("%+v %v", r, err)
	}
}

func TestAdded(t *testing.T) {
	r, err := Parse("POST a.dev a=1 Accept:text/plain")
	if err != nil {
		t.Fatal(err)
	}
	if h := r.Headers; len(h) != 2 || h[0].Added || !h[1].Added || h[1].Name != "Content-Type" {
		t.Errorf("%+v", h)
	}
	if v, ok := r.Header("content-type"); !ok || v != "application/json" {
		t.Errorf("Header: %q %v", v, ok)
	}
}

func TestForm(t *testing.T) {
	for in, want := range map[string]Part{
		`'a=  x y ;type=text/plain; charset=utf-8'`: {Name: "a", Value: "x y", Type: "text/plain; charset=utf-8"},
		`'b="q;\"z"'`:                      {Name: "b", Value: `q;"z`},
		`'d=@t/f;filename="x;y";type=a/b'`: {Name: "d", File: "t/f", Filename: "x;y", Type: "a/b"},
		`'d=@"a,b"'`:                       {Name: "d", File: "a,b"},
		`'e=<t/f'`:                         {Name: "e", File: "t/f", Inline: true},
		`'f=@-'`:                           {Name: "f", File: "-"},
		`"g=$V"`:                           {Name: "g", Value: "${V}"},
		`'g=$V'`:                           {Name: "g", Value: "$$V"},
		`'h=a=b'`:                          {Name: "h", Value: "a=b"},
	} {
		r, err := Parse("curl a.dev -F " + in)
		if err != nil || len(r.Body.Form) != 1 || r.Body.Form[0] != want || r.Method != "POST" {
			t.Errorf("-F %s: %+v %v", in, r.Body.Form, err)
			continue
		}
		again, err := Parse(r.Curl())
		if err != nil || len(again.Body.Form) != 1 || again.Body.Form[0] != want {
			t.Errorf("-F %s: as curl, %s: %+v %v", in, r.Curl(), again.Body.Form, err)
		}
	}
	r, err := Parse(`curl a.dev --form-string 'a=@x;type=y'`)
	if err != nil || r.Body.Form[0] != (Part{Name: "a", Value: "@x;type=y"}) || !strings.Contains(r.Curl(), "--form-string 'a=@x;type=y'") {
		t.Errorf("--form-string: %+v %v", r.Body.Form, err)
	}
}

func TestErrors(t *testing.T) {
	for _, c := range []struct {
		in, want string
		arg      int
	}{
		// From http-term.
		{"curl", "nothing to send", 0},
		{"curl -H 'X: 1'", "URL is missing", 0},
		{"curl api.dev --bogus", "unknown option --bogus", 3},
		{"curl api.dev -H nocolon", "expects a header", 4},
		{"curl a.dev b.dev", "unexpected argument", 3},
		{"POST a.dev n:=nope", "expects JSON", 3},
		{"POST a.dev a=1 -d b=2", "not both", 0},
		{"POST a.dev stray", "fields look like name=value", 3},

		{"", "nothing to send", 0},
		{"GET", "URL is missing", 0},
		{"curl a.dev --digest", "--digest is not supported: parley logs in", 3},
		{"curl a.dev -sZ", "curl's -Z is not supported", 3},
		{"curl a.dev -:", "curl's -: is not supported", 3},
		{"curl a.dev --no-keepalive", "curl's --no-keepalive is not supported", 3},
		{"curl a.dev --location-trusted", "never follows", 3},
		{"curl a.dev --compressed=1", "takes no value", 3},
		{"curl a.dev -d", "-d needs a value", 3},
		{"curl a.dev | jq .", "| is for a shell", 3},
		{"curl a.dev -d $(cat f)", "runs no commands", 4},
		{"curl a.dev -d \"`x`\"", "runs no commands", 4},
		{"a.dev ${A:-b}", "only ${NAME}", 2},
		{"curl a.dev/{a,b}", "add -g", 0},
		{"curl a.dev/[1-3]", "add -g", 0},
		{"ftp://a.dev", "ftp:// is not supported", 0},
		{"/users", "no host", 0},
		{"'a.dev/a b'", "%20", 0},
		{"a.dev/%zz", "%25", 0},
		{"a.dev:port", "host and port", 0},
		{"POST a.dev --json '{}'", "is curl's", 4},
		{"curl a.dev -I -d x", "sends no body", 0},
		{"curl a.dev -G -F a=b", "-G puts", 0},
		{"curl a.dev -d x -T f", "one body", 0},
		{"curl a.dev -u a:b --oauth2-bearer t", "one login", 0},
		{"curl a.dev -F 'c=u;v'", "curl would drop", 4},
		{"curl a.dev -F 'c=@a,b'", "one file for each part", 4},
		{"curl a.dev -F c=@", "name of a file", 4},
		{"curl a.dev -m soon", "expects seconds", 4},
		{"curl a.dev -m NaN", "expects seconds", 4},
		{"curl a.dev -H $'A: b\\nC: d'", "line break", 4},
		{"curl a.dev -H 'A B: c'", "no name for a header", 4},
		{"curl a.dev -C -", "name it with -o", 0},
	} {
		_, err := Parse(c.in)
		var e *Error
		if !errors.As(err, &e) || !strings.Contains(e.Msg, c.want) || e.Arg != c.arg {
			t.Errorf("%s: %+v, want %q at %d", c.in, err, c.want, c.arg)
		}
	}
}

// An error may be logged, or shown in a recorded CI job.
func TestErrorsQuoteNoValue(t *testing.T) {
	for _, in := range []string{
		"curl a.dev -H s3cret", "curl a.dev -H 's3 cret s3cret: x'", "curl a.dev -H Authorization: Bearer s3cret",
		"a.dev Authorization:Bearer s3cret", "curl a.dev -ms3cret", "curl a.dev --max-time=s3cret", "curl a.dev --bogus=s3cret",
		"curl a.dev -Zs3cret", "a.dev n:=s3cret", "'https://ada:s3cret@a.dev:x/'", "'https://a.dev/ ?t=s3cret'", "https://a.dev/%zz?t=s3cret",
		"curl https://a.dev/{s3cret}", "curl a.dev -F s3cret", "curl a.dev -F 'a=b;s3cret'", "curl a.dev --resolve s3cret",
		"curl a.dev -Xs3cret@", "curl a.dev -d s3cret -T s3cret",
	} {
		if _, err := Parse(in); err == nil || strings.Contains(err.Error(), "s3cret") {
			t.Errorf("%s: %v", in, err)
		}
	}
}

func TestComplete(t *testing.T) {
	for in, want := range map[string]bool{
		"GET api.dev": true, "curl api.dev \\": false, "curl api.dev \\  ": false, "curl api.dev -d '{": false,
		`curl api.dev -d "{`: false, `curl a.dev -d $'a\'`: false, "curl a.dev -d $(x)": true, "": true,
	} {
		if Complete(in) != want {
			t.Errorf("Complete(%q) = %v", in, !want)
		}
	}
}

func TestParseArgs(t *testing.T) {
	r, err := ParseArgs([]string{"curl", "a.dev/x y", "-g"})
	if err == nil {
		t.Errorf("a URL with a space: %+v", r)
	}
	r, err = ParseArgs([]string{"POST", "a.dev", "a=it's | $TOKEN", "X-A:b c"})
	if err != nil {
		t.Fatal(err)
	}
	if got, want := show(t, r, env("TOKEN", "t")), "POST https://a.dev\nX-A: b c"+jsonHs+`{"a":"it's | t"}`; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	r, err = ParseArgs([]string{"curl", "a.dev", "-d", "$TOKEN"})
	if err != nil || r.Body.Data[0].Value != "$$TOKEN" {
		t.Errorf("a body: %+v %v", r.Body, err)
	}
}

// Every option is documented once, and none is both known and unsupported.
func TestOptionTable(t *testing.T) {
	docs, err := os.ReadFile("../../docs/requests.md")
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, o := range options {
		if seen[o.long] || o.short != 0 && seen[string(o.short)] {
			t.Errorf("--%s is there twice", o.long)
		}
		seen[o.long], seen[string(o.short)] = true, true
		// A quiet one may be written as its --no- form, and - ends "-C -".
		documented := bytes.Contains(docs, []byte("`--"+o.long)) || o.quiet && bytes.Contains(docs, []byte("`--no-"+o.long+"`"))
		if !documented || o.short != 0 && !bytes.Contains(docs, []byte("`-"+string(o.short))) {
			t.Errorf("--%s is not in docs/requests.md", o.long)
		}
		if o.flag != nil && (o.value != nil || o.quiet) || o.flag == nil && o.value == nil && !o.quiet {
			t.Errorf("--%s must be a flag, have a value, or be quiet", o.long)
		}
	}
	for _, o := range unsupported {
		if long := o[strings.LastIndexByte(o, ':')+1:]; seen[long] {
			t.Errorf("--%s is supported", long)
		}
	}
}

// The real shell reads what quote writes as quote meant it.
func TestQuoteInShell(t *testing.T) {
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("no sh")
	}
	texts := []Text{"a", "", "a b", "it's", "$$HOME", "a$$", "${V}", "x${V}y\"\\`!$$V", "~", "~/x", "=a", "*", "a\nb", "é", "#a", "-n", `\$$V`, "{a,b}"}
	script, want := "printf '%s\\0'", ""
	for _, text := range texts {
		script += " " + quote(text)
		s, err := text.Expand(func(string) (string, bool) { return `v "$X" '`, true })
		if err != nil {
			t.Fatal(err)
		}
		want += s + "\x00"
	}
	cmd := exec.Command(sh, "-c", script)
	cmd.Env = []string{`V=v "$X" '`, "HOME=/nowhere"}
	out, err := cmd.Output()
	if err != nil || !bytes.Equal(out, []byte(want)) {
		t.Errorf("%s\n got %q\nwant %q\n%v", script, out, want, err)
	}
}

func seeds(f *testing.F) {
	for _, s := range []string{
		"GET api.dev/users", `curl -sSL a.dev -H 'A: $B' -d '{"a":1}'`, `POST :8000/x a=$B c:=[1,2] q==x X:y`, "curl -G a.dev -d a=b --data-urlencode c@d",
		`curl a.dev -F 'a="b;c";type=text/plain; x=y;filename=z'`, `curl a.dev --data-raw $'\u00e9\'' --compressed`, "curl -T f -g 'a.dev/{a}/../b'",
		`curl a.dev --json '{}' --json @f --url-query +a`, "$B/x", "curl a.dev -m 0.1 --tls-max 1.2 -x '' -b $C", `a.dev "x=\$y${z}!"`,
	} {
		f.Add(s)
	}
}

// Whatever can be parsed gives a curl command that is the same request.
func FuzzParse(f *testing.F) {
	seeds(f)
	f.Fuzz(func(t *testing.T, s string) {
		r, err := Parse(s)
		if err != nil {
			return
		}
		once := r.Curl()
		again, err := Parse(once)
		if err != nil {
			t.Fatalf("%q as curl, %s: %v", s, once, err)
		}
		if twice := again.Curl(); twice != once {
			t.Fatalf("%q as curl:\n%s\nthen\n%s", s, once, twice)
		}
		e := env()
		e.Lookup = func(string) (string, bool) { return "1", true }
		if got, want := show(t, again, e), show(t, r, e); sorted(got) != sorted(want) {
			t.Fatalf("%q as curl, %s\n got %q\nwant %q", s, once, got, want)
		}
	})
}

func FuzzParseArgs(f *testing.F) {
	f.Add("curl", "a.dev", "-HA:b", "-d@f")
	f.Add("POST", "a.dev", "a=$B", `c=\$D`)
	f.Fuzz(func(t *testing.T, a, b, c, d string) {
		if r, err := ParseArgs([]string{a, b, c, d}); err == nil {
			_ = r.Curl()
		}
	})
}

func FuzzQuote(f *testing.F) {
	f.Add("it's $HOME", "V")
	f.Add("\\", "")
	f.Fuzz(func(t *testing.T, s, v string) {
		want := Literal(s) + live("$"+v) + Literal(s)
		words, err := split(quote(want))
		if err != nil || len(words) != 1 || words[0].shell != want || words[0].text != want {
			t.Fatalf("%q quoted as %s: %+v %v", want, quote(want), words, err)
		}
	})
}

func TestReadsNoFileWhileParsing(t *testing.T) {
	name := filepath.Join(t.TempDir(), "absent")
	r, err := Parse("curl a.dev -d @" + name)
	if err != nil {
		t.Fatal(err)
	}
	e := Env{Open: func(name string) (io.ReadCloser, error) { return os.Open(name) }}
	if _, err := r.Payload(e); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a missing file: %v", err)
	}
}

func TestFieldsEscapeVariables(t *testing.T) {
	r, err := Parse("POST a.dev password=$PW")
	if err != nil {
		t.Fatal(err)
	}
	if body, err := r.Payload(env("PW", `x"y\`)); string(body) != `{"password":"x\"y\\"}` {
		t.Errorf("%s %v", body, err)
	}
}
