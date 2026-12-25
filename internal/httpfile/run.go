package httpfile

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"math/big"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/arthurdaquinosilva/parley/internal/exchange"
	"github.com/arthurdaquinosilva/parley/internal/jsonpath"
	"github.com/arthurdaquinosilva/parley/internal/request"
	"github.com/arthurdaquinosilva/parley/internal/secret"
)

// Runner runs the requests of a file, and remembers their responses for the
// requests that use them.
type Runner struct {
	File *File
	Env  *Environment   // nil: none
	Envs []*Environment // to name in errors
	Vars *secret.Vars   // for {{$processEnv X}} and {{$dotenv X}}
	Mask *secret.Mask
	Open func(name string) (io.ReadCloser, error)
	Now  func() time.Time // nil: time.Now

	// Send sends a request; its body is kept for later requests.
	Send func(ctx context.Context, r request.Request, env request.Env) (*exchange.Exchange, []byte, error)
	// Confirm is asked before a request that writes to production; an
	// error stops it. nil: such a request is refused.
	Confirm func(r *Request, method, url string) error
	// Before is told of a request that is sent because another needs it.
	Before func(r *Request, neededBy *Request)

	results map[string]*Result
	running []string
	secrets map[string]string // values that stand behind ${…} in a Text
}

// Result is a response.
type Result struct {
	Request  request.Request
	Exchange *exchange.Exchange
	Body     []byte
}

// ErrProduction is a request to production that nobody agreed to.
var ErrProduction = errors.New("this environment is production, and the request writes to it")

// Writes reports whether a method may change something.
func Writes(method string) bool {
	return !slices.Contains([]string{"GET", "HEAD", "OPTIONS", "TRACE"}, method)
}

// Lookup finds the variables in the requests that Build makes.
func (r *Runner) Lookup(name string) (string, bool) {
	if v, ok := r.secrets[name]; ok {
		return v, true
	}
	if r.Vars != nil {
		return r.Vars.Lookup(name)
	}
	return "", false
}

// Prepare builds a request, after sending those whose responses it uses,
// and asks before it writes to production.
func (r *Runner) Prepare(ctx context.Context, q *Request) (request.Request, request.Env, error) {
	env := request.Env{Lookup: r.Lookup, Open: r.open}
	req, err := r.Build(ctx, q)
	if err != nil {
		return req, env, err
	}
	if r.Env != nil && r.Env.Production && Writes(req.Method) {
		url, err := req.FullURL(env)
		if err != nil {
			return req, env, err
		}
		if r.Confirm == nil {
			return req, env, ErrProduction
		}
		if err := r.Confirm(q, req.Method, r.Mask.URL(url)); err != nil {
			return req, env, err
		}
	}
	return req, env, nil
}

// Result is the response of a named request that was sent; nil: none was.
func (r *Runner) Result(name string) *Result { return r.results[name] }

// NeedsError is a request whose response another needs, and which failed.
type NeedsError struct{ Name, Why string }

func (e *NeedsError) Error() string { return e.Name + ", whose response this needs, " + e.Why }

// Run sends a request of the file, after those whose responses it uses.
func (r *Runner) Run(ctx context.Context, q *Request) (*Result, error) {
	req, env, err := r.Prepare(ctx, q)
	if err != nil {
		return nil, err
	}
	x, body, err := r.Send(ctx, req, env)
	if err != nil {
		return nil, err
	}
	res := &Result{Request: req, Exchange: x, Body: body}
	if q.Name != "" {
		if r.results == nil {
			r.results = map[string]*Result{}
		}
		r.results[q.Name] = res
	}
	return res, nil
}

// open opens a file by its path from the .http file's folder.
func (r *Runner) open(name string) (io.ReadCloser, error) {
	if r.Open == nil {
		return nil, errors.New("files cannot be read here")
	}
	if name != "-" && !filepath.IsAbs(name) {
		name = filepath.Join(filepath.Dir(r.File.Path), name)
	}
	return r.Open(name)
}

// Build fills in a request's variables. Secrets stay names in it, which
// Lookup knows. It may send other requests, whose responses this one uses.
func (r *Runner) Build(ctx context.Context, q *Request) (request.Request, error) {
	b := &builder{Runner: r, ctx: ctx, q: q}
	req, err := b.build()
	if err != nil {
		var own *Error
		if errors.As(err, &own) || errors.Is(err, ErrProduction) {
			return req, err
		}
		return req, &Error{r.File.Path, q.Line, err}
	}
	return req, nil
}

// Error is a mistake in a file.
type Error struct {
	Path string
	Line int
	Err  error
}

func (e *Error) Error() string { return fmt.Sprintf("%s:%d: %v", e.Path, e.Line, e.Err) }
func (e *Error) Unwrap() error { return e.Err }

type builder struct {
	*Runner
	ctx   context.Context
	q     *Request
	depth int
}

var template = regexp.MustCompile(`\{\{\s*(.+?)\s*\}\}`)

// text fills in the {{…}} of s.
func (b *builder) text(s string) (request.Text, error) {
	var out strings.Builder
	last := 0
	for _, m := range template.FindAllStringSubmatchIndex(s, -1) {
		out.WriteString(string(request.Literal(s[last:m[0]])))
		v, err := b.value(s[m[2]:m[3]])
		if err != nil {
			return "", err
		}
		out.WriteString(string(v))
		last = m[1]
	}
	out.WriteString(string(request.Literal(s[last:])))
	return request.Text(out.String()), nil
}

// value is what {{expr}} stands for.
func (b *builder) value(expr string) (request.Text, error) {
	if strings.HasPrefix(expr, "$") {
		return b.system(expr)
	}
	if name, rest, ok := strings.Cut(expr, ".response."); ok {
		return b.response(name, rest)
	}
	if v, ok := b.File.Vars[expr]; ok {
		if b.depth++; b.depth > 20 {
			return "", fmt.Errorf("the variable @%s is defined by itself", expr)
		}
		t, err := b.text(v)
		b.depth--
		return t, err
	}
	if b.Env != nil {
		if v, ok := b.Env.Vars[expr]; ok {
			if b.Env.Private[expr] && secret.Variable(expr) {
				return b.secret(expr, v), nil
			}
			if b.depth++; b.depth > 20 {
				return "", fmt.Errorf("the variable %s is defined by itself", expr)
			}
			t, err := b.text(v)
			b.depth--
			return t, err
		}
	}
	msg := fmt.Sprintf("{{%s}} is not set", expr)
	switch {
	case b.Env != nil:
		msg += " in the environment " + b.Env.Name
	case len(b.Envs) > 0:
		msg += ": choose an environment (" + names(b.Envs) + ")"
	}
	return "", errors.New(msg)
}

var notWord = regexp.MustCompile(`[^A-Za-z0-9_]+`)

// secret keeps a value apart, and returns the variable that stands for it.
func (b *builder) secret(name, value string) request.Text {
	if b.secrets == nil {
		b.Runner.secrets = map[string]string{}
	}
	name = strings.Trim(notWord.ReplaceAllString(name, "_"), "_")
	if name == "" || name[0] >= '0' && name[0] <= '9' {
		name = "_" + name
	}
	base := name
	for i := 2; ; i++ { // a-b and a_b are two
		if old, ok := b.secrets[name]; !ok || old == value {
			break
		}
		name = base + "_" + strconv.Itoa(i)
	}
	b.secrets[name] = value
	b.Mask.Add(value)
	return request.Variable(name)
}

// response is a value from the response of another request, which is sent
// first if it was not yet.
func (b *builder) response(name, rest string) (request.Text, error) {
	res := b.results[name]
	if res == nil {
		dep := (*Request)(nil)
		for _, r := range b.File.Requests {
			if r.Name == name {
				dep = r
			}
		}
		if dep == nil {
			return "", fmt.Errorf("{{%s.response…}}: no request has # @name %s", name, name)
		}
		if dep == b.q || slices.Contains(b.running, name) {
			return "", fmt.Errorf("%s needs its own response: %s", name, strings.Join(append(b.running, name), " needs "))
		}
		b.running = append(b.running, name)
		defer func() { b.running = b.running[:len(b.running)-1] }()
		if b.Before != nil {
			b.Before(dep, b.q)
		}
		var err error
		if res, err = b.Run(b.ctx, dep); err != nil {
			return "", err
		}
	}
	if f := res.Exchange.Failure; f != nil {
		return "", &NeedsError{name, "failed: " + f.Message}
	}
	if s := res.Exchange.Status(); s >= 400 {
		return "", &NeedsError{name, fmt.Sprintf("was answered with %d %s", s, res.Exchange.Last().Reason)}
	}
	part, path, _ := strings.Cut(rest, ".")
	switch part {
	case "headers":
		v := res.Exchange.Last().Header(path)
		if v == "" {
			return "", fmt.Errorf("the response of %s has no header %s", name, path)
		}
		if secret.Header(path) {
			return b.secret(name+"_"+path, v), nil
		}
		return request.Literal(v), nil
	case "body":
		if path == "*" || path == "" {
			return b.secret(name+"_body", string(res.Body)), nil
		}
		p, err := jsonpath.Parse(path)
		if err != nil {
			return "", err
		}
		doc, err := jsonpath.Decode(res.Body)
		if err != nil {
			return "", fmt.Errorf("the response of %s is not JSON", name)
		}
		v, err := p.Get(doc)
		if err != nil {
			return "", fmt.Errorf("in the response of %s, %w", name, err)
		}
		if secret.Name(p.Last()) {
			return b.secret(name+"_"+p.Last(), jsonpath.Text(v)), nil
		}
		return request.Literal(jsonpath.Text(v)), nil
	}
	return "", fmt.Errorf("{{%s.response.%s}}: expected body or headers", name, rest)
}

// system is a {{$…}}.
func (b *builder) system(expr string) (request.Text, error) {
	f := strings.Fields(expr)
	name, args := f[0], f[1:]
	now := time.Now
	if b.Now != nil {
		now = b.Now
	}
	if v, ok := strings.CutPrefix(name, "$env."); ok {
		name, args = "$processEnv", []string{v}
	}
	switch name {
	case "$processEnv", "$dotenv":
		if len(args) != 1 || !regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`).MatchString(args[0]) {
			return "", fmt.Errorf("%s expects the name of a variable", name)
		}
		return request.Variable(args[0]), nil
	case "$guid", "$uuid", "$random.uuid":
		u := make([]byte, 16)
		_, _ = rand.Read(u) // never fails
		u[6], u[8] = u[6]&0x0f|0x40, u[8]&0x3f|0x80
		return request.Text(fmt.Sprintf("%x-%x-%x-%x-%x", u[:4], u[4:6], u[6:8], u[8:10], u[10:])), nil
	case "$timestamp", "$isoTimestamp", "$datetime":
		layout := time.RFC3339
		if name == "$datetime" {
			if len(args) == 0 || args[0] != "iso8601" && args[0] != "rfc1123" {
				return "", errors.New("$datetime expects iso8601 or rfc1123")
			}
			if args[0] == "rfc1123" {
				layout = "Mon, 02 Jan 2006 15:04:05 GMT"
			}
			args = args[1:]
		}
		t, err := shift(now().UTC(), args)
		if err != nil {
			return "", err
		}
		if name == "$timestamp" {
			return request.Text(strconv.FormatInt(t.Unix(), 10)), nil
		}
		return request.Text(t.Format(layout)), nil
	case "$randomInt":
		low, high := int64(0), int64(1000)
		if len(args) == 2 {
			var e1, e2 error
			low, e1 = strconv.ParseInt(args[0], 10, 32)
			high, e2 = strconv.ParseInt(args[1], 10, 32)
			if e1 != nil || e2 != nil {
				args = args[:1]
			}
		}
		if len(args) == 1 || len(args) > 2 || high <= low {
			return "", errors.New("$randomInt expects a lowest number and one above the highest")
		}
		n, err := rand.Int(rand.Reader, big.NewInt(high-low))
		if err != nil {
			return "", err
		}
		return request.Text(strconv.FormatInt(low+n.Int64(), 10)), nil
	}
	return "", fmt.Errorf("{{%s}} is not supported", name)
}

// shift moves a time by "-3 h", as VS Code writes it.
func shift(t time.Time, args []string) (time.Time, error) {
	if len(args) == 0 {
		return t, nil
	}
	n, err := strconv.Atoi(args[0])
	if err != nil || len(args) != 2 || n > 1e6 || n < -1e6 {
		return t, errors.New("a time is moved by a number and a unit, as in $timestamp -3 h")
	}
	switch args[1] {
	case "y":
		return t.AddDate(n, 0, 0), nil
	case "M":
		return t.AddDate(0, n, 0), nil
	case "w":
		return t.AddDate(0, 0, 7*n), nil
	case "d":
		return t.AddDate(0, 0, n), nil
	case "h", "m", "s", "ms":
		unit, err := time.ParseDuration("1" + args[1])
		return t.Add(time.Duration(n) * unit), err
	}
	return t, errors.New("the units of time are y, M, w, d, h, m, s and ms")
}

// build makes the request.
func (b *builder) build() (request.Request, error) {
	q := b.q
	var r request.Request
	if q.Curl != "" {
		var err error
		if r, err = b.fromCurl(q.Curl); err != nil {
			return r, err
		}
	} else {
		r = request.Request{Method: q.Method, Follow: true, MaxRedirects: request.DefaultMaxRedirects}
		url, err := b.text(q.URL)
		if err != nil {
			return r, err
		}
		url = request.Text(strings.ReplaceAll(string(url), " ", "%20")) // as the editors do
		if s := string(url); !strings.HasPrefix(s, "${") {
			url = request.Text(request.CompleteURL(s))
		}
		r.URL = url
		switch q.Version {
		case "HTTP/1.1", "HTTP/1.0":
			r.HTTP = request.HTTP1
		case "HTTP/2", "HTTP/2.0":
			r.HTTP = request.HTTP2
		}
		if err := b.headers(&r); err != nil {
			return r, err
		}
		if err := b.body(&r); err != nil {
			return r, err
		}
	}
	if q.NoRedirect {
		r.Follow = false
	}
	if q.Insecure {
		r.Insecure = true
	}
	if q.Timeout > 0 {
		r.Timeout = q.Timeout
	}
	return r, nil
}

func (b *builder) headers(r *request.Request) error {
	for _, h := range b.q.Headers {
		v, err := b.text(h.Value)
		if err != nil {
			return err
		}
		if strings.EqualFold(h.Name, "Authorization") {
			// Both editors write a login as "Basic user password".
			if login, ok := strings.CutPrefix(string(v), "Basic "); ok {
				login = strings.TrimSpace(login)
				if user, pw, ok := strings.Cut(login, ":"); ok {
					r.User = request.Text(user + ":" + strings.TrimSpace(pw))
					continue
				}
				if user, pw, ok := strings.Cut(login, " "); ok {
					r.User = request.Text(user + ":" + strings.TrimSpace(pw))
					continue
				}
			}
			if strings.HasPrefix(string(v), "Digest ") || strings.HasPrefix(string(v), "AWS ") {
				return errors.New("of the logins, Basic and Bearer are supported")
			}
		}
		r.Headers = append(r.Headers, request.Header{Name: h.Name, Value: v})
	}
	return nil
}

func (b *builder) body(r *request.Request) error {
	lines := b.q.Body
	if len(lines) == 0 {
		return nil
	}
	kind, _ := r.Header("Content-Type")
	end := "\n"
	switch {
	case strings.HasPrefix(string(kind), "multipart/"):
		end = "\r\n"
	case strings.HasPrefix(string(kind), "application/x-www-form-urlencoded"):
		end = "" // one form may be written on several lines
	}
	var text strings.Builder
	flush := func() error {
		if text.Len() == 0 {
			return nil
		}
		t, err := b.text(text.String())
		text.Reset()
		// JSON is the kind of data that is joined with nothing between.
		r.Body.Data = append(r.Body.Data, request.Data{Kind: request.JSON, Value: t})
		return err
	}
	for i, l := range lines {
		name, isFile := strings.CutPrefix(l, "< ")
		name2, isTemplate := strings.CutPrefix(l, "<@ ")
		switch {
		case isFile:
			if err := flush(); err != nil {
				return err
			}
			file, err := b.text(strings.TrimSpace(name))
			if err != nil {
				return err
			}
			r.Body.Data = append(r.Body.Data, request.Data{Kind: request.JSON, File: file})
		case isTemplate:
			file, err := b.open(strings.TrimSpace(name2))
			if err != nil {
				return err
			}
			content, err := io.ReadAll(io.LimitReader(file, 16<<20))
			file.Close()
			if err != nil {
				return err
			}
			text.Write(content)
		default:
			text.WriteString(l)
		}
		if i < len(lines)-1 || end == "\r\n" {
			text.WriteString(end)
		}
	}
	return flush()
}

// fromCurl reads a curl command. Its {{…}} are filled in after the command
// is split, so that no value can end a quote: until then a number that is
// not in the command stands for each.
func (b *builder) fromCurl(command string) (request.Request, error) {
	var marks []string
	var values []string
	next := 731900588234010
	var failed error
	command = template.ReplaceAllStringFunc(command, func(m string) string {
		v, err := b.value(template.FindStringSubmatch(m)[1])
		if err != nil && failed == nil {
			failed = err
		}
		mark := strconv.Itoa(next)
		for strings.Contains(command, mark) {
			next += 1000
			mark = strconv.Itoa(next)
		}
		next++
		marks, values = append(marks, mark), append(values, string(v))
		return mark
	})
	if failed != nil {
		return request.Request{}, failed
	}
	// A URL that starts with a value has its scheme in it.
	r, err := request.Parse(command)
	if err != nil {
		return r, err
	}
	var pairs []string
	for i := range marks {
		pairs = append(pairs, marks[i], values[i])
	}
	if len(marks) > 0 {
		for _, prefix := range []string{"https://", "http://"} {
			if rest, ok := strings.CutPrefix(string(r.URL), prefix+marks[0]); ok && !strings.Contains(command, prefix+marks[0]) {
				if v := values[0] + rest; strings.HasPrefix(v, "${") {
					r.URL = request.Text(marks[0] + rest)
				} else {
					r.URL = request.Text(request.CompleteURL(v))
				}
			}
		}
	}
	replace := strings.NewReplacer(pairs...)
	return r.Map(func(t request.Text) request.Text { return request.Text(replace.Replace(string(t))) }), nil
}
