// Package ui is parley's terminal interface: a request editor, responses,
// the history, saved requests and the diagnosis, built from tuikit. It
// never waits for the network: sending happens elsewhere, and arrives as
// messages.
package ui

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/charmbracelet/bubbles/viewport"
	tea "github.com/charmbracelet/bubbletea"

	"github.com/arthurdaquinosilva/parley/internal/config"
	"github.com/arthurdaquinosilva/parley/internal/editor"
	"github.com/arthurdaquinosilva/parley/internal/expect"
	"github.com/arthurdaquinosilva/parley/internal/history"
	"github.com/arthurdaquinosilva/parley/internal/httpfile"
	"github.com/arthurdaquinosilva/parley/internal/session"
	"github.com/arthurdaquinosilva/parley/internal/show"
	"github.com/arthurdaquinosilva/tuikit/chrome"
	"github.com/arthurdaquinosilva/tuikit/widget"
)

type tab int

const (
	tabRequest tab = iota
	tabHistory
	tabSaved
	tabWhy
	tabLearn
)

var tabs = []chrome.Tab{{Name: "Request", Short: "Req"}, {Name: "History", Short: "Hist"}, {Name: "Saved", Short: "Saved"}, {Name: "Why", Short: "Why"}, {Name: "Learn", Short: "Learn"}}

// Options are what the UI starts with.
type Options struct {
	Version string
	Session *session.Session
	Text    string // in the editor, to begin with
	State   config.State
	Vi      bool
	Demo    bool
	Now     func() time.Time
	Copy    func(string) // puts text on the clipboard

	// History reads the past requests, Files the project's .http files and
	// their environments, and Open makes a runner for one.
	History func() ([]history.Entry, error)
	Clear   func() error
	Files   func() Project
	Open    func(f *httpfile.File, env string) (*httpfile.Runner, []string, error)
	// SaveTo is where ctrl+s puts a request; it returns the file's path.
	SaveTo func(file, name, request string) (string, error)
	// Edit opens a file at a line in the user's editor; nil: it cannot.
	Edit func(path string, line int) tea.Cmd
	// Variables are the names that $ completes.
	Variables func() []string
}

// Project is what Saved shows.
type Project struct {
	Files        []*httpfile.File
	Environments []*httpfile.Environment
	Problems     []string
}

// look is how a response is looked at: which part, scrolled how far.
type look struct {
	part, off, x int
	find         string
}

// Model is the state of the UI.
type Model struct {
	opts Options
	ctx  context.Context
	stop context.CancelFunc
	w, h int
	tab  tab

	editor  *editor.Editor
	editing bool // keys go to the editor
	comp    completion
	names   []string // for completing $

	resp    *response // of the Request view
	latest  *response // what Why explains
	looks   [3]look   // of Request, History and Saved
	inside  bool      // History, Saved: keys go to the response, not the list
	sending *sending

	entries  []history.Entry
	histErr  string
	hist     widget.Cursor
	filter   string
	histResp *response
	marked   time.Time // the entry to compare with
	diff     []show.Diff

	project   Project
	saved     widget.Cursor
	env       string
	runners   map[string]*httpfile.Runner
	cases     map[*httpfile.Request]expect.Case
	responses map[*httpfile.Request]*response

	whyOff   int
	learn    viewport.Model
	learning bool // a Learn page over another view
	help     bool
	helpOff  int
	palette  *palette
	menu     *menu
	question *question
	input    *input
	problems chan error

	status    string
	statusErr bool
	statusEnd time.Time
}

type question struct {
	msg string
	yes func(*Model) tea.Cmd
	no  func(*Model) tea.Cmd // may be nil
}

type input struct {
	label, text string
	secret      bool
	done        func(*Model, string) tea.Cmd // at enter
	live        func(*Model, string)         // at each key; esc clears
	gone        func(*Model) tea.Cmd         // at esc; may be nil
}

type menu struct {
	title string
	items []widget.MenuItem
	do    []func(*Model) tea.Cmd
	sel   int
}

// New returns a model ready to run.
func New(o Options) Model {
	if o.Now == nil {
		o.Now = time.Now
	}
	m := Model{opts: o, learn: viewport.New(0, 0), editor: editor.New(o.Text), editing: true, env: o.State.Env,
		runners: map[string]*httpfile.Runner{}, cases: map[*httpfile.Request]expect.Case{}, responses: map[*httpfile.Request]*response{}, problems: make(chan error, 8)}
	m.editor.SetVi(o.Vi)
	m.ctx, m.stop = context.WithCancel(context.Background())
	if i := slices.Index(config.Tabs, o.State.Tab); i >= 0 {
		m.tab = tab(i)
	}
	if o.Text != "" {
		m.tab = tabRequest
	}
	if o.Variables != nil {
		m.names = o.Variables()
	}
	problems := m.problems
	o.Session.Problem = func(err error) {
		select {
		case problems <- err:
		default: // enough was said
		}
	}
	return m
}

// Session is what to remember for the next run.
func (m Model) Session() config.State { return config.State{Tab: config.Tabs[m.tab], Env: m.env} }

// Close ends all that the model started.
func (m Model) Close() { m.stop() }

type (
	historyMsg struct {
		entries []history.Entry
		err     error
	}
	projectMsg Project
	problemMsg struct{ err error }
	tickMsg    struct{ from *sending }
	// EditedMsg says that the user's editor was closed.
	EditedMsg struct{ Err error }
)

// Init implements tea.Model.
func (m Model) Init() tea.Cmd { return tea.Batch(m.readHistory(), m.readProject(), m.nextProblem()) }

func (m Model) nextProblem() tea.Cmd {
	return func() tea.Msg {
		select {
		case err := <-m.problems:
			return problemMsg{err}
		case <-m.ctx.Done():
			return nil
		}
	}
}

func (m Model) readHistory() tea.Cmd {
	read := m.opts.History
	return func() tea.Msg {
		e, err := read()
		return historyMsg{e, err}
	}
}

func (m Model) readProject() tea.Cmd {
	read := m.opts.Files
	return func() tea.Msg { return projectMsg(read()) }
}

// Update implements tea.Model.
func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.w, m.h = msg.Width, msg.Height
		m.sizeLearn()
	case historyMsg:
		m.takeHistory(msg)
	case projectMsg:
		m.takeProject(Project(msg))
	case problemMsg:
		m.say(msg.err.Error(), true)
		return m, m.nextProblem()
	case EditedMsg:
		if msg.Err != nil {
			m.say("the editor: "+msg.Err.Error(), true)
		}
		return m, m.readProject()
	case eventMsg:
		if msg.from != m.sending {
			return m, nil // of a request that was given up
		}
		return m, m.takeEvent(msg.event)
	case tickMsg:
		if msg.from == m.sending && m.sending != nil {
			return m, tick(m.sending) // draws the time that passes
		}
	case tea.KeyMsg:
		return m.handleKey(msg)
	case tea.MouseMsg:
		return m.handleMouse(msg)
	}
	return m, nil
}

func (m *Model) takeHistory(msg historyMsg) {
	m.entries, m.histErr = msg.entries, ""
	if msg.err != nil && !errors.Is(msg.err, context.Canceled) {
		m.histErr = msg.err.Error()
	}
	m.pickHistory()
}

func (m *Model) takeProject(p Project) {
	m.project = p
	m.runners = map[string]*httpfile.Runner{} // the files may have changed
	m.cases, m.responses = map[*httpfile.Request]expect.Case{}, map[*httpfile.Request]*response{}
	if _, err := httpfile.Pick(p.Environments, m.env); err != nil {
		m.env = ""
	}
	if m.env == "" && len(p.Environments) > 0 && !p.Environments[0].Production {
		m.env = p.Environments[0].Name
	}
	m.saved.Move(0, len(m.items()), m.savedRows())
}

func (m *Model) say(s string, bad bool) {
	m.status, m.statusErr, m.statusEnd = safe(m.opts.Session.Mask, s, 300), bad, m.opts.Now().Add(6*time.Second)
}
