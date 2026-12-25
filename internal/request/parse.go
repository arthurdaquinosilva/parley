package request

import (
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"
)

// Parse reads a request as typed or pasted: a curl command, or the short
// form. A shell's quoting is understood; its commands are not run.
func Parse(text string) (Request, error) {
	words, err := split(text)
	if err != nil {
		return Request{}, err
	}
	return parse(words)
}

// ParseArgs is Parse for arguments that a shell has already split.
func ParseArgs(args []string) (Request, error) { return parse(wordsOf(args)) }

// OptionWidth is how many of the arguments after one of curl's options are
// its value: 0 or 1. It is 0 for what is no option.
func OptionWidth(arg string) int {
	if len(arg) < 2 || arg[0] != '-' {
		return 0
	}
	if strings.HasPrefix(arg, "--") {
		if o := byLong[arg[2:]]; o != nil && o.value != nil {
			return 1
		}
		return 0
	}
	for i := 1; i < len(arg); i++ {
		if o := byShort[arg[i]]; o == nil {
			return 0
		} else if o.value != nil {
			return map[bool]int{true: 1}[i+1 == len(arg)]
		}
	}
	return 0
}

var methods = []string{"GET", "POST", "PUT", "PATCH", "DELETE", "HEAD", "OPTIONS", "TRACE"}

// item is what may follow the URL in the short form, as in HTTPie. The
// earliest separator wins: a=b:c is a field, X-A:b=c a header.
var item = regexp.MustCompile(`(?s)^([^=:\s]+)(:=|==|=|:)(.*)$`)

type parser struct {
	r      Request
	curl   bool   // a curl command, not the short form
	arg    int    // the argument being read, from 1
	option string // the option being read, as typed

	method               string
	get, head            bool
	globoff, pathAsIs    bool
	netrc, netrcOptional bool
	urlGiven             bool
	url                  word
	data                 []Data   // -d: the body, or with -G the query
	defaults             []Header // from -A, -e and -r: a -H of that name wins
}

func (p *parser) errorf(format string, a ...any) error {
	return &Error{Arg: p.arg, Msg: fmt.Sprintf(format, a...)}
}

func parse(words []word) (Request, error) {
	p := &parser{r: Request{MaxRedirects: DefaultMaxRedirects}}
	i := 0
	if len(words) > 0 && words[0].raw == "curl" {
		p.curl = true
		i++
	}
	if i == len(words) {
		return Request{}, &Error{Msg: "nothing to send"}
	}
	if !p.curl {
		if m, ok := methodWord(words); ok {
			p.method = m
			i++
		}
	}
	operands := false // after --
	for i < len(words) {
		w := words[i]
		i++
		p.arg = i
		switch {
		case w.op:
			return Request{}, p.errorf("%s is for a shell: parley reads one request", w.raw)
		case !operands && w.raw == "--":
			operands = true
		case !operands && len(w.raw) > 1 && w.raw[0] == '-':
			used, err := p.readOption(w, words[i:])
			if err != nil {
				return Request{}, err
			}
			i += used
		default:
			if err := p.operand(w); err != nil {
				return Request{}, err
			}
		}
	}
	p.arg = 0
	if err := p.finish(); err != nil {
		return Request{}, err
	}
	return p.r, nil
}

// methodWord is the method that the short form starts with, if it does: a
// usual one in any case, or another in capitals with something after it.
func methodWord(words []word) (string, bool) {
	w := words[0].raw
	if m := strings.ToUpper(w); slices.Contains(methods, m) {
		return m, true
	}
	if len(words) < 2 || w == "" || strings.Trim(w, "ABCDEFGHIJKLMNOPQRSTUVWXYZ-_") != "" || w[0] == '-' {
		return "", false
	}
	return w, true
}

// readOption reads the option w, or a bundle of short ones, and returns how
// many of the words after it were its value.
func (p *parser) readOption(w word, rest []word) (int, error) {
	value := func(o *option, w word) error { return o.value(p, w) }
	next := func(o *option) (int, error) {
		if len(rest) == 0 || rest[0].op {
			return 0, p.errorf("%s needs a value", p.option)
		}
		p.arg++
		return 1, value(o, rest[0])
	}
	if strings.HasPrefix(w.raw, "--") {
		name, _, attached := strings.Cut(w.raw[2:], "=")
		p.option = "--" + name
		o, on := byLong[name], true
		if o == nil {
			if no, ok := strings.CutPrefix(name, "no-"); ok && byLong[no] != nil && byLong[no].value == nil {
				o, on = byLong[no], false
			}
		}
		switch {
		case o == nil:
			return 0, p.unknown(p.option)
		case o.value != nil && attached: // curl has no --name=value, but it is a common habit
			return 0, value(o, w.from(len(name)+3))
		case o.value != nil:
			return next(o)
		case attached:
			return 0, p.errorf("%s takes no value", p.option)
		case o.flag != nil:
			o.flag(p, on)
		}
		return 0, nil
	}
	for i := 1; i < len(w.raw); i++ {
		_, size := utf8.DecodeRuneInString(w.raw[i:])
		p.option = "-" + w.raw[i:i+size]
		o := byShort[w.raw[i]]
		switch {
		case o == nil:
			return 0, p.unknown(p.option)
		case o.value != nil && i+1 < len(w.raw):
			return 0, value(o, w.from(i+1))
		case o.value != nil:
			return next(o)
		case o.flag != nil:
			o.flag(p, true)
		}
	}
	return 0, nil
}

// operand reads an argument that is no option: the URL, then, in the short
// form, items.
func (p *parser) operand(w word) error {
	if !p.urlGiven {
		return p.setURL(w)
	}
	if p.curl {
		return p.errorf("unexpected argument after the URL: parley sends one request at a time (is a quote missing?)")
	}
	m := item.FindStringSubmatch(w.raw)
	if m == nil {
		if name, ok := strings.CutSuffix(w.raw, ";"); ok && isToken(name) {
			p.r.Headers = append(p.r.Headers, Header{Name: name})
			return nil
		}
		return p.errorf("unexpected argument: fields look like name=value (is a quote missing?)")
	}
	// The same split, on the value that may have variables.
	name, sep := m[1], m[2]
	at := item.FindStringSubmatchIndex(string(w.text))
	value := w.text[at[6]:]
	switch sep {
	case "=":
		return p.field(Field{Name: name, Value: value})
	case ":=":
		if !json.Valid([]byte(sample(value))) {
			return p.errorf("%s:= expects JSON, such as 36, true or '[1, 2]'", name)
		}
		return p.field(Field{Name: name, Value: value, JSON: true})
	case "==":
		p.r.Query = append(p.r.Query, Data{Kind: Encoded, Name: Literal(escape(name)), Value: value})
		return nil
	}
	return p.addHeader(name, value)
}

// field adds a member to the JSON body. A repeated name replaces the first.
func (p *parser) field(f Field) error {
	if v, _ := f.Value.Plain(); !utf8.ValidString(f.Name) || !utf8.ValidString(v) {
		return p.errorf("a field must be UTF-8 text, as JSON is: send other bytes with --data-binary")
	}
	for i, old := range p.r.Body.Fields {
		if old.Name == f.Name {
			p.r.Body.Fields[i] = f
			return nil
		}
	}
	p.r.Body.Fields = append(p.r.Body.Fields, f)
	return nil
}

// header reads the value of -H: "Name: value", "Name:" to send none, or
// "Name;" to send an empty one.
func (p *parser) header(w word) error {
	if strings.HasPrefix(w.raw, "@") {
		return p.errorf("curl's -H @file is not supported")
	}
	name, value, ok := strings.Cut(string(w.text), ":")
	if !ok {
		if name, ok := strings.CutSuffix(w.raw, ";"); ok && isToken(strings.TrimSpace(name)) {
			p.r.Headers = append(p.r.Headers, Header{Name: strings.TrimSpace(name)})
			return nil
		}
		return p.errorf("-H expects a header, as in 'Name: value'")
	}
	plain, _ := Text(name).Plain()
	return p.addHeader(strings.TrimSpace(plain), Text(value))
}

func (p *parser) addHeader(name string, value Text) error {
	if !isToken(name) {
		return p.errorf("that is no name for a header: it may have letters, digits and dashes")
	}
	if strings.ContainsAny(string(value), "\r\n\x00") {
		return p.errorf("the header %s has a line break in its value", name)
	}
	value = Text(strings.Trim(string(value), " \t"))
	p.r.Headers = append(p.r.Headers, Header{Name: name, Value: value, Remove: value == ""})
	return nil
}

// later adds the header of an option such as -A, unless -H has it too.
func (p *parser) later(name string, value Text) error {
	if strings.ContainsAny(string(value), "\r\n\x00") {
		return p.errorf("%s has a line break in its value", p.option)
	}
	value = Text(strings.Trim(string(value), " \t"))
	p.defaults = slices.DeleteFunc(p.defaults, func(h Header) bool { return h.Name == name })
	p.defaults = append(p.defaults, Header{Name: name, Value: value, Remove: value == ""})
	return nil
}

func (p *parser) setURL(w word) error {
	if p.urlGiven {
		return p.errorf("a second URL: parley sends one request at a time")
	}
	if w.raw == "" {
		return p.errorf("the URL is empty")
	}
	p.url, p.urlGiven = w, true
	return nil
}

// Header is the value of the last header of that name.
func (r *Request) Header(name string) (Text, bool) {
	for _, h := range slices.Backward(r.Headers) {
		if strings.EqualFold(h.Name, name) && !h.Remove {
			return h.Value, true
		}
	}
	return "", false
}

// add adds a header of parley's own, unless the user decided about it.
func (r *Request) add(name string, value Text) {
	if !slices.ContainsFunc(r.Headers, func(h Header) bool { return strings.EqualFold(h.Name, name) }) {
		r.Headers = append(r.Headers, Header{Name: name, Value: value, Added: true})
	}
}

// finish checks the request as a whole, and decides what was left open.
func (p *parser) finish() error {
	r := &p.r
	if !p.urlGiven {
		return p.errorf("the URL is missing")
	}
	url, err := p.finishURL()
	if err != nil {
		return err
	}
	r.URL = url

	if p.get {
		if !r.Body.IsZero() || slices.ContainsFunc(p.data, func(d Data) bool { return d.Kind == JSON }) {
			return p.errorf("-G puts -d in the URL: it does not go with another kind of body")
		}
		r.Query = append(r.Query, p.data...)
	} else {
		r.Body.Data = p.data
	}
	kinds := 0
	for _, given := range []bool{len(r.Body.Fields) > 0, len(r.Body.Data) > 0, len(r.Body.Form) > 0, r.Body.Upload != ""} {
		if given {
			kinds++
		}
	}
	switch {
	case kinds > 1:
		return p.errorf("a request has one body: use name=value fields, -d, -F or -T, not both")
	case p.head && kinds > 0:
		return p.errorf("-I asks for the headers only, so it sends no body")
	case r.User != "" && r.Bearer != "":
		return p.errorf("a request has one login: use -u or --oauth2-bearer, not both")
	case r.Output != "" && r.RemoteName:
		return p.errorf("the response goes to one file: use -o or -O, not both")
	case r.Resume && r.Output == "" && !r.RemoteName:
		return p.errorf("-C goes on with a file: name it with -o or -O")
	case r.MaxTLS != TLSAny && r.MinTLS > r.MaxTLS:
		return p.errorf("--tls-max is below the lowest version asked for")
	}

	for _, h := range p.defaults {
		if !slices.ContainsFunc(r.Headers, func(o Header) bool { return strings.EqualFold(o.Name, h.Name) }) {
			r.Headers = append(r.Headers, h)
		}
	}
	jsonOption := slices.ContainsFunc(p.data, func(d Data) bool { return d.Kind == JSON })
	switch d := r.Body.Data; {
	case len(r.Body.Fields) > 0, jsonOption:
		r.add("Content-Type", "application/json")
		r.add("Accept", "application/json")
	case len(d) == 1 && d[0].File == "" && d[0].Kind != Encoded && looksLikeJSON(d[0].Value):
		// curl would label it as a form, and nobody means that.
		r.add("Content-Type", "application/json")
	case len(d) > 0:
		r.add("Content-Type", formType)
	}

	switch {
	case r.NetrcFile != "" && !p.netrcOptional, p.netrc && !p.netrcOptional:
		r.Netrc = NetrcRequired
	case p.netrcOptional:
		r.Netrc = NetrcOptional
	}
	r.Method = p.method
	if r.Method == "" {
		r.Method = r.impliedMethod()
		if p.head {
			r.Method = "HEAD"
		}
	}
	return nil
}

const formType = "application/x-www-form-urlencoded"

// impliedMethod is the method curl takes from the body.
func (r *Request) impliedMethod() string {
	switch {
	case r.Body.Upload != "":
		return "PUT"
	case !r.Body.IsZero():
		return "POST"
	}
	return "GET"
}

// sample is t with 0 for each variable: JSON with variables is JSON when
// this is, whether they are in strings or stand for numbers.
func sample(t Text) string { return t.fill(func(string) string { return "0" }) }

func looksLikeJSON(t Text) bool {
	s := strings.TrimLeft(sample(t), " \t\r\n")
	return s != "" && (s[0] == '{' || s[0] == '[') && json.Valid([]byte(s))
}

// isToken reports whether s may name a method or a header (RFC 9110, 5.6.2).
func isToken(s string) bool {
	return s != "" && !strings.ContainsFunc(s, func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("!#$%&'*+-.^_`|~", r))
	})
}
