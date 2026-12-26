package client

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"compress/zlib"
	"context"
	"crypto/tls"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httptrace"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/arthurdaquinosilva/parley/internal/exchange"
	"github.com/arthurdaquinosilva/parley/internal/request"
)

// send parses and sends a command, and returns the exchange and the body.
func send(t *testing.T, command string, change ...func(*Options)) (*exchange.Exchange, string) {
	t.Helper()
	e, body, err := trySend(t, command, change...)
	if err != nil {
		t.Fatalf("%s: %v", command, err)
	}
	return e, body
}

func trySend(t *testing.T, command string, change ...func(*Options)) (*exchange.Exchange, string, error) {
	t.Helper()
	r, err := request.Parse(command)
	if err != nil {
		t.Fatalf("%s: %v", command, err)
	}
	var body bytes.Buffer
	o := Options{
		UserAgent: "parley/test",
		Env: request.Env{Open: OpenFile, Lookup: func(n string) (string, bool) {
			v, ok := map[string]string{"TOKEN": "tok3n", "PW": "p:w"}[n]
			return v, ok
		}},
		Response: func(_ *exchange.Exchange, r io.Reader) error { _, err := io.Copy(&body, r); return err },
	}
	for _, f := range change {
		f(&o)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	e, err := Send(ctx, &r, o)
	return e, body.String(), err
}

// raw listens and gives each connection to f, after reading a request.
func raw(t *testing.T, f func(net.Conn)) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				_, _ = http.ReadRequest(bufio.NewReader(c))
				f(c)
			}()
		}
	}()
	return l.Addr().String()
}

func echo(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	fmt.Fprintf(w, "%s %s %s\n", r.Method, r.RequestURI, r.Proto)
	names := []string{}
	for n := range r.Header {
		names = append(names, n)
	}
	slices.Sort(names)
	for _, n := range names {
		fmt.Fprintf(w, "%s: %s\n", n, strings.Join(r.Header[n], "|"))
	}
	fmt.Fprintf(w, "\n%s", body)
}

func TestSend(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(echo))
	defer srv.Close()
	e, body := send(t, "POST "+srv.URL+"/a/{x}/é%20b?q=1 name=ada X-Token:$TOKEN -g")
	want := "POST /a/{x}/%C3%A9%20b?q=1 HTTP/1.1\nAccept: application/json\nContent-Length: 14\nContent-Type: application/json\n" +
		"User-Agent: parley/test\nX-Token: tok3n\n\n{\"name\":\"ada\"}"
	if body != want {
		t.Errorf("got %q\nwant %q", body, want)
	}
	h := e.Last()
	if e.Failure != nil || h.Status != 200 || h.Reason != "OK" || h.Protocol != "HTTP/1.1" || h.SentBody != 14 || h.Connections != 1 || h.Address == "" {
		t.Errorf("%+v", h)
	}
	p := h.Phases
	if p.Connect <= 0 || p.Wait <= 0 || p.Total < p.Connect+p.Wait || p.DNS != 0 || p.TLS != 0 {
		t.Errorf("phases %+v", p)
	}
	if e.Body.Size != int64(len(body)) || e.Body.Received != e.Body.Size {
		t.Errorf("body %+v, %d", e.Body, len(body))
	}
	added := map[string]bool{}
	for _, x := range h.Sent {
		added[x.Name] = x.Added
	}
	if !added["User-Agent"] || !added["Accept"] || !added["Content-Type"] || added["X-Token"] {
		t.Errorf("added: %v", added)
	}

	if _, body := send(t, "curl "+srv.URL+" -A '' -H Accept: -X POST -H 'x-lower: 1'"); body != "POST / HTTP/1.1\nContent-Length: 0\nX-Lower: 1\n\n" {
		t.Errorf("got %q", body)
	}
}

func TestLogins(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(echo))
	defer srv.Close()
	netrc := filepath.Join(t.TempDir(), "netrc")
	if err := os.WriteFile(netrc, []byte("# mine\nmachine 127.0.0.1\n login bob password \"s\\\"x\"\ndefault login d password e\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	withLogin := strings.Replace(srv.URL, "://", "://carl:url@", 1)
	for args, want := range map[string]string{
		srv.URL + ` -u "ada:$PW"`:                             "Basic " + b64("ada:p:w"),
		withLogin:                                             "Basic " + b64("carl:url"),
		withLogin + " -u ada:x":                               "Basic " + b64("ada:x"),
		srv.URL + ` --oauth2-bearer "$TOKEN"`:                 "Bearer tok3n",
		srv.URL + ` -u a:b -H 'Authorization: mine'`:          "mine",
		srv.URL + " --netrc-file " + netrc:                    "Basic " + b64(`bob:s"x`),
		withLogin + " --netrc-file " + netrc:                  "Basic " + b64(`bob:s"x`),
		withLogin + " --netrc-optional --netrc-file " + netrc: "Basic " + b64("carl:url"),
		srv.URL + " -u ada":                                   "Basic " + b64("ada:asked"),
	} {
		var secrets []string
		_, body := send(t, "curl "+args, func(o *Options) {
			o.Password = func(string) (string, error) { return "asked", nil }
			o.Secret = func(s string) { secrets = append(secrets, s) }
		})
		if !strings.Contains(body, "Authorization: "+want+"\n") {
			t.Errorf("%s: %q", args, body)
		}
		if _, token, ok := strings.Cut(want, " "); ok && !slices.Contains(secrets, token) {
			t.Errorf("%s: the mask was not told of %q: %q", args, token, secrets)
		}
	}
	if _, _, err := trySend(t, "curl "+srv.URL+" -u ada"); err == nil {
		t.Error("no password, and no error")
	}
	if _, _, err := trySend(t, "curl "+srv.URL+" --netrc-file /nowhere"); err == nil {
		t.Error("no .netrc, and no error")
	}
}

func b64(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }

func TestRedirects(t *testing.T) {
	other := httptest.NewServer(http.HandlerFunc(echo))
	defer other.Close()
	mux := http.NewServeMux()
	mux.HandleFunc("/", echo)
	mux.HandleFunc("/to/{code}", func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		http.SetCookie(w, &http.Cookie{Name: "seen", Value: "yes", Path: "/"})
		w.Header().Set("Location", r.URL.Query().Get("u"))
		var code int
		fmt.Sscan(r.PathValue("code"), &code)
		w.WriteHeader(code)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	for _, c := range []struct{ args, want string }{
		{"curl -L URL/to/302?u=/end -d a=1", "GET /end"},
		{"curl -L URL/to/303?u=/end -T " + os.DevNull, "GET /end"},
		{"curl -L URL/to/307?u=/end -d a=1", "POST /end"},
		{"curl -L URL/to/302?u=/end -X DELETE", "DELETE /end"},
		{"curl -L URL/to/301?u=../end%20x", "GET /end%20x"},
	} {
		e, body := send(t, strings.ReplaceAll(c.args, "URL", srv.URL))
		if !strings.HasPrefix(body, c.want+" ") || len(e.Hops) != 2 || e.Hops[0].Status/100 != 3 || e.Hops[1].Because != exchange.Redirect {
			t.Errorf("%s: %q %+v", c.args, body, e.Hops)
		}
		if strings.HasPrefix(c.want, "POST") != strings.HasSuffix(body, "\n\na=1") {
			t.Errorf("%s: the body: %q", c.args, body)
		}
	}

	// The same host keeps the logins; another gets none of them.
	secrets := ` -u ada:pw -H 'X-Api-Key: k' -H "X-Mine: $TOKEN" -H 'X-Plain: p' -b c=1`
	_, body := send(t, "curl -L "+srv.URL+"/to/302?u=/end"+secrets)
	for _, h := range []string{"Authorization: Basic", "X-Api-Key: k", "X-Mine: tok3n", "X-Plain: p", "Cookie: c=1; seen=yes"} {
		if !strings.Contains(body, h) {
			t.Errorf("the same host did not get %s: %q", h, body)
		}
	}
	withLogin := strings.Replace(srv.URL, "://", "://carl:url@", 1)
	for _, first := range []string{srv.URL, withLogin} {
		e, body := send(t, "curl -L "+first+"/to/302?u="+url.QueryEscape(other.URL)+secrets)
		if !strings.Contains(body, "X-Plain: p") {
			t.Errorf("an ordinary header was lost: %q", body)
		}
		for _, h := range []string{"Authorization", "X-Api-Key", "X-Mine", "Cookie", "tok3n"} {
			if strings.Contains(body, h) {
				t.Errorf("another host got %s: %q", h, body)
			}
		}
		if len(e.Notes) != 1 {
			t.Errorf("notes: %q", e.Notes)
		}
	}
	e, _ := send(t, "curl -L "+srv.URL+"/to/307?u="+url.QueryEscape(other.URL)+" -d password=1")
	if e.Status() != 307 || len(e.Hops) != 1 || len(e.Notes) != 1 {
		t.Errorf("a body was sent to another host: %+v", e)
	}
	e, _ = send(t, "curl -L "+srv.URL+"/to/302?u=ftp://x/")
	if e.Status() != 302 || len(e.Notes) != 1 {
		t.Errorf("ftp: %+v", e)
	}
	e, _ = send(t, "curl "+srv.URL+"/to/302?u=/end")
	if e.Status() != 302 || len(e.Hops) != 1 {
		t.Errorf("without -L: %+v", e)
	}
	loop := httptest.NewServer(http.RedirectHandler("/again", http.StatusFound))
	defer loop.Close()
	e, _ = send(t, "curl -L --max-redirs 3 "+loop.URL)
	if e.Failure == nil || e.Failure.Kind != exchange.Redirects || len(e.Hops) != 4 {
		t.Errorf("a loop: %+v", e)
	}
}

func TestOrigin(t *testing.T) {
	parse := func(s string) *url.URL { u, _ := url.Parse(s); return u }
	for _, c := range []struct {
		a, b string
		want bool
	}{
		{"https://a.dev", "https://A.dev:443/x", true}, {"http://a.dev", "http://a.dev:80", true},
		{"https://a.dev", "http://a.dev", false}, {"http://a.dev", "https://a.dev", false},
		{"https://a.dev", "https://a.dev:444", false}, {"https://a.dev", "https://b.a.dev", false},
	} {
		if sameOrigin(parse(c.a), parse(c.b)) != c.want {
			t.Errorf("%s %s", c.a, c.b)
		}
	}
}

func TestRetries(t *testing.T) {
	var n atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if n.Add(1) < 3 {
			w.Header().Set("Retry-After", "0")
			w.WriteHeader(503)
			return
		}
		echo(w, r)
	}))
	defer srv.Close()
	e, body := send(t, "curl --retry 5 -d a=1 "+srv.URL)
	if len(e.Hops) != 3 || e.Status() != 200 || e.Hops[1].Because != exchange.Retry || !strings.HasSuffix(body, "a=1") {
		t.Errorf("%+v %q", e.Hops, body)
	}
	n.Store(0)
	if e, _ := send(t, "curl "+srv.URL); len(e.Hops) != 1 || e.Status() != 503 {
		t.Errorf("tried again without being asked: %+v", e.Hops)
	}
	e, _ = send(t, "curl --retry 2 --retry-delay 0.01 --retry-connrefused "+closed(t))
	if len(e.Hops) != 3 || e.Failure == nil || e.Failure.Kind != exchange.Refused {
		t.Errorf("%+v", e)
	}
}

func closed(t *testing.T) string {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	return "http://" + l.Addr().String()
}

func TestFailures(t *testing.T) {
	silent := raw(t, func(net.Conn) { time.Sleep(3 * time.Second) })
	reset := raw(t, func(c net.Conn) { _ = c.(*net.TCPConn).SetLinger(0) })
	gone := raw(t, func(net.Conn) {})
	half := raw(t, func(c net.Conn) { fmt.Fprint(c, "HTTP/1.1 200 OK\r\nContent-Length: 10\r\n\r\nhalf") })
	chunk := raw(t, func(c net.Conn) { fmt.Fprint(c, "HTTP/1.1 200 OK\r\nTransfer-Encoding: chunked\r\n\r\n5\r\nha") })
	slow := raw(t, func(c net.Conn) {
		fmt.Fprint(c, "HTTP/1.1 200 OK\r\nContent-Length: 10\r\n\r\nhalf")
		time.Sleep(3 * time.Second)
	})
	garbage := raw(t, func(c net.Conn) { fmt.Fprint(c, "SSH-2.0-OpenSSH\r\n\r\n") })
	header := raw(t, func(c net.Conn) { fmt.Fprint(c, "HTTP/1.1 200 OK\r\nbroken header\r\n\r\n") })
	huge := raw(t, func(c net.Conn) { fmt.Fprint(c, "HTTP/1.1 200 OK\r\nX: "+strings.Repeat("x", 2<<20)+"\r\n\r\n") })
	badGzip := raw(t, func(c net.Conn) {
		fmt.Fprint(c, "HTTP/1.1 200 OK\r\nContent-Encoding: gzip\r\nContent-Length: 5\r\n\r\nhello")
	})
	tlsSrv := httptest.NewTLSServer(http.HandlerFunc(echo))
	defer tlsSrv.Close()
	tlsSrv.Config.ErrorLog = nil
	for _, c := range []struct {
		args  string
		kind  exchange.Kind
		phase string
	}{
		{closed(t), exchange.Refused, "connect"},
		{"-m 0.2 " + silent, exchange.Timeout, "wait"},
		{"-m 0.2 " + slow, exchange.Timeout, "download"},
		{reset, exchange.Reset, "wait"},
		{gone, exchange.Reset, "wait"},
		{half, exchange.Cut, "download"},
		{chunk, exchange.Cut, "download"},
		{garbage, exchange.Protocol, ""},
		{header, exchange.Protocol, ""},
		{huge, exchange.Protocol, ""},
		{"--compressed " + badGzip, exchange.Protocol, "download"},
		{tlsSrv.URL, exchange.Certificate, "tls"},
		{strings.Replace(half, "127", "https://127", 1), exchange.TLSFailed, "tls"},
		{"http://nowhere..invalid", exchange.DNS, "dns"},
		{"-x " + strings.TrimPrefix(closed(t), "http://") + " http://a.invalid", exchange.Proxy, ""},
	} {
		e, _ := send(t, "curl "+c.args)
		if e.Failure == nil || e.Failure.Kind != c.kind || c.phase != "" && e.Failure.Phase != c.phase {
			t.Errorf("%s: %+v, want %s in %s", c.args, e.Failure, c.kind, c.phase)
		} else if strings.Contains(e.Failure.Message, "http://") {
			t.Errorf("%s: the message quotes a URL: %s", c.args, e.Failure.Message)
		} else {
			t.Log(e.Failure.Message)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(100*time.Millisecond, cancel)
	r, _ := request.Parse(silent)
	if e, err := Send(ctx, &r, Options{}); err != nil || e.Failure == nil || e.Failure.Kind != exchange.Canceled {
		t.Errorf("canceled: %+v %v", e, err)
	}
}

func TestTLS(t *testing.T) {
	var mu sync.Mutex
	var saw *tls.ConnectionState
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		saw = r.TLS
		mu.Unlock()
		echo(w, r)
	}))
	srv.EnableHTTP2 = true
	srv.TLS = &tls.Config{ClientAuth: tls.RequestClientCert}
	srv.StartTLS()
	defer srv.Close()
	dir := t.TempDir()
	ca := filepath.Join(dir, "ca.pem")
	if err := os.WriteFile(ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw}), 0o600); err != nil {
		t.Fatal(err)
	}

	e, body := send(t, "curl --cacert "+ca+" "+srv.URL)
	h := e.Last()
	if e.Failure != nil || !strings.Contains(body, "HTTP/2") || h.TLS == nil || !h.TLS.Verified || h.TLS.ALPN != "h2" || len(h.TLS.Chain) == 0 || h.Phases.TLS <= 0 {
		t.Errorf("%+v %+v %q", e.Failure, h.TLS, body)
	}
	if _, body := send(t, "curl --http1.1 --tls-max 1.2 --cacert "+ca+" "+srv.URL); !strings.Contains(body, "HTTP/1.1") {
		t.Errorf("%q", body)
	}
	if saw.Version != tls.VersionTLS12 {
		t.Errorf("--tls-max: %x", saw.Version)
	}
	e, _ = send(t, "curl -k "+srv.URL)
	if x := e.Last().TLS; e.Failure != nil || x.Verified || x.Problem == "" {
		t.Errorf("-k: %+v %+v", e.Failure, x)
	}
	e, _ = send(t, "curl "+srv.URL)
	if x := e.Last().TLS; e.Failure == nil || x == nil || x.Verified || len(x.Chain) == 0 || x.Problem == "" {
		t.Errorf("a bad certificate: %+v %+v", e.Failure, x)
	}

	// Its own certificate serves as the client's.
	pair := srv.TLS.Certificates[0]
	key, err := x509Key(pair)
	if err != nil {
		t.Fatal(err)
	}
	keyFile := filepath.Join(dir, "key.pem")
	if err := os.WriteFile(keyFile, key, 0o600); err != nil {
		t.Fatal(err)
	}
	send(t, "curl -k --cert "+ca+" --key "+keyFile+" "+srv.URL)
	if len(saw.PeerCertificates) != 1 {
		t.Error("the client's certificate did not arrive")
	}
	for _, args := range []string{"--cert " + ca, "--cert " + keyFile + ":pw", "--key " + keyFile, "--cacert " + keyFile} {
		if _, _, err := trySend(t, "curl "+args+" "+srv.URL); err == nil {
			t.Errorf("%s: no error", args)
		}
	}
}

func TestHTTP2PriorKnowledge(t *testing.T) {
	srv := httptest.NewUnstartedServer(http.HandlerFunc(echo))
	srv.Config.Protocols = new(http.Protocols)
	srv.Config.Protocols.SetUnencryptedHTTP2(true)
	srv.Start()
	defer srv.Close()
	if _, body := send(t, "curl --http2-prior-knowledge -g '"+srv.URL+"/{x}'"); !strings.HasPrefix(body, "GET /{x} HTTP/2") {
		t.Errorf("%q", body)
	}
}

func TestCompression(t *testing.T) {
	want := strings.Repeat("hello ", 1000)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		kind := strings.Trim(r.URL.Path, "/")
		w.Header().Set("Content-Encoding", kind)
		w.Header().Set("X-Asked", r.Header.Get("Accept-Encoding"))
		var z io.WriteCloser = gzip.NewWriter(w)
		if kind == "deflate" {
			z = zlib.NewWriter(w)
		}
		fmt.Fprint(z, want)
		z.Close()
	}))
	defer srv.Close()
	for _, kind := range []string{"gzip", "deflate"} {
		e, body := send(t, "curl --compressed "+srv.URL+"/"+kind)
		if body != want || e.Body.Encoding != kind || e.Body.Size != 6000 || e.Body.Received >= 6000 || e.Last().Header("X-Asked") != "gzip, deflate" {
			t.Errorf("%s: %d bytes, %+v", kind, len(body), e.Body)
		}
	}
	e, body := send(t, "curl "+srv.URL+"/gzip")
	if body == want || e.Body.Encoding != "" || e.Last().Header("X-Asked") != "" {
		t.Errorf("without --compressed the bytes changed: %+v", e.Body)
	}
	if _, body := send(t, "curl "+srv.URL+"/gzip", func(o *Options) { o.Decode = true }); body != want {
		t.Error("Decode did not")
	}
}

func TestUploads(t *testing.T) {
	type got struct {
		length int64
		parts  []string
	}
	ch := make(chan got, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		g := got{length: r.ContentLength}
		if m, err := r.MultipartReader(); err == nil {
			for {
				p, err := m.NextRawPart()
				if err != nil {
					break
				}
				b, _ := io.ReadAll(p)
				g.parts = append(g.parts, fmt.Sprintf("%s|%s|%s|%s", p.FormName(), p.FileName(), p.Header.Get("Content-Type"), b))
			}
		} else {
			b, _ := io.ReadAll(r.Body)
			g.parts = []string{string(b)}
		}
		ch <- g
	}))
	defer srv.Close()
	dir := t.TempDir()
	file := filepath.Join(dir, "a.txt")
	if err := os.WriteFile(file, []byte("content"), 0o600); err != nil {
		t.Fatal(err)
	}
	stdin := func(o *Options) {
		o.Env.Open = func(n string) (io.ReadCloser, error) {
			if n == "-" {
				return io.NopCloser(strings.NewReader("from stdin")), nil
			}
			return os.Open(n)
		}
	}
	for args, want := range map[string]got{
		"-T " + file: {7, []string{"content"}},
		"-T -":       {-1, []string{"from stdin"}},
		"-F a=1 -F f=@" + file + " -F 'g=<" + file + "' -F 'h=@-;filename=\"x\\\"y\";type=a/b'": {-1,
			[]string{"a|||1", "f|a.txt|text/plain|content", "g|||content", "h|x%22y|a/b|from stdin"}},
	} {
		send(t, "curl "+args+" "+srv.URL, stdin)
		if g := <-ch; g.length != want.length || !slices.Equal(g.parts, want.parts) {
			t.Errorf("%s: %+v", args, g)
		}
	}
	send(t, "curl -F a=1 -F f=@"+file+" "+srv.URL)
	if g := <-ch; g.length <= 0 || len(g.parts) != 2 {
		t.Errorf("a form of known size: %+v", g)
	}
	for _, args := range []string{"-T /nowhere/x", "-F a=@/nowhere/x", "-T " + dir} {
		if _, _, err := trySend(t, "curl "+args+" "+srv.URL); err == nil {
			t.Errorf("%s: no error", args)
		}
	}
}

func TestCookies(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/login" {
			w.Header()["Set-Cookie"] = []string{"sid=s3ss; Path=/; HttpOnly", "old=1; Max-Age=0", "evil=1; Domain=other.dev", "deep=1; Path=/deep", "sec=1; Secure"}
		}
		fmt.Fprint(w, r.Header.Get("Cookie"))
	}))
	defer srv.Close()
	file := filepath.Join(t.TempDir(), "jar")
	send(t, "curl -c "+file+" "+srv.URL+"/login")
	b, err := os.ReadFile(file)
	if err != nil || !strings.Contains(string(b), "#HttpOnly_127.0.0.1\tFALSE\t/\tFALSE\t0\tsid\ts3ss\n") || strings.Contains(string(b), "evil") || strings.Contains(string(b), "\told\t") {
		t.Fatalf("%q %v", b, err)
	}
	if st, _ := os.Stat(file); st.Mode().Perm() != 0o600 {
		t.Errorf("mode %v", st.Mode())
	}
	if _, body := send(t, "curl -b "+file+" "+srv.URL); body != "sid=s3ss" {
		t.Errorf("%q", body)
	}
	if _, body := send(t, "curl -b x=y -b "+file+" "+srv.URL+"/deep/er"); body != "x=y; deep=1; sid=s3ss" {
		t.Errorf("%q", body)
	}
	if _, body := send(t, "curl "+srv.URL); body != "" {
		t.Errorf("a cookie nobody asked for: %q", body)
	}
}

func TestJar(t *testing.T) {
	u := func(s string) *url.URL { u, _ := url.Parse(s); return u }
	now := time.Now()
	j := &jar{}
	j.store(u("https://www.shop.co.uk/a/b"), []string{"a=1; Domain=shop.co.uk", "b=2; Domain=co.uk", "c=3; Domain=uk", "d=4", "e=5; Secure; Path=/a", "junk"}, now)
	names := func(url string) string {
		var s string
		for _, c := range j.forURL(u(url), now) {
			s += c.name
		}
		return s
	}
	for url, want := range map[string]string{
		"https://www.shop.co.uk/a/x": "ade", "http://www.shop.co.uk/a": "", "https://api.shop.co.uk/a": "a",
		"https://evil.co.uk/a": "", "https://notshop.co.uk/a": "", "https://www.shop.co.uk/ab": "",
	} {
		if got := names(url); got != want {
			t.Errorf("%s: %q, want %q", url, got, want)
		}
	}
}

func TestProxies(t *testing.T) {
	origin := httptest.NewServer(http.HandlerFunc(echo))
	defer origin.Close()
	tlsOrigin := httptest.NewTLSServer(http.HandlerFunc(echo))
	defer tlsOrigin.Close()
	saw := make(chan string, 4)
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		saw <- r.Method + " " + r.RequestURI + " " + r.Header.Get("Proxy-Authorization") + " " + r.Header.Get("Authorization")
		if r.Header.Get("Proxy-Authorization") == "Basic "+b64("no:no") {
			w.WriteHeader(407)
			return
		}
		if r.Method != "CONNECT" {
			fmt.Fprint(w, "proxied")
			return
		}
		up, err := net.Dial("tcp", r.Host)
		if err != nil {
			w.WriteHeader(502)
			return
		}
		w.WriteHeader(200)
		c, _, _ := w.(http.Hijacker).Hijack()
		go func() { _, _ = io.Copy(up, c); up.Close() }()
		_, _ = io.Copy(c, up)
		c.Close()
	}))
	defer proxy.Close()
	host := strings.TrimPrefix(proxy.URL, "http://")

	e, body := send(t, "curl -x "+host+" -U me:pw http://a.invalid/x?y=1")
	if got := <-saw; body != "proxied" || got != "GET http://a.invalid/x?y=1 Basic "+b64("me:pw")+" " || e.Last().Proxy != proxy.URL {
		t.Errorf("%q %q %+v", body, got, e.Last())
	}
	// A login for the origin does not reach the proxy, nor the other way.
	_, body = send(t, "curl -k -x "+host+" -U me:pw -u ada:x "+tlsOrigin.URL+"/x")
	if got := <-saw; !strings.HasPrefix(got, "CONNECT ") || !strings.HasSuffix(got, b64("me:pw")+" ") || !strings.Contains(body, b64("ada:x")) || strings.Contains(body, "Proxy") {
		t.Errorf("%q %q", got, body)
	}
	e, _ = send(t, "curl -k -x "+host+" -U no:no "+tlsOrigin.URL)
	<-saw
	if e.Failure == nil || e.Failure.Kind != exchange.Proxy || !strings.Contains(e.Failure.Message, "407") {
		t.Errorf("%+v", e.Failure)
	}

	env := func(vars ...string) func(*Options) {
		return func(o *Options) {
			o.Environ = func(n string) string {
				if i := slices.Index(vars, n); i >= 0 {
					return vars[i+1]
				}
				return ""
			}
		}
	}
	if _, body := send(t, origin.URL, env("http_proxy", proxy.URL)); body != "proxied" {
		t.Error("http_proxy was not used for localhost")
	}
	<-saw
	for _, o := range [][]string{{"HTTP_PROXY", proxy.URL}, {"http_proxy", proxy.URL, "no_proxy", "a.dev, 127.0.0.0/8"}, {"http_proxy", proxy.URL, "NO_PROXY", "*"}} {
		if _, body := send(t, origin.URL, env(o...)); body == "proxied" {
			t.Errorf("%v: the proxy was used", o)
		}
	}
	if _, body := send(t, "curl "+origin.URL+" -x ''", env("http_proxy", proxy.URL)); body == "proxied" {
		t.Error("-x '' used the proxy")
	}
	if _, _, err := trySend(t, "curl -x socks4://x "+origin.URL); err == nil {
		t.Error("socks4: no error")
	}
}

func TestWhereToConnect(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, r.Host) }))
	defer srv.Close()
	_, port, _ := net.SplitHostPort(strings.TrimPrefix(srv.URL, "http://"))
	if _, body := send(t, "curl http://made.up:"+port+" --resolve made.up:"+port+":127.0.0.1"); body != "made.up:"+port {
		t.Errorf("--resolve: %q", body)
	}
	if _, body := send(t, "curl "+srv.URL+" -H 'Host: other.dev'"); body != "other.dev" {
		t.Errorf("-H Host: %q", body)
	}
	if e, _ := send(t, "curl -6 "+srv.URL); e.Failure == nil {
		t.Error("-6 reached an IPv4 address")
	}
	dir, err := os.MkdirTemp("", "p") // a socket's path must be short
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	l, err := net.Listen("unix", filepath.Join(dir, "s"))
	if err != nil {
		t.Skip(err)
	}
	unix := &httptest.Server{Listener: l, Config: &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, "socket ", r.Host) })}}
	unix.Start()
	defer unix.Close()
	if _, body := send(t, "curl http://docker/x --unix-socket "+l.Addr().String()); body != "socket docker" {
		t.Errorf("--unix-socket: %q", body)
	}
}

// The body is handed over as it comes, not at its end.
func TestStreams(t *testing.T) {
	next := make(chan bool)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		for i := range 3 {
			fmt.Fprintf(w, "data: %d\n\n", i)
			w.(http.Flusher).Flush()
			<-next
		}
	}))
	defer srv.Close()
	stop := errors.New("enough")
	_, _, err := trySend(t, srv.URL, func(o *Options) {
		o.Response = func(e *exchange.Exchange, r io.Reader) error {
			if e.Status() != 200 {
				t.Errorf("%+v", e)
			}
			lines := bufio.NewScanner(r)
			for i := range 3 {
				if !lines.Scan() || lines.Text() != fmt.Sprintf("data: %d", i) {
					t.Errorf("%q", lines.Text())
				}
				lines.Scan()
				next <- true
			}
			return stop
		}
	})
	if err != stop {
		t.Errorf("the caller's error: %v", err)
	}
}

func FuzzFiles(f *testing.F) {
	f.Add("machine a login b password \"c d\"\nmacdef x\ny\n\ndefault login z")
	f.Add("#HttpOnly_.a.dev\tTRUE\t/\tTRUE\t0\tn\tv\n.a\t\t\t\t9\t\t")
	f.Fuzz(func(t *testing.T, s string) {
		_, _ = findMachine(parseNetrc(s), "a")
		j := &jar{}
		_ = j.read("x", func(string) (io.ReadCloser, error) { return io.NopCloser(strings.NewReader(s)), nil })
		u, _ := url.Parse("https://b.a.dev/x")
		j.store(u, strings.Split(s, "\n"), time.Now())
		_ = j.forURL(u, time.Now())
		if to, err := parseReference(s); err == nil {
			_ = rawPath(u.ResolveReference(to))
		}
	})
}

// A fast server's answer may arrive before Go says that the request was
// written: the wait still counts from when its last part was handed over.
func TestWaitWhenWrittenLate(t *testing.T) {
	t0 := time.Now()
	at := func(ms int) time.Time { return t0.Add(time.Duration(ms) * time.Millisecond) }
	for name, c := range map[string]struct {
		handed, wrote time.Time
		sending       bool
		send, wait    int
	}{
		"in order":             {at(2), at(3), false, 3, 7},
		"said late":            {at(2), at(11), false, 2, 8},
		"never said":           {at(2), time.Time{}, false, 2, 8},
		"answered in the body": {at(9), at(12), true, 10, 0},
	} {
		st := &connState{started: t0, gotConn: t0, handed: c.handed, wrote: c.wrote, sending: c.sending, firstByte: at(10), allDone: at(15)}
		p := st.phases()
		if p.Send != at(c.send).Sub(t0) || p.Wait != at(c.wait).Sub(t0) || p.Download != at(5).Sub(t0) {
			t.Errorf("%s: %+v", name, p)
		}
	}
}

// Go reads a body once more after its last byte, perhaps after the answer.
func TestWaitAfterLastByte(t *testing.T) {
	st := &connState{started: time.Now(), gotConn: time.Now(), sending: true}
	c := &sentCounter{strings.NewReader("body"), st, 4}
	c.Read(make([]byte, 10))
	last := st.handed
	time.Sleep(2 * time.Millisecond)
	st.firstByte = time.Now()
	c.Read(make([]byte, 10))
	if st.handed != last || st.sending || st.phases().Wait < time.Millisecond {
		t.Errorf("%+v", st.phases())
	}
}

// slowEnd is a body that takes its time to say that it has ended.
type slowEnd struct{ io.Reader }

func (s slowEnd) Read(p []byte) (int, error) {
	n, err := s.Reader.Read(p)
	if err != nil {
		time.Sleep(30 * time.Millisecond)
	}
	return n, err
}

// The same with a server: it answers while Go still looks for the body's end.
func TestWaitWithSlowEnd(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		time.Sleep(10 * time.Millisecond)
	}))
	defer srv.Close()
	st := &connState{started: time.Now(), progress: func(string) {}, sending: true}
	req, err := http.NewRequestWithContext(httptrace.WithClientTrace(t.Context(), st.trace()), "POST", srv.URL, &sentCounter{slowEnd{strings.NewReader("body")}, st, 4})
	if err != nil {
		t.Fatal(err)
	}
	req.ContentLength = 4
	tr := &http.Transport{}
	defer tr.CloseIdleConnections()
	resp, err := tr.RoundTrip(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if p := st.phases(); p.Wait < 9*time.Millisecond || p.Send > p.Wait {
		t.Errorf("%+v", p)
	}
}
