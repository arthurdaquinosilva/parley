package request

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strings"
)

var scheme = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9+.-]*://`)

// normalizeURL completes a URL: :8000/x is on localhost, and one without a
// scheme gets https, or http on this machine. (curl would take http.)
func normalizeURL(u string) string {
	if rest, ok := strings.CutPrefix(u, ":/"); ok {
		u = "localhost/" + rest
	} else if strings.HasPrefix(u, ":") {
		u = "localhost" + u
	}
	if scheme.MatchString(u) {
		return u
	}
	host := u[:len(u)-len(afterHost(u))]
	host = host[strings.LastIndexByte(host, '@')+1:]
	if !strings.HasPrefix(host, "[") {
		host, _, _ = strings.Cut(host, ":")
	}
	host = strings.ToLower(host)
	if host == "localhost" || host == "0.0.0.0" || strings.HasPrefix(host, "127.") || strings.HasPrefix(host, "[::1]") ||
		strings.HasSuffix(host, ".local") || strings.HasSuffix(host, ".localhost") {
		return "http://" + u
	}
	return "https://" + u
}

// CompleteURL gives a URL that was typed its scheme and host, as Parse does.
func CompleteURL(u string) string { return normalizeURL(u) }

// afterHost is what follows the host in u, a URL without its scheme.
func afterHost(u string) string {
	if i := strings.IndexAny(u, "/?#"); i >= 0 {
		return u[i:]
	}
	return ""
}

func startsWithVar(t Text) bool { return strings.HasPrefix(string(t), "${") }

// finishURL completes the URL, and in a curl command does what curl does to
// it: {a,b} and [1-3] make several requests, and /a/../b becomes /b.
func (p *parser) finishURL() (Text, error) {
	u := string(p.url.text)
	if !startsWithVar(Text(u)) { // a variable may hold the scheme: see FullURL
		u = normalizeURL(u)
		if s := strings.ToLower(u[:strings.Index(u, "://")]); s != "http" && s != "https" {
			return "", p.errorf("%s:// is not supported: parley speaks http and https", s)
		}
	}
	if p.curl && !p.globoff && globs(Text(u)) {
		return "", p.errorf("curl reads {…} and […] in a URL as several requests, and parley sends one: to send them as they are, add -g")
	}
	if p.curl && !p.pathAsIs {
		u = squash(u)
	}
	if plain, ok := Text(u).Plain(); ok {
		if err := checkURL(plain); err != nil {
			return "", err
		}
	}
	return Text(u), nil
}

// globs reports whether curl would expand the URL. An IPv6 address and an
// empty [] are not patterns.
func globs(u Text) bool {
	s, _ := u.Plain()
	s = s[len(scheme.FindString(s)):]
	rest := afterHost(s)
	host := s[:len(s)-len(rest)]
	if i := strings.LastIndexByte(host, '@') + 1; strings.HasPrefix(host[i:], "[") {
		host = host[:i] + strings.NewReplacer("[", "", "]", "").Replace(host[i:])
	}
	return strings.ContainsAny(strings.ReplaceAll(host+rest, "[]", ""), "{}[]")
}

// squash removes the . and .. segments of the path (RFC 3986, 5.2.4).
func squash(u string) string {
	start := len(scheme.FindString(u))
	rest := afterHost(u[start:])
	if !strings.HasPrefix(rest, "/") {
		return u
	}
	start = len(u) - len(rest)
	end := len(u)
	if i := strings.IndexAny(rest, "?#"); i >= 0 {
		end = start + i
	}
	var out []string
	segments := strings.Split(u[start+1:end], "/")
	for i, s := range segments {
		last := i == len(segments)-1
		switch s {
		case ".", "..":
			if s == ".." && len(out) > 0 {
				out = out[:len(out)-1]
			}
			if last {
				out = append(out, "")
			}
		default:
			out = append(out, s)
		}
	}
	return u[:start+1] + strings.Join(out, "/") + u[end:]
}

// escape percent-encodes s as in a form, with + for a space.
func escape(s string) string { return url.QueryEscape(s) }

// Env is where a request finds what it only names.
type Env struct {
	Lookup func(name string) (string, bool)         // variables
	Open   func(name string) (io.ReadCloser, error) // files; "-" is standard input
}

func (e Env) read(name string) ([]byte, error) {
	if e.Open == nil {
		return nil, fmt.Errorf("cannot read %s here", name)
	}
	f, err := e.Open(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(f)
}

// FullURL is the URL to send to: with variables, the query, and the name of
// an uploaded file. It has no fragment, which is never sent.
func (r *Request) FullURL(env Env) (string, error) {
	u, err := r.URL.Expand(env.Lookup)
	if err != nil {
		return "", err
	}
	if startsWithVar(r.URL) {
		u = normalizeURL(u)
	}
	u, _, _ = strings.Cut(u, "#")
	query, err := join(r.Query, env)
	if err != nil {
		return "", err
	}
	if len(query) > 0 {
		switch {
		case !strings.Contains(u, "?"):
			u += "?"
		case !strings.HasSuffix(u, "?") && !strings.HasSuffix(u, "&"):
			u += "&"
		}
		u += string(query)
	}
	if r.Body.Upload != "" && r.Body.Upload != "-" && !strings.Contains(u, "?") {
		file, err := r.Body.Upload.Expand(env.Lookup)
		if err != nil {
			return "", err
		}
		// As curl does: a URL that names no file gets this one's name.
		if p := afterHost(u[len(scheme.FindString(u)):]); p == "" || strings.HasSuffix(p, "/") {
			if p == "" {
				u += "/"
			}
			u += url.PathEscape(path.Base(file))
		}
	}
	return u, checkURL(u)
}

// checkURL says what is wrong with u without quoting it: a URL may hold a
// login or a token.
func checkURL(u string) error {
	if strings.ContainsFunc(u, func(r rune) bool { return r <= ' ' || r == 0x7f }) {
		return &Error{Msg: "the URL has a space or a control character: write a space as %20, or use name==value"}
	}
	parsed, err := url.Parse(u)
	if err != nil {
		var escapeErr url.EscapeError
		if errors.As(err, &escapeErr) {
			return &Error{Msg: "the URL has a % that starts no code such as %20: write a % as %25"}
		}
		return &Error{Msg: "the URL is not valid: check its host and port"}
	}
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return &Error{Msg: "parley speaks http and https only"}
	}
	if parsed.Hostname() == "" {
		return &Error{Msg: "the URL has no host"}
	}
	return nil
}

// Payload is the body made of Fields or Data; nil without either. Form and
// Upload may be of any size: the client streams them.
func (r *Request) Payload(env Env) ([]byte, error) {
	if len(r.Body.Fields) > 0 {
		var err error
		s := fieldsJSON(r.Body.Fields, func(name string) string {
			v, e := variable(name).Expand(env.Lookup)
			if err == nil {
				err = e
			}
			return v
		})
		if err != nil {
			return nil, err
		}
		if !json.Valid([]byte(s)) {
			return nil, &Error{Msg: "with the variables filled in, a name:=value field is not JSON"}
		}
		return []byte(s), nil
	}
	body, err := join(r.Body.Data, env)
	if body == nil && err == nil && len(r.Body.Data) > 0 {
		body = []byte{} // -d '' sends an empty body, which is not none
	}
	return body, err
}

// join puts the pieces of a body, or of a query, together as curl does.
func join(data []Data, env Env) ([]byte, error) {
	var b bytes.Buffer
	for i, d := range data {
		if i > 0 && d.Kind != JSON {
			b.WriteByte('&')
		}
		var content []byte
		if d.File != "" {
			name, err := d.File.Expand(env.Lookup)
			if err != nil {
				return nil, err
			}
			if content, err = env.read(name); err != nil {
				return nil, err
			}
			if d.Kind == Plain {
				content = slices.DeleteFunc(content, func(c byte) bool { return c == '\r' || c == '\n' || c == 0 })
			}
		} else {
			s, err := d.Value.Expand(env.Lookup)
			if err != nil {
				return nil, err
			}
			content = []byte(s)
		}
		if d.Kind == Encoded {
			if d.Name != "" {
				name, err := d.Name.Expand(env.Lookup)
				if err != nil {
					return nil, err
				}
				b.WriteString(name + "=")
			}
			content = []byte(escape(string(content)))
		}
		b.Write(content)
	}
	return b.Bytes(), nil
}

// fieldsJSON writes the fields as a JSON object, with value giving what a
// variable stands for. In a string, that is escaped like the rest of it.
func fieldsJSON(fields []Field, value func(name string) string) string {
	var b strings.Builder
	for i, f := range fields {
		b.WriteString(map[bool]string{true: "{", false: ","}[i == 0])
		b.WriteString(jsonString(f.Name) + ":")
		if s := f.Value.fill(value); f.JSON {
			b.WriteString(s)
		} else {
			b.WriteString(jsonString(s))
		}
	}
	b.WriteString("}")
	return b.String()
}

func jsonString(s string) string {
	var b strings.Builder
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(s) // a string always encodes
	return strings.TrimSuffix(b.String(), "\n")
}
