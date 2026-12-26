package ui

import (
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/arthurdaquinosilva/parley/internal/demo"
	"github.com/arthurdaquinosilva/tuikit/chrome"
	"github.com/arthurdaquinosilva/tuikit/style"
	"github.com/arthurdaquinosilva/tuikit/widget"
)

// command is one thing the palette can do.
type command struct {
	name string
	keys string // as shown
	key  string // pressed, after going to tab and leaving the editor
	tab  tab    // where the key works; -1 is anywhere
	do   func(*Model) tea.Cmd
}

const anywhere tab = -1

var commands = []command{
	{name: "Send the request in the editor", keys: "ctrl+r", tab: tabRequest, do: func(m *Model) tea.Cmd { m.switchTab(tabRequest); return m.sendTyped() }},
	{name: "Write a request: go to the editor", keys: "i", key: "i", tab: tabRequest},
	{name: "Clear the editor", keys: "", tab: tabRequest, do: func(m *Model) tea.Cmd { m.switchTab(tabRequest); m.write(""); m.editing = true; return nil }},
	{name: "Save the request in the editor to a .http file", keys: "ctrl+s", tab: tabRequest, do: func(m *Model) tea.Cmd { m.switchTab(tabRequest); m.askSave(); return nil }},
	{name: "Stop what is under way", keys: "esc", do: func(m *Model) tea.Cmd { m.cancel(); return nil }},
	{name: "Copy: as curl, the body, the headers, the diagnosis", keys: "y", key: "y", tab: anywhere},
	{name: "Find in the body", keys: "/", do: func(m *Model) tea.Cmd { m.askFind(); return nil }},
	{name: "Show or hide secrets", keys: "S", key: "S", tab: anywhere},
	{name: "Look at the chosen request of the history", keys: "2 enter", key: "enter", tab: tabHistory},
	{name: "Send a past request again", keys: "2 r", key: "r", tab: tabHistory},
	{name: "Edit a past request", keys: "2 e", key: "e", tab: tabHistory},
	{name: "Mark a past request, to compare with another", keys: "2 space", key: " ", tab: tabHistory},
	{name: "Compare the marked response with this one", keys: "2 d", key: "d", tab: tabHistory},
	{name: "Filter the history", keys: "2 /", key: "/", tab: tabHistory},
	{name: "Forget the history", keys: "", do: func(m *Model) tea.Cmd { m.askClear(); return nil }},
	{name: "Run the chosen saved request", keys: "3 r", key: "r", tab: tabSaved},
	{name: "Test the chosen file: send all, check what they expect", keys: "3 t", key: "t", tab: tabSaved},
	{name: "Choose the environment", keys: "3 v", key: "v", tab: tabSaved},
	{name: "Open the file in your editor", keys: "3 e", key: "e", tab: tabSaved},
	{name: "Read the project's files again", keys: "3 R", key: "R", tab: tabSaved},
	{name: "Ask plumb about the way to the server", keys: "4 p", key: "p", tab: tabWhy},
	{name: "Learn about what is on screen", keys: "w", key: "w", tab: anywhere},
	{name: "Go to Request", keys: "1", key: "1", tab: anywhere},
	{name: "Go to History", keys: "2", key: "2", tab: anywhere},
	{name: "Go to Saved: .http files, environments and tests", keys: "3", key: "3", tab: anywhere},
	{name: "Go to Why: where the time went, what failed", keys: "4", key: "4", tab: anywhere},
	{name: "Go to Learn", keys: "5", key: "5", tab: anywhere},
	{name: "All keys", keys: "?", key: "?", tab: anywhere},
	{name: "Quit", keys: "q", key: "q", tab: anywhere},
}

type palette struct {
	text string
	cur  widget.Cursor
}

// matches are the commands whose name holds every word typed, or whose key
// is what was typed; also the demo's requests.
func (m Model) matches() []command {
	all := append([]command(nil), commands...)
	if m.opts.Demo {
		for _, text := range demo.Requests {
			all = append(all, command{name: "Try " + text, keys: "demo", do: func(m *Model) tea.Cmd {
				m.switchTab(tabRequest)
				m.write(text)
				return m.sendTyped()
			}})
		}
	}
	words := strings.Fields(strings.ToLower(m.palette.text))
	var out, exact []command
	for _, c := range all {
		ok := true
		for _, w := range words {
			ok = ok && strings.Contains(strings.ToLower(c.name), w)
		}
		switch {
		case m.palette.text != "" && c.keys == m.palette.text:
			exact = append(exact, c)
		case ok:
			out = append(out, c)
		}
	}
	return append(exact, out...)
}

func (m Model) paletteKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	p := *m.palette // a copy: the model's is shared with its older copies
	m.palette = &p
	list, rows := m.matches(), m.paletteRows()
	switch msg.Type {
	case tea.KeyEsc, tea.KeyCtrlP:
		m.palette = nil
	case tea.KeyUp, tea.KeyCtrlK:
		p.cur.Move(-1, len(list), rows)
	case tea.KeyDown, tea.KeyCtrlJ:
		p.cur.Move(1, len(list), rows)
	case tea.KeyPgUp:
		p.cur.Move(-rows, len(list), rows)
	case tea.KeyPgDown:
		p.cur.Move(rows, len(list), rows)
	case tea.KeyEnter:
		m.palette = nil
		if p.cur.Pos < len(list) {
			return m.do(list[p.cur.Pos])
		}
	case tea.KeyBackspace:
		if r := []rune(p.text); len(r) > 0 {
			p.text, p.cur = string(r[:len(r)-1]), widget.Cursor{}
		}
	case tea.KeyRunes, tea.KeySpace:
		if len(p.text) < 200 {
			p.text, p.cur = p.text+string(msg.Runes), widget.Cursor{}
		}
	}
	return m, nil
}

// do carries out c, as pressing its key where it works would.
func (m Model) do(c command) (tea.Model, tea.Cmd) {
	m.help, m.learning = false, false
	if c.do != nil {
		cmd := c.do(&m)
		return m, cmd
	}
	if c.tab != anywhere {
		m.switchTab(c.tab)
	}
	m.editing = false // the key is a command here, not text
	k := tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(c.key)}
	if c.key == "enter" {
		k = tea.KeyMsg{Type: tea.KeyEnter}
	}
	return m.handleKey(k)
}

func (m Model) viewPalette(w, h int) string {
	list := m.matches()
	return widget.Table{
		Columns: []widget.Column{{ID: 0, Title: "COMMAND", Width: 20, Flex: true}, {ID: 1, Title: "KEY", Width: 8, Right: true, Prio: 1}},
		Rows:    len(list),
		Cursor:  m.palette.cur,
		Empty:   "No command has those words.",
		Above:   []string{style.S.Key.Render("› ") + style.S.Text.Render(tail(m.palette.text, max(1, w-12))) + cursor(), ""},
		Cell: func(i int, c widget.Column, sel bool) string {
			s, st := list[i].name, style.S.Text
			if c.ID == 1 {
				s, st = list[i].keys, style.S.Key
			}
			if sel {
				return s
			}
			return st.Render(s)
		},
	}.Render("Commands", style.S.Muted.Render("type some of its words"), w, h, true)
}

// paletteRows is how many commands show at once.
func (m Model) paletteRows() int {
	_, bh := chrome.BodySize(m.w, m.h)
	return max(1, widget.TableRows(bh, 2))
}
