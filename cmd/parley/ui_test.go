package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/arthurdaquinosilva/parley/internal/secret"
	"github.com/arthurdaquinosilva/parley/internal/session"
	"github.com/arthurdaquinosilva/parley/internal/ui"
)

func uiApp(t *testing.T, args ...string) *app {
	t.Helper()
	place(t)
	a := &app{in: strings.NewReader(""), out: new(strings.Builder), err: new(strings.Builder)}
	a.args = args
	a.session = &session.Session{Mask: &secret.Mask{}, Vars: &secret.Vars{}}
	return a
}

// What the UI starts with is what was typed.
func TestUIText(t *testing.T) {
	for _, c := range []struct {
		args []string
		want string
	}{
		{nil, ""},
		{[]string{"POST", "a.dev/login", "user=ada", "password=$PW"}, "POST a.dev/login user=ada password=$PW"},
		{[]string{"a.dev", "name=Ada L"}, `curl https://a.dev -H 'Content-Type: application/json' -H 'Accept: application/json' -d '{"name":"Ada L"}'`},
		{[]string{"curl", "a.dev", "-H", "X: 1"}, "curl https://a.dev -H 'X: 1'"},
	} {
		o, err := uiApp(t, c.args...).uiOptions()
		if err != nil || o.Text != c.want {
			t.Errorf("%q: %q, %v; want %q", c.args, o.Text, err, c.want)
		}
	}
	if _, err := uiApp(t, "a.dev", "-?").uiOptions(); err == nil {
		t.Error("a mistake in the command opens the UI")
	}
}

func TestUIProject(t *testing.T) {
	a := uiApp(t)
	for name, text := range map[string]string{"good.http": "GET https://a.dev\n", "bad.http": "GET https://a.dev\n# @expect nonsense\n", "http-client.env.json": `{"dev": {"a": "1"}}`} {
		if err := os.WriteFile(name, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	p := a.project()
	if len(p.Files) != 1 || len(p.Problems) != 1 || !strings.Contains(p.Problems[0], "bad.http") || len(p.Environments) != 1 {
		t.Errorf("%+v", p)
	}
	path, err := saveTo("new", "ada", "a.dev password=$PW")
	b, _ := os.ReadFile("new.http")
	if err != nil || path != "new.http" || !strings.Contains(string(b), "{{$processEnv PW}}") && !strings.Contains(string(b), "PW") {
		t.Errorf("%s, %v:\n%s", path, err, b)
	}
}

// A panic in the UI, or in what runs beside it, leaves a report without the
// secrets parley knows.
func TestUICrash(t *testing.T) {
	a := uiApp(t)
	a.session.Mask.Add("hunter22")
	for name, crash := range map[string]func(g guarded){
		"command": func(g guarded) { g.guard(func() tea.Msg { panic("with hunter22") })() },
		"batch": func(g guarded) {
			g.guard(func() tea.Msg { return tea.BatchMsg{func() tea.Msg { panic(`with "a body"`) }} })().(tea.BatchMsg)[0]()
		},
	} {
		var report string
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("%s: Bubble Tea has to know of it", name)
				}
			}()
			crash(guarded{ui.Model{}, &report, a.mask})
		}()
		b, err := os.ReadFile(report)
		if err != nil || !strings.Contains(string(b), "panic: with") || strings.Contains(string(b), "hunter22") || strings.Contains(string(b), "a body") {
			t.Errorf("%s: %v\n%s", name, err, b)
		}
		if info, err := os.Stat(report); err == nil && info.Mode().Perm() != 0o600 {
			t.Errorf("%s: %v", filepath.Base(report), info.Mode())
		}
		os.Remove(report)
	}
}

func TestUINeedsATerminal(t *testing.T) {
	a := uiApp(t)
	if code := a.runUI(); code != exitUsage || !strings.Contains(a.err.(*strings.Builder).String(), "needs a terminal") {
		t.Errorf("%d", code)
	}
}
