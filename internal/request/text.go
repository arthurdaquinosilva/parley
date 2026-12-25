package request

import (
	"fmt"
	"regexp"
	"strings"
)

// Text is a string that may hold variables, so that a secret stays a name
// until the moment it is sent. In it ${NAME} is a variable and $$ a dollar
// sign; Literal and live make one from ordinary strings.
type Text string

// Literal is s without variables.
func Literal(s string) Text { return Text(strings.ReplaceAll(s, "$", "$$")) }

func variable(name string) Text { return Text("${" + name + "}") }

var varRef = regexp.MustCompile(`\\?\$(?:[A-Za-z_][A-Za-z0-9_]*|\{[A-Za-z_][A-Za-z0-9_]*\})`)

// live reads s with $NAME and ${NAME} as variables. \$NAME is not one: it
// stands for $NAME. Any other dollar sign is itself.
func live(s string) Text {
	var b strings.Builder
	last := 0
	for _, m := range varRef.FindAllStringIndex(s, -1) {
		b.WriteString(string(Literal(s[last:m[0]])))
		if ref := s[m[0]:m[1]]; ref[0] == '\\' {
			b.WriteString(string(Literal(ref[1:])))
		} else {
			b.WriteString(string(variable(strings.Trim(ref, "${}"))))
		}
		last = m[1]
	}
	b.WriteString(string(Literal(s[last:])))
	return Text(b.String())
}

// each walks t, calling lit for text and ref for the names of variables.
func (t Text) each(lit, ref func(string)) {
	s := string(t)
	for {
		i := strings.IndexByte(s, '$')
		if i < 0 {
			break
		}
		if i > 0 {
			lit(s[:i])
		}
		s = s[i+1:]
		if end := strings.IndexByte(s, '}'); strings.HasPrefix(s, "{") && end > 0 {
			ref(s[1:end])
			s = s[end+1:]
			continue
		}
		s = strings.TrimPrefix(s, "$")
		lit("$")
	}
	if s != "" {
		lit(s)
	}
}

// Vars are the names of the variables in t.
func (t Text) Vars() []string {
	var names []string
	t.each(func(string) {}, func(n string) { names = append(names, n) })
	return names
}

// Plain is t as an ordinary string; ok is false when it has variables.
func (t Text) Plain() (s string, ok bool) {
	return t.fill(func(string) string { return "" }), len(t.Vars()) == 0
}

func (t Text) fill(value func(name string) string) string {
	var b strings.Builder
	t.each(func(s string) { b.WriteString(s) }, func(n string) { b.WriteString(value(n)) })
	return b.String()
}

// Expand is t with its variables filled in. One that is not set is an
// error, never an empty string.
func (t Text) Expand(lookup func(name string) (string, bool)) (string, error) {
	var err error
	s := t.fill(func(n string) string {
		var v string
		ok := false
		if lookup != nil {
			v, ok = lookup(n)
		}
		if !ok && err == nil {
			err = &Error{Msg: fmt.Sprintf(`$%s is not set (to send it as it is, write \$%s)`, n, n)}
		}
		return v
	})
	if err != nil {
		return "", err
	}
	return s, nil
}
