package show

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"

	"github.com/arthurdaquinosilva/parley/internal/exchange"
)

func TestKindOf(t *testing.T) {
	for _, c := range []struct {
		kind, body string
		want       Kind
	}{
		{"application/json", `{"a":1}`, JSON}, {"application/vnd.api+json; charset=utf-8", "not", JSON}, {"", "[1, 2]", JSON}, {"text/plain", "[1]", JSON},
		{"", "<!DOCTYPE html><p>x", Markup}, {"image/svg+xml", "<svg/>", Markup}, {"image/png", "\x89PNG", Binary}, {"", "\x00\x01", Binary},
		{"text/plain", "hello", Text}, {"text/plain", "\xff\xfe\xfd\xfc\xfb\xfa", Binary}, {"", "", Empty}, {"application/json", "\x1f\x8b\x00", Binary},
	} {
		if got := KindOf(c.kind, []byte(c.body)); got != c.want {
			t.Errorf("%s %q: %s, want %s", c.kind, c.body, got, c.want)
		}
	}
}

func TestLines(t *testing.T) {
	got := Lines(JSON, "", []byte(`{"name":"ação","n":[1,2.50],"big":12345678901234567890}`))
	if want := []string{"{", `  "name": "ação",`, `  "n": [`, "    1,", "    2.50", "  ],", `  "big": 12345678901234567890`, "}"}; !slices.Equal(got, want) {
		t.Errorf("%q", got)
	}
	if got := Lines(Text, "", []byte("a\x1b[2J\r\n\tb\n")); !slices.Equal(got, []string{"a", "    b"}) {
		t.Errorf("%q", got)
	}
	if got := Lines(Binary, "image/png", make([]byte, 2048)); len(got) != 1 || !strings.Contains(got[0], "image/png, 2.00 KiB") {
		t.Errorf("%q", got)
	}
}

func TestDuration(t *testing.T) {
	for d, want := range map[time.Duration]string{0: "0 ms", 1234 * time.Microsecond: "1.2 ms", 143 * time.Millisecond: "143 ms", 2310 * time.Millisecond: "2.31 s", 95 * time.Second: "1m35s"} {
		if got := Duration(d); got != want {
			t.Errorf("%v: %s", d, got)
		}
	}
}

func TestExchange(t *testing.T) {
	bad := "x\x1b]0;evil\x07y"
	e := &exchange.Exchange{Failure: &exchange.Failure{Message: bad}, Notes: []string{bad}, Hops: []exchange.Hop{{URL: bad, Reason: bad, Method: bad, Address: bad, Proxy: bad,
		Headers: []exchange.Header{{Name: bad, Value: bad}}, TLS: &exchange.TLS{Problem: bad, Version: bad, Cipher: bad, Chain: []exchange.Cert{{Subject: bad, Names: []string{bad}}}}}}}
	Exchange(e)
	h := e.Hops[0]
	for _, s := range []string{e.Failure.Message, e.Notes[0], h.URL, h.Reason, h.Method, h.Address, h.Proxy, h.TLS.Version, h.TLS.Cipher, h.Headers[0].Name, h.Headers[0].Value, h.TLS.Problem, h.TLS.Chain[0].Subject, h.TLS.Chain[0].Names[0]} {
		if s != "xy" {
			t.Errorf("%q", s)
		}
	}
}

// Colour adds nothing but colour, and nothing a server sends acts on the
// terminal.
func FuzzDraw(f *testing.F) {
	f.Add("application/json", `{"a\"b": [1, true, null, "x"], "c": -1.5e3}`)
	f.Add("text/html", "<p class='x'>a\x1b[31m</p")
	f.Add("", "\x00")
	f.Fuzz(func(t *testing.T, kind, body string) {
		k := KindOf(kind, []byte(body))
		for _, l := range Lines(k, kind, []byte(body)) {
			if h := Highlight(k, l); ansi.Strip(h) != l || strings.ContainsAny(l, "\x1b\r\n\x07\u009b") {
				t.Fatalf("%q drawn as %q", l, h)
			}
		}
	})
}
