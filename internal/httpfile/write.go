package httpfile

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"

	"github.com/arthurdaquinosilva/parley/internal/request"
	"github.com/arthurdaquinosilva/parley/internal/secret"
)

// Format writes a request for a .http file, under a name. A variable becomes
// {{$processEnv NAME}}, which VS Code understands too. What the format
// cannot say, such as a proxy, makes it a curl command, which it can hold.
func Format(name string, r request.Request) (string, error) {
	if !validName.MatchString(name) {
		return "", errors.New("a name is one word of letters, digits, - and _")
	}
	if _, hidden := (&secret.Mask{}).Request(r); hidden {
		return "", errors.New("the request has a secret written out in it: put that in a variable, as $NAME, and save it then")
	}
	head := "### " + name + "\n# @name " + name + "\n"
	if text, ok := plain(r); ok {
		return head + text, nil
	}
	command := r.Curl()
	if strings.Contains(command, "{{") || strings.Contains(command, "\n") {
		return "", errors.New("the request cannot be written in a .http file: it has {{ or a line break in it")
	}
	return head + variables.ReplaceAllString(command, "{{$$processEnv $1}}") + "\n", nil
}

var variables = regexp.MustCompile(`\$\{([A-Za-z_][A-Za-z0-9_]*)\}`)

// plain writes a request in the format's own way; ok is false when it
// cannot say everything.
func plain(r request.Request) (string, bool) {
	known := request.Request{Method: r.Method, URL: r.URL, Headers: r.Headers, User: r.User, Bearer: r.Bearer, Query: r.Query, Body: r.Body,
		Timeout: r.Timeout, Insecure: r.Insecure, Follow: r.Follow, HTTP: r.HTTP, MaxRedirects: request.DefaultMaxRedirects}
	if !reflect.DeepEqual(known, r) || r.HTTP == request.HTTP2Prior || len(r.Body.Form) > 0 || len(r.Query) > 0 && r.Query[0].File != "" {
		return "", false
	}
	ok := true
	// write puts a Text in the file's words.
	write := func(t request.Text) string {
		if strings.Contains(string(t), "{{") {
			ok = false
		}
		s := variables.ReplaceAllString(string(t), "\x00$1\x00")
		p, _ := request.Text(s).Plain()
		parts := strings.Split(p, "\x00")
		for i := 1; i < len(parts); i += 2 {
			parts[i] = "{{$processEnv " + parts[i] + "}}"
		}
		return strings.Join(parts, "")
	}
	var b strings.Builder
	if !r.Follow {
		b.WriteString("# @no-redirect\n")
	}
	if r.Insecure {
		b.WriteString("# @insecure\n")
	}
	if r.Timeout > 0 {
		fmt.Fprintf(&b, "# @timeout %s\n", r.Timeout)
	}
	url := r.URL
	if len(r.Query) > 0 {
		for _, d := range r.Query {
			if d.File != "" || d.Kind == request.Encoded && len(d.Value.Vars()) > 0 {
				return "", false // nothing would encode the value
			}
		}
		query := r
		query.URL, query.Body = "https://x/", request.Body{}
		full, err := query.FullURL(request.Env{Lookup: func(n string) (string, bool) { return "\x00" + n + "\x00", true }})
		if err != nil {
			return "", false
		}
		_, q, _ := strings.Cut(full, "?")
		join := "?"
		if strings.Contains(string(url), "?") {
			join = "&"
		}
		base, _, _ := strings.Cut(string(url), "#")
		url = request.Text(base+join) + request.Literal(q)
	}
	line := r.Method + " " + write(url)
	if r.HTTP != request.HTTPAny {
		line += map[request.HTTPVersion]string{request.HTTP1: " HTTP/1.1", request.HTTP2: " HTTP/2"}[r.HTTP]
	}
	b.WriteString(line + "\n")
	if r.User != "" {
		if !strings.Contains(string(r.User), ":") {
			return "", false
		}
		b.WriteString("Authorization: Basic " + write(r.User) + "\n")
	}
	if r.Bearer != "" {
		b.WriteString("Authorization: Bearer " + write(r.Bearer) + "\n")
	}
	for _, h := range r.Headers {
		if h.Remove || h.Value == "" {
			return "", false
		}
		b.WriteString(h.Name + ": " + write(h.Value) + "\n")
	}
	body := ""
	switch {
	case r.Body.Upload == "-":
		return "", false
	case r.Body.Upload != "":
		// -T adds the file's name to a URL that ends in /.
		same, env := r, request.Env{Lookup: func(n string) (string, bool) { return "https://x/" + n, true }}
		same.Body = request.Body{}
		with, err1 := r.FullURL(env)
		without, err2 := same.FullURL(env)
		if err1 != nil || err2 != nil || with != without {
			return "", false
		}
		body = "< " + write(r.Body.Upload)
	case len(r.Body.Fields) > 0:
		text := request.FieldsText(r.Body.Fields)
		var pretty bytes.Buffer
		if json.Indent(&pretty, []byte(text), "", "  ") == nil {
			text = request.Text(pretty.String())
		}
		body = write(text)
	case len(r.Body.Data) == 1 && r.Body.Data[0].Kind != request.Encoded:
		if d := r.Body.Data[0]; d.File == "" {
			body = write(d.Value)
		} else if d.Kind != request.Plain && d.File != "-" {
			body = "< " + write(d.File)
		} else {
			return "", false
		}
	case len(r.Body.Data) > 0:
		return "", false
	}
	for l := range strings.SplitSeq(body, "\n") { // what the format would read as its own
		if strings.HasPrefix(l, "###") || strings.HasPrefix(l, ">") || strings.HasPrefix(l, "<") && r.Body.Upload == "" && (len(r.Body.Data) == 0 || r.Body.Data[0].File == "") {
			return "", false
		}
	}
	if strings.HasSuffix(body, "\n") || strings.HasPrefix(body, "\n") || strings.Contains(body, "\r") || strings.ContainsAny(line, "\r\n") {
		return "", false
	}
	if body != "" {
		b.WriteString("\n" + body + "\n")
	}
	return b.String(), ok
}

// Save adds a request at the end of a file, which is made if need be. It
// changes nothing that is there.
func Save(path, name string, r request.Request) error {
	text, err := Format(name, r)
	if err != nil {
		return err
	}
	old, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if len(old) > 0 {
		f, err := Parse(path, string(old))
		if err != nil {
			return err
		}
		for _, q := range f.Requests {
			if q.Name == name {
				return fmt.Errorf("%s has a request named %s already", path, name)
			}
		}
		if !bytes.HasSuffix(old, []byte("\n")) {
			text = "\n" + text
		}
		text = "\n" + text
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	_, err = f.WriteString(text)
	if e := f.Close(); err == nil {
		err = e
	}
	return err
}

// Load reads and parses a file.
func Load(path string) (*File, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return Parse(path, string(b))
}

// List finds the .http and .rest files of a project: those under root, but
// not in hidden folders, or those of dependencies.
func List(root string) ([]string, error) {
	var found []string
	seen := 0
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil // a folder that cannot be read has none
		}
		if seen++; seen > 50_000 {
			return fs.SkipAll
		}
		if d.IsDir() {
			if n := d.Name(); path != root && (strings.HasPrefix(n, ".") || n == "node_modules" || n == "vendor" || n == "target" || n == "dist") {
				return fs.SkipDir
			}
			return nil
		}
		if ext := filepath.Ext(path); ext == ".http" || ext == ".rest" {
			found = append(found, path)
		}
		return nil
	})
	return found, err
}
