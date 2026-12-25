package request

import (
	"errors"
	"strings"
)

// parsePart reads the value of curl's -F: name=content, name=@file or
// name=<file, then ;type=… and ;filename=….
func parsePart(t Text) (Part, error) {
	name, s, ok := strings.Cut(string(t), "=")
	if !ok || name == "" {
		return Part{}, errors.New("-F expects name=value or name=@file")
	}
	part := Part{Name: Text(name)}
	file := strings.HasPrefix(s, "@")
	switch {
	case file:
		s = s[1:]
	case strings.HasPrefix(s, "<"):
		s, part.Inline = s[1:], true
	case strings.HasPrefix(s, "("):
		return Part{}, errors.New("curl's nested forms, -F 'name=(…', are not supported: for that text, use --form-string")
	}
	s = strings.TrimLeft(s, " \t")
	quoted := strings.HasPrefix(s, `"`)
	value, s, err := formWord(s)
	if err != nil {
		return Part{}, err
	}
	if file || part.Inline {
		if value == "" {
			return Part{}, errors.New("-F needs the name of a file after @ or <")
		}
		if file && !quoted && strings.Contains(value, ",") {
			return Part{}, errors.New(`-F takes one file for each part: repeat -F, or, if the comma is in the name, quote it: 'name=@"a,b"'`)
		}
		part.File = Text(value)
	} else {
		part.Value = Text(value)
	}
	for s != "" {
		s = strings.TrimLeft(s[1:], " \t") // after the ;
		switch {
		case strings.HasPrefix(s, "type="):
			// A type has parameters of its own: text/plain; charset=utf-8.
			end := len(s)
			for i := range len(s) {
				if next := strings.TrimLeft(s[i+1:], " \t"); s[i] == ';' && isFormOption(next) {
					end = i
					break
				}
			}
			part.Type, s = Text(strings.TrimSpace(s[len("type="):end])), s[end:]
			if part.Type == "" || strings.ContainsAny(string(part.Type), "\r\n") {
				return Part{}, errors.New("-F needs a type after ;type=, such as text/plain")
			}
		case strings.HasPrefix(s, "filename="):
			value, s, err = formWord(s[len("filename="):])
			if err != nil {
				return Part{}, err
			}
			part.Filename = Text(value)
		case isFormOption(s):
			return Part{}, errors.New("of -F's options, only ;type= and ;filename= are supported")
		default:
			return Part{}, errors.New(`a ; in -F starts an option, and curl would drop what follows: use --form-string, or quote the value: 'name="a;b"'`)
		}
	}
	return part, nil
}

func isFormOption(s string) bool {
	for _, o := range []string{"type=", "filename=", "headers=", "encoder="} {
		if strings.HasPrefix(s, o) {
			return true
		}
	}
	return false
}

// formWord reads up to the next ; and returns the rest from there on. In
// double quotes a ; is text, and \" and \\ are a quote and a backslash.
func formWord(s string) (value, rest string, err error) {
	if strings.HasPrefix(s, `"`) {
		var b strings.Builder
		for i := 1; i < len(s); i++ {
			switch {
			case s[i] == '\\' && i+1 < len(s) && (s[i+1] == '"' || s[i+1] == '\\'):
				i++
				b.WriteByte(s[i])
			case s[i] == '"':
				rest := strings.TrimLeft(s[i+1:], " \t")
				if rest != "" && rest[0] != ';' {
					return "", "", errors.New("-F has text after a closing quote")
				}
				return b.String(), rest, nil
			default:
				b.WriteByte(s[i])
			}
		}
		// Without a closing quote, curl takes the quote as text.
	}
	end := strings.IndexByte(s, ';')
	if end < 0 {
		end = len(s)
	}
	return strings.TrimRight(s[:end], " \t"), s[end:], nil
}

// formValue is the opposite of formWord.
func formValue(t Text) Text {
	s := string(t)
	if s == strings.Trim(s, " \t") && !strings.ContainsAny(s, "\";,\\") && !strings.ContainsAny(s[:min(1, len(s))], "@<(") {
		return t
	}
	return Text(`"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s) + `"`)
}
