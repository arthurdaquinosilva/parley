// Package client sends a request and measures it. It follows redirects,
// tries again, and keeps cookies itself, so that each step is seen and no
// login goes where it should not.
package client

import (
	"bufio"
	"bytes"
	"compress/flate"
	"compress/gzip"
	"compress/zlib"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/arthurdaquinosilva/parley/internal/exchange"
	"github.com/arthurdaquinosilva/parley/internal/request"
	"github.com/arthurdaquinosilva/parley/internal/secret"
)

// Limits where the request has none of its own.
const (
	DefaultConnectTimeout = 30 * time.Second
	// DefaultIdle is how long nothing may arrive, before the response or in
	// the middle of it. An event stream may be silent for longer.
	DefaultIdle = 5 * time.Minute
)

// Options are what a request does not say.
type Options struct {
	Env       request.Env
	Environ   func(name string) string // for proxies; nil: no proxies from the environment
	UserAgent string
	Netrc     string        // the path of the usual .netrc
	Timeout   time.Duration // when the request has none
	// Password asks for the password of -u USER; nil: an error.
	Password func(user string) (string, error)
	// Secret hears of every login the client puts together.
	Secret func(value string)
	// Decode undoes the response's compression even when it was not asked
	// for with --compressed: to show it, not to save it.
	Decode bool
	// Header adds headers of the caller's, such as Range to go on with a
	// download.
	Header []exchange.Header
	// Response is called once, when the final response starts, to read its
	// body. What it leaves unread is not downloaded. nil: the body is read
	// and dropped.
	Response func(e *exchange.Exchange, body io.Reader) error
	// Progress is called as the state changes, from the sending goroutine:
	// "looking up", "connecting"….
	Progress func(what string)
}

// Send sends r. The error is a mistake in the request, or what
// Options.Response returned; a failure on the network is in the Exchange.
func Send(ctx context.Context, r *request.Request, o Options) (*exchange.Exchange, error) {
	s := &sender{r: r, o: o, ex: &exchange.Exchange{Started: time.Now()}}
	if s.o.Secret == nil {
		s.o.Secret = func(string) {}
	}
	if s.o.Progress == nil {
		s.o.Progress = func(string) {}
	}
	if err := s.prepare(); err != nil {
		return nil, err
	}
	defer s.transport.CloseIdleConnections()
	timeout := r.Timeout
	if timeout == 0 {
		timeout = o.Timeout
	}
	if timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeoutCause(ctx, timeout, fmt.Errorf("no complete response within %s", timeout))
		defer cancel()
	}
	err := s.run(ctx)
	s.ex.Total = time.Since(s.ex.Started)
	if err != nil {
		return s.ex, err
	}
	return s.ex, s.saveCookies()
}

type sender struct {
	r         *request.Request
	o         Options
	ex        *exchange.Exchange
	transport *http.Transport
	proxies   proxies
	jar       *jar // nil: no cookies are kept
	body      body

	first   *url.URL // where the logins of the request belong
	headers []exchange.Header
	// sensitive are the names of the headers that stay with the first host.
	sensitive map[string]bool
	host      string // from -H Host:
	cookie    string // from -b name=value
	basic     string // user:password
	netrc     []machine
	state     *connState
}

// prepare fills in the variables and reads the files that are needed before
// anything is sent.
func (s *sender) prepare() error {
	r, look := s.r, s.o.Env.Lookup
	full, err := r.FullURL(s.o.Env)
	if err != nil {
		return err
	}
	if s.first, err = parseURL(full); err != nil {
		return err
	}
	if s.body, err = makeBody(r, s.o.Env); err != nil {
		return err
	}
	if err := s.prepareHeaders(); err != nil {
		return err
	}
	if err := s.prepareLogin(); err != nil {
		return err
	}
	if len(r.Cookies) > 0 || r.CookieJar != "" {
		s.jar = &jar{}
	}
	var pairs []string
	for _, c := range r.Cookies {
		v, err := c.Expand(look)
		if err != nil {
			return err
		}
		if strings.Contains(v, "=") {
			pairs = append(pairs, v)
			s.o.Secret(v)
			continue
		}
		if err := s.jar.read(v, s.o.Env.Open); err != nil {
			return err
		}
	}
	s.cookie = strings.Join(pairs, "; ")
	if s.proxies, err = s.readProxies(); err != nil {
		return err
	}
	s.transport, err = s.newTransport()
	return err
}

func (s *sender) prepareHeaders() error {
	s.sensitive = map[string]bool{}
	removed := map[string]bool{}
	for _, h := range s.r.Headers {
		if h.Remove {
			removed[strings.ToLower(h.Name)] = true
			continue
		}
		v, err := h.Value.Expand(s.o.Env.Lookup)
		if err != nil {
			return err
		}
		if strings.ContainsAny(v, "\r\n\x00") {
			return fmt.Errorf("the header %s has a line break in its value", h.Name)
		}
		v = strings.Trim(v, " \t")
		switch strings.ToLower(h.Name) {
		case "host":
			s.host = v
			continue
		case "content-length":
			if n, err := strconv.ParseInt(v, 10, 64); err != nil || n != s.body.size {
				return errors.New("parley sets Content-Length itself, to the length of the body: leave it out")
			}
			continue
		case "transfer-encoding":
			if !strings.EqualFold(v, "chunked") {
				return errors.New("of Transfer-Encoding, only chunked is supported")
			}
			s.body.size = -1
			continue
		}
		if secret.Header(h.Name) || len(h.Value.Vars()) > 0 {
			s.sensitive[strings.ToLower(h.Name)] = true
			if secret.Header(h.Name) {
				s.o.Secret(v)
				if _, token, ok := strings.Cut(v, " "); ok { // Bearer TOKEN
					s.o.Secret(token)
				}
			}
		}
		s.headers = append(s.headers, exchange.Header{Name: h.Name, Value: v, Added: h.Added})
	}
	for _, h := range s.o.Header {
		h.Added = true
		s.headers = append(s.headers, h)
	}
	add := func(name, value string) {
		if !removed[strings.ToLower(name)] && !has(s.headers, name) {
			s.headers = append(s.headers, exchange.Header{Name: name, Value: value, Added: true})
		}
	}
	if s.body.contentType != "" {
		add("Content-Type", s.body.contentType)
	}
	add("Accept", "*/*")
	add("User-Agent", s.o.UserAgent)
	if s.r.Compressed {
		add("Accept-Encoding", "gzip, deflate")
	}
	return nil
}

func has(headers []exchange.Header, name string) bool {
	return slices.ContainsFunc(headers, func(h exchange.Header) bool { return strings.EqualFold(h.Name, name) })
}

func (s *sender) prepareLogin() error {
	r, look := s.r, s.o.Env.Lookup
	if r.User != "" {
		v, err := r.User.Expand(look)
		if err != nil {
			return err
		}
		if !strings.Contains(v, ":") {
			if s.o.Password == nil {
				return errors.New("-u has no password: write it as user:$PASSWORD")
			}
			pw, err := s.o.Password(v)
			if err != nil {
				return err
			}
			v += ":" + pw
		}
		s.basic = v
	}
	if r.Bearer != "" {
		v, err := r.Bearer.Expand(look)
		if err != nil {
			return err
		}
		if strings.ContainsAny(v, "\r\n\x00") {
			return errors.New("the bearer token has a line break in it")
		}
		s.o.Secret(v)
		if !has(s.headers, "Authorization") {
			s.headers = append(s.headers, exchange.Header{Name: "Authorization", Value: "Bearer " + v})
			s.sensitive["authorization"] = true
		}
	}
	if r.Netrc != request.NetrcOff {
		path, err := r.NetrcFile.Expand(look)
		if err != nil {
			return err
		}
		if path == "" {
			path = s.o.Netrc
		}
		if s.netrc, err = readNetrc(path, s.o.Env.Open); err != nil && r.Netrc == request.NetrcRequired {
			return err
		}
	}
	return nil
}

// login is the user:password for u, which is at the first host or not.
func (s *sender) login(u *url.URL, home bool) string {
	if home && s.basic != "" {
		return s.basic
	}
	fromURL := ""
	if u.User != nil {
		pw, _ := u.User.Password()
		fromURL = u.User.Username() + ":" + pw
	}
	if fromURL == "" || s.r.Netrc == request.NetrcRequired {
		if m, ok := findMachine(s.netrc, u.Hostname()); ok {
			return m.login + ":" + m.password
		}
	}
	return fromURL
}

func (s *sender) run(ctx context.Context) error {
	hop := exchange.Hop{Method: s.r.Method}
	u, redirects, tries, started := s.first, 0, 0, time.Now()
	delay := time.Second
	for {
		resp, failure, finish := s.hop(ctx, &hop, u)
		hop.Failure = failure

		if wait, again := s.again(&hop, failure, tries, started, delay); again && ctx.Err() == nil {
			finish(true)
			s.ex.Hops = append(s.ex.Hops, hop)
			tries++
			delay = min(2*delay, 10*time.Minute)
			s.o.Progress(fmt.Sprintf("waiting %s to try again", wait))
			select {
			case <-ctx.Done():
				s.ex.Failure = s.fail(ctx, ctx.Err(), "wait")
				return nil
			case <-time.After(wait):
			}
			hop = exchange.Hop{Because: exchange.Retry, Method: hop.Method}
			continue
		}
		if failure != nil {
			finish(true)
			s.ex.Hops = append(s.ex.Hops, hop)
			s.ex.Failure = failure
			return nil
		}

		next, why := s.next(&hop, u)
		if next != nil {
			if s.r.MaxRedirects >= 0 && redirects >= s.r.MaxRedirects {
				finish(true)
				s.ex.Hops = append(s.ex.Hops, hop)
				s.ex.Failure = &exchange.Failure{Kind: exchange.Redirects, Phase: "wait",
					Message: fmt.Sprintf("stopped after %d redirects: the last one leads on to another", redirects)}
				return nil
			}
			finish(true)
			s.ex.Hops = append(s.ex.Hops, hop)
			redirects++
			method := hop.Method
			if hop.Status == 303 && method != "HEAD" || hop.Status <= 302 && method == "POST" {
				method = "GET"
				s.body = body{}
				s.headers = slices.DeleteFunc(s.headers, func(h exchange.Header) bool { return strings.HasPrefix(strings.ToLower(h.Name), "content-") })
			}
			hop = exchange.Hop{Because: exchange.Redirect, Method: method}
			u = next
			continue
		}
		if why != "" {
			s.ex.Notes = append(s.ex.Notes, why)
		}
		s.ex.Hops = append(s.ex.Hops, hop)
		return s.deliver(ctx, resp, finish)
	}
}

// next is where the response leads, if it is a redirect to follow; or else
// why it is not followed.
func (s *sender) next(hop *exchange.Hop, u *url.URL) (*url.URL, string) {
	location := hop.Header("Location")
	if !s.r.Follow || location == "" || !slices.Contains([]int{301, 302, 303, 307, 308}, hop.Status) {
		return nil, ""
	}
	ref, err := parseReference(location)
	if err != nil {
		return nil, "the redirect was not followed: its Location is not a valid URL"
	}
	to := u.ResolveReference(ref)
	if to.Scheme != "http" && to.Scheme != "https" || to.Hostname() == "" {
		return nil, "the redirect was not followed: it leads to something that is not http or https"
	}
	to.Fragment, to.RawFragment = "", ""
	if ref.User == nil && sameOrigin(u, to) {
		to.User = u.User
	}
	if !sameOrigin(s.first, to) {
		if hop.Status >= 307 && s.body.open != nil {
			return nil, "the redirect was not followed: it asks to send the body to another host, " + to.Host
		}
		note := "logins, cookies and headers from variables were not sent on to " + to.Host
		if !slices.Contains(s.ex.Notes, note) && s.hasLogins() {
			s.ex.Notes = append(s.ex.Notes, note)
		}
	}
	return to, ""
}

func (s *sender) hasLogins() bool {
	return len(s.sensitive) > 0 || s.basic != "" || s.cookie != "" || s.first.User != nil
}

func sameOrigin(a, b *url.URL) bool {
	return a.Scheme == b.Scheme && strings.EqualFold(a.Hostname(), b.Hostname()) && port(a) == port(b)
}

func port(u *url.URL) string {
	if p := u.Port(); p != "" {
		return p
	}
	return map[string]string{"http": "80", "https": "443"}[u.Scheme]
}

// again says whether to send once more, and after how long.
func (s *sender) again(hop *exchange.Hop, f *exchange.Failure, tries int, started time.Time, delay time.Duration) (time.Duration, bool) {
	retry := s.r.Retry
	if tries >= retry.Max {
		return 0, false
	}
	transient := f == nil && slices.Contains([]int{408, 429, 500, 502, 503, 504}, hop.Status)
	if f != nil {
		transient = f.Kind == exchange.Timeout || f.Kind == exchange.Refused && retry.Refused ||
			f.Kind != exchange.Canceled && retry.EveryFailed
	} else if retry.EveryFailed && hop.Status >= 400 {
		transient = true
	}
	if !transient {
		return 0, false
	}
	if s.body.once {
		s.ex.Notes = append(s.ex.Notes, "not tried again: the body came from standard input, which can be read once")
		return 0, false
	}
	if retry.Delay > 0 {
		delay = retry.Delay
	} else if n, err := strconv.Atoi(hop.Header("Retry-After")); err == nil && n >= 0 && f == nil {
		delay = time.Duration(min(n, 24*3600)) * time.Second
	}
	if retry.MaxTime > 0 && time.Since(started)+delay > retry.MaxTime {
		return 0, false
	}
	return delay, true
}

// deliver hands the final body to the caller and finishes the measurement.
func (s *sender) deliver(ctx context.Context, resp *http.Response, finish func(bool)) error {
	hop := s.ex.Last()
	encoding := strings.ToLower(strings.TrimSpace(resp.Header.Get("Content-Encoding")))
	received := &counter{r: resp.Body}
	var r io.Reader = received
	if (s.o.Decode || s.r.Compressed) && resp.StatusCode != http.StatusPartialContent {
		switch encoding {
		case "gzip", "x-gzip":
			r = &lazy{open: func() (io.Reader, error) { return gzip.NewReader(received) }}
			s.ex.Body.Encoding = "gzip"
		case "deflate":
			r = &lazy{open: func() (io.Reader, error) { return inflate(received) }}
			s.ex.Body.Encoding = "deflate"
		}
	}
	size := &counter{r: r}
	var err error
	if s.o.Response != nil {
		err = s.o.Response(s.ex, size)
	} else {
		_, _ = io.Copy(io.Discard, size)
	}
	s.ex.Body.Received, s.ex.Body.Size = received.n, size.n
	finish(false)
	hop.Phases = s.state.phases()
	for name, values := range resp.Trailer {
		for _, v := range values {
			hop.Trailers = append(hop.Trailers, exchange.Header{Name: name, Value: v})
		}
	}
	if broken := received.err; broken != nil && broken != io.EOF {
		s.ex.Failure = s.fail(ctx, broken, "download")
	} else if size.err != nil && size.err != io.EOF {
		s.ex.Failure = &exchange.Failure{Kind: exchange.Protocol, Phase: "download",
			Message: "the body says it is " + s.ex.Body.Encoding + ", but does not decode"}
	}
	hop.Failure = s.ex.Failure
	if s.ex.Failure != nil && err != nil && (errors.Is(err, received.err) || errors.Is(err, size.err)) {
		err = nil // the caller met the same failure while reading
	}
	return err
}

// counter counts what is read, and keeps the error that ended it.
type counter struct {
	r   io.Reader
	n   int64
	err error
}

func (c *counter) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n += int64(n)
	if err != nil {
		c.err = err
	}
	return n, err
}

// lazy opens a decoder at the first read: a gzip.Reader reads its header at
// once, and a body may be empty or not have started.
type lazy struct {
	open func() (io.Reader, error)
	r    io.Reader
	err  error
}

func (l *lazy) Read(p []byte) (int, error) {
	if l.r == nil && l.err == nil {
		l.r, l.err = l.open()
	}
	if l.err != nil {
		return 0, l.err
	}
	return l.r.Read(p)
}

// inflate reads "deflate", which is zlib by the standard and raw deflate
// from some servers.
func inflate(r io.Reader) (io.Reader, error) {
	b := bufio.NewReader(r)
	head, err := b.Peek(2)
	if err != nil {
		return nil, err
	}
	if head[0]&0x0f == 8 && (int(head[0])<<8|int(head[1]))%31 == 0 {
		return zlib.NewReader(b)
	}
	return flate.NewReader(b), nil
}

func basicHeader(login string) string {
	return "Basic " + base64.StdEncoding.EncodeToString([]byte(login))
}

// parseURL parses a URL without ever quoting it in an error.
func parseURL(s string) (*url.URL, error) {
	u, err := url.Parse(s)
	if err != nil {
		return nil, errors.New("the URL is not valid")
	}
	return u, nil
}

// parseReference reads a Location. Servers send spaces and other bytes that
// do not belong in one: they are encoded, as browsers do.
func parseReference(s string) (*url.URL, error) {
	var b bytes.Buffer
	for i := range len(s) {
		if c := s[i]; c <= ' ' || c >= 0x7f {
			fmt.Fprintf(&b, "%%%02X", c)
		} else {
			b.WriteByte(c)
		}
	}
	return url.Parse(b.String())
}
