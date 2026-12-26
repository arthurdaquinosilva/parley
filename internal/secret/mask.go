// Package secret knows what must not be seen: which headers, variables and
// parameters hold secrets, and how to hide them in whatever is shown or
// written. It also finds the values of variables, in the environment, an
// ignored .env file, and the system's keychain.
package secret

import (
	"encoding/base64"
	"encoding/json"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"sync"

	"github.com/arthurdaquinosilva/parley/internal/exchange"
)

// Hidden stands for a secret.
const Hidden = "••••••"

// name matches what usually names a secret, whatever joins its words:
// X-Api-Key, access_token, clientSecret.
var name = regexp.MustCompile(`(?i)(auth|token|secret|passw|pwd|passphrase|credential|api[-_.]?key|access[-_.]?key|private[-_.]?key|signature|session|cookie|jwt|csrf|xsrf|bearer|otp$|^pw$|^pass$|^key$|^sig$|[-_.]key$)`)

// notSecret are headers and fields that match, but hold no secret.
var notSecret = regexp.MustCompile(`(?i)^(www-authenticate|proxy-authenticate|authority|:authority|author|author[-_](name|id|email)|authors|token_type|tokens?_(used|count|limit)|x-ratelimit.*|access-control-.*|authentication-info|max_tokens|total_tokens|(prompt|completion|input|output)_tokens)$`)

// Name reports whether a header, field or parameter of that name holds a
// secret.
func Name(s string) bool { return name.MatchString(s) && !notSecret.MatchString(s) }

// Header is Name, for headers.
func Header(s string) bool { return Name(s) }

// public are the variables whose values are safe to show. Any other one's
// value is taken for a secret.
var public = regexp.MustCompile(`(?i)^(home|user|username|logname|lang|pwd|shell|tmpdir|(.*_)?(host|hostname|url|uri|port|base|domain|region|env|environment|version|path|dir|id))$`)

// Variable reports whether the value of the variable $s is hidden.
func Variable(s string) bool {
	return !public.MatchString(s) || s != "PWD" && Name(s) && !strings.EqualFold(s, "pwd")
}

// minLength is the shortest secret that is searched for in other text: a
// shorter one would hide half the page. It is still hidden where it stands
// for itself, as in a header.
const minLength = 4

// Mask hides the secrets it has been told of. It may be used from several
// goroutines, and nil hides none.
type Mask struct {
	mu     sync.RWMutex
	values []string // the longest first
	show   bool
}

// Show turns the mask off: the user asked to see the secrets.
func (m *Mask) Show(on bool) {
	m.mu.Lock()
	m.show = on
	m.mu.Unlock()
}

// Shown reports whether the mask is off.
func (m *Mask) Shown() bool {
	if m == nil {
		return true
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.show
}

// Add tells the mask of a secret. It is hidden as it is, and as it looks in
// a URL, in JSON and in base64.
func (m *Mask) Add(v string) {
	if m == nil || len(v) < minLength {
		return
	}
	j, _ := json.Marshal(v)
	esc := strings.Trim(string(j), `"`)
	forms := []string{v, url.QueryEscape(v), url.PathEscape(v), esc,
		base64.StdEncoding.EncodeToString([]byte(v)), base64.RawURLEncoding.EncodeToString([]byte(v))}
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, f := range forms {
		if !slices.Contains(m.values, f) {
			m.values = append(m.values, f)
		}
	}
	slices.SortStableFunc(m.values, func(a, b string) int { return len(b) - len(a) })
}

// Text is s without the secrets the mask knows, and without the login of
// any URL in it.
func (m *Mask) Text(s string) string {
	if m.Shown() {
		return s
	}
	return urlLogin.ReplaceAllString(m.known(s), "${1}${2}:"+Hidden+"@")
}

// known hides the secrets the mask was told of.
func (m *Mask) known(s string) string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	for _, v := range m.values {
		s = strings.ReplaceAll(s, v, Hidden)
	}
	return s
}

var urlLogin = regexp.MustCompile(`(://)([^/?#\s:@"']*):[^/?#\s@"']*@`)

// URL is Text, and hides the parameters that are named like a secret.
func (m *Mask) URL(u string) string {
	if m.Shown() {
		return u
	}
	base, query, ok := strings.Cut(u, "?")
	if !ok {
		return m.Text(u)
	}
	query, fragment, hasFragment := strings.Cut(query, "#")
	params := strings.Split(query, "&")
	for i, p := range params {
		n, v, _ := strings.Cut(p, "=")
		if plain, err := url.QueryUnescape(n); err == nil && Name(plain) && v != "" {
			params[i] = n + "=" + Hidden
		}
	}
	u = base + "?" + strings.Join(params, "&")
	if hasFragment {
		u += "#" + fragment
	}
	return m.Text(u)
}

// Value is the value of a header, or of a field, as it may be shown. Of
// "Bearer x" the first word stays.
func (m *Mask) Value(name, value string) string {
	if m.Shown() || value == "" {
		return value
	}
	switch {
	case strings.EqualFold(name, "set-cookie"):
		// The name and the attributes explain a cookie; its value is the
		// secret.
		pair, attributes, _ := strings.Cut(value, ";")
		n, _, ok := strings.Cut(pair, "=")
		if !ok {
			return Hidden
		}
		if attributes != "" {
			attributes = ";" + attributes
		}
		return n + "=" + Hidden + m.Text(attributes)
	case strings.EqualFold(name, "cookie"):
		var out []string
		for pair := range strings.SplitSeq(value, ";") {
			n, _, _ := strings.Cut(strings.TrimSpace(pair), "=")
			out = append(out, n+"="+Hidden)
		}
		return strings.Join(out, "; ")
	case Header(name):
		if scheme, _, ok := strings.Cut(value, " "); ok && len(scheme) <= 12 && !strings.ContainsAny(scheme, "=:,") {
			return scheme + " " + Hidden
		}
		return Hidden
	}
	if strings.EqualFold(name, "location") || strings.EqualFold(name, "referer") {
		return m.URL(value)
	}
	return m.Text(value)
}

func (m *Mask) headers(list []exchange.Header) []exchange.Header {
	list = slices.Clone(list)
	for i := range list {
		list[i].Value = m.Value(list[i].Name, list[i].Value)
	}
	return list
}

// Exchange is a copy of e that is safe to show and to write.
func (m *Mask) Exchange(e *exchange.Exchange) *exchange.Exchange {
	c := *e
	c.Notes = slices.Clone(e.Notes)
	for i := range c.Notes {
		c.Notes[i] = m.Text(c.Notes[i])
	}
	c.Failure = m.failure(e.Failure)
	c.Hops = slices.Clone(e.Hops)
	for i := range c.Hops {
		h := &c.Hops[i]
		h.URL, h.Proxy = m.URL(h.URL), m.URL(h.Proxy)
		h.Sent, h.Headers, h.Trailers = m.headers(h.Sent), m.headers(h.Headers), m.headers(h.Trailers)
		h.Failure = m.failure(h.Failure)
		h.Reason = m.Text(h.Reason)
	}
	c.Body.Text = m.Text(e.Body.Text)
	return &c
}

func (m *Mask) failure(f *exchange.Failure) *exchange.Failure {
	if f == nil {
		return nil
	}
	c := *f
	c.Message = m.Text(c.Message)
	return &c
}

var jsonMember = regexp.MustCompile(`"((?:[^"\\]|\\.)*)"(\s*:\s*)("(?:[^"\\]|\\.)*"?|[0-9][0-9.eE+-]*)`)

// Body is Text, and hides the JSON members and form fields that are named
// like a secret, such as the access_token of a login's response. It is for
// what is kept on disk.
func (m *Mask) Body(s string) string {
	if m.Shown() {
		return s
	}
	s = jsonMember.ReplaceAllStringFunc(s, func(x string) string {
		f := jsonMember.FindStringSubmatch(x)
		if !Name(f[1]) || strings.HasPrefix(f[3], `"{{`) && strings.HasSuffix(f[3], `}}"`) { // a variable's name is no secret
			return x
		}
		return `"` + f[1] + `"` + f[2] + `"` + Hidden + `"`
	})
	if !strings.ContainsAny(s, " \n{<") && strings.Contains(s, "=") {
		s = strings.TrimPrefix(m.URL("?"+s), "?")
	}
	return m.Text(s)
}

// Closed is a mask that knows the same secrets and hides them, whatever m
// shows: for what is written to disk.
func (m *Mask) Closed() *Mask {
	c := &Mask{}
	if m != nil {
		m.mu.RLock()
		defer m.mu.RUnlock()
		c.values = slices.Clone(m.values)
	}
	return c
}
