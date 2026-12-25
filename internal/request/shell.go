package request

import (
	"errors"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"
)

// ErrIncomplete is a command that goes on: a quote is open, or it ends in a
// backslash.
var ErrIncomplete = &Error{Msg: "the command is not finished: a quote is open, or it ends in a backslash"}

// Complete reports whether text can be parsed as it is, rather than going
// on in the next line.
func Complete(text string) bool {
	_, err := split(strings.TrimRight(text, " \t"))
	return !errors.Is(err, ErrIncomplete)
}

// word is one argument, read three ways.
type word struct {
	raw string // without variables: for names of options, methods, fields
	// Variables also in single quotes, where a shell has none:
	// -H 'Authorization: Bearer $TOKEN' means the token.
	text Text
	// Variables only where a shell has them. For bodies, in which a dollar
	// sign is common: '{"query": "query($id: ID!) …"}'.
	shell Text
	op    bool // a shell's operator, such as | or >
}

// wordsOf are arguments that a shell has already split. What it left as
// $NAME was quoted.
func wordsOf(args []string) []word {
	words := make([]word, len(args))
	for i, a := range args {
		words[i] = word{raw: a, text: live(a), shell: Literal(a)}
	}
	return words
}

// from is w without its first n bytes, which must hold no dollar sign.
func (w word) from(n int) word {
	return word{raw: w.raw[n:], text: w.text[n:], shell: w.shell[n:]}
}

var varStart = regexp.MustCompile(`^\$(?:[A-Za-z_][A-Za-z0-9_]*|\{[A-Za-z_][A-Za-z0-9_]*\})`)

// split cuts a command into words as a POSIX shell would, with bash's
// $'…', which browsers write in "Copy as cURL". It runs nothing: a command
// substitution is an error. An unquoted line break is a space.
func split(s string) ([]word, error) {
	var words []word
	var raw, text, shell strings.Builder
	in := false
	add := func(r string, t, sh Text) {
		in = true
		raw.WriteString(r)
		text.WriteString(string(t))
		shell.WriteString(string(sh))
	}
	lit := func(s string) { add(s, Literal(s), Literal(s)) }
	flush := func() {
		if in {
			words = append(words, word{raw: raw.String(), text: Text(text.String()), shell: Text(shell.String())})
		}
		raw.Reset()
		text.Reset()
		shell.Reset()
		in = false
	}
	// dollar handles a $ where the shell sees it, and returns its length.
	dollar := func(s string) (int, error) {
		if v := varStart.FindString(s); v != "" {
			t := variable(strings.Trim(v, "${}"))
			add(v, t, t)
			return len(v), nil
		}
		if strings.HasPrefix(s, "$(") {
			return 0, &Error{Arg: len(words) + 1, Msg: "$(…) is for a shell: parley runs no commands"}
		}
		if strings.HasPrefix(s, "${") {
			return 0, &Error{Arg: len(words) + 1, Msg: "of the shell's ${…}, only ${NAME} is supported"}
		}
		lit("$")
		return 1, nil
	}
	for i := 0; i < len(s); {
		c := s[i]
		switch {
		case c == ' ' || c == '\t' || c == '\n' || c == '\r':
			flush()
			i++
		case c == '\\':
			rest := s[i+1:]
			switch {
			case rest == "":
				return nil, ErrIncomplete
			case strings.HasPrefix(rest, "\r\n"):
				i += 3
			case rest[0] == '\n':
				i += 2
			default:
				lit(rest[:1])
				i += 2
			}
		case c == '\'':
			end := strings.IndexByte(s[i+1:], '\'')
			if end < 0 {
				return nil, ErrIncomplete
			}
			q := s[i+1 : i+1+end]
			add(q, live(q), Literal(q))
			i += end + 2
		case strings.HasPrefix(s[i:], "$'"):
			q, n, err := ansiQuoted(s[i+2:])
			if err != nil {
				return nil, err
			}
			add(q, live(q), Literal(q))
			i += 2 + n
		case c == '"' || strings.HasPrefix(s[i:], `$"`):
			if c == '$' {
				i++
			}
			i++
			lit("")
			for ; ; i++ {
				if i >= len(s) {
					return nil, ErrIncomplete
				}
				if s[i] == '"' {
					i++
					break
				}
				switch {
				case s[i] == '\\' && i+1 < len(s) && s[i+1] == '\n':
					i++
				case s[i] == '\\' && i+1 < len(s) && strings.IndexByte("\\\"$`", s[i+1]) >= 0:
					i++
					lit(s[i : i+1])
				case s[i] == '`':
					return nil, &Error{Arg: len(words) + 1, Msg: "`…` is for a shell: parley runs no commands"}
				case s[i] == '$':
					n, err := dollar(s[i:])
					if err != nil {
						return nil, err
					}
					i += n - 1
				default:
					lit(s[i : i+1])
				}
			}
		case c == '`':
			return nil, &Error{Arg: len(words) + 1, Msg: "`…` is for a shell: parley runs no commands"}
		case c == '$':
			n, err := dollar(s[i:])
			if err != nil {
				return nil, err
			}
			i += n
		case !in && strings.IndexByte("|&;<>", c) >= 0:
			words = append(words, word{raw: s[i : i+1], op: true})
			i++
		case !in && c == '~' && (i+1 == len(s) || strings.IndexByte("/ \t\r\n", s[i+1]) >= 0):
			add("~", variable("HOME"), variable("HOME"))
			i++
		default:
			lit(s[i : i+1])
			i++
		}
	}
	flush()
	return words, nil
}

// ansiQuoted reads the rest of a $'…', and returns how much of s it was.
func ansiQuoted(s string) (string, int, error) {
	const plain = "abefnrtv\\'\"?"
	const means = "\a\b\x1b\f\n\r\t\v\\'\"?"
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\'' {
			return b.String(), i + 1, nil
		}
		if s[i] != '\\' {
			b.WriteByte(s[i])
			continue
		}
		if i++; i == len(s) {
			break
		}
		// digits reads up to n of them in the base, from s[from].
		digits := func(from, n, base int) (uint64, int) {
			end := from
			for end < len(s) && end < from+n {
				if _, err := strconv.ParseUint(s[end:end+1], base, 8); err != nil {
					break
				}
				end++
			}
			v, _ := strconv.ParseUint(s[from:end], base, 32)
			return v, end - from
		}
		switch c := s[i]; {
		case strings.IndexByte(plain, c) >= 0:
			b.WriteByte(means[strings.IndexByte(plain, c)])
		case c == 'x' || c == 'u' || c == 'U':
			v, n := digits(i+1, map[byte]int{'x': 2, 'u': 4, 'U': 8}[c], 16)
			switch {
			case n == 0:
				b.WriteString(s[i-1 : i+1])
			case c == 'x':
				b.WriteByte(byte(v))
			case v > utf8.MaxRune:
				return "", 0, &Error{Msg: `$'…' has a \U that is no character`}
			default:
				b.WriteRune(rune(v))
			}
			i += n
		case c >= '0' && c <= '7':
			v, n := digits(i, 3, 8)
			b.WriteByte(byte(v))
			i += n - 1
		default:
			b.WriteByte('\\')
			b.WriteByte(c)
		}
	}
	return "", 0, ErrIncomplete
}

// quote writes t so that a shell, and split, read it back: variables in
// double quotes, to be filled in there.
func quote(t Text) string {
	s, plain := t.Plain()
	if plain && !varRef.MatchString(s) {
		if s != "" && strings.IndexByte("=~", s[0]) < 0 && !strings.ContainsFunc(s, unsafeInShell) {
			return s
		}
		return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
	}
	var b strings.Builder
	b.WriteByte('"')
	t.each(func(s string) {
		for i := range len(s) {
			switch s[i] {
			case '"', '\\', '$', '`':
				b.WriteByte('\\')
				b.WriteByte(s[i])
			case '!': // history, in an interactive bash
				b.WriteString(`"'!'"`)
			default:
				b.WriteByte(s[i])
			}
		}
	}, func(n string) { b.WriteString("${" + n + "}") })
	b.WriteByte('"')
	return b.String()
}

func unsafeInShell(r rune) bool {
	return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("_@%+=:,./-~", r))
}
