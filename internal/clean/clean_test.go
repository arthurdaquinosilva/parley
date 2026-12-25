package clean

import (
	"slices"
	"testing"
	"unicode"

	"github.com/charmbracelet/x/ansi"
)

func TestText(t *testing.T) {
	for in, want := range map[string]string{
		"example.com":                "example.com",
		"\x1b[2J\x1b[Hgotcha":        "gotcha",
		"\x1b]0;evil title\x07name":  "name",
		"\x1b]8;;http://x\x1b\\link": "link",
		"a\tb\nc":                    "a    b ⏎ c",
		"\u202egnp.exe":              "gnp.exe",
		"pay\u200bpal":               "paypal",
		"\u009b31mred":               "red",
		"bad\xffbyte":                "bad�byte",
		"日本語":                        "日本語",
	} {
		if got := Text(in); got != want {
			t.Errorf("Text(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestLines(t *testing.T) {
	if got := Lines("a\r\n\x1b[31mb\x1b[0m\n\nc\n"); !slices.Equal(got, []string{"a", "b", "", "c"}) {
		t.Errorf("%q", got)
	}
}

func TestLimited(t *testing.T) {
	if got := Limited("ééé", 3); got != "é…" {
		t.Errorf("%q", got)
	}
}

func FuzzText(f *testing.F) {
	for _, s := range []string{"web", "\x1b[2J\x1b[Hgotcha", "a\tb\nc", "\x1b]0;title\x07x", "\u202eevil", "\x9b31m", "\x1bX\x1b\\"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		out := Text(s)
		for _, r := range out {
			if unicode.IsControl(r) {
				t.Fatalf("Text(%q) = %q keeps %U", s, out, r)
			}
		}
		if ansi.Strip(out) != out {
			t.Fatalf("Text(%q) = %q keeps an escape sequence", s, out)
		}
	})
}
