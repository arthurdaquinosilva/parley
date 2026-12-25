package explain

import (
	"strings"
	"testing"
	"time"

	"github.com/arthurdaquinosilva/parley/internal/exchange"
)

const ms = time.Millisecond

func ok(status int, change ...func(*exchange.Exchange, *exchange.Hop)) *exchange.Exchange {
	e := &exchange.Exchange{Total: 143 * ms, Hops: []exchange.Hop{{Method: "GET", URL: "https://a.dev/", Status: status, Reason: "Reason", Connections: 1,
		Phases: exchange.Phases{DNS: 9 * ms, Connect: 25 * ms, TLS: 32 * ms, Wait: 58 * ms, Download: 3 * ms, Total: 143 * ms}}}}
	for _, f := range change {
		f(e, &e.Hops[0])
	}
	return e
}

func failed(kind exchange.Kind, phase string) *exchange.Exchange {
	return ok(0, func(e *exchange.Exchange, _ *exchange.Hop) {
		e.Failure = &exchange.Failure{Kind: kind, Phase: phase, Message: "it broke"}
	})
}

func header(name, value string) func(*exchange.Exchange, *exchange.Hop) {
	return func(_ *exchange.Exchange, h *exchange.Hop) {
		h.Headers = append(h.Headers, exchange.Header{Name: name, Value: value})
	}
}

func TestJudge(t *testing.T) {
	now := time.Date(2026, 12, 25, 0, 0, 0, 0, time.UTC)
	for name, c := range map[string]struct {
		e     *exchange.Exchange
		level Level
		says  []string
	}{
		"fine":      {ok(200), Fine, []string{"200 Reason in 143 ms, 58 ms of it waiting for the server."}},
		"slow wait": {ok(200, func(e *exchange.Exchange, h *exchange.Hop) { e.Total, h.Phases.Wait = 3*time.Second, 2900*ms }), Note, []string{"Slow: 2.90 s of 3.00 s went to wait", "the server's own work"}},
		"slow download": {ok(200, func(e *exchange.Exchange, h *exchange.Hop) {
			e.Total, h.Phases.Download, e.Body.Received = 3*time.Second, 2*time.Second, 4<<20
		}), Note, []string{"4.0 MiB came at 2.0 MiB a second"}},
		"unauthorized": {ok(401, header("Www-Authenticate", "Bearer")), Bad, []string{"not logged in", "asks for: Bearer"}},
		"method":       {ok(405, header("Allow", "POST")), Bad, []string{"not for GET", "allows POST"}},
		"too fast":     {ok(429, header("Retry-After", "30")), Bad, []string{"after 30 seconds"}},
		"gateway":      {ok(504), Bad, []string{"504 Gateway Timeout: a proxy waited"}},
		"teapot":       {ok(418), Bad, []string{"418 I'm a teapot"}},
		"unknown 5xx":  {ok(599), Bad, []string{"the server's mistake"}},
		"redirect":     {ok(302, header("Location", "/x")), Note, []string{"redirect to /x", "-L"}},
		"cache":        {ok(200, header("Age", "60")), Note, []string{"came from a cache", "60 seconds"}},
		"cache hit":    {ok(200, header("X-Cache", "Hit from edge")), Note, []string{"came from a cache"}},
		"followed": {ok(200, func(e *exchange.Exchange, h *exchange.Hop) {
			first := *h
			first.Status = 301
			h.Because = exchange.Redirect
			e.Hops = []exchange.Hop{first, *h}
			e.Notes = []string{"logins were not sent on"}
		}), Note, []string{"1 redirect, 143 ms before", "301 to https://a.dev/", "Logins were not sent on"}},
		"retried": {ok(200, func(e *exchange.Exchange, h *exchange.Hop) {
			first := *h
			first.Status = 503
			h.Because = exchange.Retry
			e.Hops = []exchange.Hop{first, *h}
		}), Note, []string{"It was sent 2 times", "503 Reason"}},
		"not verified": {ok(200, func(_ *exchange.Exchange, h *exchange.Hop) { h.TLS = &exchange.TLS{Problem: "it expired"} }), Note, []string{"not verified", "it expired"}},
		"expiring": {ok(200, func(_ *exchange.Exchange, h *exchange.Hop) {
			h.TLS = &exchange.TLS{Verified: true, Chain: []exchange.Cert{{NotAfter: now.Add(50 * time.Hour)}}}
		}), Note, []string{"expires in 2 days"}},
		"plain login": {ok(200, func(_ *exchange.Exchange, h *exchange.Hop) {
			h.URL, h.Sent = "http://a.dev/", []exchange.Header{{Name: "Authorization", Value: "x"}}
		}), Bad, []string{"without encryption"}},
		"local login": {ok(200, func(_ *exchange.Exchange, h *exchange.Hop) {
			h.URL, h.Sent = "http://localhost:1/", []exchange.Header{{Name: "Authorization", Value: "x"}}
		}), Fine, nil},
		"large":       {ok(200, header("Content-Type", "application/json"), func(e *exchange.Exchange, _ *exchange.Hop) { e.Body.Size = 1 << 20 }), Note, []string{"not compressed", "--compressed"}},
		"refused":     {failed(exchange.Refused, "connect"), Bad, []string{"No response: it broke.", "refused", "Is the server running"}},
		"silence":     {failed(exchange.Timeout, "connect"), Bad, []string{"firewall"}},
		"slow server": {failed(exchange.Timeout, "wait"), Bad, []string{"look at the server"}},
		"canceled":    {failed(exchange.Canceled, "wait"), Note, []string{"It was it broke"}},
		"cut": {ok(200, func(e *exchange.Exchange, _ *exchange.Hop) {
			e.Failure = &exchange.Failure{Kind: exchange.Cut, Message: "short"}
		}), Bad,
			[]string{"The response is not whole: short."}},
		"nothing": {&exchange.Exchange{}, Note, []string{"Nothing was sent"}},
	} {
		v := Judge(c.e, now)
		text := v.Summary
		for _, f := range v.Findings {
			text += "\n" + f.Title + "\n" + f.Detail
			if f.Topic == "" {
				t.Errorf("%s: %q has no topic", name, f.Title)
			}
		}
		if v.Level != c.level {
			t.Errorf("%s: level %d, want %d\n%s", name, v.Level, c.level, text)
		}
		for _, s := range c.says {
			if !strings.Contains(text, s) {
				t.Errorf("%s does not say %q:\n%s", name, s, text)
			}
		}
	}
	// A timeout, a refusal and an unreachable network are different answers.
	seen := map[string]exchange.Kind{}
	for _, k := range []exchange.Kind{exchange.DNS, exchange.Refused, exchange.Unreachable, exchange.Timeout, exchange.Reset, exchange.Certificate,
		exchange.TLSFailed, exchange.Proxy, exchange.Protocol, exchange.Cut, exchange.Redirects} {
		title, _, topic := advice(&exchange.Failure{Kind: k, Phase: "connect"}, nil)
		if title == "" || topic == "" || seen[title] != "" {
			t.Errorf("%s: %q, as for %q", k, title, seen[title])
		}
		seen[title] = k
	}
}
