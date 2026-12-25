package main

import (
	"errors"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/arthurdaquinosilva/parley/internal/config"
	"github.com/arthurdaquinosilva/parley/internal/history"
	"github.com/arthurdaquinosilva/parley/internal/request"
	"github.com/arthurdaquinosilva/parley/internal/show"
	"github.com/arthurdaquinosilva/tuikit/style"
)

func historyPath() string { return filepath.Join(config.StateDir(), "history.jsonl") }

func (a *app) runHistory() int {
	load := func() ([]history.Entry, error) {
		if a.demo {
			return a.demoServer.History(), nil
		}
		return a.session.History.Load()
	}
	fail := func(err error) int {
		a.say("%v", err)
		return exitUsage
	}
	what := ""
	if len(a.args) > 0 {
		what = a.args[0]
	}
	if what == "clear" && len(a.args) == 1 {
		if a.demo {
			return fail(errors.New("the demo has no history of its own"))
		}
		if err := a.session.History.Clear(); err != nil {
			return fail(err)
		}
		a.say("the history is empty now")
		return exitOK
	}
	list, err := load()
	if err != nil {
		return fail(err)
	}
	pick := func(s string) (history.Entry, error) {
		n, err := strconv.Atoi(s)
		if err != nil || n < 1 || n > len(list) {
			return history.Entry{}, fmt.Errorf("there is no request %s in the history: it has 1 to %d, 1 is the newest", s, len(list))
		}
		return list[n-1], nil
	}
	switch {
	case what == "show" && len(a.args) == 2:
		e, err := pick(a.args[1])
		if err != nil {
			return fail(err)
		}
		return a.showEntry(e)
	case what == "send" && len(a.args) == 2:
		e, err := pick(a.args[1])
		if err != nil {
			return fail(err)
		}
		if e.Hidden {
			return fail(errors.New("a secret was written out in that request, and secrets are not kept: write it again, with the secret as $NAME"))
		}
		r, err := request.Parse(e.Request)
		if err != nil {
			return fail(err)
		}
		return a.send(r, a.session.Env())
	case what == "diff" && len(a.args) == 3:
		old, err := pick(a.args[1])
		if err != nil {
			return fail(err)
		}
		e, err := pick(a.args[2])
		if err != nil {
			return fail(err)
		}
		for _, l := range show.Compare(old.Exchange, e.Exchange) {
			fmt.Fprintln(a.out, l.Render())
		}
		return exitOK
	}
	query := strings.Join(a.args, " ")
	type row struct {
		N int `json:"n"`
		history.Entry
	}
	rows := []row{}
	for i, e := range list {
		if e.Match(query) {
			rows = append(rows, row{i + 1, e})
		}
	}
	if a.json {
		if a.printJSON(rows) != nil {
			return exitNoResponse
		}
		return exitOK
	}
	if len(rows) == 0 {
		a.say("nothing found")
	}
	for _, r := range rows {
		status := "–"
		if n := r.Exchange.Status(); n > 0 && r.Exchange.Failure == nil {
			status = strconv.Itoa(n)
		}
		c := show.StatusColor(r.Exchange.Status())
		if r.Exchange.Failure != nil {
			c = style.C.Red
		}
		fmt.Fprintf(a.out, "%4d  %s  %s %9s  %s\n", r.N, style.S.Muted.Render(r.Time.Local().Format("2006-01-02 15:04")), style.FG(c).Render(fmt.Sprintf("%3s", status)),
			show.Duration(r.Exchange.Total), oneLine(r.Request))
	}
	return exitOK
}

// oneLine is a command on one line, as short as can be.
func oneLine(command string) string {
	r, err := request.Parse(command)
	if err != nil {
		return show.OneLine(command, 200)
	}
	return show.OneLine(show.Short(r), 200)
}

func (a *app) showEntry(e history.Entry) int {
	switch {
	case a.json:
		if a.printJSON(e) != nil {
			return exitNoResponse
		}
	case a.curl:
		fmt.Fprintln(a.out, e.Request)
	case a.body:
		fmt.Fprint(a.out, e.Exchange.Body.Text)
	default:
		fmt.Fprintf(a.out, "%s\n%s\n\n", style.S.Muted.Render(e.Time.Local().Format(time.RFC1123)), style.S.Bold.Render(e.Request))
		if e.Exchange.Status() > 0 {
			a.printHead(e.Exchange)
			if err := a.printBody(e.Exchange, strings.NewReader(e.Exchange.Body.Text)); err != nil {
				return exitNoResponse
			}
			if e.Exchange.Body.Cut {
				a.say("only the start of the body was kept")
			}
		}
		a.printVerdict(e.Exchange)
	}
	return exitOK
}
