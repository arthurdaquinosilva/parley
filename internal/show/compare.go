package show

import (
	"fmt"
	"slices"
	"strings"

	"github.com/arthurdaquinosilva/parley/internal/clean"
	"github.com/arthurdaquinosilva/parley/internal/exchange"
	"github.com/arthurdaquinosilva/parley/internal/request"
	"github.com/arthurdaquinosilva/tuikit/style"
)

// Diff is a line of a comparison: only in the old one ('-'), only in the
// new one ('+'), in both (' '), or a heading ('#').
type Diff struct {
	Op   byte
	Text string
}

// Render draws the line, with its sign, so that it reads without colour.
func (d Diff) Render() string {
	switch d.Op {
	case '-':
		return style.FG(style.C.Red).Render("- " + d.Text)
	case '+':
		return style.FG(style.C.Green).Render("+ " + d.Text)
	case '#':
		return style.S.Bold.Render(d.Text)
	}
	return style.S.Muted.Render("  " + d.Text)
}

// Compare shows how two exchanges differ: status, headers, body and time.
// Headers that are always new, such as Date, are left out.
func Compare(old, e *exchange.Exchange) []Diff {
	status := func(e *exchange.Exchange) string {
		if e.Failure != nil {
			return "no response: " + clean.Limited(e.Failure.Message, 300)
		}
		return clean.Limited(fmt.Sprintf("%d %s", e.Status(), e.Last().Reason), 300)
	}
	out := []Diff{{'#', "Status"}}
	out = append(out, diff([]string{status(old)}, []string{status(e)})...)
	out = append(out, Diff{'#', "Time"})
	out = append(out, diff([]string{Duration(old.Total)}, []string{Duration(e.Total)})...)
	headers := func(e *exchange.Exchange) (list []string) {
		if h := e.Last(); h != nil {
			for _, x := range h.Headers {
				if !strings.EqualFold(x.Name, "Date") && !strings.EqualFold(x.Name, "Age") {
					list = append(list, clean.Limited(x.Name+": "+x.Value, MaxLine))
				}
			}
		}
		slices.Sort(list)
		return list
	}
	out = append(out, Diff{'#', "Headers"})
	out = append(out, diff(headers(old), headers(e))...)
	body := func(e *exchange.Exchange) []string {
		h := e.Last()
		if h == nil {
			return nil
		}
		if e.Body.Text == "" && e.Body.Size > 0 {
			return []string{fmt.Sprintf("%d bytes that are not text", e.Body.Size)}
		}
		t := h.Header("Content-Type")
		return Lines(KindOf(t, []byte(e.Body.Text)), t, []byte(e.Body.Text))
	}
	out = append(out, Diff{'#', "Body"})
	return append(out, diff(body(old), body(e))...)
}

// maxDiff bounds the work, which grows with the product of the lengths.
const maxDiff = 2000

// diff is the shortest way from a to b, line by line. Beyond maxDiff lines
// that differ, they are shown one after the other.
func diff(a, b []string) []Diff {
	var head, tail []Diff
	for len(a) > 0 && len(b) > 0 && a[0] == b[0] {
		head = append(head, Diff{' ', a[0]})
		a, b = a[1:], b[1:]
	}
	for len(a) > 0 && len(b) > 0 && a[len(a)-1] == b[len(b)-1] {
		tail = append(tail, Diff{' ', a[len(a)-1]})
		a, b = a[:len(a)-1], b[:len(b)-1]
	}
	slices.Reverse(tail)
	if len(a) <= maxDiff && len(b) <= maxDiff {
		// same[i][j] is the length of the longest common part of a[i:], b[j:].
		same := make([][]int32, len(a)+1)
		for i := range same {
			same[i] = make([]int32, len(b)+1)
		}
		for i := len(a) - 1; i >= 0; i-- {
			for j := len(b) - 1; j >= 0; j-- {
				if a[i] == b[j] {
					same[i][j] = same[i+1][j+1] + 1
				} else {
					same[i][j] = max(same[i+1][j], same[i][j+1])
				}
			}
		}
		i, j := 0, 0
		for i < len(a) && j < len(b) {
			switch {
			case a[i] == b[j]:
				head = append(head, Diff{' ', a[i]})
				i++
				j++
			case same[i+1][j] >= same[i][j+1]:
				head = append(head, Diff{'-', a[i]})
				i++
			default:
				head = append(head, Diff{'+', b[j]})
				j++
			}
		}
		a, b = a[i:], b[j:]
	}
	for _, l := range a {
		head = append(head, Diff{'-', l})
	}
	for _, l := range b {
		head = append(head, Diff{'+', l})
	}
	return append(head, tail...)
}

// Short is a request in a few words, for a list: its method, its URL, and
// whether there is a body.
func Short(r request.Request) string {
	url, _ := r.URL.Plain()
	if url == "" {
		url = string(r.URL)
	}
	s := r.Method + " " + strings.TrimPrefix(url, "https://")
	for i, q := range r.Query {
		sep := "&"
		if i == 0 && !strings.Contains(url, "?") {
			sep = "?"
		}
		s += sep + string(q.Name)
		if q.Name != "" {
			s += "="
		}
		s += string(q.Value)
	}
	return s
}

// OneLine is s, safe to draw, on one line of at most n bytes.
func OneLine(s string, n int) string {
	return clean.Limited(strings.Join(strings.Fields(strings.ReplaceAll(s, "\\\n", " ")), " "), n)
}
