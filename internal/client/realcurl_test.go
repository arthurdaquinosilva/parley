package client

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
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

func x509Key(pair tls.Certificate) ([]byte, error) {
	b, err := x509.MarshalPKCS8PrivateKey(pair.PrivateKey)
	return pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: b}), err
}

var boundary = regexp.MustCompile(`-*(parley-|-{10,})[A-Za-z0-9]+`)

// The same command, sent by parley and by the real curl, arrives the same.
func TestRealCurl(t *testing.T) {
	if _, err := exec.LookPath("curl"); err != nil {
		t.Skip("no curl")
	}
	got := make(chan string, 8)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var lines []string
		for name, values := range r.Header {
			// curl leaves out the length of no body, which some servers
			// refuse. A form's length follows from the boundary's; Expect is curl's way
			// to send a large body.
			if name == "User-Agent" && len(values[0]) > 4 || name == "Expect" || name == "Proxy-Connection" || name == "Content-Length" && values[0] == "0" || name == "Content-Length" && strings.HasPrefix(r.Header.Get("Content-Type"), "multipart") {
				continue
			}
			lines = append(lines, name+": "+strings.Join(values, ", "))
		}
		slices.Sort(lines)
		got <- boundary.ReplaceAllString(r.Method+" "+r.RequestURI+" "+r.Host+"\n"+strings.Join(lines, "\n")+"\n\n"+string(body), "BOUNDARY")
		if to := r.URL.Query().Get("to"); to != "" {
			w.Header().Set("Location", to)
			w.Header().Add("Set-Cookie", "k=v; Path=/")
			w.WriteHeader(302)
		}
	}))
	defer srv.Close()
	dir := t.TempDir()
	t.Chdir(dir)
	for name, content := range map[string]string{
		"f.txt": "a\r\nb \xff\n",
		"jar":   "127.0.0.1\tFALSE\t/\tFALSE\t0\tfrom\tjar\n",
		"netrc": "machine 127.0.0.1 login ada password pw\n",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	take := func(n int) string {
		var all []string
		for range n {
			select {
			case s := <-got:
				all = append(all, s)
			case <-time.After(5 * time.Second):
				t.Fatal("no request came")
			}
		}
		return strings.Join(all, "\n==\n")
	}
	for _, args := range []string{
		"URL",
		"URL/a/../b/%7Bx%7D/é?q=é",
		"-g 'URL/{x}/[y]?z={w}'",
		"-I URL",
		"-X DELETE URL/1",
		"-X POST URL",
		"URL -d a=1 -d @f.txt",
		"URL --data-binary @f.txt",
		`URL --json '{"a":1}'`,
		"URL -F a=1 -F f=@f.txt -F 'g=<f.txt' -F 'h=@f.txt;filename=\"x;y\\\"z\";type=a/b'",
		"-T f.txt URL/d/",
		"URL -u ada:pw",
		"http://ada:p%40w@HOST/",
		"URL --netrc-file netrc",
		"URL --oauth2-bearer tok",
		"URL -b a=1",
		"URL -b jar",
		"URL -H 'Host: other.dev' -H 'X-A: 1' -H 'X-A: 2' -H Accept:",
		"URL -r 0-5 -e ref -A one",
		"-L 'URL/?to=/end' -u ada:pw",
		"-L 'URL/?to=/end' -d a=1",
		"-L 'URL/?to=/end' -b jar",
		"-x HOST http://a.invalid/x?y=1 -U me:pw",
	} {
		command := "curl " + strings.NewReplacer("URL", srv.URL, "HOST", strings.TrimPrefix(srv.URL, "http://")).Replace(args)
		n := 1
		if strings.Contains(args, "to=") {
			n = 2
		}
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		cmd := exec.CommandContext(ctx, "sh", "-c", command+" -sS")
		cmd.Env = append(os.Environ(), "CURL_HOME="+dir, "HOME="+dir)
		out, err := cmd.CombinedOutput()
		cancel()
		if err != nil {
			t.Errorf("%s: %v %s", command, err, out)
			continue
		}
		want := strings.Replace(take(n), "%c3%a9", "%C3%A9", 1)
		send(t, command)
		if s := take(n); s != want {
			t.Errorf("%s\nparley %q\n  curl %q", args, s, want)
		}
	}
}
