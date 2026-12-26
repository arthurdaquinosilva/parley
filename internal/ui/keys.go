package ui

import (
	"encoding/json"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/arthurdaquinosilva/parley/internal/clean"
	"github.com/arthurdaquinosilva/parley/internal/request"
	"github.com/arthurdaquinosilva/parley/internal/show"
	"github.com/arthurdaquinosilva/tuikit/chrome"
	"github.com/arthurdaquinosilva/tuikit/style"
	"github.com/arthurdaquinosilva/tuikit/widget"
)

var helpGroups = []chrome.Group{
	{Title: "General", Items: []chrome.Binding{
		{Keys: "1 – 5", Desc: "Request · History · Saved · Why · Learn"},
		{Keys: "tab", Desc: "next view (in the editor: complete)"},
		{Keys: "ctrl+p", Desc: "find a command by name"},
		{Keys: "w", Desc: "the Learn page about what is on screen"},
		{Keys: "y", Desc: "copy: curl, body, headers, diagnosis"},
		{Keys: "S", Desc: "show or hide secrets"},
		{Keys: "?", Desc: "toggle this help"},
		{Keys: "q ctrl+c", Desc: "quit"},
	}},
	{Title: "Writing a request", Items: []chrome.Binding{
		{Keys: "i", Desc: "go to the editor"},
		{Keys: "ctrl+r", Desc: "send"},
		{Keys: "ctrl+s", Desc: "save to a .http file"},
		{Keys: "ctrl+z", Desc: "undo"},
		{Keys: "esc", Desc: "leave the editor; stop a request"},
	}},
	{Title: "A response", Items: []chrome.Binding{
		{Keys: "←→ h l", Desc: "body · headers · sent · time · certificate"},
		{Keys: "↑↓ pgup", Desc: "scroll"},
		{Keys: "home end", Desc: "first · last line"},
		{Keys: "< >", Desc: "see the end of long lines"},
		{Keys: "/ n N", Desc: "find in the body · next · previous"},
		{Keys: "r", Desc: "send again"},
	}},
	{Title: "History", Items: []chrome.Binding{
		{Keys: "enter", Desc: "look at the response (esc: back)"},
		{Keys: "r", Desc: "send it again"},
		{Keys: "e", Desc: "edit it"},
		{Keys: "space d", Desc: "mark one · compare it with another"},
		{Keys: "/", Desc: "filter"},
	}},
	{Title: "Saved", Items: []chrome.Binding{
		{Keys: "r", Desc: "run a request, and those it needs"},
		{Keys: "t", Desc: "test the file"},
		{Keys: "v", Desc: "choose the environment"},
		{Keys: "e", Desc: "open the file in $EDITOR"},
		{Keys: "R", Desc: "read the files again"},
	}},
	{Title: "Why", Items: []chrome.Binding{
		{Keys: "p", Desc: "ask plumb about the way to the server"},
	}},
}

func helpNote() []string {
	return []string{style.S.Muted.Render("Nothing is sent while you type. Learn (5) explains HTTP, and what parley shows.")}
}

func (m Model) handleKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	k := msg.String()
	if k == "ctrl+c" {
		m.stop()
		return m, tea.Quit
	}
	switch {
	case m.question != nil:
		q := m.question
		m.question = nil
		if k == "y" || k == "enter" && q.no == nil { // enter does not agree to production
			return m, q.yes(&m)
		}
		if q.no != nil {
			return m, q.no(&m)
		}
		return m, nil
	case m.input != nil:
		return m.inputKey(msg)
	case m.palette != nil:
		return m.paletteKey(msg)
	case m.menu != nil:
		return m.menuKey(k)
	}
	if k == "ctrl+p" {
		m.palette = &palette{}
		return m, nil
	}
	if m.typing() {
		return m.editorKey(msg)
	}
	switch k {
	case "q":
		m.stop()
		return m, tea.Quit
	case "?":
		m.help, m.helpOff = !m.help, 0
		return m, nil
	case "1", "2", "3", "4", "5":
		m.switchTab(tab(k[0] - '1'))
		return m, m.arrive()
	case "tab":
		m.switchTab((m.tab + 1) % tab(len(tabs)))
		return m, m.arrive()
	case "shift+tab":
		m.switchTab((m.tab + tab(len(tabs)) - 1) % tab(len(tabs)))
		return m, m.arrive()
	}
	if m.help {
		bw, bh := chrome.BodySize(m.w, m.h)
		top := max(0, len(chrome.HelpLines(helpGroups, helpNote(), bw))-widget.CardBody(bh))
		switch k {
		case "esc":
			m.help = false
		case "up", "k":
			m.helpOff = max(0, m.helpOff-1)
		case "down", "j":
			m.helpOff = min(m.helpOff+1, top)
		case "pgdown", "end":
			m.helpOff = top
		case "pgup", "home":
			m.helpOff = 0
		}
		return m, nil
	}
	if m.learning || m.tab == tabLearn {
		switch k {
		case "esc", "w":
			m.learning = false
		case "home", "g":
			m.learn.GotoTop()
		case "end", "G":
			m.learn.GotoBottom()
		case "up", "down", "k", "j", "pgup", "pgdown":
			var cmd tea.Cmd
			m.learn, cmd = m.learn.Update(msg)
			return m, cmd
		}
		return m, nil
	}
	switch k {
	case "w":
		m.openLearn(m.topic())
		return m, nil
	case "y":
		m.askCopy()
		return m, nil
	case "S":
		m.toggleSecrets()
		return m, nil
	case "ctrl+s":
		m.switchTab(tabRequest)
		m.askSave()
		return m, nil
	case "ctrl+r":
		if m.tab == tabRequest {
			return m, m.sendTyped()
		}
	case "esc":
		switch {
		case m.sending != nil:
			m.cancel()
		case m.diff != nil && m.tab == tabHistory:
			m.diff, m.inside = nil, false
		case m.inside:
			m.inside = false
		case m.tab == tabRequest:
			m.looks[tabRequest].find = ""
		case m.tab == tabHistory && m.filter != "":
			m.filter = ""
			m.pickHistory()
		}
		return m, nil
	}
	switch m.tab {
	case tabRequest:
		switch k {
		case "i", "e", "enter":
			m.editing = true
		case "r":
			return m, m.sendTyped()
		case "/":
			m.askFind()
		default:
			_, r := requestLayout(chrome.BodySize(m.w, m.h))
			m.looks[tabRequest].key(k, m.resp, r.w, r.h)
		}
	case tabHistory:
		return m.historyKey(k)
	case tabSaved:
		return m.savedKey(k)
	case tabWhy:
		switch k {
		case "p":
			return m, m.askPlumb()
		case "up", "k":
			m.whyOff = max(0, min(m.whyOff, m.whyMax())-1)
		case "down", "j":
			m.whyOff = min(m.whyMax(), m.whyOff+1)
		case "home", "g", "pgup":
			m.whyOff = 0
		case "end", "G", "pgdown":
			m.whyOff = m.whyMax()
		}
	}
	return m, nil
}

func (m Model) editorKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch k := msg.String(); k {
	case "ctrl+r":
		return m, m.sendTyped()
	case "ctrl+s":
		m.askSave()
		return m, nil
	case "esc":
		if m.editor.WantsEsc() {
			break
		}
		if m.sending != nil {
			m.cancel()
			return m, nil
		}
		m.editing = false
		return m, nil
	case "tab":
		if m.editor.Typing() && m.complete() {
			return m, nil
		}
		m.editing = false
		return m, nil
	}
	e, _ := requestLayout(chrome.BodySize(m.w, m.h))
	if m.editor.Vi() && m.editor.Idle() && msg.String() == "q" {
		m.stop()
		return m, tea.Quit
	}
	m.editor.Key(msg, max(1, widget.CardBody(e.h)-1))
	return m, nil
}

// inner handles the keys of the response beside a list.
func (m *Model) inner(k string) bool {
	if !m.inside {
		return false
	}
	if k == "/" {
		m.askFind()
		return true
	}
	w, h := chrome.BodySize(m.w, m.h)
	_, d := m.listLayout(w, h)
	return m.looks[m.tab].key(k, m.shown(), d.w, d.h)
}

func (m Model) historyKey(k string) (tea.Model, tea.Cmd) {
	list := m.matching()
	if m.diff != nil && m.inside {
		off := &m.looks[tabHistory].off
		_, h := chrome.BodySize(m.w, m.h)
		top := max(0, len(m.diff)-widget.CardBody(h))
		switch k {
		case "up", "k":
			*off = max(0, *off-1)
		case "down", "j":
			*off = min(top, *off+1)
		case "pgup", "home", "g":
			*off = 0
		case "pgdown", "end", "G":
			*off = top
		}
		return m, nil
	}
	if m.inner(k) {
		return m, nil
	}
	if m.hist.Pos >= len(list) && k != "/" {
		return m, nil
	}
	switch k {
	case "/":
		m.input = &input{label: "/", text: m.filter, live: func(m *Model, s string) { m.filter, m.hist = s, widget.Cursor{}; m.pickHistory() },
			done: func(*Model, string) tea.Cmd { return nil }}
	case "enter":
		m.inside, m.looks[tabHistory] = true, look{}
	case "e", "r":
		m.write(list[m.hist.Pos].Request)
		m.switchTab(tabRequest)
		if k == "r" {
			return m, m.sendTyped()
		}
		m.editing = true
	case " ":
		if t := list[m.hist.Pos].Time; m.marked.Equal(t) {
			m.marked = m.marked.AddDate(-1000, 0, 0) // none
		} else {
			m.marked = t
		}
	case "d":
		for _, e := range m.entries {
			if e.Time.Equal(m.marked) {
				old, now := e.Exchange, list[m.hist.Pos].Exchange
				if old.Started.After(now.Started) {
					old, now = now, old
				}
				m.diff, m.inside, m.looks[tabHistory] = show.Compare(old, now), true, look{}
				return m, nil
			}
		}
		m.say("mark one with space, choose another, then press d", true)
	default:
		if listKey(&m.hist, k, len(list), m.histRows()) {
			m.looks[tabHistory].off = 0
			m.pickHistory()
		}
	}
	return m, nil
}

func (m Model) savedKey(k string) (tea.Model, tea.Cmd) {
	if m.inner(k) {
		return m, nil
	}
	if k == "R" {
		return m, m.readProject()
	}
	if k == "v" {
		m.askEnvironment()
		return m, nil
	}
	it, ok := m.item()
	if !ok {
		return m, nil
	}
	switch k {
	case "r":
		if it.q == nil {
			m.say("choose a request in the file; t tests them all", false)
			return m, nil
		}
		return m, m.runSaved(it.f, it.q)
	case "t":
		return m, m.testFile(it.f)
	case "enter":
		m.inside = true
	case "e":
		line := 1
		if it.q != nil {
			line = it.q.Line
		}
		if m.opts.Edit == nil {
			m.say("there is no file to edit here", true)
			return m, nil
		}
		return m, m.opts.Edit(it.f.Path, line)
	default:
		if listKey(&m.saved, k, len(m.items()), m.savedRows()) {
			m.looks[tabSaved].off = 0
		}
	}
	return m, nil
}

// listKey moves the cursor of a list of n rows, of which rows show.
func listKey(c *widget.Cursor, k string, n, rows int) bool {
	d := 0
	switch k {
	case "up", "k":
		d = -1
	case "down", "j":
		d = 1
	case "pgup":
		d = -rows
	case "pgdown":
		d = rows
	case "home", "g":
		d = -n
	case "end", "G":
		d = n
	default:
		return false
	}
	c.Move(d, n, max(rows, 1))
	return true
}

// write puts a request in the editor; undo brings back what was there.
func (m *Model) write(text string) {
	m.editor.ReplaceRange(0, len(m.editor.Text()), text)
	m.editor.SetOffset(len(text))
	m.comp = completion{}
}

func (m *Model) switchTab(t tab) {
	m.help, m.learning, m.inside, m.diff = false, false, false, nil
	m.tab = t
}

// arrive refreshes what a view shows.
func (m *Model) arrive() tea.Cmd {
	if m.tab == tabHistory {
		return m.readHistory()
	}
	return nil
}

func (m *Model) askFind() {
	at := min(int(m.tab), 2)
	if m.shown() == nil {
		return
	}
	m.input = &input{label: "find", text: m.looks[at].find, done: func(m *Model, s string) tea.Cmd {
		lk := &m.looks[at]
		lk.find = s
		if r := m.shown(); s != "" && r != nil {
			lk.off--
			if !lk.next(r, 1) {
				lk.off = max(0, lk.off)
				m.say("the body does not have that", true)
			}
			lk.off = max(0, lk.off)
		}
		return nil
	}}
}

func (m *Model) askSave() {
	text := strings.TrimSpace(m.editor.Text())
	if _, err := request.Parse(text); err != nil {
		m.say(err.Error(), true)
		return
	}
	file := "requests.http"
	if len(m.project.Files) > 0 {
		file = m.project.Files[0].Path
	}
	m.input = &input{label: "save as FILE:NAME", text: file + ":", done: func(m *Model, s string) tea.Cmd {
		i := strings.LastIndexByte(s, ':')
		if i < 1 || i == len(s)-1 {
			m.say("it needs a file and a name, such as api.http:login", true)
			return nil
		}
		path, err := m.opts.SaveTo(s[:i], s[i+1:], text)
		if err != nil {
			m.say(err.Error(), true)
			return nil
		}
		m.say("saved in "+path, false)
		return m.readProject()
	}}
}

func (m *Model) askClear() {
	m.question = &question{msg: "Forget all past requests?", yes: func(m *Model) tea.Cmd {
		if err := m.opts.Clear(); err != nil {
			m.say(err.Error(), true)
		}
		return m.readHistory()
	}}
}

func (m *Model) askEnvironment() {
	if len(m.project.Environments) == 0 {
		m.say("there are no environments: they are in http-client.env.json", false)
		return
	}
	mn := &menu{title: "Environment"}
	for i, e := range m.project.Environments {
		desc := "its variables fill in {{names}}"
		if e.Production {
			desc = "production: parley asks before it writes there"
		}
		if e.Name == m.env {
			mn.sel = i
		}
		mn.items = append(mn.items, widget.MenuItem{Label: safe(m.opts.Session.Mask, e.Name, 60), Desc: desc, Danger: e.Production})
		mn.do = append(mn.do, func(m *Model) tea.Cmd {
			m.env = e.Name
			clear(m.runners) // their responses are another environment's
			return nil
		})
	}
	m.menu = mn
}

func (m *Model) askCopy() {
	r := m.shown()
	mask := m.opts.Session.Mask
	mn := &menu{title: "Copy"}
	add := func(key, label, desc string, text func() string) {
		mn.items = append(mn.items, widget.MenuItem{Key: key, Label: label, Desc: desc})
		mn.do = append(mn.do, func(m *Model) tea.Cmd {
			s, put := text(), m.opts.Copy
			m.say("copied, if the terminal allows it", false)
			return func() tea.Msg { put(s); return nil }
		})
	}
	command := m.editor.Text()
	if list := m.matching(); m.tab == tabHistory && m.hist.Pos < len(list) {
		command = list[m.hist.Pos].Request
	}
	if q, err := request.Parse(command); err == nil && m.tab != tabSaved {
		add("c", "The request as curl", "variables stay names; hidden secrets stay hidden", func() string {
			masked, _ := mask.Request(q)
			return masked.Curl()
		})
	}
	if r != nil {
		add("b", "The body", "as text, without the secrets parley knows", func() string { return mask.Text(string(r.body)) })
		add("h", "The headers", "", func() string {
			var b strings.Builder
			if h := r.safe.Last(); h != nil {
				for _, x := range h.Headers {
					b.WriteString(x.Name + ": " + x.Value + "\n")
				}
			}
			return b.String()
		})
		add("d", "The diagnosis", "the sentence, and what is worth knowing", func() string {
			s := r.verdict.Summary + "\n"
			for _, f := range r.verdict.Findings {
				s += "\n" + f.Title + "\n" + f.Detail + "\n"
			}
			return s
		})
		add("j", "Everything as JSON", "what parley --json prints, without the body", func() string {
			b, err := json.MarshalIndent(mask.Exchange(r.e), "", "  ")
			if err != nil {
				return err.Error()
			}
			return string(b)
		})
	}
	if len(mn.items) == 0 {
		m.say("there is nothing to copy yet", true)
		return
	}
	m.menu = mn
}

func (m Model) menuKey(k string) (tea.Model, tea.Cmd) {
	mn := *m.menu
	m.menu = &mn
	choose := -1
	switch k {
	case "esc", "q":
		m.menu = nil
	case "up", "k":
		mn.sel = max(0, mn.sel-1)
	case "down", "j":
		mn.sel = min(len(mn.items)-1, mn.sel+1)
	case "enter":
		choose = mn.sel
	default:
		for i, it := range mn.items {
			if it.Key != "" && it.Key == k {
				choose = i
			}
		}
	}
	if choose >= 0 {
		m.menu = nil
		return m, mn.do[choose](&m)
	}
	return m, nil
}

// toggleSecrets shows what is hidden, or hides it again.
func (m *Model) toggleSecrets() {
	mask := m.opts.Session.Mask
	mask.Show(!mask.Shown())
	again := func(r *response) *response {
		if r == nil {
			return nil
		}
		n := build(mask, r.e, r.body, r.cut, m.opts.Now())
		n.partial, n.savedAs, n.report, n.reportErr = r.partial, r.savedAs, r.report, r.reportErr
		return n
	}
	old := []*response{m.resp, m.latest, m.histResp}
	for _, r := range m.responses {
		old = append(old, r)
	}
	for _, r := range old {
		m.replace(r, again(r))
	}
	if mask.Shown() {
		m.say("secrets are shown; S hides them. What was not kept in the history stays hidden", false)
	}
}

func (m Model) inputKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	in := *m.input // a copy: the model's is shared with its older copies
	m.input = &in
	switch msg.Type {
	case tea.KeyEsc:
		m.input = nil
		if in.live != nil {
			in.live(&m, "")
		}
		if in.gone != nil {
			return m, in.gone(&m)
		}
		return m, nil
	case tea.KeyEnter:
		m.input = nil
		return m, in.done(&m, in.text)
	case tea.KeyBackspace:
		if r := []rune(in.text); len(r) > 0 {
			in.text = string(r[:len(r)-1])
		}
	case tea.KeyCtrlU:
		in.text = ""
	case tea.KeyRunes, tea.KeySpace:
		if len(in.text) < 2048 {
			if in.secret {
				in.text += string(msg.Runes)
			} else {
				in.text += clean.Text(string(msg.Runes))
			}
		}
	}
	if in.live != nil {
		in.live(&m, in.text)
	}
	return m, nil
}

func (m Model) handleMouse(msg tea.MouseMsg) (tea.Model, tea.Cmd) {
	press := msg.Action == tea.MouseActionPress
	bw, bh := chrome.BodySize(m.w, m.h)
	x, y := msg.X-1, msg.Y-chrome.Top // in the body
	edit, resp := requestLayout(bw, bh)
	list, detail := m.listLayout(bw, bh)
	if m.question != nil || m.input != nil || !press {
		return m, nil
	}
	if msg.Button == tea.MouseButtonWheelUp || msg.Button == tea.MouseButtonWheelDown {
		k := tea.KeyMsg{Type: tea.KeyUp}
		if msg.Button == tea.MouseButtonWheelDown {
			k.Type = tea.KeyDown
		}
		plain := !m.help && !m.learning && m.palette == nil && m.menu == nil
		switch { // the wheel scrolls what is under it
		case plain && m.tab == tabRequest && resp.has(x, y):
			m.looks[tabRequest].key(k.String(), m.resp, resp.w, resp.h)
			return m, nil
		case plain && (m.tab == tabHistory && m.diff == nil || m.tab == tabSaved) && detail.has(x, y):
			m.looks[m.tab].key(k.String(), m.shown(), detail.w, detail.h)
			return m, nil
		}
		return m.handleKey(k)
	}
	if msg.Button != tea.MouseButtonLeft {
		return m, nil
	}
	if msg.Y == chrome.TabRow || msg.Y == chrome.TabRow+1 {
		if i, ok := m.header().TabAt(msg.X, m.w); ok {
			m.palette, m.menu = nil, nil
			m.switchTab(tab(i))
			return m, m.arrive()
		}
		return m, nil
	}
	if m.help || m.learning || m.palette != nil || m.menu != nil {
		return m, nil
	}
	// part chooses the part of a response whose name was clicked.
	part := func(at tab, r rect) {
		if m.shown() == nil {
			return
		}
		row := r.y + widget.CardTop
		if top := splitResponse(r.w, r.h); top > 0 {
			row += top + 1
		}
		if p, ok := partAt(x - r.x - 1 - widget.CardPadX); ok && y == row {
			m.looks[at] = look{part: p}
		}
	}
	switch m.tab {
	case tabRequest:
		switch {
		case edit.has(x, y):
			m.editing = true
		case resp.has(x, y):
			m.editing = false
			part(tabRequest, resp)
		}
	case tabHistory, tabSaved:
		c, n := &m.hist, len(m.matching())
		if m.tab == tabSaved {
			c, n = &m.saved, len(m.items())
		}
		switch {
		case detail.has(x, y):
			m.inside = true
			if m.diff == nil {
				part(m.tab, detail)
			}
		case list.has(x, y):
			m.inside, m.diff = false, nil
			if row := y - widget.CardTop - 1; row >= 0 && row < m.histRows() && c.Offset+row < n {
				if c.Pos == c.Offset+row {
					m.inside = true
				}
				c.Pos = c.Offset + row
				if m.tab == tabHistory {
					m.pickHistory()
				}
			}
		}
	}
	return m, nil
}
