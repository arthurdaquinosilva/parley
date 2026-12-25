package secret

import (
	"net/url"
	"slices"
	"strings"

	"github.com/arthurdaquinosilva/parley/internal/exchange"
	"github.com/arthurdaquinosilva/parley/internal/request"
)

// Request is a copy of r that is safe to show and to keep. Variables stay
// variables; hidden is whether anything written out was hidden, so that the
// copy cannot be sent as it is.
func (m *Mask) Request(r request.Request) (masked request.Request, hidden bool) {
	if m.Shown() {
		return r, false
	}
	keep := func(before, after request.Text) request.Text {
		if before != after {
			hidden = true
		}
		return after
	}
	plain := func(t request.Text) request.Text { return keep(t, request.Text(m.known(string(t)))) }
	// all hides everything but variables, and the word before a secret.
	all := func(t request.Text) request.Text { return keep(t, hideLiteral(t)) }

	r.URL = plain(keep(r.URL, hideURL(r.URL)))
	r.Proxy = plain(keep(r.Proxy, hideURL(r.Proxy)))
	r.Headers = slices.Clone(r.Headers)
	for i, h := range r.Headers {
		switch {
		case strings.EqualFold(h.Name, "cookie"):
			r.Headers[i].Value = keep(h.Value, hideCookies(h.Value))
		case Header(h.Name):
			r.Headers[i].Value = all(h.Value)
		default:
			r.Headers[i].Value = plain(h.Value)
		}
	}
	data := func(list []request.Data) []request.Data {
		list = slices.Clone(list)
		for i, d := range list {
			name, _ := d.Name.Plain()
			if n, err := url.QueryUnescape(name); err == nil && Name(n) {
				list[i].Value = all(d.Value)
			} else {
				list[i].Value = plain(keep(d.Value, hideBody(d.Value)))
			}
		}
		return list
	}
	r.Query, r.Body.Data = data(r.Query), data(r.Body.Data)
	r.Body.Fields = slices.Clone(r.Body.Fields)
	for i, f := range r.Body.Fields {
		if !Name(f.Name) {
			r.Body.Fields[i].Value = plain(keep(f.Value, hideBody(f.Value)))
			continue
		}
		if v := all(f.Value); v != f.Value {
			r.Body.Fields[i] = request.Field{Name: f.Name, Value: v}
		}
	}
	r.Body.Form = slices.Clone(r.Body.Form)
	for i, p := range r.Body.Form {
		if name, _ := p.Name.Plain(); Name(name) {
			r.Body.Form[i].Value = all(p.Value)
		} else {
			r.Body.Form[i].Value = plain(p.Value)
		}
	}
	r.Cookies = slices.Clone(r.Cookies)
	for i, c := range r.Cookies {
		if strings.Contains(string(c), "=") {
			r.Cookies[i] = keep(c, hideCookies(c))
		}
	}
	r.User, r.ProxyUser = keep(r.User, hideLogin(r.User)), keep(r.ProxyUser, hideLogin(r.ProxyUser))
	r.Bearer = all(r.Bearer)
	return r, hidden
}

const hiddenText = request.Text(Hidden)

// hideLiteral hides what is written out in t, and keeps its variables and
// the scheme before them: "Bearer ${TOKEN}".
func hideLiteral(t request.Text) request.Text {
	if t == "" {
		return ""
	}
	s := string(t)
	scheme := ""
	if word, rest, ok := strings.Cut(s, " "); ok && len(word) <= 12 && !strings.ContainsAny(word, "=:,$") {
		scheme, s = word+" ", rest
	}
	if v := request.Text(s); len(v.Vars()) == 1 && strings.HasPrefix(s, "${") && strings.HasSuffix(s, "}") {
		return t // nothing but a variable
	}
	return request.Text(scheme) + hiddenText
}

// hideLogin keeps the user of user:password.
func hideLogin(t request.Text) request.Text {
	user, password, ok := strings.Cut(string(t), ":")
	if !ok {
		return t
	}
	return request.Text(user+":") + hideLiteral(request.Text(password))
}

func hideCookies(t request.Text) request.Text {
	pairs := strings.Split(string(t), ";")
	for i, p := range pairs {
		if n, v, ok := strings.Cut(p, "="); ok {
			pairs[i] = n + "=" + string(hideLiteral(request.Text(v)))
		}
	}
	return request.Text(strings.Join(pairs, ";"))
}

func hideURL(t request.Text) request.Text {
	s := string(t)
	base, query, ok := strings.Cut(s, "?")
	base = urlLogin.ReplaceAllStringFunc(base, func(x string) string {
		login := strings.TrimSuffix(strings.TrimPrefix(x, "://"), "@")
		return "://" + string(hideLogin(request.Text(login))) + "@"
	})
	if !ok {
		return request.Text(base)
	}
	return request.Text(base + "?" + hideParams(query))
}

func hideParams(query string) string {
	params := strings.Split(query, "&")
	for i, p := range params {
		n, v, _ := strings.Cut(p, "=")
		if plain, err := url.QueryUnescape(n); err == nil && Name(plain) && v != "" {
			params[i] = n + "=" + string(hideLiteral(request.Text(v)))
		}
	}
	return strings.Join(params, "&")
}

// hideBody hides JSON members and form fields that are named like secrets.
func hideBody(t request.Text) request.Text {
	s := jsonMember.ReplaceAllStringFunc(string(t), func(x string) string {
		f := jsonMember.FindStringSubmatch(x)
		value := strings.Trim(f[3], `"`)
		if !Name(f[1]) || hideLiteral(request.Text(value)) == request.Text(value) {
			return x
		}
		return `"` + f[1] + `"` + f[2] + `"` + Hidden + `"`
	})
	if !strings.ContainsAny(s, " \n{<") && strings.Contains(s, "=") {
		s = hideParams(s)
	}
	return request.Text(s)
}

// AddRequest tells the mask of the secrets written out in r, so that they
// are hidden wherever else they turn up.
func (m *Mask) AddRequest(r request.Request) {
	literal := func(t request.Text) {
		if s, ok := t.Plain(); ok {
			m.Add(s)
			if _, token, ok := strings.Cut(s, " "); ok {
				m.Add(token)
			}
		}
	}
	password := func(t request.Text) {
		if _, pw, ok := strings.Cut(string(t), ":"); ok {
			literal(request.Text(pw))
		}
	}
	for _, h := range r.Headers {
		if Header(h.Name) && !h.Added {
			literal(h.Value)
		}
	}
	for _, f := range r.Body.Fields {
		if Name(f.Name) && !f.JSON {
			literal(f.Value)
		}
	}
	for _, p := range r.Body.Form {
		if name, _ := p.Name.Plain(); Name(name) {
			literal(p.Value)
		}
	}
	params := func(query string) {
		for p := range strings.SplitSeq(query, "&") {
			n, v, _ := strings.Cut(p, "=")
			if plain, err := url.QueryUnescape(n); err == nil && Name(plain) {
				m.Add(v)
				if plain, err := url.QueryUnescape(v); err == nil {
					m.Add(plain)
				}
			}
		}
	}
	for _, d := range slices.Concat(r.Query, r.Body.Data) {
		if name, _ := d.Name.Plain(); Name(name) {
			literal(d.Value)
		}
		if s, ok := d.Value.Plain(); ok {
			for _, f := range jsonMember.FindAllStringSubmatch(s, -1) {
				if Name(f[1]) {
					m.Add(strings.Trim(f[3], `"`))
				}
			}
			if !strings.Contains(s, "{") {
				params(s)
			}
		}
	}
	for _, c := range r.Cookies {
		for pair := range strings.SplitSeq(string(c), ";") {
			if _, v, ok := strings.Cut(pair, "="); ok {
				literal(request.Text(v))
			}
		}
	}
	for _, t := range []request.Text{r.URL, r.Proxy} {
		if s, ok := t.Plain(); ok {
			for _, x := range urlLogin.FindAllString(s, -1) {
				_, pw, _ := strings.Cut(strings.TrimSuffix(strings.TrimPrefix(x, "://"), "@"), ":")
				m.Add(pw)
				if plain, err := url.PathUnescape(pw); err == nil {
					m.Add(plain)
				}
			}
			if _, query, ok := strings.Cut(s, "?"); ok {
				params(query)
			}
		}
	}
	password(r.User)
	password(r.ProxyUser)
	literal(r.Bearer)
}

// AddExchange tells the mask of the secrets that came up on the way: logins
// and parameters in the addresses that redirects lead to, and cookies.
func (m *Mask) AddExchange(e *exchange.Exchange) {
	address := func(raw string) {
		u, err := url.Parse(raw)
		if err != nil {
			return
		}
		if pw, ok := u.User.Password(); ok {
			m.Add(pw)
		}
		for _, query := range []string{u.RawQuery, u.RawFragment, u.Fragment} {
			for pair := range strings.SplitSeq(query, "&") {
				name, value, _ := strings.Cut(pair, "=")
				if n, err := url.QueryUnescape(name); err == nil && Name(n) {
					m.Add(value)
					if v, err := url.QueryUnescape(value); err == nil {
						m.Add(v)
					}
				}
			}
		}
	}
	for _, h := range e.Hops {
		address(h.URL)
		for _, x := range h.Headers {
			switch {
			case strings.EqualFold(x.Name, "Location"), strings.EqualFold(x.Name, "Content-Location"), strings.EqualFold(x.Name, "Refresh"):
				address(x.Value)
			case strings.EqualFold(x.Name, "Set-Cookie"):
				cookie, _, _ := strings.Cut(x.Value, ";")
				_, value, _ := strings.Cut(cookie, "=")
				m.Add(strings.TrimSpace(value))
			case Header(x.Name) && !strings.EqualFold(x.Name, "Www-Authenticate"):
				m.Add(x.Value)
			}
		}
	}
}
