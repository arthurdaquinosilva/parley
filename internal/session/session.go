// Package session is what the command line and the UI share: it finds
// variables, sends requests, keeps the start of their responses in the
// history, and opens .http files, all with one mask for the secrets.
package session

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"unicode/utf8"

	"github.com/arthurdaquinosilva/parley/internal/client"
	"github.com/arthurdaquinosilva/parley/internal/exchange"
	"github.com/arthurdaquinosilva/parley/internal/history"
	"github.com/arthurdaquinosilva/parley/internal/httpfile"
	"github.com/arthurdaquinosilva/parley/internal/plumb"
	"github.com/arthurdaquinosilva/parley/internal/request"
	"github.com/arthurdaquinosilva/parley/internal/secret"
)

// Sender sends a request: client.Send, or the demo's.
type Sender func(ctx context.Context, r *request.Request, o client.Options) (*exchange.Exchange, error)

// Session is a run of parley.
type Session struct {
	Vars    *secret.Vars
	Mask    *secret.Mask
	History history.Store
	Client  client.Options // what every request has in common
	Send    Sender
	// Layers asks plumb about the way to an address: plumb.Why, or the
	// demo's.
	Layers func(ctx context.Context, url string) (*plumb.Report, error)
	// Problem hears of what went wrong beside the request, such as a
	// history that cannot be written.
	Problem func(error)
}

// MaxBody is how much of a response is kept in memory.
const MaxBody = 16 << 20

// New is a session on this machine, in the folder dir. The warnings are for
// the user.
func New(version, dir string, h history.Store) (*Session, []string, error) {
	mask := &secret.Mask{}
	s := &Session{Mask: mask, History: h, Send: client.Send, Layers: plumb.Why, Problem: func(error) {},
		Vars:   &secret.Vars{Environ: os.LookupEnv, Keychain: secret.System, Mask: mask},
		Client: client.Options{Environ: os.Getenv, UserAgent: "parley/" + version}}
	if home, err := os.UserHomeDir(); err == nil {
		s.Client.Netrc = filepath.Join(home, ".netrc")
	}
	warnings, err := s.dotenv(s.Vars, dir)
	return s, warnings, err
}

func (s *Session) dotenv(v *secret.Vars, dir string) ([]string, error) {
	path := secret.FindDotenv(dir)
	if path == "" {
		return nil, nil
	}
	vars, warning, err := secret.LoadDotenv(path)
	if err != nil {
		return nil, err
	}
	v.Dotenv = vars
	if warning != "" {
		return []string{warning}, nil
	}
	return nil, nil
}

// Env is where a request that was typed finds variables and files.
func (s *Session) Env() request.Env {
	return request.Env{Lookup: s.Vars.Lookup, Open: client.OpenFile}
}

// Call is what is particular to one request.
type Call struct {
	Env      request.Env
	Decode   bool
	Header   []exchange.Header
	Password func(user string) (string, error)
	Response func(e *exchange.Exchange, body io.Reader) error
	Progress func(what string)
}

// Do sends a request, and puts it in the history.
func (s *Session) Do(ctx context.Context, r request.Request, c Call) (*exchange.Exchange, error) {
	s.Mask.AddRequest(r)
	o := s.Client
	o.Env, o.Decode, o.Header, o.Password, o.Progress, o.Secret = c.Env, c.Decode, c.Header, c.Password, c.Progress, s.Mask.Add
	start := &head{max: history.MaxBody + 1}
	o.Response = func(e *exchange.Exchange, body io.Reader) error {
		s.Mask.AddExchange(e)
		body = io.TeeReader(body, start)
		if c.Response != nil {
			return c.Response(e, body)
		}
		_, err := io.Copy(io.Discard, body)
		return err
	}
	e, err := s.Send(ctx, &r, o)
	if e != nil && len(e.Hops) > 0 {
		s.Mask.AddExchange(e)
		kept := *e
		Keep(&kept, start.b, len(start.b) > history.MaxBody || e.Body.Size > int64(len(start.b)))
		if err := s.History.Add(history.New(r, &kept, s.Mask)); err != nil {
			s.Problem(errors.New("the history was not written: " + err.Error()))
		}
	}
	return e, s.Vars.Explain(err)
}

// head keeps the start of what is written to it.
type head struct {
	b   []byte
	max int
}

func (h *head) Write(p []byte) (int, error) {
	if room := h.max - len(h.b); room > 0 {
		h.b = append(h.b, p[:min(room, len(p))]...)
	}
	return len(p), nil
}

// Keep puts a body into the exchange, as text if it is.
func Keep(e *exchange.Exchange, b []byte, cut bool) {
	e.Body.Cut = cut
	if cut { // perhaps in the middle of a character
		for i := 1; i < utf8.UTFMax && i <= len(b); i++ {
			if c := b[len(b)-i]; utf8.RuneStart(c) {
				if !utf8.FullRune(b[len(b)-i:]) {
					b = b[:len(b)-i]
				}
				break
			}
		}
	}
	if utf8.Valid(b) && bytes.IndexByte(b, 0) < 0 {
		e.Body.Text = string(b)
	} else {
		e.Body.Base64 = b
	}
}

// Fetch is Do for a response that is kept in memory, up to MaxBody; what
// is beyond that is not downloaded, and cut is true. more, unless nil,
// sees the body grow.
func (s *Session) Fetch(ctx context.Context, r request.Request, c Call, more func(e *exchange.Exchange, sofar []byte)) (e *exchange.Exchange, body []byte, cut bool, err error) {
	c.Decode = true
	c.Response = func(e *exchange.Exchange, in io.Reader) error {
		buf := make([]byte, 32<<10)
		for {
			if more != nil {
				more(e, body[:len(body):len(body)])
			}
			n, err := in.Read(buf)
			body = append(body, buf[:n]...)
			if len(body) > MaxBody {
				body, cut = body[:MaxBody], true
				return nil
			}
			if err != nil { // the client records what it was
				return nil
			}
		}
	}
	e, err = s.Do(ctx, r, c)
	return e, body, cut, err
}

// Why asks plumb about the way to the address of a request. plumb is told
// the path too, unless there is a secret in it: other users of the machine
// can see what a program is told.
func (s *Session) Why(ctx context.Context, address string) (*plumb.Report, error) {
	target, err := plumb.Target(address)
	if err != nil {
		return nil, err
	}
	mask := s.Mask.Closed()
	if mask.URL(target) != target {
		u, err := url.Parse(target)
		if err != nil {
			return nil, err
		}
		if target = u.Scheme + "://" + u.Host + "/"; mask.URL(target) != target {
			return nil, errors.New("there is a secret in the server's name, so plumb was not asked")
		}
	}
	return s.Layers(ctx, target)
}

// Open makes a runner for a .http file, in an environment ("": none).
func (s *Session) Open(f *httpfile.File, env string) (*httpfile.Runner, []string, error) {
	dir := filepath.Dir(f.Path)
	envs, warning, err := httpfile.LoadEnvironments(dir)
	if err != nil {
		return nil, nil, err
	}
	var warnings []string
	if warning != "" {
		warnings = append(warnings, warning)
	}
	chosen, err := httpfile.Pick(envs, env)
	if err != nil {
		return nil, warnings, err
	}
	vars := *s.Vars
	more, err := s.dotenv(&vars, dir)
	if err != nil {
		return nil, warnings, err
	}
	return s.Runner(f, chosen, envs, &vars), append(warnings, more...), nil
}

// Runner is Open with everything found already.
func (s *Session) Runner(f *httpfile.File, env *httpfile.Environment, envs []*httpfile.Environment, vars *secret.Vars) *httpfile.Runner {
	r := &httpfile.Runner{File: f, Env: env, Envs: envs, Vars: vars, Mask: s.Mask, Open: client.OpenFile}
	r.Send = func(ctx context.Context, q request.Request, env request.Env) (*exchange.Exchange, []byte, error) {
		e, body, _, err := s.Fetch(ctx, q, Call{Env: env}, nil)
		return e, body, err
	}
	return r
}
