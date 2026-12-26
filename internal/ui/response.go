package ui

import (
	"fmt"
	"strings"
	"time"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"github.com/arthurdaquinosilva/parley/internal/clean"
	"github.com/arthurdaquinosilva/parley/internal/exchange"
	"github.com/arthurdaquinosilva/parley/internal/explain"
	"github.com/arthurdaquinosilva/parley/internal/plumb"
	"github.com/arthurdaquinosilva/parley/internal/secret"
	"github.com/arthurdaquinosilva/parley/internal/show"
	"github.com/arthurdaquinosilva/tuikit/format"
	"github.com/arthurdaquinosilva/tuikit/layout"
	"github.com/arthurdaquinosilva/tuikit/style"
	"github.com/arthurdaquinosilva/tuikit/widget"
)

// response is an exchange made ready to draw. It does not change: a new
// look at it is a new response.
type response struct {
	e       *exchange.Exchange // as it came, to build again with secrets shown
	body    []byte
	cut     bool
	partial bool   // more is coming
	savedAs string // the file the body went to

	safe    *exchange.Exchange // without secrets, and clean
	kind    show.Kind
	lines   []string
	verdict explain.Verdict

	report    *plumb.Report
	reportErr string
}

const (
	maxDrawn = 4 << 20 // of a body
	maxLines = 100_000
)

// safe is text without secrets, safe to draw on one line.
func safe(m *secret.Mask, s string, n int) string { return clean.Limited(m.Text(s), n) }

// build takes a moment for large bodies, so it runs beside the UI.
func build(m *secret.Mask, e *exchange.Exchange, body []byte, cut bool, now time.Time) *response {
	r := &response{e: e, body: body, cut: cut, safe: m.Exchange(e)}
	show.Exchange(r.safe)
	r.verdict = explain.Judge(e, now)
	r.verdict.Summary = safe(m, r.verdict.Summary, 2000)
	for i := range r.verdict.Findings {
		f := &r.verdict.Findings[i]
		f.Title, f.Detail = safe(m, f.Title, 1000), safe(m, f.Detail, 3000)
	}
	kindOf := ""
	if h := e.Last(); h != nil {
		kindOf = h.Header("Content-Type")
	}
	drawn := body[:min(len(body), maxDrawn)]
	r.kind = show.KindOf(kindOf, drawn)
	if r.kind != show.Binary {
		drawn = []byte(m.Text(string(drawn)))
	}
	r.lines = show.Lines(r.kind, kindOf, drawn)
	if r.kind == show.Binary {
		r.lines = []string{show.Describe(kindOf, int64(len(body)), drawn)}
	}
	if len(r.lines) > maxLines {
		r.lines = r.lines[:maxLines]
	} else if len(body) <= maxDrawn && !cut {
		return r
	}
	r.lines = append(r.lines, "… and more: save it with -o FILE to see the rest")
	return r
}

const (
	partBody = iota
	partHeaders
	partSent
	partTime
	partCertificate
)

var partNames = []string{"Body", "Headers", "Sent", "Time", "Certificate"}

// headline is the status, or that there is none.
func (r *response) headline() (string, lipgloss.Color) {
	h := r.safe.Last()
	switch {
	case h == nil:
		return "nothing was sent", style.C.Muted
	case h.Status == 0:
		return "no response", style.C.Red
	}
	return strings.TrimSpace(fmt.Sprintf("%d %s", h.Status, h.Reason)), show.StatusColor(h.Status)
}

func (r *response) facts() string {
	h := r.safe.Last()
	if h == nil {
		return ""
	}
	facts := []string{show.Duration(r.safe.Total)}
	if h.Status > 0 {
		facts = append(facts, format.Bytes(uint64(max(r.safe.Body.Size, 0))))
	}
	for _, s := range []string{h.Protocol, h.Address} {
		if s != "" {
			facts = append(facts, s)
		}
	}
	return strings.Join(facts, " · ")
}

// count is how many lines a part has at a width.
func (r *response) count(part, w int) int {
	if part == partBody {
		return len(r.lines)
	}
	return len(r.partLines(part, w))
}

// window is the lines of a part that show, styled.
func (r *response) window(lk look, w, rows int) []string {
	if lk.part != partBody {
		all := r.partLines(lk.part, w)
		from := min(lk.off, max(0, len(all)-1))
		return all[min(from, len(all)):min(len(all), from+rows)]
	}
	if len(r.lines) == 0 {
		what := "The body is empty."
		switch {
		case r.savedAs != "":
			what = "The body went to " + r.savedAs + "."
		case r.safe.Failure != nil:
			out := []string{}
			for _, l := range format.Wrap(r.verdict.Summary, max(1, w)) {
				out = append(out, style.S.Text.Render(l))
			}
			for _, f := range r.verdict.Findings {
				out = append(out, "")
				for _, l := range format.Wrap(f.Title+". "+f.Detail, max(1, w)) {
					out = append(out, style.S.Muted.Render(l))
				}
			}
			return out[:min(len(out), max(rows, 0))]
		}
		return []string{style.S.Muted.Render(what)}
	}
	var out []string
	for i := lk.off; i < len(r.lines) && len(out) < rows; i++ {
		l := r.lines[i]
		if lk.find != "" && strings.Contains(strings.ToLower(l), strings.ToLower(lk.find)) {
			// Plain on the selection's colours, so that it stands out in mono too.
			out = append(out, style.Selected().Render(layout.Fit(ansi.Cut(l, lk.x, lk.x+w), w)))
			continue
		}
		out = append(out, ansi.Cut(show.Highlight(r.kind, l), lk.x, lk.x+w))
	}
	return out
}

func headerLines(list []exchange.Header, w int, added bool) (out []string) {
	for _, h := range list {
		note := ""
		if added && h.Added {
			note = "  (added by parley)"
		}
		for i, l := range format.Wrap(h.Name+": "+h.Value+note, max(1, w)) {
			if i == 0 && strings.HasPrefix(l, h.Name+":") {
				l = style.FG(style.C.Cyan).Render(h.Name+":") + style.S.Text.Render(l[len(h.Name)+1:])
			} else {
				l = style.S.Text.Render(l)
			}
			out = append(out, l)
		}
	}
	return out
}

func (r *response) partLines(part, w int) (out []string) {
	last := r.safe.Last()
	if last == nil {
		return nil
	}
	switch part {
	case partHeaders:
		if last.Status == 0 {
			return []string{style.S.Muted.Render("There was no response.")}
		}
		out = headerLines(last.Headers, w, false)
		if len(last.Trailers) > 0 {
			out = append(out, "", style.S.Title.Render("After the body"))
			out = append(out, headerLines(last.Trailers, w, false)...)
		}
	case partSent:
		for i, h := range r.safe.Hops {
			if i > 0 {
				out = append(out, "", style.S.Muted.Render("then, because of a "+h.Because+":"))
			}
			out = append(out, style.S.Bold.Render(h.Method+" "+h.URL))
			out = append(out, headerLines(h.Sent, w, true)...)
			if h.SentBody > 0 {
				out = append(out, style.S.Muted.Render("and a body of "+format.Bytes(uint64(h.SentBody))))
			}
		}
	case partTime:
		for i, h := range r.safe.Hops {
			if len(r.safe.Hops) > 1 {
				if i > 0 {
					out = append(out, "")
				}
				status := "no response"
				if h.Status > 0 {
					status = fmt.Sprint(h.Status)
				}
				out = append(out, style.S.Bold.Render(h.Method+" "+h.URL)+style.S.Muted.Render("  "+status))
			}
			out = append(out, phaseLines(explain.Phases(&h), w, true)...)
		}
	case partCertificate:
		t := last.TLS
		if t == nil {
			return []string{style.S.Muted.Render("The connection was not encrypted: there is no certificate.")}
		}
		row := func(name, value string, s lipgloss.Style) {
			for i, l := range format.Wrap(value, max(1, w-14)) {
				if i > 0 {
					name = ""
				}
				out = append(out, style.S.Muted.Render(layout.Fit(name, 14))+s.Render(l))
			}
		}
		if t.Verified {
			row("verified", "yes", style.FG(style.C.Green))
		} else {
			row("verified", strings.TrimSuffix("no: "+t.Problem, ": "), style.FG(style.C.Red))
		}
		row("version", t.Version+"  "+t.Cipher, style.S.Text)
		if t.ALPN != "" {
			row("protocol", t.ALPN, style.S.Text)
		}
		for i, c := range t.Chain {
			out = append(out, "", style.S.Bold.Render(c.Subject)+style.S.Muted.Render(map[bool]string{true: "  the server's"}[i == 0]))
			row("issued by", c.Issuer, style.S.Text)
			row("valid", c.NotBefore.Format("2006-01-02")+" to "+c.NotAfter.Format("2006-01-02"), style.S.Text)
			if len(c.Names) > 0 {
				row("for", strings.Join(c.Names, ", "), style.S.Text)
			}
		}
	}
	for i := range out {
		out[i] = ansi.Truncate(out[i], w, "…")
	}
	return out
}

// phaseBar is all phases in one bar.
func phaseBar(phases []explain.Phase, w int) string {
	total := time.Duration(0)
	for _, p := range phases {
		total += p.Took
	}
	var segs []widget.Segment
	for _, p := range phases {
		if p.Took > 0 {
			segs = append(segs, widget.Segment{Frac: float64(p.Took) / float64(total), Color: phaseColor[p.Name]})
		}
	}
	return widget.StackedBar(segs, w)
}

// phaseLines is a row for each phase: its name, time, bar and, with means,
// what goes on in it.
func phaseLines(phases []explain.Phase, w int, means bool) (out []string) {
	longest := time.Duration(1)
	for _, p := range phases {
		longest = max(longest, p.Took)
	}
	bar := min(30, max(4, w-24))
	for _, p := range phases {
		if !p.Known {
			out = append(out, style.S.Faint.Render(fmt.Sprintf("  %-9s%9s", p.Name, "–")))
			continue
		}
		l := style.Dot(phaseColor[p.Name]) + " " + style.S.Subtle.Render(layout.Fit(p.Name, 9)) + style.S.Text.Render(layout.FitLeft(show.Duration(p.Took), 9)) +
			"  " + widget.Bar(float64(p.Took)/float64(longest), bar, phaseColor[p.Name])
		if room := w - 22 - bar - 2; means && room > 20 {
			l += "  " + style.S.Muted.Render(format.Truncate(p.Means, room))
		}
		out = append(out, l)
	}
	return out
}

// split is how a response is laid out in w×h cells: the height of the
// Status and Time cards, 0 when there is no room for them.
func splitResponse(w, h int) (top int) {
	if h >= 24 && w >= 60 {
		return 8 + widget.CardChrome
	}
	return 0
}

// draw is the response as cards of w×h cells altogether.
func (r *response) draw(lk look, w, h int, focused bool) string {
	top := splitResponse(w, h)
	name, color := r.headline()
	title, info := name, style.S.Muted.Render(r.facts())
	var above string
	if top > 0 {
		title, info = "Response", ""
		ws := layout.Split(w, 0.5, 0.5)
		body := []string{style.FG(color).Bold(true).Render(name), style.S.Muted.Render(r.facts()), ""}
		in := widget.CardInner(ws[0])
		for _, l := range format.Wrap(r.verdict.Summary, in) {
			body = append(body, style.S.Subtle.Render(l))
		}
		if len(r.verdict.Findings) > 0 {
			body = append(body, "")
			lead := mark(r.verdict.Findings[0].Level) + " "
			for _, l := range format.Wrap(r.verdict.Findings[0].Title, in-2) {
				body = append(body, lead+style.S.Text.Render(l))
				lead = "  "
			}
		}
		times := append([]string{phaseBar(r.verdict.Phases, widget.CardInner(ws[1])), ""}, phaseLines(r.verdict.Phases, widget.CardInner(ws[1]), false)...)
		above = layout.Row(widget.Card("Status", "", body, ws[0], top, false), widget.Card("Time", style.S.Muted.Render(show.Duration(r.safe.Total)), times, ws[1], top, false))
		h -= top + layout.GapY
	}
	in, rows := widget.CardInner(w), widget.CardBody(h)
	head := []string{r.partBar(lk.part)}
	if rows > 5 {
		head = append(head, "")
	}
	rows = max(0, rows-len(head))
	n := r.count(lk.part, in)
	if n > rows && top > 0 {
		info = style.S.Muted.Render(fmt.Sprintf("%d–%d of %d", lk.off+1, min(n, lk.off+rows), n))
	}
	if r.partial {
		info = style.FG(style.C.Accent).Render("more is coming")
	}
	return layout.Stack(above, widget.Card(title, info, append(head, r.window(lk, in, rows)...), w, h, focused))
}

// responseRows is how many lines of a part show in a response of w×h.
func responseRows(w, h int) int {
	if top := splitResponse(w, h); top > 0 {
		h -= top + layout.GapY
	}
	rows := widget.CardBody(h)
	if rows > 5 {
		rows--
	}
	return max(1, rows-1)
}

func (r *response) partBar(part int) string {
	var out []string
	for i, n := range partNames {
		if i == part {
			out = append(out, style.S.Bold.Underline(true).Render(n))
		} else {
			out = append(out, style.S.Muted.Render(n))
		}
	}
	return strings.Join(out, "  ")
}

// partAt is the part whose name is under column x of the bar.
func partAt(x int) (int, bool) {
	at := 0
	for i, n := range partNames {
		if x >= at && x < at+len(n) {
			return i, true
		}
		at += len(n) + 2
	}
	return 0, false
}

// key moves through a response; w×h is its size on screen.
func (lk *look) key(k string, r *response, w, h int) bool {
	if r == nil {
		return false
	}
	rows := responseRows(w, h)
	top := max(0, r.count(lk.part, widget.CardInner(w))-rows)
	switch k {
	case "up", "k":
		lk.off--
	case "down", "j":
		lk.off++
	case "pgup":
		lk.off -= rows
	case "pgdown", " ":
		lk.off += rows
	case "home", "g":
		lk.off, lk.x = 0, 0
	case "end", "G":
		lk.off = top
	case "left", "h":
		lk.part, lk.off, lk.x = (lk.part+len(partNames)-1)%len(partNames), 0, 0
		return true
	case "right", "l":
		lk.part, lk.off, lk.x = (lk.part+1)%len(partNames), 0, 0
		return true
	case "<":
		lk.x = max(0, lk.x-20)
	case ">":
		lk.x = min(show.MaxLine, lk.x+20)
	case "n", "N":
		lk.next(r, map[string]int{"n": 1, "N": -1}[k])
	default:
		return false
	}
	lk.off = max(0, min(lk.off, top))
	return true
}

// next goes to the next line of the body that has what is looked for.
func (lk *look) next(r *response, d int) bool {
	if lk.find == "" {
		return false
	}
	want := strings.ToLower(lk.find)
	for i := 1; i <= len(r.lines); i++ {
		at := ((lk.off+d*i)%len(r.lines) + len(r.lines)) % len(r.lines)
		if strings.Contains(strings.ToLower(r.lines[at]), want) {
			lk.part, lk.off = partBody, at
			return true
		}
	}
	return false
}
