package editor

import (
	"fmt"
	"strings"
	"unicode"

	"github.com/charmbracelet/lipgloss"
	"github.com/mattn/go-runewidth"

	"github.com/arthurdaquinosilva/tuikit/layout"
	"github.com/arthurdaquinosilva/tuikit/style"
)

// ViewOptions say how to draw the editor.
type ViewOptions struct {
	Focused     bool // draw the cursor
	Placeholder string
}

// What each colour means in the editor: methods purple, options and the
// names of headers and fields cyan, strings teal, variables orange.
type class int

const (
	cText class = iota
	cMethod
	cName
	cString
	cVariable
	cPunct
	cSelect
	classCount
)

func styles() [classCount]lipgloss.Style {
	sel := lipgloss.NewStyle().Background(style.C.SelectBg).Foreground(style.C.Text)
	if style.Mono() {
		sel = lipgloss.NewStyle().Reverse(true)
	}
	return [classCount]lipgloss.Style{
		cSelect:   sel,
		cText:     style.S.Text,
		cMethod:   style.FG(style.C.Purple).Bold(true),
		cName:     style.FG(style.C.Cyan),
		cString:   style.FG(style.C.Teal),
		cVariable: style.FG(style.C.Orange).Bold(style.Mono()),
		cPunct:    style.S.Subtle,
	}
}

// classes returns, for each line, the class of each rune.
func (e *Editor) classes() [][]class {
	out := make([][]class, len(e.lines))
	quote := rune(0)  // open since an earlier line, perhaps
	word, url := 0, 1 // the URL is the first word, or the second after a method
	for i, l := range e.lines {
		c := make([]class, len(l))
		out[i] = c
		for j := 0; j < len(l); {
			r := l[j]
			start := j
			switch {
			case quote == 0 && (r == ' ' || r == '\t'):
				j++
				continue
			case quote == 0:
				word++
			}
			// A word, up to a space outside quotes.
			sep := false
			for ; j < len(l) && (quote != 0 || l[j] != ' ' && l[j] != '\t'); j++ {
				r = l[j]
				switch {
				case r == '\\' && quote != '\'':
					c[j] = cPunct
					if j+1 < len(l) {
						j++
						c[j] = cText
						if quote != 0 {
							c[j] = cString
						}
					}
					continue
				case quote != 0:
					c[j] = cString
					if r == quote {
						quote = 0
						continue
					}
				case r == '\'' || r == '"':
					quote, c[j] = r, cString
					continue
				case !sep && j > start && word > url && l[start] != '-' && (r == '=' || r == ':'):
					for k := start; k < j; k++ {
						c[k] = cName
					}
					c[j], sep = cPunct, true
					if j+1 < len(l) && l[j+1] == '=' { // := and ==
						j++
						c[j] = cPunct
					}
					continue
				}
				if r == '$' {
					end := j + 1
					brace := end < len(l) && l[end] == '{'
					if brace {
						end++
					}
					from := end
					for end < len(l) && (l[end] == '_' || l[end] < 128 && (unicode.IsLetter(l[end]) || end > from && unicode.IsDigit(l[end]))) {
						end++
					}
					if end > from && (!brace || end < len(l) && l[end] == '}') {
						if brace {
							end++
						}
						for ; j < end; j++ {
							c[j] = cVariable
						}
						j--
					}
				}
			}
			switch w := string(l[start:j]); {
			case word == 1 && (w == "curl" || strings.Trim(w, "ABCDEFGHIJKLMNOPQRSTUVWXYZ") == ""):
				for k := start; k < j; k++ {
					c[k] = cMethod
				}
				url = 2
				if w == "curl" {
					url = 1 << 30 // no items follow
				}
			case strings.HasPrefix(w, "-") && len(w) > 1:
				for k := start; k < j && l[k] != '='; k++ {
					c[k] = cName
				}
			}
		}
	}
	return out
}

// gutter is the width of the line numbers and the space after them.
func (e *Editor) gutter() int { return len(fmt.Sprint(len(e.lines))) + 2 }

// row is a part of a line that fits on one row of the screen.
type row struct{ line, from, to int }

// rows breaks the lines into rows of at most w cells, after a space where
// there is one.
func (e *Editor) rows(w int) []row {
	var out []row
	for i, l := range e.lines {
		from, x, space := 0, 0, 0
		for j, r := range l {
			rw := runewidth.RuneWidth(r)
			hangs := r == ' ' && x == w && j < len(l)-1 // the cell for the cursor is free
			if x+rw > w && j > from && !hangs {
				to := j
				if space > from {
					to = space
				}
				out = append(out, row{i, from, to})
				from, x = to, runewidth.StringWidth(string(l[to:j]))
			}
			x += rw
			if r == ' ' {
				space = j + 1
			}
		}
		out = append(out, row{i, from, len(l)})
	}
	return out
}

// cursorRow is the row the cursor is on.
func (e *Editor) cursorRow(rows []row) int {
	at := 0
	for i, r := range rows {
		if r.line == e.row && r.from <= e.col {
			at = i
		}
	}
	return at
}

// upDown moves the cursor by d rows of the screen, as the last View broke
// the lines, and keeps its column across shorter rows.
func (e *Editor) upDown(d int) {
	w := e.width
	if w == 0 {
		w = 1 << 30 // not drawn yet
	}
	rows := e.rows(w)
	at := e.cursorRow(rows)
	x := e.col - rows[at].from
	if e.aim.row == e.row && e.aim.col == e.col {
		x = max(x, e.aim.x)
	}
	to := max(0, min(at+d, len(rows)-1))
	if to == at {
		return
	}
	r := rows[to]
	end := r.to
	if r.to < len(e.lines[r.line]) {
		end-- // the place after the last rune is on the next row
	}
	e.row, e.col = r.line, max(r.from, min(r.from+x, end))
	e.want = e.col
	e.aim.row, e.aim.col, e.aim.x = e.row, e.col, x
}

// View draws the editor in w×h cells: line numbers and the text, long lines
// wrapped, scrolled to keep the cursor in view.
func (e *Editor) View(w, h int, o ViewOptions) []string {
	if h <= 0 || w <= 0 {
		return nil
	}
	g := e.gutter()
	e.width = max(1, w-g-1) // one cell is left for the cursor after the end
	rows := e.rows(e.width)
	at := e.cursorRow(rows)
	if at < e.top {
		e.top = at
	}
	if at >= e.top+h {
		e.top = at - h + 1
	}
	e.top = max(0, min(e.top, len(rows)-h))
	e.screenRow = at - e.top
	e.screenCol = g + runewidth.StringWidth(string(e.lines[e.row][rows[at].from:e.col]))
	st := styles()
	cls := e.classes()
	selFrom, selTo, selOK := e.Selection()
	out := make([]string, 0, h)
	for i := e.top; i < min(e.top+h, len(rows)); i++ {
		r := rows[i]
		num := strings.Repeat(" ", g-2)
		if r.from == 0 {
			num = fmt.Sprintf("%*d", g-2, r.line+1)
		}
		numStyle := style.S.Faint
		if r.line == e.row && o.Focused {
			numStyle = style.S.Muted
		}
		sel := [2]int{-1, -1}
		if selOK {
			start := e.lineStart(r.line)
			if a, b := max(selFrom, start), min(selTo, start+len(e.lines[r.line])+1); a < b {
				sel = [2]int{a - start, b - start}
			}
		}
		cur := -1
		if o.Focused && i == at {
			cur = e.col
		}
		out = append(out, numStyle.Render(num)+"  "+e.rowView(r, cls[r.line], st, cur, sel))
	}
	if len(e.lines) == 1 && len(e.lines[0]) == 0 && o.Placeholder != "" {
		out[0] = layout.Fit(out[0], g+1) + style.S.Muted.Render(o.Placeholder)
	}
	for len(out) < h {
		out = append(out, "")
	}
	return out
}

// rowView draws a row; the cursor is before rune cur, unless that is -1.
func (e *Editor) rowView(r row, cls []class, st [classCount]lipgloss.Style, cur int, sel [2]int) string {
	l := e.lines[r.line]
	var b strings.Builder
	start, of := r.from, class(-1)
	flush := func(to int) {
		if to > start {
			b.WriteString(st[of].Render(string(l[start:to])))
		}
		start = to
	}
	for j := r.from; j < r.to; j++ {
		c := cls[j]
		if j >= sel[0] && j < sel[1] {
			c = cSelect
		}
		if c != of || j == cur {
			flush(j)
			of = c
		}
		if j == cur {
			b.WriteString(cursor().Render(string(l[j])))
			start = j + 1
		}
	}
	flush(r.to)
	switch {
	case r.to < len(l):
	case cur == len(l):
		b.WriteString(cursor().Render(" "))
	case sel[1] > len(l):
		b.WriteString(st[cSelect].Render(" ")) // the selected end of the line
	}
	return b.String()
}

func cursor() lipgloss.Style {
	if style.Mono() {
		return lipgloss.NewStyle().Reverse(true)
	}
	return lipgloss.NewStyle().Background(style.C.Accent).Foreground(style.C.DarkFg)
}

// ScreenCursor is where the last View drew the cursor: its row in the
// view, and its column counting the gutter.
func (e *Editor) ScreenCursor() (row, col int) { return e.screenRow, e.screenCol }
