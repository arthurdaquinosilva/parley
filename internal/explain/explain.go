// Package explain says in words what an exchange means: where the time
// went, what failed, and what to look at. It has no UI and sends nothing.
package explain

import (
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/arthurdaquinosilva/parley/internal/exchange"
	"github.com/arthurdaquinosilva/parley/internal/show"
)

// Level is how something is doing.
type Level int

const (
	Fine Level = iota
	Note       // worth knowing
	Bad
)

// Phase is a part of the time.
type Phase struct {
	Name  string // DNS, Connect, TLS, Send, Wait or Download
	Took  time.Duration
	Known bool   // false: it did not happen, or was not reached
	Means string // what goes on in it
}

// Finding is one thing worth saying.
type Finding struct {
	Level  Level  `json:"level"` // 0 fine, 1 worth knowing, 2 bad
	Title  string `json:"title"`
	Detail string `json:"detail,omitempty"`
	Topic  string `json:"topic"` // the Learn page about it
}

// Verdict is all there is to say.
type Verdict struct {
	Level    Level
	Summary  string // one sentence
	Phases   []Phase
	Findings []Finding // the worst first
}

// Topics of the Learn pages. A test of the UI checks that each has one.
const (
	TopicStatus    = "Status codes"
	TopicMethods   = "Methods"
	TopicRedirects = "Redirects"
	TopicCaching   = "Caching"
	TopicAuth      = "Authentication"
	TopicTLS       = "TLS and certificates"
	TopicVersions  = "HTTP versions"
	TopicTiming    = "Where the time goes"
	TopicFailures  = "No response"
	TopicBodies    = "Bodies and content types"
	TopicCookies   = "Cookies"
	TopicCORS      = "CORS"
	TopicProxies   = "Proxies"
)

// Slow is from when on an exchange is called slow.
const Slow = time.Second

// Phases are the parts of a hop's time, in their order.
func Phases(h *exchange.Hop) []Phase {
	p := h.Phases
	return []Phase{
		{"DNS", p.DNS, p.DNS > 0, "finding the address of the name"},
		{"Connect", p.Connect, p.Connect > 0, "one round trip to the server"},
		{"TLS", p.TLS, p.TLS > 0, "agreeing on keys, checking the certificate"},
		{"Send", p.Send, p.Send > 0, "sending the request"},
		{"Wait", p.Wait, p.Wait > 0, "the request's way there, the server's work, and the first byte's way back"},
		{"Download", p.Download, p.Download > 0, "receiving the response"},
	}
}

// Judge explains e, at the time now, against which certificates expire.
func Judge(e *exchange.Exchange, now time.Time) Verdict {
	h := e.Last()
	if h == nil {
		return Verdict{Summary: "Nothing was sent.", Level: Note}
	}
	v := Verdict{Phases: Phases(h)}
	add := func(l Level, topic, title, detail string) {
		v.Findings = append(v.Findings, Finding{l, title, detail, topic})
	}

	if f := e.Failure; f != nil {
		v.Level = Bad
		v.Summary = map[bool]string{true: "The response is not whole: ", false: "No response: "}[h.Status > 0] + f.Message + "."
		if f.Kind == exchange.Canceled {
			v.Level, v.Summary = Note, "It was "+f.Message+", after "+show.Duration(e.Total)+"."
		}
		if title, detail, topic := advice(f, h); title != "" {
			add(Bad, topic, title, detail)
		}
	} else {
		v.Summary = summary(e, h)
		if h.Status >= 400 {
			v.Level = Bad
			title, detail := statusMeans(h)
			topic := TopicStatus
			if h.Status == 401 || h.Status == 403 {
				topic = TopicAuth
			}
			add(Bad, topic, title, detail)
		}
	}

	if e.Total >= Slow && e.Failure == nil {
		v.slow(e, h)
	}
	if n := len(e.Hops) - 1; n > 0 {
		var took time.Duration
		var steps []string
		redirects := 0
		for i, x := range e.Hops {
			if i < n {
				took += x.Phases.Total
			}
			if x.Because == exchange.Redirect {
				redirects++
				steps = append(steps, fmt.Sprintf("%d to %s", e.Hops[i-1].Status, x.URL))
			}
		}
		if redirects > 0 {
			add(Note, TopicRedirects, fmt.Sprintf("%s, %s before the final request", count(redirects, "redirect"), show.Duration(took)),
				strings.Join(steps, ", then ")+". Asking for the last address at once saves that time.")
		}
		if retries := n - redirects; retries > 0 {
			add(Note, TopicFailures, fmt.Sprintf("It was sent %d times", retries+1), "The earlier tries: "+tries(e)+".")
		}
	} else if h.Status >= 300 && h.Status < 400 && h.Header("Location") != "" {
		add(Note, TopicRedirects, "The response is a redirect to "+h.Header("Location"), "parley follows it with -L.")
	}
	if h.Connections > 1 {
		add(Note, TopicTiming, fmt.Sprintf("Go sent it over %d connections", h.Connections),
			"The first one, kept from an earlier request, turned out to be closed. The server may have seen the request twice.")
	}
	v.security(e, h, now, add)
	if age := h.Header("Age"); age != "" && age != "0" {
		add(Note, TopicCaching, "The response came from a cache", "It has an Age header: a cache on the way has kept it for "+age+" seconds, so the server itself may not have been asked.")
	} else if c := strings.ToLower(h.Header("X-Cache") + h.Header("Cf-Cache-Status")); strings.Contains(c, "hit") {
		add(Note, TopicCaching, "The response came from a cache", "A cache on the way says it had the response (HIT), so the server itself was not asked.")
	}
	if e.Body.Size > 100<<10 && e.Body.Encoding == "" && h.Header("Content-Encoding") == "" && compressible(h.Header("Content-Type")) && e.Failure == nil {
		detail := "Ask for that with --compressed: text often gets five times smaller."
		if slices.ContainsFunc(h.Sent, func(x exchange.Header) bool { return strings.EqualFold(x.Name, "Accept-Encoding") }) {
			detail = "It was asked to compress, and did not."
		}
		add(Note, TopicBodies, "The body was not compressed", detail)
	}
	for _, n := range e.Notes {
		add(Note, TopicRedirects, strings.ToUpper(n[:1])+n[1:], "")
	}
	slices.SortStableFunc(v.Findings, func(a, b Finding) int { return int(b.Level) - int(a.Level) })
	for _, f := range v.Findings {
		v.Level = max(v.Level, f.Level)
	}
	return v
}

func count(n int, what string) string {
	if n == 1 {
		return "1 " + what
	}
	return fmt.Sprintf("%d %ss", n, what)
}

func summary(e *exchange.Exchange, h *exchange.Hop) string {
	s := fmt.Sprintf("%d %s in %s", h.Status, h.Reason, show.Duration(e.Total))
	name, took := longest(h)
	if took <= 0 {
		return s + "."
	}
	return s + ", " + show.Duration(took) + " of it " + map[string]string{"DNS": "looking up the name", "Connect": "connecting", "TLS": "securing the connection",
		"Send": "sending the request", "Wait": "waiting for the server", "Download": "downloading"}[name] + "."
}

func longest(h *exchange.Hop) (string, time.Duration) {
	name, took := "", time.Duration(0)
	for _, p := range Phases(h) {
		if p.Took > took {
			name, took = p.Name, p.Took
		}
	}
	return name, took
}

// slow says why an exchange took long.
func (v *Verdict) slow(e *exchange.Exchange, h *exchange.Hop) {
	name, took := longest(h)
	if took < e.Total/3 {
		return // no part stands out
	}
	detail := map[string]string{
		"DNS":     "The resolver took long to answer. The next request may find the answer in a cache.",
		"Connect": "Connecting is one round trip. A long one means the server is far away, or that a packet was lost and sent again after a second.",
		"TLS":     "The handshake takes one or two round trips. A long one means distance, a lost packet, or a busy server.",
		"Send":    "The request took long to leave: it is large, or the way up is slow.",
		"Wait":    "The connection stood and the request was sent: from there on it is the server's own work, plus one round trip.",
		"Download": fmt.Sprintf("%s came at %s a second. Large bodies come faster compressed or in pages.",
			size(e.Body.Received), size(int64(float64(e.Body.Received)/max(took.Seconds(), 0.001)))),
	}[name]
	v.Findings = append(v.Findings, Finding{Note, "Slow: " + show.Duration(took) + " of " + show.Duration(e.Total) + " went to " + strings.ToLower(name), detail, TopicTiming})
}

func size(n int64) string {
	switch {
	case n < 1<<10:
		return fmt.Sprintf("%d B", n)
	case n < 1<<20:
		return fmt.Sprintf("%.1f KiB", float64(n)/(1<<10))
	}
	return fmt.Sprintf("%.1f MiB", float64(n)/(1<<20))
}

func tries(e *exchange.Exchange) string {
	var out []string
	for i, h := range e.Hops {
		if i+1 < len(e.Hops) && e.Hops[i+1].Because == exchange.Retry {
			if h.Failure != nil {
				out = append(out, h.Failure.Message)
			} else {
				out = append(out, fmt.Sprintf("%d %s", h.Status, h.Reason))
			}
		}
	}
	return strings.Join(out, "; ")
}

func compressible(contentType string) bool {
	return strings.HasPrefix(contentType, "text/") || strings.Contains(contentType, "json") || strings.Contains(contentType, "xml") || strings.Contains(contentType, "javascript")
}

func (v *Verdict) security(e *exchange.Exchange, h *exchange.Hop, now time.Time, add func(Level, string, string, string)) {
	if t := h.TLS; t != nil && h.Status > 0 {
		if !t.Verified {
			detail := "-k was given, so anyone on the way could have answered in the server's place."
			if t.Problem != "" {
				detail += " The certificate has a problem: " + t.Problem + "."
			}
			add(Note, TopicTLS, "The certificate was not verified", detail)
		}
		if len(t.Chain) > 0 {
			if left := t.Chain[0].NotAfter.Sub(now); left > 0 && left < 14*24*time.Hour {
				add(Note, TopicTLS, fmt.Sprintf("The certificate expires in %s", count(int(left.Hours()/24), "day")), "After that, clients refuse to connect. Let's Encrypt renews a month before the end: is the renewal working?")
			}
		}
	}
	for _, x := range e.Hops {
		if strings.HasPrefix(x.URL, "http://") && !local(x.URL) && slices.ContainsFunc(x.Sent, func(s exchange.Header) bool {
			return strings.EqualFold(s.Name, "Authorization") || strings.EqualFold(s.Name, "Cookie")
		}) {
			add(Bad, TopicAuth, "A login was sent without encryption", "The request went over http://, so everyone on the way could read it. Use https://, and change that password or token.")
			return
		}
	}
}

func local(url string) bool {
	host := strings.TrimPrefix(url, "http://")
	return strings.HasPrefix(host, "localhost") || strings.HasPrefix(host, "127.") || strings.HasPrefix(host, "[::1]")
}

// advice says what to try after a failure.
func advice(f *exchange.Failure, h *exchange.Hop) (title, detail, topic string) {
	topic = TopicFailures
	switch f.Kind {
	case exchange.DNS:
		return "The name was not found, so nothing was sent", "Check its spelling. A name inside a company may need its VPN; a new one may take minutes to be known everywhere.", topic
	case exchange.Refused:
		return "The machine answered, and refused", "Is the server running, and on this port? A server in a container must listen on 0.0.0.0, not only on 127.0.0.1.", topic
	case exchange.Unreachable:
		return "This machine knows no way there", "Is the network up, and the VPN? With -4 or -6, the network may lack that version of IP.", topic
	case exchange.Timeout:
		switch f.Phase {
		case "connect":
			return "Nothing came back at all", "A refusal would have come at once. Silence is what a firewall does that drops packets, or a machine that is off.", topic
		case "wait":
			return "The server took the request, and did not answer in time", "The connection works, so look at the server: a slow query, a lock, or a service behind it that is down.", topic
		case "download":
			return "The response stopped in the middle", "The server, or something on the way, stopped sending.", topic
		}
		return "It ran out of time", "", topic
	case exchange.Reset:
		return "The connection was closed without a word", "The server may have crashed on this request, or a proxy or firewall on the way cut the connection. Its log knows more.", topic
	case exchange.Certificate:
		return "Nothing was sent: the server could not prove who it is", "For a server of your own, give its authority with --cacert. -k goes on without the check, and then anyone on the way can read and change everything.", TopicTLS
	case exchange.TLSFailed:
		return "There is no secure connection", "The two sides found no version or cipher in common, or the port does not speak TLS.", TopicTLS
	case exchange.Proxy:
		return "The proxy is in the way", "It comes from -x, or from http_proxy and https_proxy in the environment. --noproxy '*' goes without.", TopicProxies
	case exchange.Protocol:
		return "Something answered, and it was not good HTTP", "Is it the right port? https:// and http:// are often mixed up.", topic
	case exchange.Cut:
		return "The response ended too early", "Less came than the server had announced: it stopped, or something on the way cut the connection.", topic
	case exchange.Redirects:
		return "The redirects go round in circles, or on and on", "Often one address sends to https and another back to http, or a login is missing that the pages need.", TopicRedirects
	}
	return "", "", ""
}

// statusMeans explains a status of 400 or more, with what the headers add.
func statusMeans(h *exchange.Hop) (title, detail string) {
	title = fmt.Sprintf("%d %s", h.Status, http.StatusText(h.Status))
	switch h.Status {
	case 400:
		return title + ": the server did not understand the request", "The body often says which part: a field that is missing, or JSON that is not valid."
	case 401:
		detail = "It wants to know who you are: the login is missing, wrong or expired."
		if w := h.Header("Www-Authenticate"); w != "" {
			detail += " It asks for: " + w + "."
		}
		return title + ": not logged in", detail
	case 403:
		return title + ": not allowed", "The server knows enough, and says no: this login may not do that. Logging in again does not help; other rights do."
	case 404:
		return title + ": nothing is there", "Check the path and the ids in it. Some servers also say 404 for what you may not see."
	case 405:
		detail = "The address exists, but not for " + h.Method + "."
		if a := h.Header("Allow"); a != "" {
			detail += " It allows " + a + "."
		}
		return title + ": wrong method", detail
	case 406:
		return title + ": no format in common", "The server has nothing in the formats that the Accept header names."
	case 409:
		return title + ": it clashes with what is there", "Something with that name exists already, or changed since you read it."
	case 411:
		return title, "The server wants to know the body's length before it reads it."
	case 412:
		return title, "A condition in the headers, such as If-Match, was not met: the resource has changed."
	case 413:
		return title + ": the body is too large", "The limit may be the server's, or that of a proxy before it."
	case 415:
		return title + ": the wrong kind of body", "Check the Content-Type header: the server does not read that format."
	case 422:
		return title + ": understood, and not valid", "The request is well formed, but a value in it is not acceptable. The body often says which."
	case 429:
		detail = "You asked more often than the server allows."
		if r := h.Header("Retry-After"); r != "" {
			if _, err := strconv.Atoi(r); err == nil {
				r += " seconds"
			}
			detail += " Try again after " + r + "."
		}
		return title + ": too fast", detail
	case 500:
		return title + ": the server failed", "The request reached it, and its code broke. Its log knows why."
	case 502:
		return title + ": a proxy got a bad answer", "You reached a proxy or load balancer; the service behind it crashed, or said something it did not understand."
	case 503:
		detail = "The server is overloaded, or down for maintenance."
		if r := h.Header("Retry-After"); r != "" {
			detail += " It says to try again after " + r + "."
		}
		return title + ": not now", detail
	case 504:
		return title + ": a proxy waited in vain", "You reached a proxy or load balancer; the service behind it did not answer it in time."
	}
	if h.Status >= 500 {
		return title + ": the server's mistake", "The request reached it, and it could not do its part."
	}
	return title + ": the request was not accepted", "4xx means that the server puts it down to the request."
}
