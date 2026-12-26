package ui

import (
	"slices"
	"strings"

	"github.com/arthurdaquinosilva/parley/internal/request"
	"github.com/arthurdaquinosilva/parley/internal/show"
)

// completion is what tab offers for the word before the cursor. Pressing
// tab again takes the next one.
type completion struct {
	list    []string
	at      int
	from    int // the column where the word starts
	version int // of the editor, right after the last one was put in
}

var headerNames = []string{"Accept:", "Accept-Encoding:", "Accept-Language:", "Authorization:", "Cache-Control:", "Content-Type:", "Cookie:", "If-Match:",
	"If-Modified-Since:", "If-None-Match:", "Origin:", "Range:", "Referer:", "User-Agent:", "X-Api-Key:", "X-Request-Id:"}

var headerValues = map[string][]string{
	"accept:":        {"application/json", "text/html", "text/event-stream", "*/*"},
	"content-type:":  {"application/json", "application/x-www-form-urlencoded", "text/plain", "application/xml"},
	"authorization:": {"Bearer", "Basic"},
	"cache-control:": {"no-cache", "no-store"},
}

// candidates are the ways to go on with the word that ends at the cursor,
// and the column it starts at.
func (m *Model) candidates() ([]string, int) {
	row, col := m.editor.Cursor()
	line := []rune(m.editor.Line(row))
	before := string(line[:col])
	start := strings.LastIndexAny(before, " \t") + 1
	word := strings.TrimLeft(before[start:], `'"`)
	from := len([]rune(before)) - len([]rune(word))
	first := row == 0 && strings.TrimSpace(before[:start]) == ""

	var all []string
	if i := strings.LastIndexByte(word, '$'); i >= 0 && !strings.ContainsAny(word[i+1:], "/:=&?.-") {
		from += len([]rune(word[:i]))
		word = word[i:]
		for _, n := range m.names {
			all = append(all, "$"+n)
		}
	} else if name, value, ok := strings.Cut(word, ":"); ok && headerValues[strings.ToLower(name)+":"] != nil {
		from += len([]rune(name)) + 1
		word = value
		all = headerValues[strings.ToLower(name)+":"]
	} else {
		switch {
		case strings.HasPrefix(word, "-"):
			all = request.OptionNames()
		case first:
			all = append([]string{"GET", "POST", "PUT", "PATCH", "DELETE", "HEAD", "OPTIONS", "curl"}, m.urls()...)
		case word != "":
			all = append(m.urls(), headerNames...)
		}
	}
	var out []string
	for _, c := range all {
		if len(c) > len(word) && strings.EqualFold(c[:len(word)], word) && !slices.Contains(out, c) {
			if out = append(out, c); len(out) == 20 {
				break
			}
		}
	}
	return out, from
}

// urls are those of the history, without their queries.
func (m *Model) urls() []string {
	var out []string
	for _, e := range m.entries[:min(len(m.entries), 200)] {
		if r, err := request.Parse(e.Request); err == nil {
			u, _, _ := strings.Cut(string(r.URL), "?")
			u = strings.TrimPrefix(u, "https://")
			if !slices.Contains(out, u) && !strings.ContainsAny(u, "•'\" $") {
				out = append(out, u)
			}
		}
	}
	return out
}

// complete puts in the first candidate, or the next one, and reports
// whether there was any.
func (m *Model) complete() bool {
	c := &m.comp
	if len(c.list) > 0 && c.version == m.editor.Version() {
		c.at = (c.at + 1) % len(c.list)
	} else {
		list, from := m.candidates()
		if len(list) == 0 {
			return false
		}
		*c = completion{list: list, from: from}
	}
	m.editor.Replace(c.from, c.list[c.at])
	c.version = m.editor.Version()
	return true
}

// describe is a request in a few words, without its secrets.
func (m *Model) describe(r request.Request) string {
	masked, _ := m.opts.Session.Mask.Request(r)
	return show.OneLine(m.opts.Session.Mask.Text(show.Short(masked)), 200)
}
