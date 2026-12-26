package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/charmbracelet/x/term"

	"github.com/arthurdaquinosilva/parley/internal/clean"
	"github.com/arthurdaquinosilva/parley/internal/exchange"
	"github.com/arthurdaquinosilva/parley/internal/explain"
	"github.com/arthurdaquinosilva/parley/internal/httpfile"
	"github.com/arthurdaquinosilva/parley/internal/request"
	"github.com/arthurdaquinosilva/parley/internal/session"
	"github.com/arthurdaquinosilva/parley/internal/show"
	"github.com/arthurdaquinosilva/tuikit/format"
	"github.com/arthurdaquinosilva/tuikit/style"
)

const (
	maxPretty = 1 << 20  // JSON larger than this is drawn as it came
	maxDrawn  = 4 << 20  // of a body on a terminal
	maxJSON   = 10 << 20 // of a body in --json
)

func exitCode(e *exchange.Exchange) int {
	switch {
	case e.Failure != nil || e.Status() == 0:
		return exitNoResponse
	case e.Status() >= 400:
		return exitBad
	}
	return exitOK
}

// send sends a request, shows the response, and returns the exit code.
func (a *app) send(r request.Request, env request.Env) int {
	if a.curl {
		return a.printCurl(r)
	}
	p := &progress{app: a}
	d := &session.Download{Say: a.say, Progress: p.at}
	call := session.Call{Env: env, Password: a.askPassword, Decode: r.Compressed || a.json || a.outTTY}
	if r.Output != "" || r.RemoteName {
		if a.json {
			a.say("--json prints the body itself: leave out -o and -O")
			return exitUsage
		}
		header, err := d.Prepare(&r, env)
		if err != nil {
			a.say("%v", err)
			return exitUsage
		}
		if d.Path != "" {
			call.Decode, call.Header = r.Compressed, header
		}
	}
	var kept []byte
	cut := false
	call.Response = func(e *exchange.Exchange, body io.Reader) error {
		if a.sent {
			a.printSent(r, env, e)
		}
		switch {
		case a.json:
			b, _ := io.ReadAll(io.LimitReader(body, maxJSON+1))
			if cut = len(b) > maxJSON; cut {
				b = b[:maxJSON]
			}
			kept = b
			return nil // the client keeps the error
		case d.Path != "":
			defer p.end()
			return d.Save(e, body, a.session.Mask)
		case !a.outTTY && e.Last().Method == "HEAD" && !a.body:
			a.printHead(e) // such a response is its headers
			return nil
		case !a.outTTY:
			_, err := io.Copy(session.Writer{Writer: a.out}, body)
			return session.OnlyWrites(err)
		}
		if !a.body {
			a.printHead(e)
		}
		return a.printBody(e, body)
	}
	e, err := a.session.Do(a.ctx, r, call)
	var w session.WriteError
	switch {
	case errors.As(err, &w):
		a.say("the output could not be written: %v", w.Err)
		return exitNoResponse
	case err != nil:
		a.say("%v", err)
		return exitUsage
	}
	if a.sent && e.Status() == 0 {
		a.printSent(r, env, e)
	}
	if a.json {
		session.Keep(e, kept, cut)
		if err := a.printJSON(struct {
			*exchange.Exchange
			Summary string `json:"summary"`
		}{a.session.Mask.Exchange(e), a.session.Mask.Text(explain.Judge(e, time.Now()).Summary)}); err != nil {
			return exitNoResponse
		}
		return exitCode(e)
	}
	if d.Complete {
		a.say("%s was complete already", d.Path)
		return exitOK
	}
	if a.errTTY && d.Size > 0 {
		a.say("%s: %s", d.Path, format.Bytes(uint64(d.Size)))
	}
	a.printVerdict(e)
	return exitCode(e)
}

func (a *app) printJSON(v any) error {
	j := json.NewEncoder(a.out)
	j.SetIndent("", "  ")
	j.SetEscapeHTML(false)
	return j.Encode(v)
}

func (a *app) printCurl(r request.Request) int {
	if !a.session.Mask.Shown() {
		var hidden bool
		if r, hidden = a.session.Mask.Request(r); hidden {
			a.say("a secret that is written out in the request is hidden: --show-secrets prints it, and as $NAME it stays a name")
		}
	}
	fmt.Fprintln(a.out, r.Curl())
	return exitOK
}

func (a *app) runSave(r request.Request) int {
	file, name, ok := strings.Cut(a.save, ":")
	if !ok || file == "" {
		a.say("--save expects FILE:NAME, such as api.http:login")
		return exitUsage
	}
	if err := httpfile.Save(file, name, r); err != nil {
		a.say("%v", err)
		return exitUsage
	}
	a.say("saved as %s in %s: parley run %s %s", name, file, file, name)
	return exitOK
}

// printHead prints the status and the headers.
func (a *app) printHead(e *exchange.Exchange) {
	safe := a.session.Mask.Exchange(e)
	show.Exchange(safe)
	for i, h := range safe.Hops[:len(safe.Hops)-1] {
		fmt.Fprintf(a.out, "%s\n", style.S.Muted.Render(fmt.Sprintf("%s → %s", statusOf(&h), safe.Hops[i+1].URL)))
	}
	h := safe.Last()
	fmt.Fprintf(a.out, "%s %s\n", style.S.Muted.Render(h.Protocol), style.FG(show.StatusColor(h.Status)).Bold(true).Render(strings.TrimSpace(fmt.Sprintf("%d %s", h.Status, h.Reason))))
	for _, x := range h.Headers {
		fmt.Fprintf(a.out, "%s %s\n", style.FG(style.C.Cyan).Render(x.Name+":"), style.S.Text.Render(x.Value))
	}
	fmt.Fprintln(a.out)
}

func statusOf(h *exchange.Hop) string {
	if h.Failure != nil {
		return h.Failure.Message
	}
	return strings.TrimSpace(fmt.Sprintf("%d %s", h.Status, h.Reason))
}

// printBody draws a body on the terminal, as it comes.
func (a *app) printBody(e *exchange.Exchange, body io.Reader) error {
	contentType := e.Last().Header("Content-Type")
	in := bufio.NewReaderSize(body, 64<<10)
	_, _ = in.Peek(1) // waits for the first bytes, whatever they are
	head, _ := in.Peek(max(1, in.Buffered()))
	kind := show.KindOf(contentType, head)
	out := session.Writer{Writer: a.out}
	if kind == show.Binary {
		n, _ := io.Copy(io.Discard, in)
		_, err := fmt.Fprintln(out, style.S.Muted.Render(show.Describe(contentType, n, head)))
		return session.OnlyWrites(err)
	}
	streams := strings.HasPrefix(contentType, "text/event-stream") || strings.Contains(contentType, "ndjson")
	var whole []byte
	if !streams && (kind == show.JSON || strings.HasPrefix(strings.TrimSpace(string(head)), "{") || strings.HasPrefix(strings.TrimSpace(string(head)), "[")) {
		whole, _ = io.ReadAll(io.LimitReader(in, maxPretty+1)) // the client keeps the error
		if len(whole) <= maxPretty {
			kind = show.KindOf(contentType, whole)
			for _, l := range show.Lines(kind, contentType, []byte(a.session.Mask.Text(string(whole)))) {
				if _, err := fmt.Fprintln(out, show.Highlight(kind, l)); err != nil {
					return session.OnlyWrites(err)
				}
			}
			return nil
		}
	}
	in = bufio.NewReaderSize(io.MultiReader(strings.NewReader(string(whole)), in), 64<<10)
	for drawn := 0; ; {
		line, long, err := in.ReadLine()
		if err != nil {
			return nil
		}
		text := clean.Limited(a.session.Mask.Text(string(line)), show.MaxLine)
		for long && err == nil {
			_, long, err = in.ReadLine()
		}
		if _, err := fmt.Fprintln(out, show.Highlight(kind, text)); err != nil {
			return session.OnlyWrites(err)
		}
		if drawn += len(line); drawn > maxDrawn && !streams {
			_, err := fmt.Fprintln(out, style.S.Muted.Render("… and more: pipe it, or save it with -o FILE"))
			return session.OnlyWrites(err)
		}
	}
}

// printSent shows what was sent, on stderr.
func (a *app) printSent(r request.Request, env request.Env, e *exchange.Exchange) {
	safe := a.session.Mask.Exchange(e)
	show.Exchange(safe)
	paint := func(s interface{ Render(...string) string }, text string) string {
		if a.errTTY {
			return s.Render(text)
		}
		return text
	}
	for i, h := range safe.Hops {
		fmt.Fprintln(a.err, paint(style.S.Bold, "> "+h.Method+" "+h.URL))
		for _, x := range h.Sent {
			note := ""
			if x.Added {
				note = paint(style.S.Subtle, "  (added by parley)")
			}
			fmt.Fprintln(a.err, "> "+paint(style.FG(style.C.Cyan), x.Name+":")+" "+x.Value+note)
		}
		if i == 0 {
			payload, err := r.Payload(env)
			switch {
			case err != nil || h.SentBody == 0:
			case len(payload) == 0:
				fmt.Fprintf(a.err, ">\n> (a body of %s)\n", format.Bytes(uint64(h.SentBody)))
			default:
				fmt.Fprintln(a.err, ">")
				kind := show.KindOf("", payload)
				for _, l := range show.Lines(kind, "", []byte(a.session.Mask.Body(string(payload[:min(len(payload), maxPretty)])))) {
					fmt.Fprintln(a.err, "> "+l)
				}
			}
		}
		if i < len(safe.Hops)-1 {
			fmt.Fprintln(a.err, "< "+statusOf(&h))
		}
	}
	fmt.Fprintln(a.err)
}

// printVerdict says on stderr what the exchange means: everything on a
// terminal, and in a pipe only what went wrong.
func (a *app) printVerdict(e *exchange.Exchange) {
	v := explain.Judge(e, time.Now())
	text := func(s string) string { return clean.Text(a.session.Mask.Text(s)) }
	if !a.outTTY || !a.errTTY {
		if e.Failure != nil {
			a.say("%s", v.Summary)
		}
		for _, f := range v.Findings {
			if f.Level == explain.Bad || f.Topic == explain.TopicTLS {
				a.say("%s. %s", f.Title, f.Detail)
			}
		}
		return
	}
	fmt.Fprintln(a.err)
	s := style.S.Muted
	if v.Level == explain.Bad {
		s = style.FG(style.C.Red)
	}
	fmt.Fprintln(a.err, s.Render(text(v.Summary)))
	for _, f := range v.Findings {
		mark, detail := style.S.Subtle.Render("·"), ""
		if f.Level == explain.Bad || f.Topic == explain.TopicTLS {
			mark, detail = style.FG(style.C.Orange).Render("◆"), " "+text(f.Detail)
		}
		fmt.Fprintf(a.err, "%s %s%s\n", mark, style.S.Text.Render(text(f.Title)+"."), style.S.Muted.Render(detail))
	}
}

// progress draws how far a download is, on a terminal.
type progress struct {
	*app
	last  time.Time
	drawn bool
}

func (p *progress) at(n, total int64) {
	if !p.errTTY || time.Since(p.last) < 200*time.Millisecond {
		return
	}
	p.last, p.drawn = time.Now(), true
	of := ""
	if total > 0 {
		of = fmt.Sprintf(" of %s, %d%%", format.Bytes(uint64(total)), 100*n/total)
	}
	fmt.Fprintf(p.err, "\r\x1b[K%s%s", format.Bytes(uint64(n)), of)
}

func (p *progress) end() {
	if p.drawn {
		fmt.Fprint(p.err, "\r\x1b[K")
	}
}

func (a *app) askPassword(user string) (string, error) {
	return a.readPassword("Password for " + clean.Text(user) + ": ")
}

// askTerminal reads a line from the terminal without showing it, also when
// standard input is a file.
func (a *app) askTerminal(prompt string) (string, error) {
	tty, err := os.OpenFile("/dev/tty", os.O_RDWR, 0)
	if err != nil {
		return "", errors.New("there is no terminal to ask for a password on: write it as user:$PASSWORD")
	}
	defer tty.Close()
	fmt.Fprint(tty, prompt)
	b, err := term.ReadPassword(tty.Fd())
	fmt.Fprintln(tty)
	return string(b), err
}
