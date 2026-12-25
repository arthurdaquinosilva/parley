package main

import (
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/arthurdaquinosilva/parley/internal/clean"
	"github.com/arthurdaquinosilva/parley/internal/exchange"
	"github.com/arthurdaquinosilva/parley/internal/explain"
	"github.com/arthurdaquinosilva/parley/internal/plumb"
	"github.com/arthurdaquinosilva/parley/internal/request"
	"github.com/arthurdaquinosilva/parley/internal/session"
	"github.com/arthurdaquinosilva/parley/internal/show"
	"github.com/arthurdaquinosilva/tuikit/style"
)

// runWhy sends a request, explains what came back, and asks plumb about
// the way there.
func (a *app) runWhy(r request.Request) int {
	if r.Output != "" || r.RemoteName {
		a.say("why shows the diagnosis, not the response: leave out -o and -O")
		return exitUsage
	}
	e, err := a.session.Do(a.ctx, r, session.Call{Env: a.session.Env(), Password: a.askPassword})
	if err != nil {
		a.say("%v", err)
		return exitUsage
	}
	v := explain.Judge(e, time.Now())
	var report *plumb.Report
	if e.Failure == nil || e.Failure.Kind != exchange.Canceled {
		if a.errTTY {
			fmt.Fprint(a.err, "asking plumb about the way there…")
		}
		report, err = a.session.Why(a.ctx, e.Last().URL)
		if a.errTTY {
			fmt.Fprint(a.err, "\r\x1b[K")
		}
	}
	mask := a.session.Mask
	if a.json {
		out := struct {
			Summary  string             `json:"summary"`
			Findings []explain.Finding  `json:"findings"`
			Exchange *exchange.Exchange `json:"exchange"`
			Layers   *plumb.Report      `json:"plumb,omitempty"`
			Problem  string             `json:"plumb_problem,omitempty"`
		}{mask.Text(v.Summary), []explain.Finding{}, mask.Exchange(e), report, ""}
		for _, f := range v.Findings {
			f.Title, f.Detail = mask.Text(f.Title), mask.Text(f.Detail)
			out.Findings = append(out.Findings, f)
		}
		if err != nil {
			out.Problem = mask.Text(err.Error())
		}
		if a.printJSON(out) != nil {
			return exitNoResponse
		}
		return exitCode(e)
	}
	a.printWhy(a.out, e, v, report, err)
	return exitCode(e)
}

func (a *app) printWhy(w io.Writer, e *exchange.Exchange, v explain.Verdict, report *plumb.Report, problem error) {
	text := func(s string) string { return clean.Text(a.session.Mask.Text(s)) }
	fmt.Fprintf(w, "%s\n\n", style.S.Bold.Render(text(v.Summary)))
	longest := time.Duration(1)
	for _, p := range v.Phases {
		longest = max(longest, p.Took)
	}
	for _, p := range v.Phases {
		if !p.Known {
			fmt.Fprintf(w, "  %s\n", style.S.Subtle.Render(fmt.Sprintf("%-9s %8s", p.Name, "–")))
			continue
		}
		bar := strings.Repeat("█", max(1, int(24*p.Took/longest)))
		fmt.Fprintf(w, "  %-9s %8s  %s %s\n", p.Name, show.Duration(p.Took), style.FG(style.C.Cyan).Render(fmt.Sprintf("%-24s", bar)), style.S.Muted.Render(p.Means))
	}
	for _, f := range v.Findings {
		mark := style.S.Muted.Render("·")
		if f.Level == explain.Bad {
			mark = style.FG(style.C.Red).Render("◆")
		}
		fmt.Fprintf(w, "\n%s %s\n", mark, style.S.Text.Render(text(f.Title)))
		if f.Detail != "" {
			fmt.Fprintf(w, "  %s\n", style.S.Muted.Render(text(f.Detail)))
		}
	}
	switch {
	case problem != nil:
		fmt.Fprintf(w, "\nThe way to the server was not looked at: %s\n", text(problem.Error()))
	case report != nil:
		fmt.Fprintf(w, "\n%s\n%s\n\n", style.S.Bold.Render("The way there: "+text(report.Summary)), style.S.Muted.Render(plumb.Note))
		for _, l := range report.Layers {
			mark, c := layerMark(l.Status)
			fmt.Fprintf(w, "  %s %-6s %s\n", style.FG(c).Render(mark), l.Name, text(l.Headline))
		}
		for _, f := range report.Findings {
			fmt.Fprintf(w, "\n%s\n  %s\n", style.S.Text.Render(text(f.Title)), style.S.Muted.Render(text(f.Detail)))
		}
	}
}
