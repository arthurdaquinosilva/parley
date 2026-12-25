// Package plumb asks plumb, the sibling tool, about the layers below HTTP.
// Its JSON is the boundary: nothing of it is copied here.
package plumb

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os/exec"
	"strings"
	"time"

	"github.com/arthurdaquinosilva/parley/internal/clean"
)

// ErrMissing is plumb not being installed.
var ErrMissing = errors.New("plumb is not installed: brew install arthurdaquinosilva/tap/plumb, " +
	"or see https://github.com/arthurdaquinosilva/plumb")

// Note goes with everything plumb says.
const Note = "plumb made measurements of its own, just now: they are about the way to the server, not about the request that was sent."

// Status is how plumb judges a layer.
type Status int

// The numbers in plumb's JSON.
const (
	Pending Status = iota
	NotAsked
	NotReached
	Fine
	Unknown
	Warn
	Broken
)

// Report is what plumb says.
type Report struct {
	Status   Status
	Summary  string
	Layers   []Layer
	Findings []Finding
}

// Layer is one of the steps to the server, from the bottom up.
type Layer struct {
	Name     string `json:"-"`
	Status   Status
	Headline string
	Note     string
	Why      string
}

// Finding is something plumb found worth saying.
type Finding struct {
	Status Status
	Title  string
	Detail string
}

var names = []string{"Local", "DNS", "Path", "TCP", "TLS", "HTTP"}

// Timeout is long enough for plumb's own limits.
const Timeout = 90 * time.Second

// Target is what plumb is told: the scheme, host, port and path. Never the
// login or the query, which may be secret and which other users of this
// machine could read in the list of processes.
func Target(raw string) (string, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.Scheme != "http" && u.Scheme != "https" {
		return "", errors.New("plumb needs an http or https address")
	}
	path, _, _ := strings.Cut(u.EscapedPath(), ";") // parameters may be sessions
	if path == "" {
		path = "/"
	}
	return u.Scheme + "://" + u.Host + path, nil
}

// Why runs plumb why on the address of a request.
func Why(ctx context.Context, rawURL string) (*Report, error) {
	target, err := Target(rawURL)
	if err != nil {
		return nil, err
	}
	bin, err := exec.LookPath("plumb")
	if err != nil {
		return nil, ErrMissing
	}
	ctx, cancel := context.WithTimeout(ctx, Timeout)
	defer cancel()
	var out, errs bytes.Buffer
	cmd := exec.CommandContext(ctx, bin, "why", "--json", target)
	cmd.Stdout, cmd.Stderr = &out, &errs
	cmd.WaitDelay = time.Second
	err = cmd.Run()
	if ctx.Err() != nil {
		return nil, fmt.Errorf("plumb was stopped: %w", ctx.Err())
	}
	// It exits 1 or 2 when something is broken or unclear, and still answers.
	if out.Len() == 0 {
		if msg := clean.Limited(strings.TrimSpace(errs.String()), 300); msg != "" {
			return nil, errors.New(msg)
		}
		return nil, fmt.Errorf("plumb did not answer: %v", err)
	}
	return Parse(out.Bytes())
}

// Parse reads plumb's JSON.
func Parse(b []byte) (*Report, error) {
	var answer struct{ Verdict *Report }
	if err := json.Unmarshal(b, &answer); err != nil || answer.Verdict == nil || len(answer.Verdict.Layers) == 0 {
		return nil, errors.New("this version of plumb says something parley does not understand: update both")
	}
	r := answer.Verdict
	r.Summary = clean.Limited(r.Summary, 1000)
	r.Layers = r.Layers[:min(len(r.Layers), len(names))]
	for i := range r.Layers {
		l := &r.Layers[i]
		l.Name = names[i]
		l.Headline, l.Note, l.Why = clean.Limited(l.Headline, 200), clean.Limited(l.Note, 200), clean.Limited(l.Why, 1000)
	}
	for i := range r.Findings {
		f := &r.Findings[i]
		f.Title, f.Detail = clean.Limited(f.Title, 500), clean.Limited(f.Detail, 2000)
	}
	return r, nil
}
