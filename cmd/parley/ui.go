package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime/debug"
	"slices"
	"strings"
	"syscall"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/muesli/termenv"

	"github.com/arthurdaquinosilva/parley/internal/config"
	"github.com/arthurdaquinosilva/parley/internal/demo"
	"github.com/arthurdaquinosilva/parley/internal/history"
	"github.com/arthurdaquinosilva/parley/internal/httpfile"
	"github.com/arthurdaquinosilva/parley/internal/request"
	"github.com/arthurdaquinosilva/parley/internal/secret"
	"github.com/arthurdaquinosilva/parley/internal/ui"
)

func (a *app) remembers() bool { return !a.noState && a.file.ShouldRemember() && !a.demo }

// uiOptions connects the UI to this machine, or to the demo.
func (a *app) uiOptions() (ui.Options, error) {
	s := a.session
	o := ui.Options{Version: version, Session: s, Vi: a.file.Vi != nil && *a.file.Vi, Demo: a.demo,
		Copy:    func(text string) { termenv.DefaultOutput().Copy(text) },
		History: s.History.Load, Clear: s.History.Clear, Open: s.Open, Files: a.project, SaveTo: saveTo, Edit: edit}
	if len(a.args) > 0 {
		r, err := request.ParseArgs(a.args)
		if err != nil {
			return o, err
		}
		o.Text = r.Curl()
		if a.args[0] != "curl" && !slices.ContainsFunc(a.args, func(w string) bool { return strings.ContainsAny(w, " \t\n'\"\\&|;<>()`#") }) {
			o.Text = strings.Join(a.args, " ") // as it was typed
		}
	}
	if a.remembers() {
		o.State, _ = config.LoadState(config.StatePath())
	}
	if a.file.Tab != "" {
		o.State.Tab = a.file.Tab
	}
	if a.tab != "" {
		o.State.Tab = a.tab
	}
	if a.file.Env != "" {
		o.State.Env = a.file.Env
	}
	if a.env != "" {
		o.State.Env = a.env
	}
	o.Variables = func() (names []string) {
		for _, e := range os.Environ() {
			n, _, _ := strings.Cut(e, "=")
			names = append(names, n)
		}
		for n := range s.Vars.Dotenv {
			names = append(names, n)
		}
		slices.Sort(names)
		return slices.Compact(names)
	}
	if !a.demo {
		return o, nil
	}
	// The demo reads and writes nothing of this machine.
	o.History = func() ([]history.Entry, error) { return a.demoServer.History(), nil }
	o.Clear = func() error { return errors.New("the demo has no history of its own") }
	o.Variables = func() []string { return []string{"DEMO_PASSWORD"} }
	o.SaveTo = func(string, string, string) (string, error) { return "", errors.New("the demo saves nothing") }
	o.Edit = nil
	file, err := httpfile.Parse("shop.http", demo.File)
	if err != nil {
		return o, err
	}
	o.Files = func() ui.Project { return ui.Project{Files: []*httpfile.File{file}, Environments: demo.Environments()} }
	o.Open = func(f *httpfile.File, env string) (*httpfile.Runner, []string, error) {
		e, err := httpfile.Pick(demo.Environments(), env)
		if err != nil {
			return nil, nil, err
		}
		return s.Runner(f, e, demo.Environments(), s.Vars), nil, nil
	}
	if o.Text == "" {
		o.Text = demo.Requests[0]
	}
	return o, nil
}

// project reads the .http files below this folder.
func (a *app) project() ui.Project {
	var p ui.Project
	paths, err := httpfile.List(".")
	if err != nil {
		p.Problems = append(p.Problems, err.Error())
	}
	for _, path := range paths {
		f, err := httpfile.Load(path)
		if err != nil {
			p.Problems = append(p.Problems, err.Error())
			continue
		}
		p.Files = append(p.Files, f)
	}
	envs, warning, err := httpfile.LoadEnvironments(".")
	if err != nil {
		p.Problems = append(p.Problems, err.Error())
	}
	if warning != "" {
		p.Problems = append(p.Problems, warning)
	}
	p.Environments = envs
	return p
}

func saveTo(file, name, text string) (string, error) {
	r, err := request.Parse(text)
	if err != nil {
		return "", err
	}
	if ext := filepath.Ext(file); ext != ".http" && ext != ".rest" {
		file += ".http"
	}
	return file, httpfile.Save(file, name, r)
}

// edit opens a file in $VISUAL or $EDITOR, at a line where the editor
// understands +LINE.
func edit(path string, line int) tea.Cmd {
	words := strings.Fields(or(os.Getenv("VISUAL"), os.Getenv("EDITOR")))
	if len(words) == 0 {
		words = []string{"vi"}
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return func() tea.Msg { return ui.EditedMsg{Err: err} }
	}
	switch filepath.Base(words[0]) {
	case "vi", "vim", "nvim", "nano", "emacs", "micro", "kak", "joe":
		words = append(words, fmt.Sprintf("+%d", line))
	}
	return tea.ExecProcess(exec.Command(words[0], append(words[1:], abs)...), func(err error) tea.Msg { return ui.EditedMsg{Err: err} })
}

func (a *app) runUI() int {
	if !a.inTTY || !a.outTTY {
		a.say("the UI needs a terminal. To send a request: parley GET example.com (see parley --help)")
		return exitUsage
	}
	o, err := a.uiOptions()
	if err != nil {
		a.say("%v", err)
		return exitUsage
	}
	progOpts := []tea.ProgramOption{tea.WithAltScreen()}
	if !a.noMouse {
		progOpts = append(progOpts, tea.WithMouseCellMotion())
	}
	var crash string
	m := ui.New(o)
	defer m.Close()
	prog := tea.NewProgram(guarded{m, &crash, a.mask}, progOpts...)
	hup := make(chan os.Signal, 1)
	signal.Notify(hup, syscall.SIGHUP, syscall.SIGTERM)
	defer signal.Stop(hup)
	go func() {
		<-hup
		prog.Quit()
	}()
	last, err := prog.Run()
	if err != nil {
		a.say("%v", err)
		a.sayCrash(crash)
		return exitNoResponse
	}
	if g, ok := last.(guarded); ok {
		g.Close()
		if a.remembers() {
			if err := config.SaveState(config.StatePath(), g.Session()); err != nil {
				a.say("the view was not saved: %v", err)
			}
		}
	}
	return exitOK
}

// guarded writes a crash report when the UI panics, and lets the panic go
// on to Bubble Tea, which puts the terminal back.
type guarded struct {
	ui.Model
	report *string // where the report was written, for runUI to say
	mask   func() *secret.Mask
}

func (g guarded) Init() tea.Cmd { return g.guard(g.Model.Init()) }

func (g guarded) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	defer g.recover()
	m, cmd := g.Model.Update(msg)
	g.Model = m.(ui.Model)
	return g, g.guard(cmd)
}

func (g guarded) View() string {
	defer g.recover()
	return g.Model.View()
}

// guard does the same for a command, which runs on a goroutine of its own,
// and for those in the batch it may return.
func (g guarded) guard(cmd tea.Cmd) tea.Cmd {
	if cmd == nil {
		return nil
	}
	return func() tea.Msg {
		defer g.recover()
		msg := cmd()
		if batch, ok := msg.(tea.BatchMsg); ok {
			for i := range batch {
				batch[i] = g.guard(batch[i])
			}
		}
		return msg
	}
}

func (g guarded) recover() {
	if r := recover(); r != nil {
		*g.report = writeCrash(r, debug.Stack(), g.mask())
		panic(r)
	}
}
