package client

import (
	"cmp"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptrace"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/arthurdaquinosilva/parley/internal/exchange"
)

// hop sends one request and reads the start of its response. finish closes
// it, and must be called; drop says that nobody wants the body.
func (s *sender) hop(ctx context.Context, h *exchange.Hop, u *url.URL) (*http.Response, *exchange.Failure, func(drop bool)) {
	ctx, cancel := context.WithCancelCause(ctx)
	st := &connState{started: time.Now(), progress: s.o.Progress}
	s.state = st
	home := sameOrigin(s.first, u)
	h.URL = (&url.URL{Scheme: u.Scheme, Host: u.Host, Opaque: "//" + u.Host + rawPath(u), RawQuery: u.RawQuery, ForceQuery: u.ForceQuery}).String()

	proxy := s.proxies.forURL(u)
	req := &http.Request{Method: h.Method, Header: http.Header{}, ProtoMajor: 1, ProtoMinor: 1, Host: u.Host}
	// Opaque keeps the path as it was written: {x} stays {x}.
	req.URL = &url.URL{Scheme: u.Scheme, Host: u.Host, Opaque: rawPath(u), RawQuery: u.RawQuery, ForceQuery: u.ForceQuery}
	if proxy != nil {
		h.Proxy = (&url.URL{Scheme: proxy.Scheme, Host: proxy.Host}).String()
		if u.Scheme == "http" && !strings.HasPrefix(proxy.Scheme, "socks") {
			req.URL.Opaque = "//" + u.Host + rawPath(u)
		}
	}
	if s.host != "" && home {
		req.Host = s.host
	}
	h.Sent = append(h.Sent, exchange.Header{Name: "Host", Value: req.Host, Added: req.Host != s.host})
	for _, x := range s.headers {
		if home || !s.sensitive[strings.ToLower(x.Name)] {
			h.Sent = append(h.Sent, x)
		}
	}
	if login := s.login(u, home); login != "" && !has(h.Sent, "Authorization") {
		value := basicHeader(login)
		_, password, _ := strings.Cut(login, ":")
		s.o.Secret(password)
		s.o.Secret(strings.TrimPrefix(value, "Basic "))
		h.Sent = append(h.Sent, exchange.Header{Name: "Authorization", Value: value})
	}
	if !has(h.Sent, "Cookie") {
		var cookies []string
		if s.cookie != "" && home {
			cookies = append(cookies, s.cookie)
		}
		if s.jar != nil {
			for _, c := range s.jar.forURL(u, time.Now()) {
				if c.from == "" && u.Hostname() == s.first.Hostname() && !home && !mayFollow(s.first.Scheme+":"+port(s.first), u) {
					continue // a file does not say which port a cookie is for
				}
				cookies = append(cookies, c.name+"="+c.value)
				s.o.Secret(c.value)
			}
		}
		if len(cookies) > 0 {
			h.Sent = append(h.Sent, exchange.Header{Name: "Cookie", Value: strings.Join(cookies, "; ")})
		}
	}
	for _, x := range h.Sent[1:] {
		req.Header[x.Name] = append(req.Header[x.Name], x.Value)
	}
	// Go looks for this one under its usual spelling, and an empty value
	// keeps its own from being sent.
	ua := ""
	for name, v := range req.Header {
		if strings.EqualFold(name, "User-Agent") {
			ua = v[len(v)-1]
			delete(req.Header, name)
		}
	}
	req.Header["User-Agent"] = []string{ua}

	finish := func(bool) { cancel(nil) }
	if s.body.open != nil {
		rc, err := s.body.open()
		if err != nil {
			return nil, &exchange.Failure{Kind: exchange.Other, Phase: "send", Message: "the body could not be read: " + err.Error()}, finish
		}
		req.Body = struct {
			io.Reader
			io.Closer
		}{&sentCounter{rc, st, s.body.size}, rc}
		req.ContentLength = s.body.size
		st.sending = true
		if s.body.size == 0 {
			rc.Close()
			req.Body = http.NoBody
			st.sending = false
		}
		switch {
		case s.body.size < 0:
			h.Sent = append(h.Sent, exchange.Header{Name: "Transfer-Encoding", Value: "chunked", Added: true})
		default:
			h.Sent = append(h.Sent, exchange.Header{Name: "Content-Length", Value: strconv.FormatInt(s.body.size, 10), Added: true})
		}
	}

	if s.body.open == nil && (h.Method == "POST" || h.Method == "PUT" || h.Method == "PATCH") {
		h.Sent = append(h.Sent, exchange.Header{Name: "Content-Length", Value: "0", Added: true})
	}
	if proxy != nil && proxy.User != nil && u.Scheme == "http" && !strings.HasPrefix(proxy.Scheme, "socks") {
		pw, _ := proxy.User.Password()
		h.Sent = append(h.Sent, exchange.Header{Name: "Proxy-Authorization", Value: basicHeader(proxy.User.Username() + ":" + pw)})
	}

	idle := newIdle(DefaultIdle, func() { cancel(errIdle) })
	s.o.Progress("connecting")
	resp, err := s.transport.RoundTrip(req.WithContext(httptrace.WithClientTrace(ctx, st.trace())))
	st.fill(h)
	if err != nil {
		idle.stop()
		h.Phases = st.phases()
		f := s.fail(ctx, err, st.phase())
		var bad *tls.CertificateVerificationError
		if errors.As(err, &bad) {
			h.TLS = &exchange.TLS{Problem: certProblem(bad.Err), Chain: chain(bad.UnverifiedCertificates)}
		}
		return nil, f, finish
	}
	s.o.Progress("receiving")
	h.Protocol, h.Status, h.Reason = strings.Replace(resp.Proto, "HTTP/2.0", "HTTP/2", 1), resp.StatusCode, reason(resp)
	h.Headers = headerList(resp.Header)
	if resp.TLS != nil {
		h.TLS = s.tlsInfo(resp.TLS)
	}
	if s.jar != nil {
		s.jar.store(u, resp.Header["Set-Cookie"], time.Now())
	}
	h.Phases = st.phases()
	if kind, _, _ := strings.Cut(resp.Header.Get("Content-Type"), ";"); strings.EqualFold(strings.TrimSpace(kind), "text/event-stream") {
		idle.stop()
	}
	resp.Body = &idleBody{resp.Body, idle}
	return resp, nil, func(drop bool) {
		if n := resp.ContentLength; drop && n >= 0 && n <= 64<<10 { // so that the connection can be used again
			_, _ = io.CopyN(io.Discard, resp.Body, 64<<10)
		}
		resp.Body.Close()
		idle.stop()
		st.done()
		cancel(nil)
	}
}

// rawPath is the path as it was written: RawPath is only set where Go
// would write it otherwise. Like curl, it encodes what is not ASCII.
func rawPath(u *url.URL) string {
	p := u.RawPath
	if p == "" {
		p = u.EscapedPath()
	}
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	var b strings.Builder
	for i := range len(p) {
		if p[i] < 0x80 {
			b.WriteByte(p[i])
		} else {
			fmt.Fprintf(&b, "%%%02X", p[i])
		}
	}
	return b.String()
}

func reason(resp *http.Response) string {
	_, r, _ := strings.Cut(resp.Status, " ")
	if r == "" {
		r = http.StatusText(resp.StatusCode)
	}
	return r
}

// headerList is in alphabetical order: Go does not keep the order received.
func headerList(h http.Header) []exchange.Header {
	var list []exchange.Header
	for name, values := range h {
		for _, v := range values {
			list = append(list, exchange.Header{Name: name, Value: v})
		}
	}
	slices.SortStableFunc(list, func(a, b exchange.Header) int { return cmp.Compare(a.Name, b.Name) })
	return list
}

// connState gathers what httptrace reports, which it does from several
// goroutines.
type connState struct {
	mu       sync.Mutex
	progress func(string)

	started                            time.Time
	dnsStart, dnsDone                  time.Time
	connectStart, connectDone          time.Time
	tlsStart, tlsDone                  time.Time
	gotConn, wrote, firstByte, allDone time.Time
	// handed is when the last part of the request was handed to the
	// connection; sending says that some of the body is still to come.
	handed  time.Time
	sending bool
	addr    string
	reused  bool
	conns   int
	sent    int64
}

func (c *connState) set(t *time.Time, what string) {
	c.mu.Lock()
	*t = time.Now()
	c.mu.Unlock()
	if what != "" {
		c.progress(what)
	}
}

func (c *connState) trace() *httptrace.ClientTrace {
	return &httptrace.ClientTrace{
		DNSStart: func(httptrace.DNSStartInfo) { c.set(&c.dnsStart, "looking up the name") },
		DNSDone:  func(httptrace.DNSDoneInfo) { c.set(&c.dnsDone, "") },
		ConnectStart: func(string, string) {
			c.mu.Lock()
			first := c.connectStart.IsZero()
			c.mu.Unlock()
			if first { // several addresses may be tried at once
				c.set(&c.connectStart, "connecting")
			}
		},
		ConnectDone: func(_, _ string, err error) {
			if err == nil {
				c.set(&c.connectDone, "")
			}
		},
		TLSHandshakeStart: func() { c.set(&c.tlsStart, "securing the connection") },
		TLSHandshakeDone: func(_ tls.ConnectionState, err error) {
			if err == nil {
				c.set(&c.tlsDone, "")
			}
		},
		GotConn: func(i httptrace.GotConnInfo) {
			c.set(&c.gotConn, "sending")
			c.mu.Lock()
			defer c.mu.Unlock()
			c.conns++
			c.reused = i.Reused
			if a := i.Conn.RemoteAddr(); a != nil {
				c.addr = a.String()
			}
		},
		WroteHeaders:         func() { c.set(&c.handed, "") },
		WroteRequest:         func(httptrace.WroteRequestInfo) { c.set(&c.wrote, "waiting for the response") },
		GotFirstResponseByte: func() { c.set(&c.firstByte, "") },
	}
}

func (c *connState) done() { c.set(&c.allDone, "") }

func (c *connState) fill(h *exchange.Hop) {
	c.mu.Lock()
	defer c.mu.Unlock()
	h.Address, h.Reused, h.Connections, h.SentBody = c.addr, c.reused, c.conns, c.sent
}

// phase is what was going on: the part that started last and did not end.
func (c *connState) phase() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	switch {
	case !c.firstByte.IsZero():
		return "download"
	case !c.wrote.IsZero():
		return "wait"
	case !c.gotConn.IsZero():
		return "send"
	case !c.tlsStart.IsZero():
		return "tls"
	case !c.connectStart.IsZero():
		return "connect"
	}
	return "dns"
}

func (c *connState) phases() exchange.Phases {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := time.Now()
	if !c.allDone.IsZero() {
		now = c.allDone
	}
	// span is from a to b, or to now when b has not come.
	span := func(a, b time.Time) time.Duration {
		if a.IsZero() {
			return 0
		}
		if b.IsZero() {
			b = now
		}
		return max(0, b.Sub(a))
	}
	p := exchange.Phases{Total: now.Sub(c.started)}
	if !c.reused {
		p.DNS, p.Connect, p.TLS = span(c.dnsStart, c.dnsDone), span(c.connectStart, c.connectDone), span(c.tlsStart, c.tlsDone)
	}
	wrote := c.wrote
	if !c.firstByte.IsZero() && (wrote.IsZero() || wrote.After(c.firstByte)) {
		// Go may say that all was written only after a fast answer.
		wrote = c.handed
		if c.sending || wrote.IsZero() || wrote.After(c.firstByte) {
			wrote = c.firstByte // it answered before the body was all sent
		}
	}
	p.Send = span(c.gotConn, wrote)
	if !wrote.IsZero() {
		p.Wait = span(wrote, c.firstByte)
	}
	p.Download = span(c.firstByte, c.allDone)
	return p
}

type sentCounter struct {
	r    io.Reader
	st   *connState
	size int64 // of the body; -1 when it is not known
}

func (s *sentCounter) Read(p []byte) (int, error) {
	n, err := s.r.Read(p)
	s.st.mu.Lock()
	s.st.sent += int64(n)
	// After a body of a known size Go looks for more, perhaps when the
	// answer is there already: that read hands over nothing.
	if s.st.sending {
		s.st.handed = time.Now()
		s.st.sending = err == nil && (s.size < 0 || s.st.sent < s.size)
	}
	s.st.mu.Unlock()
	return n, err
}

var errIdle = errors.New("nothing arrived for " + DefaultIdle.String())

// idle calls a function when nothing has happened for a while.
type idle struct {
	t *time.Timer
	d time.Duration
}

func newIdle(d time.Duration, f func()) *idle { return &idle{time.AfterFunc(d, f), d} }
func (i *idle) stop()                         { i.t.Stop() }

type idleBody struct {
	io.ReadCloser
	idle *idle
}

func (b *idleBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	if n > 0 && b.idle.t.Stop() { // not when it was stopped for good
		b.idle.t.Reset(b.idle.d)
	}
	return n, err
}

// fail says what an error of net/http means. Its text names hosts and
// ports, never a whole URL.
func (s *sender) fail(ctx context.Context, err error, phase string) *exchange.Failure {
	f := &exchange.Failure{Phase: phase}
	set := func(k exchange.Kind, msg string) *exchange.Failure {
		f.Kind, f.Message = k, msg
		return f
	}
	during := map[string]string{"dns": "while looking up the name", "connect": "while connecting", "tls": "while securing the connection",
		"send": "while sending the request", "wait": "while waiting for the response", "download": "in the middle of the response"}[phase]

	var dns *net.DNSError
	var bad *tls.CertificateVerificationError
	var alert tls.AlertError
	var record tls.RecordHeaderError
	var netErr net.Error
	var op *net.OpError
	var refused proxyError
	cause := context.Cause(ctx)
	switch {
	case errors.Is(cause, errIdle):
		return set(exchange.Timeout, errIdle.Error()+", "+during)
	case ctx.Err() != nil && errors.Is(ctx.Err(), context.Canceled):
		return set(exchange.Canceled, "canceled "+during)
	case ctx.Err() != nil:
		return set(exchange.Timeout, cause.Error()+": it ran out "+during)
	case errors.As(err, &bad):
		f.Phase = "tls"
		return set(exchange.Certificate, "the certificate is not to be trusted: "+certProblem(bad.Err))
	case errors.As(err, &refused):
		return set(exchange.Proxy, refused.Error())
	case errors.As(err, &op) && op.Op == "proxyconnect":
		inner := s.fail(ctx, op.Err, phase)
		return set(exchange.Proxy, "the proxy could not be used: "+inner.Message)
	case errors.As(err, &dns):
		f.Phase = "dns"
		switch {
		case dns.IsNotFound:
			return set(exchange.DNS, dns.Name+" has no address: the name does not exist, or is only known on another network")
		case dns.IsTimeout:
			return set(exchange.Timeout, "no answer from the DNS server about "+dns.Name)
		}
		return set(exchange.DNS, "the lookup of "+dns.Name+" failed: "+dns.Err)
	case errors.Is(err, syscall.ECONNREFUSED):
		f.Phase = "connect"
		return set(exchange.Refused, "the connection was refused: the machine is there, and nothing listens on that port"+at(err))
	case errors.Is(err, syscall.ENETUNREACH), errors.Is(err, syscall.EHOSTUNREACH), errors.Is(err, syscall.ENETDOWN):
		f.Phase = "connect"
		return set(exchange.Unreachable, "the network has no way to it"+at(err))
	case errors.As(err, &record):
		f.Phase = "tls"
		return set(exchange.TLSFailed, "the other side does not speak TLS on that port: is it http, not https?")
	case errors.As(err, &alert):
		f.Phase = "tls"
		return set(exchange.TLSFailed, "the server ended the TLS handshake: "+strings.TrimPrefix(alert.Error(), "tls: "))
	case errors.As(err, &netErr) && netErr.Timeout():
		return set(exchange.Timeout, "no answer in time, "+during+at(err))
	case strings.Contains(err.Error(), "socks connect"):
		return set(exchange.Proxy, "the proxy did not connect: "+plain(err))
	case errors.Is(err, io.ErrUnexpectedEOF) && phase == "download":
		return set(exchange.Cut, "the response was cut short: the connection closed before all of it came")
	case errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF):
		return set(exchange.Reset, "the server closed the connection without a response")
	case errors.Is(err, syscall.ECONNRESET), errors.Is(err, syscall.EPIPE):
		return set(exchange.Reset, "the connection was reset "+during)
	case strings.Contains(err.Error(), "malformed HTTP"), strings.Contains(err.Error(), "HTTP/1.x transport connection broken"),
		strings.Contains(err.Error(), "invalid header"), strings.Contains(err.Error(), "bad Content-Length"),
		strings.Contains(err.Error(), "http2:"), strings.Contains(err.Error(), "chunked encoding"), strings.Contains(err.Error(), "stream error"):
		return set(exchange.Protocol, "what came is not a valid HTTP response")
	case strings.Contains(err.Error(), "server response headers exceeded"):
		return set(exchange.Protocol, "the response's headers are longer than parley reads")
	case strings.HasPrefix(err.Error(), "tls:"), phase == "tls":
		f.Phase = "tls"
		return set(exchange.TLSFailed, "no secure connection: "+strings.TrimPrefix(plain(err), "tls: "))
	}
	return set(exchange.Other, plain(err)+" "+during)
}

// at is the address of a failed connection, when the error has one.
func at(err error) string {
	var op *net.OpError
	if errors.As(err, &op) && op.Addr != nil {
		return " (" + op.Addr.String() + ")"
	}
	return ""
}

// plain is an error's text without a URL in it.
func plain(err error) string {
	var u *url.Error
	if errors.As(err, &u) {
		return u.Err.Error()
	}
	return err.Error()
}

func certProblem(err error) string {
	var unknown x509.UnknownAuthorityError
	var host x509.HostnameError
	var invalid x509.CertificateInvalidError
	switch {
	case errors.As(err, &host):
		names := host.Certificate.DNSNames
		if len(names) == 0 {
			return "it is not for " + host.Host + ", and names no host"
		}
		if len(names) > 3 {
			names = append(slices.Clone(names[:3]), "…")
		}
		return "it is for " + strings.Join(names, ", ") + ", not for " + host.Host
	case errors.As(err, &unknown):
		if c := unknown.Cert; c != nil && c.Subject.String() == c.Issuer.String() {
			return "it is signed by itself, not by an authority this machine knows"
		}
		return "no authority this machine knows vouches for it"
	case errors.As(err, &invalid) && invalid.Reason == x509.Expired:
		if c := invalid.Cert; c != nil && time.Now().Before(c.NotBefore) {
			return "it is not valid before " + c.NotBefore.Format("2 January 2006")
		} else if c != nil {
			return "it expired on " + c.NotAfter.Format("2 January 2006")
		}
	}
	return strings.TrimPrefix(err.Error(), "x509: ")
}

func chain(certs []*x509.Certificate) []exchange.Cert {
	var list []exchange.Cert
	for _, c := range certs {
		names := slices.Clone(c.DNSNames)
		for _, ip := range c.IPAddresses {
			names = append(names, ip.String())
		}
		list = append(list, exchange.Cert{Subject: c.Subject.String(), Issuer: c.Issuer.String(), Names: names, NotBefore: c.NotBefore, NotAfter: c.NotAfter})
	}
	return list
}
