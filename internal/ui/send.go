package ui

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/arthurdaquinosilva/parley/internal/exchange"
	"github.com/arthurdaquinosilva/parley/internal/expect"
	"github.com/arthurdaquinosilva/parley/internal/httpfile"
	"github.com/arthurdaquinosilva/parley/internal/request"
	"github.com/arthurdaquinosilva/parley/internal/secret"
	"github.com/arthurdaquinosilva/parley/internal/session"
	"github.com/arthurdaquinosilva/tuikit/format"
)

// sending is something under way: a request, a file's tests, or plumb. Its
// messages are told from those of earlier ones by the pointer.
type sending struct {
	ctx     context.Context
	cancel  context.CancelFunc
	ch      chan event
	started time.Time
	what    string // "GET a.dev/x"
	stage   string // "connecting"
}

// event is news from what is under way; one of its fields is set.
type event struct {
	stage string
	ask   *ask
	take  func(*Model) // changes the model
	done  func(*Model) tea.Cmd
}

// ask is a question of the sending goroutine, which waits for the reply.
type ask struct {
	msg    string
	secret bool // text to type, rather than yes or no
	reply  chan reply
}

type reply struct {
	text string
	ok   bool
}

type eventMsg struct {
	from  *sending
	event event
}

func (s *sending) next() tea.Cmd {
	return func() tea.Msg {
		select {
		case e := <-s.ch:
			return eventMsg{s, e}
		case <-s.ctx.Done():
			// What was under way still ends, and says how.
			return eventMsg{s, <-s.ch}
		}
	}
}

func tick(s *sending) tea.Cmd {
	return tea.Tick(100*time.Millisecond, func(time.Time) tea.Msg { return tickMsg{s} })
}

// tell sends news, unless nobody listens any more.
func (s *sending) tell(e event) {
	select {
	case s.ch <- e:
	default: // news that is soon old may be dropped
	}
}

func (s *sending) wait(a *ask) reply {
	select {
	case s.ch <- event{ask: a}:
	case <-s.ctx.Done():
		return reply{}
	}
	select {
	case r := <-a.reply:
		return r
	case <-s.ctx.Done():
		return reply{}
	}
}

func (s *sending) confirm(msg string) bool {
	return s.wait(&ask{msg: msg, reply: make(chan reply, 1)}).ok
}

func (s *sending) password(user string) (string, error) {
	r := s.wait(&ask{msg: "password for " + user, secret: true, reply: make(chan reply, 1)})
	if !r.ok {
		return "", errors.New("no password was given, so nothing was sent")
	}
	return r.text, nil
}

// start runs a job beside the UI. What it returns is applied at the end.
func (m *Model) start(what string, job func(s *sending) func(*Model) tea.Cmd) tea.Cmd {
	if m.sending != nil {
		m.say("still busy: esc stops it", true)
		return nil
	}
	s := &sending{ch: make(chan event, 64), started: m.opts.Now(), what: what}
	s.ctx, s.cancel = context.WithCancel(m.ctx)
	m.sending = s
	root := m.ctx
	return tea.Batch(func() tea.Msg {
		done := event{done: job(s)}
		select {
		case s.ch <- done:
		case <-root.Done(): // parley is closing
		}
		return nil
	}, s.next(), tick(s))
}

func (m *Model) takeEvent(e event) tea.Cmd {
	s := m.sending
	switch {
	case e.done != nil:
		s.cancel()
		m.sending = nil
		return e.done(m)
	case e.take != nil:
		e.take(m)
	case e.ask != nil:
		a := e.ask
		answer := func(r reply) tea.Cmd { a.reply <- r; return nil }
		if a.secret {
			m.input = &input{label: a.msg, secret: true, done: func(_ *Model, text string) tea.Cmd { return answer(reply{text, true}) },
				gone: func(*Model) tea.Cmd { return answer(reply{}) }}
		} else {
			m.question = &question{a.msg, func(*Model) tea.Cmd { return answer(reply{ok: true}) }, func(*Model) tea.Cmd { return answer(reply{}) }}
		}
	default:
		s.stage = e.stage
	}
	return s.next()
}

// cancel stops what is under way. Its end still arrives as an event.
func (m *Model) cancel() {
	if m.sending != nil {
		m.sending.cancel()
		m.sending.stage = "stopping"
	}
}

// sendTyped sends what is in the editor.
func (m *Model) sendTyped() tea.Cmd {
	text := strings.TrimSpace(m.editor.Text())
	if text == "" {
		m.say("write a request first, such as GET api.example.com/users", true)
		return nil
	}
	if strings.Contains(text, secret.Hidden) {
		m.say(secret.Hidden+" stands for a secret that was not kept: write it again, best as $NAME", true)
		return nil
	}
	r, err := request.Parse(text)
	if err != nil {
		m.say(err.Error(), true)
		return nil
	}
	m.editing = false
	sess, now := m.opts.Session, m.opts.Now
	return m.start(m.describe(r), func(s *sending) func(*Model) tea.Cmd {
		resp, note, err := fetch(s, sess, now, r, sess.Env(), func(p *response) { s.tell(event{take: func(m *Model) { m.resp = p }}) })
		return func(m *Model) tea.Cmd {
			if err != nil {
				m.say(err.Error(), true)
				return nil
			}
			if note != "" {
				m.say(note, false)
			}
			if m.resp == nil || !m.resp.partial {
				m.looks[tabRequest].off, m.looks[tabRequest].x = 0, 0
			}
			m.resp, m.latest, m.whyOff = resp, resp, 0
			return m.readHistory()
		}
	})
}

// fetch sends a request and makes a response to draw. more sees it grow.
func fetch(s *sending, sess *session.Session, now func() time.Time, r request.Request, env request.Env, more func(*response)) (*response, string, error) {
	call := session.Call{Env: env, Decode: true, Password: s.password, Progress: func(what string) { s.tell(event{stage: what}) }}
	if r.Output != "" || r.RemoteName {
		var notes []string
		d := &session.Download{Say: func(f string, a ...any) { notes = append(notes, fmt.Sprintf(f, a...)) }}
		last := time.Time{}
		d.Progress = func(n, _ int64) {
			if time.Since(last) > 100*time.Millisecond {
				last = time.Now()
				s.tell(event{stage: format.Bytes(uint64(n)) + " saved"})
			}
		}
		var err error
		if call.Header, err = d.Prepare(&r, env); err != nil {
			return nil, "", err
		}
		if d.Path != "" {
			call.Decode = r.Compressed
			call.Response = func(e *exchange.Exchange, body io.Reader) error { return d.Save(e, body, sess.Mask) }
			e, err := sess.Do(s.ctx, r, call)
			if err != nil {
				return nil, "", err
			}
			switch {
			case d.Complete:
				notes = append(notes, d.Path+" was complete already")
			case d.Size > 0:
				notes = append(notes, "saved "+format.Bytes(uint64(d.Size))+" as "+d.Path)
			}
			resp := build(sess.Mask, e, nil, false, now())
			resp.savedAs = d.Path
			return resp, strings.Join(notes, "; "), nil
		}
	}
	last := time.Now()
	e, body, cut, err := sess.Fetch(s.ctx, r, call, func(e *exchange.Exchange, sofar []byte) {
		if time.Since(last) < 150*time.Millisecond || len(sofar) > 1<<20 {
			return
		}
		last = time.Now()
		copied := *e
		copied.Hops = append([]exchange.Hop(nil), e.Hops...)
		p := build(sess.Mask, &copied, append([]byte(nil), sofar...), false, now())
		p.partial = true
		more(p)
	})
	if err != nil {
		return nil, "", err
	}
	return build(sess.Mask, e, body, cut, now()), "", nil
}

// runner is the runner of a file, which remembers its responses until the
// file or the environment changes.
func (m *Model) runner(f *httpfile.File) (*httpfile.Runner, error) {
	if r := m.runners[f.Path]; r != nil {
		return r, nil
	}
	r, warnings, err := m.opts.Open(f, m.env)
	if err != nil {
		return nil, err
	}
	if w := append(warnings, f.Warnings...); len(w) > 0 {
		m.say(w[0], true)
	}
	m.runners[f.Path] = r
	return r, nil
}

func confirmWith(s *sending, run *httpfile.Runner) {
	run.Confirm = func(_ *httpfile.Request, method, url string) error {
		if s.confirm(run.Env.Name + " is production. Send " + method + " " + url + "?") {
			return nil
		}
		return errors.New("not sent")
	}
	run.Before = func(q, by *httpfile.Request) {
		s.tell(event{stage: "first " + q.Label() + ", whose response " + by.Label() + " needs"})
	}
}

// runSaved sends one request of a file.
func (m *Model) runSaved(f *httpfile.File, q *httpfile.Request) tea.Cmd {
	run, err := m.runner(f)
	if err != nil {
		m.say(err.Error(), true)
		return nil
	}
	sess, now := m.opts.Session, m.opts.Now
	return m.start(safe(sess.Mask, q.Label(), 60), func(s *sending) func(*Model) tea.Cmd {
		confirmWith(s, run)
		res, err := run.Run(s.ctx, q)
		var resp *response
		if err == nil {
			resp = build(sess.Mask, res.Exchange, res.Body, false, now())
		}
		return func(m *Model) tea.Cmd {
			if err != nil {
				m.say(err.Error(), true)
				return m.readHistory()
			}
			delete(m.cases, q)
			m.looks[tabSaved] = look{part: m.looks[tabSaved].part}
			m.responses[q], m.latest, m.whyOff = resp, resp, 0
			return m.readHistory()
		}
	})
}

// testFile sends all requests of a file and checks what they expect.
func (m *Model) testFile(f *httpfile.File) tea.Cmd {
	delete(m.runners, f.Path) // a test starts from nothing
	run, err := m.runner(f)
	if err != nil {
		m.say(err.Error(), true)
		return nil
	}
	for _, q := range f.Requests {
		delete(m.cases, q)
	}
	sess, now := m.opts.Session, m.opts.Now
	return m.start("the tests of "+f.Path, func(s *sending) func(*Model) tea.Cmd {
		confirmWith(s, run)
		type result struct {
			q    *httpfile.Request
			c    expect.Case
			resp *response
		}
		var all []result
		passed := 0
		for _, q := range f.Requests {
			if s.ctx.Err() != nil {
				break
			}
			s.tell(event{stage: safe(sess.Mask, q.Label(), 60)})
			c, res, _ := sess.Check(s.ctx, run, q)
			r := result{q, c, nil}
			if res != nil {
				r.resp = build(sess.Mask, res.Exchange, res.Body, false, now())
			}
			if c.OK() {
				passed++
			}
			all = append(all, r)
			s.tell(event{take: func(m *Model) { m.cases[q], m.responses[q] = c, r.resp }})
		}
		return func(m *Model) tea.Cmd {
			for _, r := range all { // news may have been dropped
				m.cases[r.q] = r.c
				if r.resp != nil {
					m.responses[r.q], m.latest = r.resp, r.resp
				}
			}
			m.say(fmt.Sprintf("%d of %d passed", passed, len(f.Requests)), passed < len(f.Requests))
			return m.readHistory()
		}
	})
}

// askPlumb asks about the way to the server of the latest response.
func (m *Model) askPlumb() tea.Cmd {
	r := m.latest
	if r == nil || r.e.Last() == nil {
		m.say("send a request first", true)
		return nil
	}
	sess, url := m.opts.Session, r.e.Last().URL
	return m.start("plumb", func(s *sending) func(*Model) tea.Cmd {
		s.tell(event{stage: "measuring the way there"})
		report, err := sess.Why(s.ctx, url)
		return func(m *Model) tea.Cmd {
			if m.latest != r {
				return nil
			}
			with := *r
			with.report, with.reportErr = report, ""
			if err != nil {
				with.reportErr = safe(sess.Mask, err.Error(), 500)
			}
			m.replace(r, &with)
			return nil
		}
	})
}

// replace puts a response in the place of another, wherever it shows.
func (m *Model) replace(old, with *response) {
	for _, p := range []**response{&m.resp, &m.latest, &m.histResp} {
		if *p == old {
			*p = with
		}
	}
	for q, r := range m.responses {
		if r == old {
			m.responses[q] = with
		}
	}
}
