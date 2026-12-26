package editor

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
)

func keys(e *Editor, ks ...string) {
	for _, k := range ks {
		var msg tea.KeyMsg
		switch k {
		case "enter":
			msg = tea.KeyMsg{Type: tea.KeyEnter}
		case "backspace":
			msg = tea.KeyMsg{Type: tea.KeyBackspace}
		case "left":
			msg = tea.KeyMsg{Type: tea.KeyLeft}
		case "up":
			msg = tea.KeyMsg{Type: tea.KeyUp}
		case "home":
			msg = tea.KeyMsg{Type: tea.KeyHome}
		case "ctrl+z":
			msg = tea.KeyMsg{Type: tea.KeyCtrlZ}
		case "ctrl+y":
			msg = tea.KeyMsg{Type: tea.KeyCtrlY}
		case "ctrl+k":
			msg = tea.KeyMsg{Type: tea.KeyCtrlK}
		case "tab":
			msg = tea.KeyMsg{Type: tea.KeyTab}
		default:
			msg = tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(k)}
		}
		e.Key(msg, 10)
	}
}

func TestTyping(t *testing.T) {
	e := New("")
	keys(e, "select 1", "enter", "from t")
	if e.Text() != "select 1\nfrom t" {
		t.Fatalf("text %q", e.Text())
	}
	keys(e, "home", "ctrl+k")
	if e.Text() != "select 1\n" {
		t.Fatalf("after ctrl+k %q", e.Text())
	}
	keys(e, "ctrl+z")
	if e.Text() != "select 1\nfrom t" {
		t.Fatalf("undo gave %q", e.Text())
	}
	keys(e, "ctrl+y")
	if e.Text() != "select 1\n" {
		t.Fatalf("redo gave %q", e.Text())
	}
	// Typing a word undoes as one step.
	e = New("")
	keys(e, "a", "b", "c", " ", "d")
	keys(e, "ctrl+z")
	if e.Text() != "abc " {
		t.Errorf("undo of typing left %q", e.Text())
	}
}

func TestIndentAndTabs(t *testing.T) {
	e := New("")
	keys(e, "tab", "select", "enter", "x")
	if e.Text() != "    select\n    x" {
		t.Fatalf("auto-indent: %q", e.Text())
	}
	keys(e, "backspace", "backspace")
	if e.Text() != "    select\n" {
		t.Fatalf("backspace through the indent: %q", e.Text())
	}
}

func TestPasteAndOffsets(t *testing.T) {
	e := New("")
	e.Insert("select 'é'\r\nfrom t;\tx\x1b")
	if e.Text() != "select 'é'\nfrom t;    x" {
		t.Fatalf("paste %q", e.Text())
	}
	if e.Offset() != len(e.Text()) {
		t.Errorf("offset %d of %d", e.Offset(), len(e.Text()))
	}
	e.SetOffset(strings.Index(e.Text(), "from"))
	if r, c := e.Cursor(); r != 1 || c != 0 {
		t.Errorf("SetOffset put the cursor at %d:%d", r, c)
	}
	if l, c := e.LineCol(strings.Index(e.Text(), "'") + 3); l != 0 || c != 9 {
		t.Errorf("LineCol after é = %d:%d", l, c)
	}
	w, from := New("select cust").WordBefore()
	if w != "cust" || from != 7 {
		t.Errorf("WordBefore = %q at %d", w, from)
	}
}

func TestView(t *testing.T) {
	e := New("POST :8000/x \\\n  'a b=$X' age:=36 X-A:$T \\\n -H \"q $B")
	o := ViewOptions{Focused: true}
	lines := e.View(30, 5, o)
	if len(lines) != 5 {
		t.Fatalf("%d lines", len(lines))
	}
	plain := ansi.Strip(strings.Join(lines, "\n"))
	if !strings.Contains(plain, "1  POST :8000/x \\") || !strings.Contains(plain, "2    'a b=$X' age:=36 X-A:$") {
		t.Errorf("view:\n%s", plain)
	}
	for _, l := range lines {
		if w := ansi.StringWidth(l); w > 30 {
			t.Errorf("line %q is %d wide", l, w)
		}
	}
	want := []string{"mmmm         p", "  sssssvvs nnnpp   nnnpvv p", " nn sssvv"}
	for i, c := range e.classes() {
		got := ""
		for _, k := range c {
			got += string(" mnsvp"[k])
		}
		if strings.TrimRight(got, " ") != want[i] {
			t.Errorf("line %d: %q, want %q", i, got, want[i])
		}
	}
}

// A long line wraps, after a space where it can, and nothing of it is lost.
func TestWrap(t *testing.T) {
	text := "curl https://api.dev/users -H 'Accept: x' " + strings.Repeat("y", 60) + "\nend"
	e := New(text)
	var got []string
	for _, l := range e.View(30, 9, ViewOptions{}) {
		if w := ansi.StringWidth(l); w > 30 {
			t.Errorf("drawn %d wide: %q", w, l)
		}
		if l != "" {
			got = append(got, ansi.Strip(l)[3:])
		}
	}
	if want := "curl https://api.dev/users |-H 'Accept: x' |" + strings.Repeat("y", 26) + "|" + strings.Repeat("y", 26) + "|yyyyyyyy|end"; strings.Join(got, "|") != want {
		t.Errorf("%q", got)
	}
	// Up goes by rows, and keeps its column.
	at := func(row, col int) {
		t.Helper()
		if r, c := e.Cursor(); r != row || c != col {
			t.Errorf("cursor at %d:%d, want %d:%d", r, c, row, col)
		}
	}
	e.SetOffset(len([]rune(text)) - 4) // the end of the first line
	keys := func(k tea.KeyType, n int) {
		for range n {
			e.Key(tea.KeyMsg{Type: k}, 5)
		}
	}
	keys(tea.KeyUp, 1)
	at(0, 76)
	keys(tea.KeyUp, 2)
	at(0, 35)
	keys(tea.KeyUp, 9)
	at(0, 8)
	keys(tea.KeyDown, 9)
	at(1, 3)
	keys(tea.KeyUp, 1)
	at(0, 102)
	// The cursor stays in view.
	if v := ansi.Strip(strings.Join(e.View(30, 1, ViewOptions{Focused: true}), "")); !strings.Contains(v, "yyyyyyyy") {
		t.Errorf("%q", v)
	}
	if r, c := e.ScreenCursor(); r != 0 || c != 11 {
		t.Errorf("drawn at %d:%d", r, c)
	}
}
