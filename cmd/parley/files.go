package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/charmbracelet/lipgloss"

	"github.com/arthurdaquinosilva/parley/internal/clean"
	"github.com/arthurdaquinosilva/parley/internal/client"
	"github.com/arthurdaquinosilva/parley/internal/demo"
	"github.com/arthurdaquinosilva/parley/internal/expect"
	"github.com/arthurdaquinosilva/parley/internal/httpfile"
	"github.com/arthurdaquinosilva/parley/internal/plumb"
	"github.com/arthurdaquinosilva/parley/internal/show"
	"github.com/arthurdaquinosilva/tuikit/style"
)

func layerMark(s plumb.Status) (string, lipgloss.Color) {
	switch s {
	case plumb.Fine:
		return "●", style.C.Green
	case plumb.Warn, plumb.Unknown:
		return "◆", style.C.Yellow
	case plumb.Broken:
		return "✗", style.C.Red
	}
	return "–", style.C.Subtle
}

// openFile makes the runner for a .http file.
func (a *app) openFile(name string) (*httpfile.Runner, error) {
	env := a.env
	if env == "" {
		env = a.file.Env
	}
	var run *httpfile.Runner
	var warnings []string
	if a.demo {
		f, err := httpfile.Parse(name, demo.File)
		if err != nil {
			return nil, err
		}
		if env == "" {
			env = "dev"
		}
		chosen, err := httpfile.Pick(demo.Environments(), env)
		if err != nil {
			return nil, err
		}
		run = a.session.Runner(f, chosen, demo.Environments(), a.session.Vars)
	} else {
		f, err := httpfile.Load(name)
		if err != nil {
			return nil, err
		}
		if run, warnings, err = a.session.Open(f, env); err != nil {
			return nil, err
		}
	}
	for _, w := range append(warnings, run.File.Warnings...) {
		a.say("%s", w)
	}
	if len(run.File.Requests) == 0 {
		return nil, fmt.Errorf("%s: %w", name, httpfile.ErrNoRequests)
	}
	run.Confirm = func(_ *httpfile.Request, method, url string) error { return a.confirm(run.Env.Name, method, url) }
	return run, nil
}

// confirm asks before a request that writes to production.
func (a *app) confirm(env, method, url string) error {
	if a.yes {
		return nil
	}
	if !a.inTTY || !a.errTTY {
		return fmt.Errorf("%w: %s %s. --yes sends it all the same", httpfile.ErrProduction, method, url)
	}
	fmt.Fprintf(a.err, "%s is production. Send %s %s? [y/N] ", clean.Text(env), method, clean.Text(url))
	answer, _ := bufio.NewReader(a.in).ReadString('\n')
	if answer = strings.ToLower(strings.TrimSpace(answer)); answer == "y" || answer == "yes" {
		return nil
	}
	return errors.New("not sent")
}

// runFile sends one request of a file.
func (a *app) runFile() int {
	if len(a.args) == 0 || len(a.args) > 2 {
		a.say("parley run needs a FILE, and the NAME of a request in it")
		return exitUsage
	}
	run, err := a.openFile(a.args[0])
	if err != nil {
		a.say("%v", err)
		return exitUsage
	}
	q := run.File.Requests[0]
	if len(a.args) == 2 {
		if q, err = run.File.Find(a.args[1]); err != nil {
			a.say("%v", err)
			return exitUsage
		}
	} else if n := len(run.File.Requests); n > 1 {
		a.say("%s has %d requests: which one?", a.args[0], n)
		for i, r := range run.File.Requests {
			fmt.Fprintf(a.err, "  %2d  %s\n", i+1, clean.Limited(a.session.Mask.Text(r.Label()), 100))
		}
		return exitUsage
	}
	run.Before = func(r, by *httpfile.Request) {
		a.say("%s needs the response of %s: sending that first", by.Label(), r.Label())
	}
	r, env, err := run.Prepare(a.ctx, q)
	if err != nil {
		a.say("%v", err)
		var needs *httpfile.NeedsError
		if errors.As(err, &needs) {
			return exitNoResponse
		}
		return exitUsage
	}
	return a.send(r, env)
}

// runTest sends the requests of files, and checks what they expect.
func (a *app) runTest() int {
	if len(a.args) == 0 {
		a.say("parley test needs one or more FILEs")
		return exitUsage
	}
	// A mistake in any file is found before anything is sent.
	var runs []*httpfile.Runner
	for _, name := range a.args {
		run, err := a.openFile(name)
		if err != nil {
			a.say("%v", err)
			return exitUsage
		}
		runs = append(runs, run)
	}
	var suites []expect.Suite
	passed, failed, unanswered, unsent, wrong := 0, 0, 0, 0, false
	started := time.Now()
	for _, run := range runs {
		suite := expect.Suite{File: run.File.Path}
		fmt.Fprintln(a.out, style.S.Bold.Render(clean.Text(run.File.Path)))
		for _, q := range run.File.Requests {
			if a.ctx.Err() != nil {
				break
			}
			c, mistake := a.check(a.ctx, run, q)
			wrong = wrong || mistake
			switch {
			case c.OK():
				passed++
			case c.Skipped != "", mistake:
				unsent++
			case c.Error != "":
				unanswered++
			default:
				failed++
			}
			suite.Cases = append(suite.Cases, c)
		}
		suites = append(suites, suite)
	}
	total := passed + failed + unanswered + unsent
	line := fmt.Sprintf("%d of %d passed", passed, total)
	for _, n := range []struct {
		n    int
		what string
	}{{failed, "failed"}, {unanswered, "without a response"}, {unsent, "not sent"}} {
		if n.n > 0 {
			line += fmt.Sprintf(", %d %s", n.n, n.what)
		}
	}
	c := style.C.Green
	if passed < total {
		c = style.C.Red
	}
	took := ""
	if a.demoServer == nil || a.demoServer.Wait {
		took = style.S.Muted.Render(", in " + show.Duration(time.Since(started)))
	}
	fmt.Fprintf(a.out, "\n%s%s\n", style.FG(c).Render(line), took)
	if a.junit != "" {
		var b strings.Builder
		err := expect.JUnit(&b, suites)
		if err == nil {
			err = writeReport(a.junit, b.String())
		}
		if err != nil {
			a.say("%v", err)
			return exitUsage
		}
	}
	switch {
	case wrong:
		return exitUsage
	case failed > 0:
		return exitBad
	case unanswered > 0 || unsent > 0 || a.ctx.Err() != nil:
		return exitNoResponse
	}
	return exitOK
}

// check sends one request of a test, unless another needed it already, and
// prints how it went. mistake is whether the file is at fault.
func (a *app) check(ctx context.Context, run *httpfile.Runner, q *httpfile.Request) (c expect.Case, mistake bool) {
	safe := func(s string) string { return clean.Text(a.session.Mask.Closed().Text(s)) }
	c = expect.Case{Name: q.Label(), Line: q.Line}
	res := run.Result(q.Name)
	var err error
	if q.Name == "" || res == nil {
		res, err = run.Run(ctx, q)
	}
	c.Name = safe(c.Name)
	mark, color, status, took := "✓", style.C.Green, "", ""
	var needs *httpfile.NeedsError
	switch {
	case errors.As(err, &needs):
		c.Skipped = safe("not sent: " + needs.Error())
		mark, color, status = "–", style.C.Yellow, c.Skipped
	case err != nil:
		mistake = true
		c.Error = safe(err.Error())
		mark, color, status = "✗", style.C.Red, c.Error
	default:
		e := res.Exchange
		c.Took = e.Total
		took = show.Duration(e.Total)
		if e.Failure != nil {
			c.Error = safe("no response: " + e.Failure.Message)
			mark, color, status = "✗", style.C.Red, c.Error
			break
		}
		status = safe(statusOf(e.Last()))
		expected := q.Expect
		if len(expected) == 0 {
			usual, _ := expect.Parse("status < 400")
			usual.Line = q.Line
			expected = []expect.Expectation{usual}
		}
		c.Checks = len(expected)
		for _, x := range expected {
			if got := x.Check(e, res.Body); got != "" {
				c.Failures = append(c.Failures, safe(fmt.Sprintf("line %d: %s: %s", x.Line, x.Text, got)))
				mark, color = "✗", style.C.Red
			}
		}
	}
	fmt.Fprintf(a.out, "  %s %-24s %s %s\n", style.FG(color).Render(mark), clean.Limited(c.Name, 60), status, style.S.Muted.Render(took))
	for _, f := range c.Failures {
		fmt.Fprintf(a.out, "      %s\n", style.FG(style.C.Red).Render(f))
	}
	return c, mistake
}

func writeReport(name, text string) error {
	if name == "-" {
		return errors.New("--junit needs a file")
	}
	return client.WriteFile(name, []byte(text))
}
