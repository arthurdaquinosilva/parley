package ui

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"github.com/arthurdaquinosilva/parley/internal/editor"
	"github.com/arthurdaquinosilva/parley/internal/expect"
	"github.com/arthurdaquinosilva/parley/internal/explain"
	"github.com/arthurdaquinosilva/parley/internal/history"
	"github.com/arthurdaquinosilva/parley/internal/httpfile"
	"github.com/arthurdaquinosilva/parley/internal/plumb"
	"github.com/arthurdaquinosilva/parley/internal/request"
	"github.com/arthurdaquinosilva/parley/internal/show"
	"github.com/arthurdaquinosilva/tuikit/chrome"
	"github.com/arthurdaquinosilva/tuikit/format"
	"github.com/arthurdaquinosilva/tuikit/layout"
	"github.com/arthurdaquinosilva/tuikit/style"
	"github.com/arthurdaquinosilva/tuikit/widget"
)

// View implements tea.Model.
func (m Model) View() string {
	w, h := chrome.BodySize(m.w, m.h)
	var body string
	switch {
	case m.w < chrome.MinWidth || m.h < chrome.MinHeight:
		// chrome.Screen asks for a bigger terminal.
	case m.palette != nil:
		body = m.viewPalette(w, h)
	case m.menu != nil:
		body = widget.Menu(m.menu.title, "", m.menu.items, m.menu.sel, w, h)
	case m.help:
		body = chrome.HelpScrolled(style.S.Muted.Render("parley "+m.opts.Version), helpGroups, helpNote(), w, h, m.helpOff)
	case m.tab == tabLearn || m.learning:
		body = widget.Card("Learn", style.S.Muted.Render(format.Percent(m.learn.ScrollPercent()*100)), strings.Split(m.learn.View(), "\n"), w, h, true)
	case m.tab == tabHistory:
		body = m.viewHistory(w, h)
	case m.tab == tabSaved:
		body = m.viewSaved(w, h)
	case m.tab == tabWhy:
		body = m.viewWhy(w, h)
	default:
		body = m.viewRequest(w, h)
	}
	return chrome.Screen{Header: m.header(), Body: body, Footer: m.footer()}.Render(m.w, m.h)
}

func (m Model) header() chrome.Header {
	active := int(m.tab)
	switch {
	case m.help, m.palette != nil:
		active = -1
	case m.learning:
		active = int(tabLearn)
	}
	var status []string
	if m.opts.Demo {
		status = append(status, style.S.Muted.Render("demo"))
	}
	if m.opts.Session.Mask.Shown() {
		status = append(status, style.FG(style.C.Yellow).Render("▲")+style.S.Muted.Render(" secrets shown"))
	}
	if m.env != "" && len(m.project.Environments) > 0 {
		s := style.S.Subtle.Render(format.Truncate(safe(m.opts.Session.Mask, m.env, 100), 24))
		if e, err := httpfile.Pick(m.project.Environments, m.env); err == nil && e != nil && e.Production {
			mark := style.FG(style.C.Red).Bold(true).Render("production")
			if s = mark + " " + s; strings.EqualFold(m.env, "production") {
				s = mark
			}
		}
		status = append(status, s)
	}
	if r := m.shown(); r != nil && r.safe.Last() != nil && r.safe.Last().TLS != nil && !r.safe.Last().TLS.Verified && r.safe.Failure == nil {
		status = append(status, style.FG(style.C.Red).Render("◆")+style.S.Muted.Render(" not verified"))
	}
	switch {
	case m.sending != nil:
		status = append(status, style.FG(style.C.Yellow).Render("○")+style.S.Muted.Render(" sending"))
	case m.latest != nil:
		name, c := m.latest.headline()
		status = append(status, style.FG(c).Render("●")+style.S.Muted.Render(" "+format.Truncate(name, 24)))
	default:
		status = append(status, style.FG(style.C.Green).Render("●")+style.S.Muted.Render(" ready"))
	}
	return chrome.Header{Logo: logo, Tabs: tabs, Active: active, Status: status}
}

func (m Model) footer() string {
	mask := m.opts.Session.Mask
	if q := m.question; q != nil {
		return chrome.Question(format.Truncate(safe(mask, q.msg, 300), max(1, m.w-24)), m.w)
	}
	if in := m.input; in != nil {
		text := in.text
		if in.secret {
			text = strings.Repeat("•", len([]rune(text)))
		}
		label := format.Truncate(safe(mask, in.label, 200), 40)
		text = tail(text, m.w-layout.Width(label)-44)
		if in.live != nil {
			return layout.Spread("  "+style.S.Key.Render(label)+" "+style.S.Text.Render(text)+cursor(), chrome.Hint("enter", "apply")+"    "+chrome.Hint("esc", "clear")+"  ", m.w)
		}
		return chrome.Prompt(label, style.S.Text.Render(text)+cursor(), m.w)
	}
	hint := chrome.Hint
	var hints []string
	end := []string{hint("?", "all keys"), hint("q", "quit")}
	switch {
	case m.palette != nil || m.menu != nil:
		hints = []string{hint("↑↓", "choose"), hint("enter", "do it"), hint("esc", "close")}
	case m.help:
		hints = []string{hint("↑↓", "scroll"), hint("esc", "close")}
	case m.learning:
		hints = append([]string{hint("esc", "back"), hint("↑↓", "scroll")}, end...)
	case m.tab == tabLearn:
		hints = append([]string{hint("↑↓", "scroll"), hint("tab", "next view")}, end...)
	case m.sending != nil && !m.typing():
		hints = append([]string{hint("esc", "stop")}, end...)
	case m.typing():
		hints = []string{hint("ctrl+r", "send"), hint("tab", "complete"), hint("ctrl+s", "save"), hint("ctrl+p", "commands"), hint("esc", "leave the editor")}
	case m.tab == tabRequest:
		hints = append([]string{hint("i", "edit"), hint("r", "send"), hint("←→", "part"), hint("/", "find"), hint("y", "copy"), hint("w", "why")}, end...)
	case m.inside:
		hints = append([]string{hint("esc", "back"), hint("←→", "part"), hint("↑↓", "scroll"), hint("/", "find"), hint("y", "copy")}, end...)
	case m.tab == tabHistory:
		hints = append([]string{hint("enter", "look"), hint("e", "edit"), hint("r", "resend"), hint("space", "mark"), hint("d", "diff"), hint("/", "filter")}, end...)
	case m.tab == tabSaved:
		hints = append([]string{hint("r", "run"), hint("t", "test file"), hint("enter", "look"), hint("v", "environment"), hint("e", "edit file")}, end...)
	case m.tab == tabWhy:
		hints = append([]string{hint("p", "ask plumb"), hint("↑↓", "scroll"), hint("w", "learn"), hint("y", "copy")}, end...)
	}
	right := ""
	switch {
	case m.status != "" && m.opts.Now().Before(m.statusEnd):
		c := style.C.Green
		if m.statusErr {
			c = style.C.Red
		}
		// A long message takes the hints' place rather than being cut.
		if msg := style.FG(c).Render(m.status); layout.Width(msg)+20 > m.w/2 {
			return layout.Fit("  "+msg, m.w)
		}
		right = style.FG(c).Render(m.status)
	case m.sending != nil:
		right = style.FG(style.C.Accent).Render(m.sendingLine(m.w / 2))
	case m.typing() && m.editor.Vi():
		right = style.S.Muted.Render(m.editor.ViStatus())
	case m.tab == tabHistory && m.filter != "":
		right = style.S.Muted.Render("filter ") + style.FG(style.C.Yellow).Render(format.Truncate(m.filter, 30))
	}
	return chrome.Footer(hints, right, m.w)
}

func (m Model) sendingLine(w int) string {
	s := m.sending
	stage := s.stage
	if stage == "" {
		stage = s.what
	}
	return format.Truncate(safe(m.opts.Session.Mask, stage, 200), max(8, w-10)) + " " + fmt.Sprintf("%.1f s", max(0, m.opts.Now().Sub(s.started).Seconds()))
}

// tail keeps the end of s, where one types, when it is wider than w.
func tail(s string, w int) string {
	r := []rune(s)
	if layout.Width(s) <= w {
		return s
	}
	for len(r) > 0 && layout.Width(string(r)) >= w {
		r = r[1:]
	}
	return "…" + string(r)
}

// typing reports whether keys go to the request editor.
func (m Model) typing() bool {
	return m.tab == tabRequest && m.editing && !m.help && !m.learning && m.palette == nil && m.menu == nil
}

// shown is the response on screen, if any.
func (m Model) shown() *response {
	switch m.tab {
	case tabHistory:
		return m.histResp
	case tabSaved:
		if it, ok := m.item(); ok && it.q != nil {
			return m.responses[it.q]
		}
		return nil
	case tabWhy:
		return m.latest
	}
	return m.resp
}

// rect is a part of the body.
type rect struct{ x, y, w, h int }

func (r rect) has(x, y int) bool { return x >= r.x && x < r.x+r.w && y >= r.y && y < r.y+r.h }

// wide is from which width on two cards are beside each other.
const wide = 116

// requestLayout is where the editor and the response are.
func requestLayout(w, h int) (edit, resp rect) {
	if w >= wide {
		ws := layout.Split(w, 0.4, 0.6)
		return rect{0, 0, ws[0], h}, rect{ws[0] + layout.GapX, 0, ws[1], h}
	}
	top := min(max(h/3, 3+widget.CardChrome), 12)
	return rect{0, 0, w, top}, rect{0, top + layout.GapY, w, h - top - layout.GapY}
}

// listLayout is where a list and what is chosen in it are. When there is
// room for one only, it is the one the keys go to.
func (m Model) listLayout(w, h int) (list, detail rect) {
	switch {
	case w >= wide:
		ws := layout.Split(w, 0.42, 0.58)
		return rect{0, 0, ws[0], h}, rect{ws[0] + layout.GapX, 0, ws[1], h}
	case m.inside:
		return rect{}, rect{0, 0, w, h}
	}
	return rect{0, 0, w, h}, rect{}
}

func (m Model) viewRequest(w, h int) string {
	e, r := requestLayout(w, h)
	editing := m.editing
	left := m.viewEditor(e.w, e.h, editing)
	right := ""
	if m.resp != nil {
		right = m.resp.draw(m.looks[tabRequest], r.w, r.h, !editing)
	} else {
		right = widget.Card("Response", "", m.welcome(widget.CardInner(r.w)), r.w, r.h, !editing)
	}
	if e.w == w {
		return layout.Stack(left, right)
	}
	return layout.Row(left, right)
}

func (m Model) viewEditor(w, h int, focused bool) string {
	rows, in := widget.CardBody(h), widget.CardInner(w)
	body := m.editor.View(in, max(1, rows-1), editor.ViewOptions{Focused: focused, Placeholder: "GET api.example.com/users"})
	if len(body) > max(1, rows-1) {
		body = body[:max(1, rows-1)]
	}
	body = append(body, m.editorLine(in))
	info := ""
	if m.sending != nil {
		info = style.FG(style.C.Accent).Render(m.sendingLine(max(10, in/2)))
	}
	return widget.Card("Request", info, body, w, h, focused)
}

// editorLine says under the editor what would be sent, or what is wrong.
func (m Model) editorLine(w int) string {
	if m.editing && len(m.comp.list) > 0 && m.comp.version == m.editor.Version() {
		var parts []string
		for i := range min(len(m.comp.list), 6) {
			at := (m.comp.at + i) % len(m.comp.list)
			s := style.S.Muted
			if i == 0 {
				s = style.S.Bold
			}
			parts = append(parts, s.Render(m.comp.list[at]))
		}
		return ansi.Truncate(style.S.Key.Render("tab ")+strings.Join(parts, "  "), w, "…")
	}
	text := m.editor.Text()
	if strings.TrimSpace(text) == "" {
		return style.S.Muted.Render(ansi.Truncate("a pasted curl command, or METHOD URL name=value", w, "…"))
	}
	r, err := request.Parse(text)
	switch {
	case errors.Is(err, request.ErrIncomplete):
		return style.S.Muted.Render(ansi.Truncate("it goes on: a quote is open, or the line ends in \\", w, "…"))
	case err != nil:
		return ansi.Truncate(style.FG(style.C.Red).Render("◆ ")+style.S.Subtle.Render(safe(m.opts.Session.Mask, err.Error(), 500)), w, "…")
	}
	s := style.FG(style.C.Green).Render("● ") + style.S.Subtle.Render(m.describe(r))
	if r.Insecure {
		s = style.FG(style.C.Red).Render("◆ not verified ") + style.S.Subtle.Render(m.describe(r))
	}
	for _, h := range r.Headers {
		if h.Added && strings.EqualFold(h.Name, "Content-Type") {
			v, _ := h.Value.Plain()
			s += style.S.Muted.Render("  as " + v)
		}
	}
	return ansi.Truncate(s, w, "…")
}

func (m Model) welcome(w int) []string {
	out := []string{style.S.Big.Render("Say something to a server"), ""}
	for _, l := range format.Wrap("Write a request, or paste a curl command, and press ctrl+r. Nothing is sent before that.", w) {
		out = append(out, style.S.Subtle.Render(l))
	}
	out = append(out, "")
	for _, e := range [][2]string{{"GET api.example.com/users", "https, unless you say otherwise"}, {"POST :8000/login user=ada", "localhost, with a JSON body"},
		{"a.dev/me Authorization:'Bearer $TOKEN'", "a header, and a variable"}, {"curl -L https://a.dev -F f=@cat.png", "curl's options"}} {
		out = append(out, style.S.Text.Render(layout.Fit(e[0], 42))+style.S.Muted.Render(e[1]))
	}
	return append(out, "", style.S.Muted.Render("2 past requests    3 saved ones    5 how HTTP works    ? all keys"))
}

// matching are the history's entries that the filter lets through.
func (m Model) matching() []history.Entry {
	if m.filter == "" {
		return m.entries
	}
	var out []history.Entry
	for _, e := range m.entries {
		if e.Match(m.filter) {
			out = append(out, e)
		}
	}
	return out
}

// pickHistory makes the chosen entry's response ready.
func (m *Model) pickHistory() {
	list := m.matching()
	m.hist.Move(0, len(list), m.histRows())
	m.histResp = nil
	if m.hist.Pos < len(list) {
		e := list[m.hist.Pos]
		body := []byte(e.Exchange.Body.Text)
		if len(e.Exchange.Body.Base64) > 0 {
			body = e.Exchange.Body.Base64
		}
		m.histResp = build(m.opts.Session.Mask, e.Exchange, body, e.Exchange.Body.Cut, e.Time)
	}
}

func (m Model) histRows() int {
	_, h := chrome.BodySize(m.w, m.h)
	return max(1, widget.TableRows(h, 0))
}

func (m Model) viewHistory(w, h int) string {
	l, d := m.listLayout(w, h)
	list := m.matching()
	left, right := "", ""
	if l.w > 0 {
		empty := "No requests yet. What you send appears here, without its secrets."
		switch {
		case m.histErr != "":
			empty = safe(m.opts.Session.Mask, m.histErr, 300)
		case m.filter != "":
			empty = "No request has those words."
		}
		now := m.opts.Now()
		left = widget.Table{
			Columns: []widget.Column{{ID: 0, Title: "", Width: 1}, {ID: 1, Title: "STATUS", Width: 6, Right: true}, {ID: 2, Title: "REQUEST", Width: 20, Flex: true}, {ID: 3, Title: "TIME", Width: 7, Right: true, Prio: 1}, {ID: 4, Title: "WHEN", Width: 9, Right: true, Prio: 2}},
			Rows:    len(list), Cursor: m.hist, Empty: empty,
			Cell: func(i int, c widget.Column, sel bool) string {
				e := list[i]
				s, st := "", style.S.Text
				switch c.ID {
				case 0:
					if e.Time.Equal(m.marked) {
						s, st = "✓", style.S.Key
					}
				case 1:
					s, st = "–", style.FG(style.C.Red)
					if n := e.Exchange.Status(); n > 0 && e.Exchange.Failure == nil {
						s, st = fmt.Sprint(n), style.FG(show.StatusColor(n))
					}
				case 2:
					s = m.entryText(e)
				case 3:
					s, st = show.Duration(e.Exchange.Total), style.S.Subtle
				case 4:
					s, st = strings.TrimSuffix(format.Ago(e.Time, now), " ago"), style.S.Muted
				}
				if sel {
					return s
				}
				return st.Render(s)
			},
		}.Render("History", style.S.Muted.Render(fmt.Sprint(len(list))), l.w, l.h, !m.inside)
	}
	if d.w > 0 {
		switch {
		case m.diff != nil:
			var lines []string
			for _, x := range m.diff[min(m.looks[tabHistory].off, max(0, len(m.diff)-1)):] {
				lines = append(lines, ansi.Truncate(x.Render(), widget.CardInner(d.w), "…"))
			}
			right = widget.Card("The marked one, and this", style.S.Muted.Render("- before   + after"), lines, d.w, d.h, m.inside)
		case m.histResp != nil:
			right = m.histResp.draw(m.looks[tabHistory], d.w, d.h, m.inside)
		default:
			right = widget.Card("Response", "", nil, d.w, d.h, m.inside)
		}
	}
	return beside(left, right)
}

func beside(left, right string) string {
	if left == "" || right == "" {
		return left + right
	}
	return layout.Row(left, right)
}

// entryText is an entry's request in a few words.
func (m Model) entryText(e history.Entry) string {
	if r, err := request.Parse(e.Request); err == nil {
		return show.OneLine(show.Short(r), 300)
	}
	return show.OneLine(e.Request, 300)
}

// item is a row of Saved: a file, or a request in it.
type item struct {
	f *httpfile.File
	q *httpfile.Request
}

func (m Model) items() []item {
	var out []item
	for _, f := range m.project.Files {
		out = append(out, item{f, nil})
		for _, q := range f.Requests {
			out = append(out, item{f, q})
		}
	}
	return out
}

func (m Model) item() (item, bool) {
	list := m.items()
	if m.saved.Pos < 0 || m.saved.Pos >= len(list) {
		return item{}, false
	}
	return list[m.saved.Pos], true
}

func (m Model) savedRows() int { return m.histRows() }

func (m Model) viewSaved(w, h int) string {
	l, d := m.listLayout(w, h)
	mask := m.opts.Session.Mask
	list := m.items()
	left, right := "", ""
	if l.w > 0 {
		empty := "No .http files in this folder. ctrl+s in the editor saves a request."
		if len(m.project.Problems) > 0 {
			empty = safe(mask, m.project.Problems[0], 500)
		}
		left = widget.Table{
			Columns: []widget.Column{{ID: 0, Title: "", Width: 1}, {ID: 1, Title: "REQUEST", Width: 20, Flex: true}, {ID: 2, Title: "RESULT", Width: 12, Right: true, Prio: 1}},
			Rows:    len(list), Cursor: m.saved, Empty: empty,
			Cell: func(i int, c widget.Column, sel bool) string {
				it := list[i]
				s, st := "", style.S.Text
				if it.q == nil {
					switch c.ID {
					case 1:
						s, st = safe(mask, it.f.Path, 300), style.S.Bold
					case 2:
						s, st = m.fileResult(it.f), style.S.Muted
					}
				} else {
					cs, tested := m.cases[it.q]
					switch c.ID {
					case 0:
						if tested {
							s, st = caseMark(cs)
						}
					case 1:
						s = "  " + safe(mask, it.q.Label(), 200)
					case 2:
						if r := m.responses[it.q]; r != nil {
							s, st = show.Duration(r.safe.Total), style.S.Subtle
							if n := r.safe.Status(); n > 0 {
								s, st = fmt.Sprintf("%d %7s", n, s), style.FG(show.StatusColor(n))
							}
						}
					}
				}
				if sel {
					return s
				}
				return st.Render(s)
			},
		}.Render("Saved", style.S.Muted.Render(count(len(m.project.Files), "file")), l.w, l.h, !m.inside)
	}
	if d.w > 0 {
		right = m.viewItem(d.w, d.h)
	}
	return beside(left, right)
}

func caseMark(c expect.Case) (string, lipgloss.Style) {
	switch {
	case c.OK():
		return "✓", style.FG(style.C.Green)
	case c.Skipped != "":
		return "–", style.FG(style.C.Yellow)
	}
	return "✗", style.FG(style.C.Red)
}

func (m Model) fileResult(f *httpfile.File) string {
	n, passed := 0, 0
	for _, q := range f.Requests {
		if c, ok := m.cases[q]; ok {
			n++
			if c.OK() {
				passed++
			}
		}
	}
	if n == 0 {
		return ""
	}
	return fmt.Sprintf("%d of %d", passed, len(f.Requests))
}

// viewItem is the chosen request: what went wrong in its test, then its
// response, or without one its source.
func (m Model) viewItem(w, h int) string {
	it, ok := m.item()
	in := widget.CardInner(w)
	if !ok {
		var lines []string
		for _, l := range format.Wrap("Requests are kept in .http files, which JetBrains' editors and VS Code read too, so a team can share them. Learn (5) says how to write tests and environments.", in) {
			lines = append(lines, style.S.Subtle.Render(l))
		}
		return widget.Card("Saved requests", "", lines, w, h, m.inside)
	}
	mask := m.opts.Session.Mask
	if it.q == nil {
		return widget.Card(safe(mask, it.f.Path, 200), "", m.fileLines(it.f, in), w, h, m.inside)
	}
	c, tested := m.cases[it.q]
	r := m.responses[it.q]
	if !tested || c.OK() {
		if r != nil {
			return r.draw(m.looks[tabSaved], w, h, m.inside)
		}
		return widget.Card(safe(mask, it.q.Label(), 200), style.S.Muted.Render("not sent yet"), m.sourceLines(it.q, in), w, h, m.inside)
	}
	var lines []string
	problems := append(slices.Clone(c.Failures), c.Error, c.Skipped)
	for _, p := range problems {
		if p == "" {
			continue
		}
		for i, l := range format.Wrap(p, max(1, in-2)) {
			lead := "  "
			if i == 0 {
				lead = style.FG(style.C.Red).Render("✗ ")
			}
			lines = append(lines, lead+style.S.Text.Render(l))
		}
	}
	if r == nil {
		return widget.Card(safe(mask, it.q.Label(), 200), "", lines, w, h, m.inside)
	}
	top := min(len(lines), max(1, h/4)) + widget.CardChrome
	return layout.Stack(widget.Card("Not as expected", "", lines, w, top, false), r.draw(m.looks[tabSaved], w, h-top-layout.GapY, m.inside))
}

func (m Model) fileLines(f *httpfile.File, w int) []string {
	out := []string{style.S.Subtle.Render(count(len(f.Requests), "request") + ". t sends all, and checks what they expect."), ""}
	env := m.env
	if env == "" {
		env = "none"
	}
	out = append(out, style.S.Muted.Render("environment  ")+style.S.Text.Render(safe(m.opts.Session.Mask, env, 100))+style.S.Muted.Render("   v chooses another"))
	for _, p := range append(slices.Clone(f.Warnings), m.project.Problems...) {
		out = append(out, "")
		for i, l := range format.Wrap(safe(m.opts.Session.Mask, p, 500), max(1, w-2)) {
			lead := "  "
			if i == 0 {
				lead = style.FG(style.C.Yellow).Render("▲ ")
			}
			out = append(out, lead+style.S.Subtle.Render(l))
		}
	}
	return out
}

func count(n int, what string) string {
	if n != 1 {
		what += "s"
	}
	return fmt.Sprintf("%d %s", n, what)
}

var onlyVariable = regexp.MustCompile(`^([A-Za-z]+ )?\{\{[^{}]*\}\}$`)

// sourceLines is a saved request as it is written, with {{names}}.
func (m Model) sourceLines(q *httpfile.Request, w int) []string {
	mask := m.opts.Session.Mask
	var out []string
	add := func(st lipgloss.Style, s string) {
		for _, l := range format.Wrap(s, max(1, w)) {
			out = append(out, st.Render(l))
		}
	}
	if q.Curl != "" {
		for l := range strings.SplitSeq(q.Curl, "\n") {
			add(style.S.Text, safe(mask, l, 2000))
		}
	} else {
		add(style.S.Bold, safe(mask, q.Method+" "+q.URL, 2000))
		for _, h := range q.Headers {
			v := h.Value
			if !onlyVariable.MatchString(v) { // a name is no secret
				v = mask.Value(h.Name, v)
			}
			add(style.S.Text, safe(mask, h.Name+": "+v, 2000))
		}
		if len(q.Body) > 0 {
			out = append(out, "")
			for _, l := range strings.Split(mask.Body(strings.Join(q.Body[:min(len(q.Body), 200)], "\n")), "\n") {
				add(style.S.Subtle, safe(mask, l, 2000))
			}
		}
	}
	if len(q.Expect) > 0 {
		out = append(out, "", style.S.Title.Render("It expects"))
		for _, e := range q.Expect {
			add(style.S.Subtle, "· "+safe(mask, e.Text, 500))
		}
	}
	return out
}

func (m Model) viewWhy(w, h int) string {
	r := m.latest
	if r == nil {
		var lines []string
		for _, l := range format.Wrap("Send a request (1), and this view says where its time went, or what failed. Then p asks plumb about the way to the server.", widget.CardInner(w)) {
			lines = append(lines, style.S.Subtle.Render(l))
		}
		return widget.Card("Why", "", lines, w, h, true)
	}
	if w < wide {
		in := widget.CardInner(w)
		lines := append(m.whyLines(r, in), "", style.S.Title.Render("The way there"), "")
		lines = append(lines, m.layerLines(r, in)...)
		return widget.Card("Why", style.S.Muted.Render(r.facts()), scrolled(lines, m.whyOff, widget.CardBody(h)), w, h, true)
	}
	ws := layout.Split(w, 0.55, 0.45)
	return layout.Row(
		widget.Card("This request", style.S.Muted.Render(r.facts()), scrolled(m.whyLines(r, widget.CardInner(ws[0])), m.whyOff, widget.CardBody(h)), ws[0], h, true),
		widget.Card("The way there", style.S.Muted.Render("plumb"), m.layerLines(r, widget.CardInner(ws[1])), ws[1], h, false))
}

func scrolled(lines []string, off, rows int) []string {
	return lines[max(0, min(off, len(lines)-rows)):]
}

// whyMax is how far the Why view scrolls.
func (m Model) whyMax() int {
	if m.latest == nil {
		return 0
	}
	w, h := chrome.BodySize(m.w, m.h)
	in := widget.CardInner(w)
	n := 0
	if w < wide {
		n = len(m.whyLines(m.latest, in)) + 3 + len(m.layerLines(m.latest, in))
	} else {
		n = len(m.whyLines(m.latest, widget.CardInner(layout.Split(w, 0.55, 0.45)[0])))
	}
	return max(0, n-widget.CardBody(h))
}

func (m Model) whyLines(r *response, w int) []string {
	name, c := r.headline()
	out := []string{style.FG(c).Bold(true).Render(name), ""}
	for _, l := range format.Wrap(r.verdict.Summary, w) {
		out = append(out, style.S.Text.Render(l))
	}
	out = append(out, "", phaseBar(r.verdict.Phases, w), "")
	out = append(out, phaseLines(r.verdict.Phases, w, true)...)
	for _, f := range r.verdict.Findings {
		out = append(out, "")
		out = append(out, findingLines(mark(f.Level), f.Title, f.Detail, w)...)
	}
	return out
}

func findingLines(mark, title, detail string, w int) (out []string) {
	for i, l := range format.Wrap(title, max(1, w-2)) {
		lead := "  "
		if i == 0 {
			lead = mark + " "
		}
		out = append(out, lead+style.S.Text.Render(l))
	}
	if detail != "" {
		for _, l := range format.Wrap(detail, max(1, w-2)) {
			out = append(out, "  "+style.S.Muted.Render(l))
		}
	}
	return out
}

func (m Model) layerLines(r *response, w int) (out []string) {
	say := func(st lipgloss.Style, s string) {
		for _, l := range format.Wrap(s, max(1, w)) {
			out = append(out, st.Render(l))
		}
	}
	switch {
	case r.reportErr != "":
		say(style.S.Subtle, r.reportErr)
		return out
	case r.report == nil:
		say(style.S.Subtle, "Press p, and plumb measures every layer below HTTP: this machine, DNS, the path, TCP and TLS.")
		out = append(out, "")
		say(style.S.Muted, "It is told the scheme, host, port and path, never the query or a login.")
		return out
	}
	say(style.S.Text, r.report.Summary)
	out = append(out, "")
	say(style.S.Muted, plumb.Note)
	out = append(out, "")
	for _, l := range r.report.Layers {
		out = append(out, layerMark(l.Status)+" "+style.S.Subtle.Render(layout.Fit(l.Name, 7))+style.S.Text.Render(format.Truncate(l.Headline, max(1, w-9))))
	}
	for _, f := range r.report.Findings {
		out = append(out, "")
		out = append(out, findingLines(layerMark(f.Status), f.Title, f.Detail, w)...)
	}
	return out
}

// topic is the Learn page about what is on screen.
func (m Model) topic() string {
	if r := m.shown(); r != nil {
		for _, f := range r.verdict.Findings {
			return f.Topic
		}
		if m.tab != tabWhy {
			return []string{explain.TopicBodies, explain.TopicCaching, explain.TopicMethods, explain.TopicTiming, explain.TopicTLS}[m.looks[min(int(m.tab), 2)].part]
		}
		return explain.TopicTiming
	}
	if m.tab == tabSaved {
		return topicFiles
	}
	return explain.TopicMethods
}
