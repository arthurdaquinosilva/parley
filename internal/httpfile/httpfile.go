// Package httpfile reads and writes .http files, the format that JetBrains'
// editors and VS Code's REST Client share, and runs the requests in them.
// What only parley understands is written as comments, so that the others
// still read the files.
package httpfile

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/arthurdaquinosilva/parley/internal/expect"
)

// File is a parsed .http file.
type File struct {
	Path     string
	Vars     map[string]string // @name = value; the values may hold {{…}}
	Requests []*Request
	Warnings []string // what is in it that parley does not do
}

// Request is a request in a file, before its variables are filled in.
type Request struct {
	Name  string // from # @name: what other requests call it
	Title string // the text after ###
	Line  int    // of the request line, from 1

	Curl    string // the request is a curl command
	Method  string
	URL     string
	Version string // "HTTP/2"
	Headers []Header
	Body    []string // its lines

	NoRedirect bool
	Insecure   bool
	Timeout    time.Duration
	Expect     []expect.Expectation
}

// Header is a header line of a file.
type Header struct{ Name, Value string }

// Label is what to call the request in a list.
func (r *Request) Label() string {
	switch {
	case r.Name != "":
		return r.Name
	case r.Title != "":
		return r.Title
	case r.Curl != "":
		return r.Curl
	}
	return r.Method + " " + r.URL
}

// Find is the request of a name, a title or a number in the file.
func (f *File) Find(name string) (*Request, error) {
	for _, r := range f.Requests {
		if r.Name == name {
			return r, nil
		}
	}
	for _, r := range f.Requests {
		if strings.EqualFold(r.Title, name) {
			return r, nil
		}
	}
	if n, err := strconv.Atoi(name); err == nil && n >= 1 && n <= len(f.Requests) {
		return f.Requests[n-1], nil
	}
	var known []string
	for _, r := range f.Requests {
		known = append(known, r.Label())
	}
	return nil, fmt.Errorf("%s has no request %q; it has: %s", f.Path, name, strings.Join(known, ", "))
}

var (
	fileVar     = regexp.MustCompile(`^@([A-Za-z_][A-Za-z0-9_.-]*)\s*=\s*(.*)$`)
	directive   = regexp.MustCompile(`^(?:#|//)\s*@([a-z-]+)(?:\s+|\s*=\s*|$)(.*)$`)
	requestLine = regexp.MustCompile(`^(?:([A-Z][A-Z_-]*)\s+)?(\S.*?)(?:\s+(HTTP/[0-9.]+)(?:\s+\(Prior Knowledge\))?)?$`)
	validName   = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_-]*$`)
)

func isComment(l string) bool { return strings.HasPrefix(l, "#") || strings.HasPrefix(l, "//") }

// Parse reads a file. An error names the line.
func Parse(path, text string) (*File, error) {
	f := &File{Path: path, Vars: map[string]string{}}
	lines := strings.Split(strings.TrimPrefix(text, "\ufeff"), "\n")
	for i := range lines {
		lines[i] = strings.TrimSuffix(lines[i], "\r")
	}
	if n := len(lines); lines[n-1] == "" {
		lines = lines[:n-1]
	}
	start, title := 0, ""
	for i := 0; i <= len(lines); i++ {
		if i < len(lines) && !strings.HasPrefix(lines[i], "###") {
			continue
		}
		if err := f.block(lines[start:i], start, title); err != nil {
			return nil, err
		}
		if i < len(lines) {
			start, title = i+1, strings.TrimSpace(strings.TrimLeft(lines[i], "#"))
		}
	}
	names := map[string]int{}
	for _, r := range f.Requests {
		if r.Name == "" {
			continue
		}
		if first := names[r.Name]; first > 0 {
			return nil, f.errorf(r.Line, "the name %s is taken by the request on line %d", r.Name, first)
		}
		names[r.Name] = r.Line
	}
	return f, nil
}

func (f *File) errorf(line int, format string, a ...any) error {
	return fmt.Errorf("%s:%d: %s", f.Path, line, fmt.Sprintf(format, a...))
}

func (f *File) warn(line int, text string) {
	f.Warnings = append(f.Warnings, fmt.Sprintf("%s:%d: %s", f.Path, line, text))
}

// block reads what stands between two ###. offset is the number of lines
// before it.
func (f *File) block(lines []string, offset int, title string) error {
	r := &Request{Title: title}
	i := 0
	// Comments, variables and scripts, up to the request line.
	for ; i < len(lines); i++ {
		l := strings.TrimSpace(lines[i])
		n := offset + i + 1
		switch {
		case l == "":
		case isComment(l):
			if err := f.directive(r, l, n); err != nil {
				return err
			}
		case strings.HasPrefix(l, "@"):
			m := fileVar.FindStringSubmatch(l)
			if m == nil {
				return f.errorf(n, "a variable is written @name = value")
			}
			f.Vars[m[1]] = strings.TrimSpace(m[2])
		case strings.HasPrefix(l, "<"):
			i = f.script(lines, i, n)
		default:
			goto request
		}
	}
	return nil // no request: comments and variables only

request:
	r.Line = offset + i + 1
	f.Requests = append(f.Requests, r)
	first := strings.TrimSpace(lines[i])
	if first == "curl" || strings.HasPrefix(first, "curl ") {
		var command []string
		for ; i < len(lines); i++ {
			if t := strings.TrimSpace(lines[i]); len(command) > 0 && t == "" && !strings.HasSuffix(command[len(command)-1], "\\") {
				break
			}
			command = append(command, lines[i])
		}
		r.Curl = strings.TrimSpace(strings.Join(command, "\n"))
		return nil
	}
	m := requestLine.FindStringSubmatch(first)
	r.Method, r.URL, r.Version = m[1], m[2], m[3]
	if r.Method == "" {
		r.Method = "GET"
	}
	// The query may go on in the next lines.
	for i++; i < len(lines); i++ {
		l := strings.TrimSpace(lines[i])
		if !strings.HasPrefix(l, "?") && !strings.HasPrefix(l, "&") {
			break
		}
		if v := regexp.MustCompile(`\s+(HTTP/[0-9.]+)$`).FindStringSubmatch(l); v != nil {
			r.Version, l = v[1], strings.TrimSpace(strings.TrimSuffix(l, v[1]))
		}
		r.URL += l
	}
	for ; i < len(lines); i++ {
		l := strings.TrimSpace(lines[i])
		n := offset + i + 1
		if l == "" {
			i++
			break
		}
		if isComment(l) {
			if err := f.directive(r, l, n); err != nil {
				return err
			}
			continue
		}
		name, value, ok := strings.Cut(l, ":")
		if !ok {
			return f.errorf(n, "expected a header, as in Name: value, or an empty line before the body")
		}
		r.Headers = append(r.Headers, Header{strings.TrimSpace(name), strings.TrimSpace(value)})
	}
	// The body, up to what other tools do with the response.
	for ; i < len(lines); i++ {
		l, n := lines[i], offset+i+1
		switch {
		case strings.HasPrefix(l, "> {%"):
			i = f.script(lines, i, n)
		case strings.HasPrefix(l, "> ") && strings.HasSuffix(strings.TrimSpace(l), ".js"):
			f.warn(n, "the script is not run: write what it checks as # @expect")
		case strings.HasPrefix(l, ">> ") || strings.HasPrefix(l, ">>! "):
			f.warn(n, "the response is not saved: use parley run -o FILE")
		case strings.HasPrefix(l, "<> "): // JetBrains' links to old responses
		default:
			r.Body = append(r.Body, l)
		}
	}
	for len(r.Body) > 0 && strings.TrimSpace(r.Body[len(r.Body)-1]) == "" {
		r.Body = r.Body[:len(r.Body)-1]
	}
	return nil
}

// script skips a {% … %}, and returns the line it ends on.
func (f *File) script(lines []string, i, n int) int {
	f.warn(n, "the script is not run: write what it checks as # @expect, and use {{name.response.body.$.x}} for values")
	for j := i; j < len(lines); j++ {
		if strings.Contains(lines[j], "%}") {
			return j
		}
	}
	return len(lines)
}

// directive reads a comment, which may be # @name value.
func (f *File) directive(r *Request, l string, n int) error {
	m := directive.FindStringSubmatch(l)
	if m == nil {
		return nil
	}
	value := strings.TrimSpace(m[2])
	switch m[1] {
	case "name":
		if !validName.MatchString(value) {
			return f.errorf(n, "@name expects one word of letters, digits, - and _")
		}
		r.Name = value
	case "expect":
		e, err := expect.Parse(value)
		if err != nil {
			return f.errorf(n, "@expect: %v", err)
		}
		e.Line = n
		r.Expect = append(r.Expect, e)
	case "no-redirect":
		r.NoRedirect = true
	case "insecure":
		r.Insecure = true
	case "timeout":
		d, err := time.ParseDuration(strings.ReplaceAll(value, " ", ""))
		if s, e := strconv.ParseFloat(value, 64); e == nil { // JetBrains: seconds
			d, err = time.Duration(s*float64(time.Second)), nil
		}
		if err != nil || d <= 0 {
			return f.errorf(n, "@timeout expects a time, such as 5s")
		}
		r.Timeout = d
	case "prompt":
		return f.errorf(n, "@prompt is not supported: use an environment, or {{$processEnv NAME}}")
	}
	return nil // other tools have directives of their own
}

// ErrNoRequests is a file with nothing to send.
var ErrNoRequests = errors.New("there are no requests in it")
