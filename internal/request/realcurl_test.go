package request

import (
	"context"
	"io"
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
)

var boundary = regexp.MustCompile(`-{10,}[A-Za-z0-9]+`)

// The real curl sends the same request for a command and for what Curl
// makes of it, and the one that parley describes.
func TestRealCurl(t *testing.T) {
	for _, tool := range []string{"curl", "sh"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skip("no " + tool)
		}
	}
	got := make(chan string, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		lines := []string{}
		for name, values := range r.Header {
			own := name == "User-Agent" && strings.HasPrefix(values[0], "curl/") || name == "Accept" && values[0] == "*/*"
			if !own && name != "Content-Length" && name != "Expect" {
				lines = append(lines, name+": "+strings.Join(values, ", "))
			}
		}
		slices.Sort(lines)
		got <- boundary.ReplaceAllString(r.Method+" "+r.RequestURI+"\n"+strings.Join(lines, "\n")+"\n\n"+string(body), "BOUNDARY")
	}))
	defer srv.Close()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "f"), []byte("a\r\nb \xff\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	send := func(command string) string {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, "sh", "-c", command+" -sS")
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "TOKEN=t 1", "NO_PROXY=*", "CURL_HOME="+dir, "HOME="+dir)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Errorf("%s: %v %s", command, err, out)
			return ""
		}
		return <-got
	}
	e := Env{
		Lookup: func(name string) (string, bool) { return "t 1", name == "TOKEN" },
		Open:   func(name string) (io.ReadCloser, error) { return os.Open(filepath.Join(dir, name)) },
	}
	for _, args := range []string{
		`URL`,
		`URL/a/../b/./c?x=/../y`,
		`--path-as-is URL/a/../b`,
		`-g 'URL/?f[a]=1'`,
		`'URL/?f[]=1#frag'`,
		`-I URL/x`,
		`-X put URL -d x`,
		`URL -H "Authorization: Bearer $TOKEN" -H 'X-E;' -H Accept: -A '' -e ref`,
		`URL -A one -H 'User-Agent: two' -r 0-5`,
		`URL -d a=1 -d '' -d @f -d "it's $TOKEN!"`,
		`URL --data-binary @f`,
		`URL --data-raw @f`,
		`URL --json '{"a": "$b"}' --json @f`,
		`URL --json x -H 'Content-Type: a/b'`,
		`URL --data-urlencode 'a b=c d&é~' --data-urlencode '=x=y' --data-urlencode n@f --data-urlencode "$TOKEN"`,
		`-G URL/?k=1 -d q=x --data-urlencode "t=$TOKEN"`,
		`-T f URL`,
		`-T f URL/d/`,
		`-T f 'URL/d/?x=1'`,
		`URL -F 'a=  x y ;type=text/plain; charset=utf-8' -F 'b="q;\"z"' -F 'd=@f;filename="x;y"' -F 'e=<f' -F "g=$TOKEN" --form-string 'h=@x;y'`,
		`URL -d '[1]' -H 'Content-Type: application/x-www-form-urlencoded'`,
	} {
		command := "curl " + strings.ReplaceAll(args, "URL", srv.URL)
		r, err := Parse(command)
		if err != nil {
			t.Errorf("%s: %v", command, err)
			continue
		}
		want := send(command)
		if got := send(r.Curl()); got != want {
			t.Errorf("%s\nas %s\n got %q\nwant %q", command, r.Curl(), got, want)
		}
		if len(r.Body.Form) > 0 || r.Body.Upload != "" {
			continue // the client makes these bodies
		}
		// What parley describes: the request line, the headers, the body.
		u, err := r.FullURL(e)
		if err != nil {
			t.Errorf("%s: %v", command, err)
			continue
		}
		body, err := r.Payload(e)
		if err != nil {
			t.Errorf("%s: %v", command, err)
			continue
		}
		req := httptest.NewRequest(r.Method, u, nil)
		var lines []string
		for _, h := range r.Headers {
			if v, _ := h.Value.Expand(e.Lookup); !h.Remove {
				lines = append(lines, http.CanonicalHeaderKey(h.Name)+": "+v)
			}
		}
		slices.Sort(lines)
		if got := r.Method + " " + req.URL.RequestURI() + "\n" + strings.Join(lines, "\n") + "\n\n" + string(body); got != want {
			t.Errorf("%s\nparley %q\n  curl %q", command, got, want)
		}
	}
}
