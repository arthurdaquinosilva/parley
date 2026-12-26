package ui

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/muesli/termenv"

	"github.com/arthurdaquinosilva/parley/internal/client"
	"github.com/arthurdaquinosilva/parley/internal/config"
	"github.com/arthurdaquinosilva/parley/internal/demo"
	"github.com/arthurdaquinosilva/parley/internal/exchange"
	"github.com/arthurdaquinosilva/parley/internal/explain"
	"github.com/arthurdaquinosilva/parley/internal/history"
	"github.com/arthurdaquinosilva/parley/internal/httpfile"
	"github.com/arthurdaquinosilva/parley/internal/request"
	"github.com/arthurdaquinosilva/parley/internal/secret"
	"github.com/arthurdaquinosilva/parley/internal/session"
	"github.com/arthurdaquinosilva/tuikit/ansisvg"
	"github.com/arthurdaquinosilva/tuikit/chrome"
	"github.com/arthurdaquinosilva/tuikit/frametest"
	"github.com/arthurdaquinosilva/tuikit/style"
)

func key(k string) tea.KeyMsg {
	named := map[string]tea.KeyType{"enter": tea.KeyEnter, "esc": tea.KeyEsc, "end": tea.KeyEnd, "home": tea.KeyHome, "backspace": tea.KeyBackspace,
		"left": tea.KeyLeft, "right": tea.KeyRight, "up": tea.KeyUp, "down": tea.KeyDown, "ctrl+p": tea.KeyCtrlP, "tab": tea.KeyTab, "ctrl+u": tea.KeyCtrlU,
		"ctrl+r": tea.KeyCtrlR, "ctrl+s": tea.KeyCtrlS, "pgup": tea.KeyPgUp, "pgdown": tea.KeyPgDown}
	if t, ok := named[k]; ok {
		return tea.KeyMsg{Type: t}
	}
	if k == "space" {
		return tea.KeyMsg{Type: tea.KeySpace, Runes: []rune(" ")}
	}
	return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(k)}
}

var t0 = time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)

// driver runs a model as Bubble Tea would, with its commands.
type driver struct {
	t    testing.TB
	m    Model
	msgs chan tea.Msg
}

func (d *driver) run(cmd tea.Cmd) {
	if cmd == nil {
		return
	}
	go func() {
		switch msg := cmd().(type) {
		case nil:
		case tea.BatchMsg:
			for _, c := range msg {
				d.run(c)
			}
		default:
			d.msgs <- msg
		}
	}()
}

func (d *driver) send(msg tea.Msg) {
	next, cmd := d.m.Update(msg)
	d.m = next.(Model)
	d.run(cmd)
}

// until takes messages until ok, and those that come right after.
func (d *driver) until(what string, ok func(Model) bool) {
	d.t.Helper()
	end := time.After(10 * time.Second)
	for !ok(d.m) {
		select {
		case msg := <-d.msgs:
			d.send(msg)
		case <-end:
			d.t.Fatalf("waited in vain for %s:\n%s", what, ansi.Strip(d.m.View()))
		}
	}
}

func idle(m Model) bool { return m.sending == nil }

// press sends keys, and waits for what they start.
func (d *driver) press(keys ...string) *driver {
	d.t.Helper()
	for _, k := range keys {
		d.send(key(k))
		if d.m.question == nil && d.m.input == nil {
			d.until("the end of "+k, func(m Model) bool { return idle(m) || m.question != nil || m.input != nil })
		}
	}
	return d
}

func (d *driver) typed(text string) *driver {
	d.send(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(text)})
	return d
}

func (d *driver) screen() string { return ansi.Strip(d.m.View()) }

func (d *driver) sees(want ...string) {
	d.t.Helper()
	for _, w := range want {
		if !strings.Contains(d.screen(), w) {
			d.t.Errorf("no %q on\n%s", w, d.screen())
		}
	}
}

func newSession(t testing.TB) *session.Session {
	t.Helper()
	s, _, err := session.New("test", t.TempDir(), history.Store{Path: filepath.Join(t.TempDir(), "history"), Max: 50})
	if err != nil {
		t.Fatal(err)
	}
	s.Vars.Keychain = nil
	return s
}

func start(t testing.TB, o Options, w, h int) *driver {
	t.Helper()
	m := New(o)
	t.Cleanup(m.Close)
	d := &driver{t: t, m: m, msgs: make(chan tea.Msg, 1000)}
	d.send(tea.WindowSizeMsg{Width: w, Height: h})
	d.send(d.m.readHistory()())
	d.send(d.m.readProject()())
	return d
}

// demoDriver is the UI on the demo, whose requests take no time.
func demoDriver(t testing.TB, w, h int) *driver {
	t.Helper()
	srv := &demo.Server{Now: func() time.Time { return t0 }}
	s := newSession(t)
	s.Send, s.Layers, s.Vars.Environ, s.History.Max = srv.Send, demo.Why, demo.Lookup, 0
	f, err := httpfile.Parse("shop.http", demo.File)
	if err != nil {
		t.Fatal(err)
	}
	return start(t, Options{Version: "test", Session: s, Demo: true, Now: func() time.Time { return t0 }, Copy: func(string) {},
		History: func() ([]history.Entry, error) { return srv.History(), nil }, Clear: func() error { return nil },
		Files: func() Project { return Project{Files: []*httpfile.File{f}, Environments: demo.Environments()} },
		Open: func(f *httpfile.File, env string) (*httpfile.Runner, []string, error) {
			e, err := httpfile.Pick(demo.Environments(), env)
			return s.Runner(f, e, demo.Environments(), s.Vars), nil, err
		},
		SaveTo: func(string, string, string) (string, error) { return "", errors.New("not here") }, Variables: func() []string { return []string{"DEMO_PASSWORD"} }}, w, h)
}

// screens are what to type into the editor and send, and the keys that then
// reach every screen worth checking.
var screens = []struct{ name, text, keys string }{
	{"welcome", "", ""},
	{"editor-error", "GET a.dev x", ""},
	{"editor-open", "POST a.dev 'x", ""},
	{"complete", "GET shop.example Acc", "tab"},
	{"json", "shop.example/orders", "ctrl+r"},
	{"json-end", "shop.example/orders", "ctrl+r end"},
	{"json-find", "shop.example/orders", "ctrl+r / s h i p enter n"},
	{"headers", "shop.example/orders", "ctrl+r right"},
	{"sent", "-L shop.example/old", "ctrl+r right right"},
	{"time", "-L shop.example/old", "ctrl+r right right right"},
	{"certificate", "shop.example/users/7", "ctrl+r left"},
	{"binary", "shop.example/logo.png", "ctrl+r"},
	{"html", "shop.example", "ctrl+r > >"},
	{"refused", "refused.example", "ctrl+r"},
	{"copy", "shop.example", "ctrl+r y"},
	{"save", "shop.example", "ctrl+s"},
	{"why-empty", "", "esc 4"},
	{"why", "shop.example/orders", "ctrl+r 4"},
	{"why-plumb", "expired.example", "ctrl+r 4 p"},
	{"why-end", "expired.example", "ctrl+r 4 p end"},
	{"history", "", "esc 2"},
	{"history-end", "", "esc 2 end"},
	{"history-filter", "", "esc 2 / o r d e r"},
	{"history-none", "", "esc 2 / z z z enter"},
	{"history-inside", "", "esc 2 down down enter"},
	{"history-diff", "", "esc 2 space end up d"},
	{"saved", "", "esc 3"},
	{"saved-request", "", "esc 3 down"},
	{"saved-tested", "", "esc 3 t"},
	{"saved-failed", "", "esc 3 t down down down"},
	{"saved-inside", "", "esc 3 t down down down enter"},
	{"environment", "", "esc 3 v"},
	{"learn", "", "esc 5"},
	{"learn-end", "", "esc 5 end"},
	{"learn-about", "refused.example", "ctrl+r w"},
	{"help", "", "esc ?"},
	{"help-end", "", "esc ? end"},
	{"palette", "", "ctrl+p"},
	{"palette-find", "", "ctrl+p h i s"},
	{"palette-none", "", "ctrl+p z z z"},
	{"quit-question", "", "esc 2 ctrl+p f o r g e t enter"},
}

func reach(t testing.TB, text, keys string, w, h int) *driver {
	t.Helper()
	d := demoDriver(t, w, h)
	if text != "" {
		d.typed(text)
	}
	return d.press(strings.Fields(keys)...)
}

var sizes = [][2]int{{70, 20}, {80, 24}, {100, 28}, {117, 33}, {118, 36}, {150, 42}, {220, 60}}

func TestEveryScreenFits(t *testing.T) {
	models := make([][]Model, len(screens))
	for i, sc := range screens {
		for _, s := range sizes {
			models[i] = append(models[i], reach(t, sc.text, sc.keys, s[0], s[1]).m)
		}
	}
	for _, cards := range style.CardStyles() {
		for _, theme := range style.Names() {
			t.Run(cards+"/"+theme, func(t *testing.T) {
				profile := termenv.TrueColor
				if theme == "mono" {
					profile = termenv.Ascii
				}
				frametest.WithCards(t, cards)
				frametest.WithTheme(t, theme, profile)
				for i, sc := range screens {
					t.Run(sc.name, func(t *testing.T) {
						t.Parallel()
						for j, s := range sizes {
							next, _ := models[i][j].Update(tea.WindowSizeMsg{Width: s[0], Height: s[1]})
							v := next.View()
							name := fmt.Sprintf("%dx%d", s[0], s[1])
							frametest.Check(t, name, v, s[0], s[1])
							if theme == "mono" {
								frametest.NoColour(t, name, v)
							}
						}
					})
				}
			})
		}
	}
}

// Any size, however odd.
func TestEverySize(t *testing.T) {
	for _, sc := range screens {
		t.Run(sc.name, func(t *testing.T) {
			t.Parallel()
			m := reach(t, sc.text, sc.keys, 100, 30).m
			for w := 1; w < 224; w += 13 {
				for h := 1; h < 64; h += 5 {
					next, _ := m.Update(tea.WindowSizeMsg{Width: w, Height: h})
					if f := next.View(); w >= chrome.MinWidth && h >= chrome.MinHeight {
						frametest.Check(t, fmt.Sprintf("%dx%d", w, h), f, w, h)
					}
				}
			}
		})
	}
}

func TestRequest(t *testing.T) {
	d := demoDriver(t, 150, 42)
	d.sees("Say something to a server", "ctrl+r send")
	d.typed("POST shop.example/login user=ada password=$DEMO_PASSWORD")
	d.sees("● POST shop.example/login", "as application/json")
	d.press("ctrl+r")
	d.sees("200 OK", "demo-token-4711", "104 ms")
	d.press("right", "right")
	d.sees("(added by parley)")
	// Hidden, until S.
	d.press("right", "right", "right", "right")
	d.sees("Set-Cookie: session=" + secret.Hidden)
	d.press("S")
	d.sees("session=9f2c71aa", "secrets shown")
	d.press("S")
	if strings.Contains(d.screen(), "9f2c71aa") {
		t.Error("S did not hide them again")
	}
	d.press("w")
	d.sees("Learn")
	d.press("esc", "4", "p")
	d.sees("Everything on the way to shop.example works.", "of its own")
}

// Nothing is sent before it is asked for, and one at a time.
func TestNothingIsSentWhileTyping(t *testing.T) {
	n := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { n++ }))
	defer srv.Close()
	d := local(t)
	for _, r := range "curl " + srv.URL + "/x -d a=1" {
		if r == ' ' {
			d.press("space")
		} else {
			d.press(string(r))
		}
	}
	d.press("enter", "enter", "tab")
	d.press("1", "2", "3", "4", "5", "1", "?", "esc")
	if n != 0 {
		t.Fatalf("%d requests were sent", n)
	}
	d.press("r")
	if n != 1 {
		t.Errorf("%d requests were sent, want 1", n)
	}
}

// local is the UI with the real client and a history of its own.
func local(t *testing.T) *driver {
	t.Helper()
	s := newSession(t)
	return start(t, Options{Session: s, Copy: func(string) {}, History: s.History.Load, Clear: s.History.Clear, Files: func() Project { return Project{} }, Open: s.Open,
		SaveTo: func(file, _, _ string) (string, error) { return file, nil }}, 150, 42)
}

func TestCancel(t *testing.T) {
	came := make(chan struct{}, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { came <- struct{}{}; <-r.Context().Done() }))
	defer srv.Close()
	d := local(t).typed(srv.URL)
	d.send(key("ctrl+r"))
	<-came
	d.sees("sending", "esc stop")
	d.send(key("ctrl+r")) // one at a time
	d.sees("still busy")
	d.send(key("esc"))
	d.until("the end", idle)
	if d.m.resp == nil || d.m.resp.e.Failure.Kind != exchange.Canceled {
		t.Errorf("%+v", d.m.resp)
	}
	d.sees("no response")
}

func TestStream(t *testing.T) {
	more := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		for i := range 100 {
			fmt.Fprintf(w, "data: event %d\n\n", i)
			w.(http.Flusher).Flush()
			select {
			case <-more:
				return
			case <-time.After(20 * time.Millisecond):
			}
		}
	}))
	defer srv.Close()
	d := local(t).typed(srv.URL)
	d.send(key("ctrl+r"))
	d.until("events", func(m Model) bool { return m.resp != nil && m.resp.partial && len(m.resp.lines) > 3 })
	d.sees("data: event 1", "more is coming")
	close(more)
	d.until("the end", idle)
	if d.m.resp.partial {
		t.Error("still partial")
	}
}

func TestPassword(t *testing.T) {
	var login string
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { u, p, _ := r.BasicAuth(); login = u + ":" + p }))
	defer srv.Close()
	d := local(t).typed("curl -u ada " + srv.URL)
	d.send(key("ctrl+r"))
	d.until("the question", func(m Model) bool { return m.input != nil })
	d.typed("s3cret")
	d.sees("password for ada", "••••••")
	if strings.Contains(d.screen(), "s3cret") {
		t.Error("the password shows")
	}
	d.send(key("enter"))
	d.until("the end", idle)
	if login != "ada:s3cret" {
		t.Errorf("sent %q", login)
	}
}

func TestDownload(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, "content") }))
	defer srv.Close()
	path := filepath.Join(t.TempDir(), "f")
	d := local(t).typed("curl -o " + path + " " + srv.URL)
	d.press("ctrl+r")
	if b, _ := os.ReadFile(path); string(b) != "content" {
		t.Errorf("saved %q", b)
	}
	d.sees("The body went to")
}

func TestHistory(t *testing.T) {
	d := demoDriver(t, 150, 42).press("esc", "2")
	d.sees("shop.example/users/7", "REQUEST", "Ada Lovelace")
	d.press("/").typed("broken").press("enter")
	d.sees("500", "c1f0", "filter broken")
	d.press("esc", "home", "space", "down", "d")
	d.sees("- before   + after")
	d.press("esc", "e")
	d.sees("curl", "ctrl+r send")
	// What was hidden cannot be sent as it is.
	d.press("esc", "i").typed(" -H 'X: " + secret.Hidden + "'").press("ctrl+r")
	d.sees("was not kept")
}

func TestSaved(t *testing.T) {
	d := demoDriver(t, 150, 42).press("esc", "3")
	d.sees("shop.http", "login", "delete-user", "4 requests")
	d.press("down", "down")
	d.sees("GET {{shop}}/users/", "Bearer {{login.response.body.$.token}}", "It expects")
	d.press("r")
	d.sees("Ada Lovelace")
	d.press("t")
	d.sees("3 of 4")
	d.press("down")
	d.sees("Not as expected", "it took 2.394s")
}

func TestProduction(t *testing.T) {
	d := demoDriver(t, 150, 42).press("esc", "3", "v", "down", "enter")
	d.sees("production")
	d.press("down", "r")
	d.sees("This writes to production. Send POST https://shop.example/login?")
	d.press("enter") // is not a yes
	d.until("the end", idle)
	if len(d.m.responses) != 0 {
		t.Fatal("it was sent")
	}
	d.sees("not sent")
	d.press("r", "y")
	d.until("the end", idle)
	d.sees("demo-token")
}

func TestComplete(t *testing.T) {
	d := demoDriver(t, 150, 42)
	for _, c := range [][2]string{{"PO", "POST"}, {"GET a.dev Content-T", "GET a.dev Content-Type:"}, {"GET a.dev Content-Type:app", "GET a.dev Content-Type:application/json"},
		{"curl a.dev --inse", "curl a.dev --insecure"}, {"a.dev p=$DEM", "a.dev p=$DEMO_PASSWORD"}, {"GET shop.example/us", "GET shop.example/users/7"}} {
		d.m.write(c[0])
		d.press("tab")
		if got := d.m.editor.Text(); got != c[1] {
			t.Errorf("%s: %q", c[0], got)
		}
	}
	d.press("tab")
	if got := d.m.editor.Text(); got != "GET shop.example/users/8" {
		t.Errorf("the next one: %q", got)
	}
	d.m.write("zzzz")
	if d.press("tab"); d.m.editing {
		t.Error("tab without anything to complete leaves the editor")
	}
}

func TestMouse(t *testing.T) {
	d := reach(t, "shop.example/orders", "ctrl+r", 150, 42)
	click := func(x, y int) {
		d.send(tea.MouseMsg{X: x, Y: y, Action: tea.MouseActionPress, Button: tea.MouseButtonLeft})
	}
	find := func(text string) (int, int) {
		for y, l := range strings.Split(d.screen(), "\n") {
			if x := strings.Index(l, text); x >= 0 {
				return ansi.StringWidth(l[:x]), y
			}
		}
		t.Fatalf("no %q on\n%s", text, d.screen())
		return 0, 0
	}
	click(find("Certificate"))
	d.sees("issued by")
	click(find("GET")) // no method was typed, so it is in the line below the editor
	if !d.m.editing {
		t.Error("a click on the editor goes there")
	}
	click(find("History"))
	d.sees("WHEN")
	click(find("shop.example/broken"))
	d.sees("c1f0")
	click(find("Saved"))
	click(find("orders"))
	if it, _ := d.m.item(); it.q == nil || it.q.Name != "orders" {
		t.Errorf("chose %+v", it)
	}
}

// Every command of the palette can be done anywhere, and every key in it is
// in the help.
func TestPalette(t *testing.T) {
	var help strings.Builder
	for _, g := range helpGroups {
		for _, i := range g.Items {
			help.WriteString(" " + strings.ReplaceAll(i.Keys, " ", "  ") + " ")
		}
	}
	for i, c := range commands {
		if k := c.key; k != "" && !strings.ContainsAny(k, "12345 ") && !strings.Contains(help.String(), " "+k+" ") {
			t.Errorf("the help does not have %q (%s)", k, c.name)
		}
		for _, text := range []string{"", "shop.example"} {
			d := demoDriver(t, 100, 30)
			if text != "" {
				d.typed(text).press("ctrl+r")
			}
			next, _ := d.m.do(commands[i])
			frametest.Check(t, c.name, next.View(), 100, 30)
		}
	}
}

// Each finding's topic has a page.
func TestTopics(t *testing.T) {
	d := demoDriver(t, 100, 30)
	for _, topic := range []string{explain.TopicStatus, explain.TopicMethods, explain.TopicRedirects, explain.TopicCaching, explain.TopicAuth, explain.TopicTLS, explain.TopicVersions,
		explain.TopicTiming, explain.TopicFailures, explain.TopicBodies, explain.TopicCookies, explain.TopicCORS, explain.TopicProxies, topicFiles, topicSecrets, topicParley} {
		d.m.openLearn(topic)
		if first := strings.Split(ansi.Strip(d.m.learn.View()), "\n")[0]; !strings.Contains(first, topic) {
			// The last pages cannot scroll to the top.
			if !strings.Contains(ansi.Strip(d.m.learn.View()), topic) {
				t.Errorf("%s: %q", topic, first)
			}
		}
	}
}

func TestState(t *testing.T) {
	d := demoDriver(t, 100, 30).press("esc", "3")
	if s := d.m.Session(); s.Tab != "saved" || s.Env != "dev" {
		t.Errorf("%+v", s)
	}
	if len(tabs) != len(config.Tabs) {
		t.Error("config.Tabs and the tabs differ")
	}
}

// hostile is text that would break a terminal if it were drawn as it came.
const hostile = "\x1b[2J\x1b]0;owned\x07\u202eevil\x9b31m\r\tend"

// Known secrets and hostile text go to every screen, and are on none.
func TestHostileAndSecret(t *testing.T) {
	const key1, srv1 = "lit-S3CRET-1", "srv-S3CRET-2"
	s := newSession(t)
	s.Send = func(_ context.Context, _ *request.Request, o client.Options) (*exchange.Exchange, error) {
		e := &exchange.Exchange{Started: t0, Total: time.Second, Notes: []string{"a " + hostile}, Hops: []exchange.Hop{{Method: "GET", URL: "http://ada:" + srv1 + "@a.dev/?token=" + srv1 + hostile, Status: 401,
			Reason: hostile, Protocol: hostile, Address: hostile, Sent: []exchange.Header{{Name: "Authorization", Value: "Bearer " + key1}, {Name: "X", Value: hostile}},
			Headers: []exchange.Header{{Name: "Set-Cookie", Value: "sid=" + srv1}, {Name: "Www-Authenticate", Value: hostile}, {Name: hostile, Value: key1}},
			TLS:     &exchange.TLS{Problem: hostile, Chain: []exchange.Cert{{Subject: hostile, Issuer: hostile, Names: []string{hostile}}}}}}}
		return e, o.Response(e, strings.NewReader("you sent "+key1+" "+hostile+"\n"+srv1))
	}
	for _, size := range [][2]int{{70, 20}, {150, 42}} {
		d := start(t, Options{Session: s, Now: func() time.Time { return t0 }, Copy: func(string) {}, History: s.History.Load, Files: func() Project { return Project{} }}, size[0], size[1])
		d.m.write("a.dev Authorization:'Bearer " + key1 + "'")
		d.press("ctrl+r")
		d.m.write("a.dev") // what is typed in the editor is not hidden
		for _, keys := range []string{"", "right", "right", "right", "right", "4", "end", "2", "enter", "right", "right", "esc", "ctrl+p", "esc", "y", "esc", "w"} {
			d.press(strings.Fields(keys)...)
			v := d.m.View()
			frametest.Check(t, keys, v, size[0], size[1])
			for _, bad := range []string{key1, srv1, "\x1b[2J", "\x1b]", "\x07", "\u202e", "\x9b"} {
				if strings.Contains(v, bad) {
					t.Errorf("after %q the screen has %q:\n%s", keys, bad, ansi.Strip(v))
				}
			}
		}
	}
}

// TestDumpFrames prints every screen in mono at three sizes when
// TUIKIT_DUMP is set (make frames).
func TestDumpFrames(t *testing.T) {
	if os.Getenv(frametest.DumpEnv) == "" {
		t.Skip("set TUIKIT_DUMP=1 to print them")
	}
	frametest.WithTheme(t, "mono", termenv.Ascii)
	for _, s := range [][2]int{{70, 20}, {120, 36}, {220, 60}} {
		for _, sc := range screens {
			frametest.Check(t, sc.name, reach(t, sc.text, sc.keys, s[0], s[1]).m.View(), s[0], s[1])
		}
	}
}

// TestScreenshots writes docs/*.svg when PARLEY_SCREENSHOTS names a
// directory (make screenshots).
func TestScreenshots(t *testing.T) {
	dir := os.Getenv("PARLEY_SCREENSHOTS")
	if dir == "" {
		t.Skip("set PARLEY_SCREENSHOTS=dir to write them")
	}
	frametest.WithTheme(t, "dark", termenv.TrueColor)
	for _, sh := range []struct{ file, title, text, keys string }{
		{"request", "parley: a request and its response", "POST shop.example/login user=ada password=$DEMO_PASSWORD", "ctrl+r"},
		{"history", "parley: past requests", "", "esc 2 down down"},
		{"compare", "parley: two responses compared", "", "esc 2 down down down down down down down down down down down down space home d"},
		{"saved", "parley: a file's tests", "", "esc 3 t down down down"},
		{"why", "parley: why it failed", "expired.example", "ctrl+r 4 p"},
		{"slow", "parley: why it was slow", "shop.example/orders", "ctrl+r 4 p"},
		{"learn", "parley: learn", "", "esc 5"},
		{"palette", "parley: commands", "", "ctrl+p h i s"},
	} {
		v := reach(t, sh.text, sh.keys, 150, 42).m.View()
		if err := os.WriteFile(filepath.Join(dir, sh.file+".svg"), []byte(ansisvg.Render(v, ansisvg.Options{Title: sh.title})), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}
