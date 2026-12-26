// Package show makes responses readable: it finds out what a body is, lays
// out JSON, colours it, and makes text from the network safe to draw. The
// command line and the UI both draw with it.
package show

import (
	"bytes"
	"encoding/json"
	"fmt"
	"mime"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/charmbracelet/lipgloss"

	"github.com/arthurdaquinosilva/parley/internal/clean"
	"github.com/arthurdaquinosilva/parley/internal/exchange"
	"github.com/arthurdaquinosilva/tuikit/format"
	"github.com/arthurdaquinosilva/tuikit/style"
)

// Kind is what a body is, as far as drawing goes.
type Kind string

const (
	Empty  Kind = "empty"
	JSON   Kind = "json"
	Markup Kind = "markup" // HTML and XML
	Text   Kind = "text"
	Binary Kind = "binary"
)

// KindOf goes by the content type, and without a useful one by the bytes.
func KindOf(contentType string, b []byte) Kind {
	if len(b) == 0 {
		return Empty
	}
	t, _, _ := mime.ParseMediaType(contentType)
	switch {
	case t == "application/json" || strings.HasSuffix(t, "+json") || t == "text/json":
		return textOr(JSON, b)
	case t == "text/html" || t == "application/xml" || t == "text/xml" || strings.HasSuffix(t, "+xml"):
		return textOr(Markup, b)
	case strings.HasPrefix(t, "text/"), t == "application/javascript", t == "application/x-www-form-urlencoded", t == "application/yaml", t == "application/x-ndjson":
		if t == "text/plain" && looksJSON(b) {
			return JSON
		}
		return textOr(Text, b)
	case strings.HasPrefix(t, "image/"), strings.HasPrefix(t, "video/"), strings.HasPrefix(t, "audio/"):
		return Binary
	}
	if looksJSON(b) {
		return JSON
	}
	if s := http.DetectContentType(b); strings.HasPrefix(s, "text/html") || strings.HasPrefix(s, "text/xml") {
		return Markup
	}
	return textOr(Text, b)
}

// textOr is k for text, and Binary for what is not: with a NUL, or mostly
// not UTF-8.
func textOr(k Kind, b []byte) Kind {
	head := b[:min(len(b), 4096)]
	if bytes.IndexByte(head, 0) >= 0 {
		return Binary
	}
	bad, n := 0, 0
	for i := 0; i < len(head); n++ {
		r, size := utf8.DecodeRune(head[i:])
		if r == utf8.RuneError && size == 1 && i+utf8.UTFMax < len(head) {
			bad++
		}
		i += size
	}
	if bad*10 > n {
		return Binary
	}
	return k
}

func looksJSON(b []byte) bool {
	t := bytes.TrimLeft(b, " \t\r\n")
	return len(t) > 0 && (t[0] == '{' || t[0] == '[') && json.Valid(b)
}

// MaxLine is how much of a line is drawn.
const MaxLine = 4000

// Lines are a body's lines, safe to draw: JSON laid out, a binary described.
func Lines(kind Kind, contentType string, b []byte) []string {
	switch kind {
	case Empty:
		return nil
	case Binary:
		return []string{Describe(contentType, int64(len(b)), b)}
	case JSON:
		var out bytes.Buffer
		if json.Indent(&out, b, "", "  ") == nil {
			b = out.Bytes()
		}
	}
	lines := strings.Split(strings.TrimSuffix(string(b), "\n"), "\n")
	for i, l := range lines {
		lines[i] = clean.Limited(strings.TrimSuffix(l, "\r"), MaxLine)
	}
	return lines
}

// Describe says what a binary body is instead of drawing it.
func Describe(contentType string, size int64, b []byte) string {
	t, _, _ := mime.ParseMediaType(contentType)
	if t == "" || t == "application/octet-stream" {
		if s := http.DetectContentType(b); s != "application/octet-stream" {
			t = s
		}
	}
	if t == "" {
		t = "binary data"
	}
	return fmt.Sprintf("%s, %s: not text, so it is not drawn. Save it with -o FILE, or pipe it.", clean.Limited(t, 100), format.Bytes(uint64(size)))
}

// Highlight colours a line that Lines made. Names are cyan, strings teal,
// numbers orange, true, false and null purple, punctuation subtle.
func Highlight(kind Kind, line string) string {
	switch kind {
	case JSON:
		return highlightJSON(line)
	case Markup:
		return highlightMarkup(line)
	case Binary:
		return style.S.Muted.Render(line)
	}
	return style.S.Text.Render(line)
}

func highlightJSON(l string) string {
	var b strings.Builder
	for i := 0; i < len(l); {
		start := i
		switch c := l[i]; {
		case c == ' ':
			for i < len(l) && l[i] == ' ' {
				i++
			}
			b.WriteString(l[start:i])
		case c == '"':
			for i++; i < len(l) && l[i] != '"'; i++ {
				if l[i] == '\\' {
					i++
				}
			}
			i = min(i+1, len(l))
			s := style.FG(style.C.Teal)
			if i < len(l) && l[i] == ':' {
				s = style.FG(style.C.Cyan).Bold(style.Mono())
			}
			b.WriteString(s.Render(l[start:i]))
		case strings.IndexByte("{}[],:", c) >= 0:
			for i < len(l) && strings.IndexByte("{}[],:", l[i]) >= 0 {
				i++
			}
			b.WriteString(style.S.Subtle.Render(l[start:i]))
		default:
			for i < len(l) && strings.IndexByte("{}[],: \"", l[i]) < 0 {
				i++
			}
			s := style.FG(style.C.Orange)
			if c == 't' || c == 'f' || c == 'n' {
				s = style.FG(style.C.Purple)
			}
			b.WriteString(s.Render(l[start:i]))
		}
	}
	return b.String()
}

func highlightMarkup(l string) string {
	var b strings.Builder
	for l != "" {
		open := strings.IndexByte(l, '<')
		if open != 0 {
			if open < 0 {
				open = len(l)
			}
			b.WriteString(style.S.Text.Render(l[:open]))
			l = l[open:]
			continue
		}
		end := strings.IndexByte(l, '>') + 1
		if end == 0 {
			end = len(l)
		}
		b.WriteString(style.FG(style.C.Cyan).Render(l[:end]))
		l = l[end:]
	}
	return b.String()
}

// StatusColor is green for success, yellow for a redirect, orange for the
// client's mistake and red for the server's.
func StatusColor(status int) lipgloss.Color {
	switch {
	case status >= 500 || status == 0:
		return style.C.Red
	case status >= 400:
		return style.C.Orange
	case status >= 300:
		return style.C.Yellow
	}
	return style.C.Green
}

// Duration is d in a few characters: 143 ms, 2.31 s.
func Duration(d time.Duration) string {
	switch {
	case d <= 0:
		return "0 ms"
	case d < 10*time.Millisecond:
		return fmt.Sprintf("%.1f ms", float64(d)/1e6)
	case d < time.Second:
		return fmt.Sprintf("%d ms", d.Milliseconds())
	case d < time.Minute:
		return fmt.Sprintf("%.2f s", d.Seconds())
	}
	return d.Round(time.Second).String()
}

// Exchange cleans, in place, all of e that is drawn on one line. The body
// is for Lines. e must be a copy: secret.Mask.Exchange makes one.
func Exchange(e *exchange.Exchange) {
	const long = 8 << 10
	headers := func(list []exchange.Header) {
		for i := range list {
			list[i].Name, list[i].Value = clean.Limited(list[i].Name, 200), clean.Limited(list[i].Value, long)
		}
	}
	failure := func(f *exchange.Failure) {
		if f != nil {
			f.Message = clean.Limited(f.Message, 1000)
		}
	}
	for i := range e.Notes {
		e.Notes[i] = clean.Limited(e.Notes[i], 1000)
	}
	failure(e.Failure)
	for i := range e.Hops {
		h := &e.Hops[i]
		h.URL, h.Reason, h.Protocol = clean.Limited(h.URL, long), clean.Limited(h.Reason, 200), clean.Limited(h.Protocol, 20)
		h.Method, h.Address, h.Proxy, h.Because = clean.Limited(h.Method, 100), clean.Limited(h.Address, 200), clean.Limited(h.Proxy, 300), clean.Limited(h.Because, 50)
		headers(h.Sent)
		headers(h.Headers)
		headers(h.Trailers)
		failure(h.Failure)
		if h.TLS == nil {
			continue
		}
		t := *h.TLS
		t.Problem, t.ALPN = clean.Limited(t.Problem, 1000), clean.Limited(t.ALPN, 50)
		t.Version, t.Cipher = clean.Limited(t.Version, 50), clean.Limited(t.Cipher, 100)
		t.Chain = make([]exchange.Cert, len(h.TLS.Chain))
		for j, c := range h.TLS.Chain {
			names := make([]string, min(len(c.Names), 100))
			for k := range names {
				names[k] = clean.Limited(c.Names[k], 300)
			}
			c.Subject, c.Issuer, c.Names = clean.Limited(c.Subject, 300), clean.Limited(c.Issuer, 300), names
			t.Chain[j] = c
		}
		h.TLS = &t
	}
}
