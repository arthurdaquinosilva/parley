// Package exchange is what was sent and what came back, as plain data: the
// client fills it in, and everything else reads it.
package exchange

import (
	"strings"
	"time"
)

// Exchange is one request as the user sees it: with its redirects and
// retries, each a Hop.
type Exchange struct {
	Started time.Time `json:"started"`
	Hops    []Hop     `json:"hops"`
	// Failure is why there is no whole response; nil when there is one.
	Failure *Failure      `json:"failure,omitempty"`
	Total   time.Duration `json:"total_ns"`
	// Notes say what parley did or left out on its own.
	Notes []string `json:"notes,omitempty"`
	Body  Body     `json:"body"`
}

// Last is the final hop; nil when nothing was sent.
func (e *Exchange) Last() *Hop {
	if len(e.Hops) == 0 {
		return nil
	}
	return &e.Hops[len(e.Hops)-1]
}

// Status is the final status, or 0 without a response.
func (e *Exchange) Status() int {
	if h := e.Last(); h != nil {
		return h.Status
	}
	return 0
}

// Reasons for a hop after the first.
const (
	Redirect = "redirect"
	Retry    = "retry"
)

// Hop is one request and its response.
type Hop struct {
	Because string `json:"because,omitempty"` // Redirect or Retry; "" for the first

	Method   string   `json:"method"`
	URL      string   `json:"url"`
	Sent     []Header `json:"sent"`
	SentBody int64    `json:"sent_body_bytes"` // as far as it got

	Address string `json:"address,omitempty"` // the peer: the server, or the proxy
	Proxy   string `json:"proxy,omitempty"`
	Reused  bool   `json:"reused,omitempty"` // an earlier hop's connection
	// Connections is how many were tried: Go sends an idempotent request
	// again when a reused connection turns out to be dead.
	Connections int `json:"connections"`

	Protocol string   `json:"protocol,omitempty"`
	Status   int      `json:"status,omitempty"`
	Reason   string   `json:"reason,omitempty"` // "Not Found"
	Headers  []Header `json:"headers,omitempty"`
	Trailers []Header `json:"trailers,omitempty"`
	TLS      *TLS     `json:"tls,omitempty"`
	Phases   Phases   `json:"phases"`
	Failure  *Failure `json:"failure,omitempty"`
}

// Header is the value of the first response header of that name.
func (h *Hop) Header(name string) string {
	for _, x := range h.Headers {
		if strings.EqualFold(x.Name, name) {
			return x.Value
		}
	}
	return ""
}

// Header is a header line.
type Header struct {
	Name  string `json:"name"`
	Value string `json:"value"`
	Added bool   `json:"added,omitempty"` // by parley, not asked for
}

// Phases are how long each part of a hop took. A part that did not happen
// is 0: a reused connection has no DNS, Connect or TLS.
type Phases struct {
	DNS      time.Duration `json:"dns_ns"`
	Connect  time.Duration `json:"connect_ns"`
	TLS      time.Duration `json:"tls_ns"`
	Send     time.Duration `json:"send_ns"`
	Wait     time.Duration `json:"wait_ns"` // for the first byte
	Download time.Duration `json:"download_ns"`
	Total    time.Duration `json:"total_ns"`
}

// TLS is the security of the connection.
type TLS struct {
	Version  string `json:"version,omitempty"`
	Cipher   string `json:"cipher,omitempty"`
	ALPN     string `json:"alpn,omitempty"`
	Verified bool   `json:"verified"`
	// Problem is why the certificate is not to be trusted. With -k the
	// request was sent all the same.
	Problem string `json:"problem,omitempty"`
	Chain   []Cert `json:"chain,omitempty"` // the server's first
}

// Cert is a certificate.
type Cert struct {
	Subject   string    `json:"subject"`
	Issuer    string    `json:"issuer"`
	Names     []string  `json:"names,omitempty"`
	NotBefore time.Time `json:"not_before"`
	NotAfter  time.Time `json:"not_after"`
}

// Body describes the final response's body. Its content is only here when
// someone asked to keep it.
type Body struct {
	Received int64  `json:"received_bytes"` // as it came
	Size     int64  `json:"bytes"`          // after undoing the compression
	Encoding string `json:"decoded_from,omitempty"`
	Text     string `json:"text,omitempty"`
	Base64   []byte `json:"base64,omitempty"` // when it is not text
	Cut      bool   `json:"cut,omitempty"`    // the content here is only the start
}

// Kind tells failures apart.
type Kind string

const (
	DNS         Kind = "dns"         // the name has no address, or its lookup failed
	Refused     Kind = "refused"     // the machine answered: nothing listens there
	Unreachable Kind = "unreachable" // no route to it
	Timeout     Kind = "timeout"     // nothing came in time; Phase says when
	Reset       Kind = "reset"       // the connection was closed or reset without a response
	Certificate Kind = "certificate"
	TLSFailed   Kind = "tls"
	Proxy       Kind = "proxy"
	Protocol    Kind = "protocol" // what came is not HTTP
	Cut         Kind = "cut"      // the response ended before it was whole
	Redirects   Kind = "redirects"
	Canceled    Kind = "canceled"
	Other       Kind = "other"
)

// Failure is why there is no response, or not a whole one.
type Failure struct {
	Kind    Kind   `json:"kind"`
	Phase   string `json:"phase"` // dns, connect, tls, send, wait or download
	Message string `json:"message"`
}
