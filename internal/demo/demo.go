// Package demo is a made-up server, for --demo: it answers without a
// network, always the same, and with made-up times. Nothing is sent.
package demo

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/arthurdaquinosilva/parley/internal/client"
	"github.com/arthurdaquinosilva/parley/internal/exchange"
	"github.com/arthurdaquinosilva/parley/internal/history"
	"github.com/arthurdaquinosilva/parley/internal/httpfile"
	"github.com/arthurdaquinosilva/parley/internal/plumb"
	"github.com/arthurdaquinosilva/parley/internal/request"
	"github.com/arthurdaquinosilva/parley/internal/secret"
)

// Server is the made-up server.
type Server struct {
	Now  func() time.Time // nil: time.Now
	Wait bool             // take the time it says it takes
}

const ms = time.Millisecond

// Requests are worth trying, for the UI and the completions.
var Requests = []string{
	"GET shop.example/users/7", "POST shop.example/login user=ada password=$DEMO_PASSWORD", "GET shop.example/orders",
	"GET shop.example/missing", "GET shop.example/broken", "GET -L shop.example/old", "GET shop.example/events", "GET shop.example/logo.png",
	"GET refused.example", "GET silent.example", "GET expired.example", "GET unknown.example",
}

// Password is what $DEMO_PASSWORD holds.
const Password = "correct-horse"

type answer struct {
	status  int
	reason  string
	headers []exchange.Header
	body    string
	wait    time.Duration // the server's own time
	down    time.Duration
}

// Send answers a request as client.Send would.
func (s *Server) Send(ctx context.Context, r *request.Request, o client.Options) (*exchange.Exchange, error) {
	now := time.Now
	if s.Now != nil {
		now = s.Now
	}
	full, err := r.FullURL(o.Env)
	if err != nil {
		return nil, err
	}
	u, err := url.Parse(full)
	if err != nil {
		return nil, errors.New("the URL is not valid")
	}
	body, err := r.Payload(o.Env)
	if err != nil {
		return nil, err
	}
	sent, err := headers(r, o, u)
	if err != nil {
		return nil, err
	}
	e := &exchange.Exchange{Started: now()}
	method, because := r.Method, ""
	for {
		h := exchange.Hop{Because: because, Method: method, URL: u.String(), Sent: sent, SentBody: int64(len(body)), Connections: 1, Reused: because != ""}
		a, failure := s.answer(&h, u, body)
		total := h.Phases.DNS + h.Phases.Connect + h.Phases.TLS + h.Phases.Send + h.Phases.Wait
		if err := s.sleep(ctx, total); err != nil {
			failure = &exchange.Failure{Kind: exchange.Canceled, Phase: "wait", Message: "canceled"}
		}
		h.Phases.Total = total
		if failure != nil {
			h.Failure, h.Status = failure, 0
			e.Hops, e.Failure, e.Total = append(e.Hops, h), failure, e.Total+total
			return e, nil
		}
		h.Status, h.Reason, h.Headers = a.status, a.reason, a.headers
		if to := h.Header("Location"); r.Follow && to != "" {
			e.Hops, e.Total = append(e.Hops, h), e.Total+total
			if u, err = u.Parse(to); err != nil {
				return e, err
			}
			because = exchange.Redirect
			continue
		}
		e.Hops, e.Total = append(e.Hops, h), e.Total+total
		if method == "HEAD" {
			a.body = ""
		}
		if o.Response != nil {
			if err := o.Response(e, &slow{ctx: ctx, s: s, r: strings.NewReader(a.body), wait: a.down}); err != nil {
				return e, err
			}
		}
		last := e.Last()
		last.Phases.Download = a.down
		last.Phases.Total += a.down
		e.Total += a.down
		e.Body.Size, e.Body.Received = int64(len(a.body)), int64(len(a.body))
		if ctx.Err() != nil {
			e.Failure = &exchange.Failure{Kind: exchange.Canceled, Phase: "download", Message: "canceled"}
		}
		return e, nil
	}
}

func (s *Server) sleep(ctx context.Context, d time.Duration) error {
	if !s.Wait {
		return ctx.Err()
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(d):
		return nil
	}
}

// slow gives a body in lines, over the time it takes.
type slow struct {
	ctx  context.Context
	s    *Server
	r    *strings.Reader
	wait time.Duration
}

func (b *slow) Read(p []byte) (int, error) {
	if err := b.s.sleep(b.ctx, b.wait/8); err != nil {
		return 0, io.ErrUnexpectedEOF
	}
	return b.r.Read(p[:min(len(p), max(1, int(b.r.Size()/8)))])
}

func headers(r *request.Request, o client.Options, u *url.URL) ([]exchange.Header, error) {
	host := exchange.Header{Name: "Host", Value: u.Host, Added: true}
	out := []exchange.Header{host}
	for _, h := range r.Headers {
		if h.Remove {
			continue
		}
		v, err := h.Value.Expand(o.Env.Lookup)
		if err != nil {
			return nil, err
		}
		if secret.Header(h.Name) && o.Secret != nil {
			o.Secret(v)
			if _, token, ok := strings.Cut(v, " "); ok {
				o.Secret(token)
			}
		}
		out = append(out, exchange.Header{Name: h.Name, Value: v, Added: h.Added})
	}
	for prefix, t := range map[string]request.Text{"Bearer ": r.Bearer, "Basic ": r.User} {
		if t == "" {
			continue
		}
		v, err := t.Expand(o.Env.Lookup)
		if err != nil {
			return nil, err
		}
		if o.Secret != nil {
			o.Secret(v)
		}
		if prefix == "Basic " {
			v = base64.StdEncoding.EncodeToString([]byte(v))
		}
		out = append(out, exchange.Header{Name: "Authorization", Value: prefix + v})
	}
	if _, ok := r.Header("Accept"); !ok {
		out = append(out, exchange.Header{Name: "Accept", Value: "*/*", Added: true})
	}
	return append(out, exchange.Header{Name: "User-Agent", Value: o.UserAgent, Added: true}), nil
}

func (s *Server) answer(h *exchange.Hop, u *url.URL, body []byte) (answer, *exchange.Failure) {
	host := u.Hostname()
	fail := func(kind exchange.Kind, phase, message string) (answer, *exchange.Failure) {
		return answer{}, &exchange.Failure{Kind: kind, Phase: phase, Message: message}
	}
	if host == "unknown.example" || !strings.HasSuffix(host, ".example") {
		h.Phases.DNS = 24 * ms
		return fail(exchange.DNS, "dns", "the name "+host+" does not exist (this is the demo: try shop.example)")
	}
	if !h.Reused {
		h.Phases.DNS = 9 * ms
	}
	h.Address = "203.0.113.10:" + map[bool]string{true: "443", false: "80"}[u.Scheme == "https"]
	switch host {
	case "refused.example":
		h.Phases.Connect = 21 * ms
		return fail(exchange.Refused, "connect", "203.0.113.10 refused the connection: nothing listens on this port")
	case "silent.example":
		h.Phases.Connect = 5 * time.Second
		return fail(exchange.Timeout, "connect", "no answer from 203.0.113.10 within 5s")
	}
	if !h.Reused {
		h.Phases.Connect = 25 * ms
	}
	if u.Scheme == "https" {
		h.TLS = &exchange.TLS{Version: "TLS 1.3", Cipher: "TLS_AES_128_GCM_SHA256", ALPN: "h2", Verified: true, Chain: []exchange.Cert{
			{Subject: host, Issuer: "Demo Authority", Names: []string{host}, NotBefore: day(2026, 11, 1), NotAfter: day(2027, 6, 1)},
			{Subject: "Demo Authority", Issuer: "Demo Root", NotBefore: day(2024, 1, 1), NotAfter: day(2034, 1, 1)}}}
		if !h.Reused {
			h.Phases.TLS = 32 * ms
		}
		if host == "expired.example" {
			h.TLS.Verified, h.TLS.Problem = false, "it expired on 2026-12-01"
			h.TLS.Chain[0].NotAfter = day(2026, 12, 1)
			return fail(exchange.Certificate, "tls", "the certificate of expired.example expired on 2026-12-01")
		}
	}
	h.Protocol = "HTTP/2.0"
	h.Phases.Send = ms
	a := route(h, u, body)
	h.Phases.Wait = 24*ms + a.wait
	a.headers = append([]exchange.Header{{Name: "Date", Value: "Fri, 25 Dec 2026 10:00:00 GMT"}, {Name: "Server", Value: "demo"}}, a.headers...)
	if a.body != "" && a.wait >= 0 && !strings.HasPrefix(headerOf(a.headers, "Content-Type"), "text/event-stream") {
		a.headers = append(a.headers, exchange.Header{Name: "Content-Length", Value: strconv.Itoa(len(a.body))})
	}
	return a, nil
}

func headerOf(list []exchange.Header, name string) string {
	for _, h := range list {
		if h.Name == name {
			return h.Value
		}
	}
	return ""
}

func day(y, m, d int) time.Time { return time.Date(y, time.Month(m), d, 0, 0, 0, 0, time.UTC) }

func jsonAnswer(status int, reason string, wait time.Duration, body string, more ...exchange.Header) answer {
	return answer{status, reason, append([]exchange.Header{{Name: "Content-Type", Value: "application/json"}}, more...), body, wait, 3 * ms}
}

func route(h *exchange.Hop, u *url.URL, body []byte) answer {
	switch path := strings.TrimSuffix(u.Path, "/"); {
	case path == "":
		return answer{200, "OK", []exchange.Header{{Name: "Content-Type", Value: "text/html; charset=utf-8"}, {Name: "Cache-Control", Value: "max-age=600"}, {Name: "Age", Value: "42"}},
			"<!DOCTYPE html>\n<html>\n<head><title>The demo shop</title></head>\n<body>\n<h1>Welcome</h1>\n<p>Try /users/7, /orders, /old or /events.</p>\n</body>\n</html>\n", 2 * ms, 2 * ms}
	case path == "/login" && h.Method == "POST":
		var in struct{ User, Password string }
		_ = json.Unmarshal(body, &in) // what is not JSON has no user
		if in.User == "" || in.Password != Password {
			return jsonAnswer(401, "Unauthorized", 80*ms, `{"error":"wrong user or password"}`, exchange.Header{Name: "Www-Authenticate", Value: `Bearer realm="shop"`})
		}
		return jsonAnswer(200, "OK", 80*ms, `{"token":"demo-token-4711","user":{"id":7,"name":"`+strings.Trim(strconv.Quote(in.User), `"`)+`"},"expires_in":3600}`,
			exchange.Header{Name: "Set-Cookie", Value: "session=9f2c71aa; HttpOnly; Secure; SameSite=Lax"})
	case strings.HasPrefix(path, "/users/"):
		id, err := strconv.Atoi(strings.TrimPrefix(path, "/users/"))
		if err != nil || id > 999 {
			return jsonAnswer(404, "Not Found", 6*ms, `{"error":"no such user"}`)
		}
		if h.Method == "DELETE" {
			return answer{204, "No Content", nil, "", 12 * ms, 0}
		}
		return jsonAnswer(200, "OK", 34*ms, fmt.Sprintf(`{"id":%d,"name":"Ada Lovelace","email":"ada@shop.example","admin":false,"tags":["math","engines"],"address":{"city":"London","zip":null}}`, id),
			exchange.Header{Name: "Etag", Value: `"a1b2c3"`}, exchange.Header{Name: "Cache-Control", Value: "private, max-age=0"})
	case path == "/users":
		if h.Method == "POST" {
			return jsonAnswer(201, "Created", 41*ms, `{"id":8,"created":true}`, exchange.Header{Name: "Location", Value: "/users/8"})
		}
		return jsonAnswer(200, "OK", 30*ms, `[{"id":7,"name":"Ada Lovelace"},{"id":8,"name":"Grace Hopper"},{"id":9,"name":"Edsger Dijkstra"}]`)
	case path == "/orders":
		var b bytes.Buffer
		b.WriteString(`{"orders":[`)
		for i := range 40 {
			if i > 0 {
				b.WriteByte(',')
			}
			fmt.Fprintf(&b, `{"id":%d,"total":%d.%02d,"status":"%s"}`, 1000+i, 10+i*7%90, i*37%100, []string{"paid", "shipped", "open"}[i%3])
		}
		b.WriteString(`],"next":"/orders?page=2"}`)
		return jsonAnswer(200, "OK", 2300*ms, b.String())
	case path == "/old":
		return answer{301, "Moved Permanently", []exchange.Header{{Name: "Location", Value: "/users/7"}}, "", 4 * ms, 0}
	case path == "/broken":
		return jsonAnswer(500, "Internal Server Error", 310*ms, `{"error":"internal error","request_id":"c1f0"}`)
	case path == "/limited":
		return jsonAnswer(429, "Too Many Requests", 2*ms, `{"error":"slow down"}`, exchange.Header{Name: "Retry-After", Value: "30"})
	case path == "/events":
		return answer{200, "OK", []exchange.Header{{Name: "Content-Type", Value: "text/event-stream"}, {Name: "Cache-Control", Value: "no-store"}},
			"event: order\ndata: {\"id\": 1040}\n\nevent: order\ndata: {\"id\": 1041}\n\nevent: paid\ndata: {\"id\": 1040}\n\n", 5 * ms, 1600 * ms}
	case path == "/logo.png":
		return answer{200, "OK", []exchange.Header{{Name: "Content-Type", Value: "image/png"}, {Name: "Etag", Value: `"logo-1"`}},
			"\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR" + strings.Repeat("\x00\x01\x02", 6000), 3 * ms, 9 * ms}
	}
	return jsonAnswer(404, "Not Found", 6*ms, `{"error":"no such page","path":`+strconv.Quote(u.Path)+`}`)
}

// Lookup is where the demo finds variables.
func Lookup(name string) (string, bool) { return Password, name == "DEMO_PASSWORD" }

// File is the demo's .http file.
const File = `@shop = https://{{host}}

### Log in
# @name login
# @expect status 200
# @expect json $.token exists
POST {{shop}}/login
Content-Type: application/json

{"user": "ada", "password": "{{$processEnv DEMO_PASSWORD}}"}

### Who am I?
# @name me
# @expect status 200
# @expect json $.name contains Ada
# @expect time < 500ms
GET {{shop}}/users/{{login.response.body.$.user.id}}
Authorization: Bearer {{login.response.body.$.token}}

### The orders
# @name orders
# @expect json $.orders.length() == 40
# @expect time < 1s
GET {{shop}}/orders

### Delete a user
# @name delete-user
# @expect status 204
DELETE {{shop}}/users/8
Authorization: Bearer {{login.response.body.$.token}}
`

// Environments are the demo's.
func Environments() []*httpfile.Environment {
	env := func(name string, production bool) *httpfile.Environment {
		return &httpfile.Environment{Name: name, Vars: map[string]string{"host": "shop.example"}, Private: map[string]bool{}, Production: production}
	}
	return []*httpfile.Environment{env("dev", false), env("production", true)}
}

// History is what the demo remembers: its requests, sent over the last day.
func (s *Server) History() []history.Entry {
	now := time.Now
	if s.Now != nil {
		now = s.Now
	}
	mask := &secret.Mask{}
	quick := &Server{Now: s.Now}
	var out []history.Entry
	for i, text := range append(Requests[:len(Requests):len(Requests)], "GET shop.example/users/8", "DELETE shop.example/users/8") {
		r, err := request.Parse(text)
		if err != nil {
			panic(err) // a test sends them all
		}
		var body []byte
		e, err := quick.Send(context.Background(), &r, client.Options{UserAgent: "parley/demo", Env: request.Env{Lookup: Lookup}, Secret: mask.Add,
			Response: func(_ *exchange.Exchange, in io.Reader) (err error) { body, err = io.ReadAll(in); return err }})
		if err != nil {
			panic(err)
		}
		e.Started = now().Add(-time.Duration(i*i*7+3) * time.Minute)
		e.Body.Text = strings.ToValidUTF8(string(body), "")
		if bytes.IndexByte(body, 0) >= 0 {
			e.Body.Text, e.Body.Base64 = "", body
		}
		mask.Add(Password)
		out = append(out, history.New(r, e, mask))
	}
	return out
}

// Why is what plumb would say about a made-up address.
func Why(ctx context.Context, rawURL string) (*plumb.Report, error) {
	target, err := plumb.Target(rawURL)
	if err != nil {
		return nil, err
	}
	u, err := url.Parse(target)
	if err != nil {
		return nil, err
	}
	fine := func(name, headline, why string) plumb.Layer {
		return plumb.Layer{Name: name, Status: plumb.Fine, Headline: headline, Why: why}
	}
	r := &plumb.Report{Status: plumb.Fine, Summary: "Everything on the way to " + u.Host + " works.", Layers: []plumb.Layer{
		fine("Local", "en0, Wi-Fi, gateway 192.168.1.1", "This machine has an address and a way out."),
		fine("DNS", "203.0.113.10 in 9 ms", "The name has an address."),
		fine("Path", "8 hops, 24 ms, no loss", "Packets reach the server."),
		fine("TCP", "open, 25 ms", "The server accepts connections on this port."),
		fine("TLS", "TLS 1.3, valid until 2027-06-01", "The certificate is valid for this name."),
		fine("HTTP", "answers in 58 ms", "The server answers requests."),
	}}
	stop := func(at int, headline, title, detail string) {
		r.Status, r.Summary = plumb.Broken, title+"."
		r.Layers[at].Status, r.Layers[at].Headline, r.Layers[at].Why = plumb.Broken, headline, detail
		for i := at + 1; i < len(r.Layers); i++ {
			r.Layers[i] = plumb.Layer{Name: r.Layers[i].Name, Status: plumb.NotReached, Headline: "not reached"}
		}
		r.Findings = []plumb.Finding{{Status: plumb.Broken, Title: title, Detail: detail}}
	}
	switch u.Hostname() {
	case "unknown.example":
		stop(1, "no such name", "The name does not exist", "The resolver was asked, and said that there is no such name.")
	case "refused.example":
		stop(3, "refused", "The server refused the connection", "The machine is there, and nothing listens on this port.")
	case "silent.example":
		stop(3, "no answer", "Something drops the packets", "Pings come back, and connections to this port do not: that is what a firewall looks like.")
	case "expired.example":
		stop(4, "expired on 2026-12-01", "The certificate has expired", "It has to be renewed on the server.")
	}
	return r, ctx.Err()
}
