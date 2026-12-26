package ui

import (
	"context"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/arthurdaquinosilva/parley/internal/client"
	"github.com/arthurdaquinosilva/parley/internal/exchange"
	"github.com/arthurdaquinosilva/parley/internal/history"
	"github.com/arthurdaquinosilva/parley/internal/request"
	"github.com/arthurdaquinosilva/tuikit/frametest"
)

// Whatever is typed and whatever a server answers, the screen stays whole.
func FuzzScreen(f *testing.F) {
	f.Add("GET a.dev x=1", "Content-Type", "application/json", `{"a": [1, "`+hostile+`"]}`, 401)
	f.Add("curl 'a.dev' -d \"$X", "Set-Cookie", hostile, "\xff\xfe\x00", 0)
	f.Add("世界 é́", "Location", "http://\x1b", "a\r\n\tb", 302)
	s := newSession(f)
	s.History.Max = 0
	f.Fuzz(func(t *testing.T, typed, name, value, body string, status int) {
		s.Send = func(_ context.Context, _ *request.Request, o client.Options) (*exchange.Exchange, error) {
			e := &exchange.Exchange{Started: t0, Total: time.Second, Hops: []exchange.Hop{{Method: "GET", URL: value, Status: status, Reason: name, Headers: []exchange.Header{{Name: name, Value: value}}}}}
			return e, o.Response(e, io.Reader(strings.NewReader(body)))
		}
		d := start(t, Options{Session: s, Now: func() time.Time { return t0 }, Copy: func(string) {}, History: func() ([]history.Entry, error) { return nil, nil }, Files: func() Project { return Project{} }}, 80, 24)
		d.typed(typed)
		look := func(keys ...string) {
			t.Helper()
			d.press(keys...)
			v := d.m.View()
			frametest.Check(t, strings.Join(keys, " "), v, 80, 24)
			for _, bad := range []string{"\x1b[2J", "\x1b]", "\x07", "\u202e"} {
				if strings.Contains(v, bad) {
					t.Errorf("%q on the screen", bad)
				}
			}
		}
		look()
		look("tab")
		d.m.write("a.dev")
		look("ctrl+r")
		look("right")
		look("right")
		look("4")
	})
}
