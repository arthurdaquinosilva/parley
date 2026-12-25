// Package clean makes text from the network safe to draw. Names, TXT
// records, certificates and headers are written by strangers: they may hold
// terminal escapes, line breaks and characters that reorder what surrounds
// them.
//
// It is a copy of plumb's; it belongs in tuikit once the siblings can use it
// from there.
package clean

import (
	"strings"
	"unicode/utf8"
)

// Text drops terminal escapes and control characters from s, expands tabs
// and marks line breaks with ⏎, so it can be drawn on one line.
func Text(s string) string {
	if utf8.ValidString(s) && !strings.ContainsFunc(s, unsafe) {
		return s
	}
	const (
		text = iota
		esc  // after ESC
		csi  // ESC [ … final byte
		osc  // ESC ] … BEL or ESC \
	)
	var b strings.Builder
	state := text
	for i, r := range s {
		switch state {
		case esc:
			switch r {
			case '[':
				state = csi
			case ']', 'P', '_', '^', 'X': // strings that end at BEL or ESC \
				state = osc
			default:
				state = text // a two-character sequence: ESC and r
			}
			continue
		case csi:
			if r >= 0x40 && r <= 0x7e {
				state = text
			}
			continue
		case osc:
			if r == 0x07 || (r == '\\' && i > 0 && s[i-1] == 0x1b) {
				state = text
			}
			continue
		}
		switch {
		case r == 0x1b:
			state = esc
		case r == 0x9b: // the one-character CSI
			state = csi
		case r == '\t':
			b.WriteString("    ")
		case r == '\n':
			b.WriteString(" ⏎ ")
		case unsafe(r):
		default:
			b.WriteRune(r) // an invalid byte becomes U+FFFD
		}
	}
	return b.String()
}

// unsafe reports whether r would act on the terminal or on the text around
// it instead of showing: controls, bidirectional overrides and isolates
// (as in "Trojan Source"), and characters without a width of their own.
func unsafe(r rune) bool {
	return r < 0x20 || (r >= 0x7f && r <= 0x9f) ||
		(r >= 0x200b && r <= 0x200f) || (r >= 0x2028 && r <= 0x202e) ||
		(r >= 0x2060 && r <= 0x2069) || r == 0xfeff
}

// Limited is Text, cut to at most n bytes with an ellipsis.
func Limited(s string, n int) string {
	if len(s) > n { // before, so that huge text costs little
		for n > 0 && !utf8.RuneStart(s[n]) {
			n--
		}
		s = s[:n] + "…"
	}
	return Text(s)
}

// Lines is Text for text of several lines, which stay lines.
func Lines(s string) []string {
	lines := strings.Split(strings.TrimSuffix(s, "\n"), "\n")
	for i, l := range lines {
		lines[i] = Text(strings.TrimSuffix(l, "\r"))
	}
	return lines
}
