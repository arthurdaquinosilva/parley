// Package expect checks a response against expectations, written one to a
// line: status 200, header Content-Type contains json, json $.id == 7,
// body contains "ok", time < 500ms.
package expect

import (
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/arthurdaquinosilva/parley/internal/exchange"
	"github.com/arthurdaquinosilva/parley/internal/jsonpath"
)

// Expectation is one thing a response must be.
type Expectation struct {
	Line    int // in its file
	Text    string
	subject string // status, header, json, body or time
	name    string // of the header
	path    jsonpath.Path
	op      string
	value   string // for json, a JSON value
	re      *regexp.Regexp
	limit   time.Duration
}

var ops = []string{"==", "!=", "<=", ">=", "<", ">", "contains", "matches", "exists", "missing"}

const usage = "expected status 200, header NAME contains TEXT, json $.PATH == VALUE, body contains TEXT, or time < 500ms"

// Parse reads an expectation.
func Parse(text string) (Expectation, error) {
	e := Expectation{Text: strings.TrimSpace(text)}
	word, rest := cut(e.Text)
	e.subject = strings.ToLower(word)
	var err error
	switch e.subject {
	case "status":
		if op, _ := cut(rest); !slices.Contains(ops, op) {
			rest = "== " + rest // status 200
		}
	case "header":
		if e.name, rest = cut(rest); e.name == "" {
			return e, errors.New("header needs a name")
		}
	case "json":
		var path string
		path, rest = cutPath(rest)
		if e.path, err = jsonpath.Parse(path); err != nil {
			return e, err
		}
	case "body", "time":
	default:
		return e, errors.New(usage)
	}
	if e.op, e.value = cut(rest); e.op == "" && (e.subject == "header" || e.subject == "json") {
		e.op = "exists"
	}
	if !slices.Contains(ops, e.op) {
		return e, fmt.Errorf("%s needs one of %s", e.subject, strings.Join(ops, " "))
	}
	return e, e.check()
}

func cut(s string) (string, string) {
	s = strings.TrimSpace(s)
	i := strings.IndexAny(s, " \t")
	if i < 0 {
		return s, ""
	}
	return s[:i], strings.TrimSpace(s[i:])
}

// cutPath is cut for a path, which may have spaces in quotes.
func cutPath(s string) (string, string) {
	var quote byte
	for i := 0; i < len(s); i++ {
		switch {
		case quote != 0:
			if s[i] == quote {
				quote = 0
			}
		case s[i] == '\'' || s[i] == '"':
			quote = s[i]
		case s[i] == ' ' || s[i] == '\t':
			return s[:i], strings.TrimSpace(s[i:])
		}
	}
	return s, ""
}

var statusValue = regexp.MustCompile(`^[1-5]([0-9][0-9]|xx)$`)

// check sees that the operator and the value make sense for the subject.
func (e *Expectation) check() error {
	bare := e.op == "exists" || e.op == "missing"
	switch {
	case bare && e.value != "":
		return fmt.Errorf("%s takes no value", e.op)
	case bare && e.subject != "header" && e.subject != "json":
		return fmt.Errorf("%s is for header and json", e.op)
	case bare:
		return nil
	case e.value == "":
		return fmt.Errorf("%s needs a value", e.op)
	}
	order := strings.ContainsAny(e.op, "<>")
	switch e.subject {
	case "status":
		if !statusValue.MatchString(e.value) || order && strings.HasSuffix(e.value, "xx") || e.op == "contains" || e.op == "matches" {
			return errors.New("status expects a number such as 200, or 2xx")
		}
		return nil
	case "time":
		d, err := time.ParseDuration(strings.ReplaceAll(e.value, " ", ""))
		if err != nil || !strings.HasPrefix(e.op, "<") {
			return errors.New("time expects a limit, as in time < 500ms")
		}
		e.limit = d
		return nil
	}
	if e.op == "matches" {
		var err error
		if e.re, err = regexp.Compile(unquote(e.value)); err != nil {
			return errors.New("matches expects a regular expression: " + strings.TrimPrefix(err.Error(), "error parsing regexp: "))
		}
		return nil
	}
	if e.subject == "json" && e.op != "contains" {
		if !json.Valid([]byte(e.value)) {
			return errors.New(`json expects a JSON value: 7, true, null, or "text" in quotes`)
		}
		if _, ok := number(e.value); order && !ok {
			return fmt.Errorf("%s compares numbers", e.op)
		}
		return nil
	}
	if _, ok := number(e.value); order && (!ok || e.subject == "body") {
		return fmt.Errorf("%s compares numbers", e.op)
	}
	e.value = unquote(e.value)
	return nil
}

// unquote removes the quotes of "text"; without them the value is as it is.
func unquote(s string) string {
	var out string
	if strings.HasPrefix(s, `"`) && json.Unmarshal([]byte(s), &out) == nil {
		return out
	}
	return s
}

func number(s string) (*big.Rat, bool) {
	if len(s) > 100 || strings.ContainsAny(s, "/_xXpP") {
		return nil, false
	}
	if i := strings.IndexAny(s, "eE"); i >= 0 {
		if n, err := strconv.Atoi(s[i+1:]); err != nil || n > 400 || n < -400 {
			return nil, false // 1e999999999 would take all the memory
		}
	}
	return new(big.Rat).SetString(s)
}

// compare says whether got op want holds.
func compare(got, op, want string) bool {
	a, okA := number(got)
	b, okB := number(want)
	switch op {
	case "==":
		return got == want || okA && okB && a.Cmp(b) == 0
	case "!=":
		return !compare(got, "==", want)
	case "contains":
		return strings.Contains(got, want)
	}
	if !okA || !okB {
		return false
	}
	c := a.Cmp(b)
	return op == "<" && c < 0 || op == ">" && c > 0 || op == "<=" && c <= 0 || op == ">=" && c >= 0
}

// Check returns "" when the response is as expected, and otherwise what it
// is instead.
func (e *Expectation) Check(x *exchange.Exchange, body []byte) string {
	h := x.Last()
	if h == nil || x.Failure != nil {
		return "there is no whole response"
	}
	switch e.subject {
	case "status":
		got := strconv.Itoa(h.Status)
		ok := compare(got, e.op, e.value)
		if class, isClass := strings.CutSuffix(e.value, "xx"); isClass {
			ok = strings.HasPrefix(got, class) == (e.op == "==")
		}
		return unless(ok, "it is "+got+" "+h.Reason)
	case "time":
		return unless(x.Total < e.limit || e.op == "<=" && x.Total == e.limit, "it took "+x.Total.Round(100*time.Microsecond).String())
	case "body":
		return e.text(string(body), "the body")
	case "header":
		var values []string
		for _, y := range h.Headers {
			if strings.EqualFold(y.Name, e.name) {
				values = append(values, y.Value)
			}
		}
		if e.op == "missing" {
			return unless(len(values) == 0, "it is there: "+strings.Join(values, ", "))
		}
		if len(values) == 0 {
			return "there is no such header"
		}
		if e.op == "exists" {
			return ""
		}
		return e.text(strings.Join(values, ", "), "it")
	}
	doc, err := jsonpath.Decode(body)
	if err != nil {
		return err.Error()
	}
	v, err := e.path.Get(doc)
	switch {
	case e.op == "missing":
		return unless(err != nil, "it is "+short(jsonpath.Text(v)))
	case err != nil:
		return err.Error()
	case e.op == "exists":
		return ""
	}
	got := jsonpath.Text(v)
	switch e.op {
	case "matches":
		return unless(e.re.MatchString(got), "it is "+short(got))
	case "contains":
		if list, ok := v.([]any); ok {
			return unless(slices.ContainsFunc(list, func(x any) bool { return same(x, e.value) || jsonpath.Text(x) == e.value }), "it is "+short(got))
		}
		return unless(strings.Contains(got, unquote(e.value)), "it is "+short(got))
	case "==":
		return unless(same(v, e.value), "it is "+short(quoted(v)))
	case "!=":
		return unless(!same(v, e.value), "it is "+short(quoted(v)))
	}
	if _, ok := v.(json.Number); !ok {
		return "it is " + jsonpath.TypeOf(v) + ": " + short(got)
	}
	return unless(compare(got, e.op, e.value), "it is "+short(got))
}

func unless(ok bool, got string) string {
	if ok {
		return ""
	}
	return got
}

func (e *Expectation) text(got, what string) string {
	ok := false
	if e.op == "matches" {
		ok = e.re.MatchString(got)
	} else {
		ok = compare(got, e.op, e.value)
	}
	return unless(ok, what+" is "+short(got))
}

// quoted is a value as it is written in an expectation.
func quoted(v any) string {
	if s, ok := v.(string); ok {
		return strconv.Quote(s)
	}
	return jsonpath.Text(v)
}

// same compares a value with one in JSON: 1.0 is 1, and the order of an
// object's members does not count.
func same(v any, want string) bool {
	w, err := jsonpath.Decode([]byte(want))
	return err == nil && equal(v, w)
}

func equal(a, b any) bool {
	switch x := a.(type) {
	case json.Number:
		y, ok := b.(json.Number)
		return ok && compare(x.String(), "==", y.String())
	case []any:
		y, ok := b.([]any)
		return ok && slices.EqualFunc(x, y, equal)
	case map[string]any:
		y, ok := b.(map[string]any)
		if !ok || len(x) != len(y) {
			return false
		}
		for k, v := range x {
			if w, ok := y[k]; !ok || !equal(v, w) {
				return false
			}
		}
		return true
	}
	return a == b
}

func short(s string) string {
	if r := []rune(s); len(r) > 200 {
		return string(r[:200]) + "…"
	}
	return s
}
