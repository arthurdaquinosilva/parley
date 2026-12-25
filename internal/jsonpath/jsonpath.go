// Package jsonpath reads one value out of a JSON document, by the part of
// JSONPath that names one: $.items[0].id, $['a b'], $.items[-1], and
// $.items.length() for how many there are.
package jsonpath

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// Path is a parsed path.
type Path []step

type step struct {
	name   string
	index  int
	kind   byte // n: a name, i: an index, l: length()
	source string
}

// Parse reads a path. The $ may be left out.
func Parse(s string) (Path, error) {
	rest := strings.TrimPrefix(s, "$")
	if rest != "" && rest[0] != '.' && rest[0] != '[' {
		rest = "." + rest
	}
	var p Path
	for rest != "" {
		if rest[0] == '.' {
			end := strings.IndexAny(rest[1:], ".[") + 1
			if end == 0 {
				end = len(rest)
			}
			name := rest[1:end]
			switch {
			case name == "length()":
				if end != len(rest) {
					return nil, errors.New("length() comes last in a path")
				}
				p = append(p, step{kind: 'l', source: ".length()"})
			case name == "" || name == "*" || strings.ContainsAny(name, "()?*"):
				return nil, fmt.Errorf("%s: a path names one value: names, [0] and length() are supported", s)
			default:
				p = append(p, step{kind: 'n', name: name, source: "." + name})
			}
			rest = rest[end:]
			continue
		}
		inner, after, ok := bracket(rest)
		if !ok {
			return nil, fmt.Errorf("%s: a [ is not closed", s)
		}
		rest = after
		if len(inner) >= 2 && (inner[0] == '\'' || inner[0] == '"') && inner[len(inner)-1] == inner[0] {
			p = append(p, step{kind: 'n', name: inner[1 : len(inner)-1], source: "[" + inner + "]"})
			continue
		}
		n, err := strconv.Atoi(inner)
		if err != nil {
			return nil, fmt.Errorf("%s: [%s] is not an index or a quoted name", s, inner)
		}
		p = append(p, step{kind: 'i', index: n, source: "[" + inner + "]"})
	}
	return p, nil
}

// bracket splits "[x]rest", where x may be quoted and hold a ].
func bracket(s string) (inner, rest string, ok bool) {
	var quote byte
	for i := 1; i < len(s); i++ {
		switch {
		case quote != 0:
			if s[i] == quote {
				quote = 0
			}
		case s[i] == '\'' || s[i] == '"':
			quote = s[i]
		case s[i] == ']':
			return s[1:i], s[i+1:], true
		case s[i] == '\n':
			return "", "", false
		}
	}
	return "", "", false
}

// String is the path as text.
func (p Path) String() string {
	var b strings.Builder
	b.WriteByte('$')
	for _, s := range p {
		b.WriteString(s.source)
	}
	return b.String()
}

// Last is the last name in the path, or "".
func (p Path) Last() string {
	for i := len(p) - 1; i >= 0; i-- {
		if p[i].kind == 'n' {
			return p[i].name
		}
	}
	return ""
}

// Decode reads a document, with numbers kept as they are written.
func Decode(doc []byte) (any, error) {
	d := json.NewDecoder(bytes.NewReader(doc))
	d.UseNumber()
	var v any
	if err := d.Decode(&v); err != nil {
		return nil, errors.New("the body is not JSON")
	}
	return v, nil
}

// Get is the value at p in a document from Decode. The error says how far
// the path led.
func (p Path) Get(v any) (any, error) {
	for i, s := range p {
		at := p[:i].String()
		switch s.kind {
		case 'n':
			m, ok := v.(map[string]any)
			if !ok {
				return nil, fmt.Errorf("%s is %s, not an object", at, TypeOf(v))
			}
			if v, ok = m[s.name]; !ok {
				return nil, fmt.Errorf("%s has no %q", at, s.name)
			}
		case 'i':
			list, ok := v.([]any)
			if !ok {
				return nil, fmt.Errorf("%s is %s, not a list", at, TypeOf(v))
			}
			n := s.index
			if n < 0 {
				n += len(list)
			}
			if n < 0 || n >= len(list) {
				return nil, fmt.Errorf("%s has %d items, so there is no [%d]", at, len(list), s.index)
			}
			v = list[n]
		case 'l':
			switch x := v.(type) {
			case []any:
				v = json.Number(strconv.Itoa(len(x)))
			case map[string]any:
				v = json.Number(strconv.Itoa(len(x)))
			case string:
				v = json.Number(strconv.Itoa(len([]rune(x))))
			default:
				return nil, fmt.Errorf("%s is %s, and has no length", at, TypeOf(v))
			}
		}
	}
	return v, nil
}

// TypeOf names the type of a value.
func TypeOf(v any) string {
	switch v.(type) {
	case nil:
		return "null"
	case bool:
		return "a boolean"
	case string:
		return "a string"
	case json.Number, float64:
		return "a number"
	case []any:
		return "a list"
	}
	return "an object"
}

// Text is a value as it goes into a request: a string without its quotes,
// and anything else as JSON.
func Text(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	var b strings.Builder
	e := json.NewEncoder(&b)
	e.SetEscapeHTML(false)
	_ = e.Encode(v) // what was decoded encodes
	return strings.TrimSuffix(b.String(), "\n")
}
