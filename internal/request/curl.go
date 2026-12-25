package request

import (
	"slices"
	"strconv"
	"strings"
	"time"
)

// Curl is a curl command that sends the same request. Variables stay
// variables, for the shell to fill in, so no secret is written out that was
// not written in the request.
//
// One difference is left: a shell does not escape for JSON what a variable
// holds, so a quote in the value of a name=$VAR field would break the body.
func (r *Request) Curl() string {
	c := &command{}
	c.words = append(c.words, "curl")
	hasBody := !r.Body.IsZero()

	// curl encodes the query: with -G, or, when there is a body, with
	// --url-query, which needs curl 7.87.
	c.flag(len(r.Query) > 0 && !hasBody, "-G")
	switch {
	case r.Method == "HEAD" && !hasBody:
		c.flag(true, "-I")
	case r.Method != r.impliedMethod():
		c.words = append(c.words, "-X", quote(Literal(r.Method)))
	}
	c.flag(globs(r.URL), "-g")
	c.flag(squash(string(r.URL)) != string(r.URL), "--path-as-is")
	c.words = append(c.words, quote(r.URL))

	for _, h := range r.Headers {
		switch {
		case h.Added && h.Name == "Content-Type" && h.Value == formType && len(r.Body.Data) > 0:
			// curl adds it too.
		case h.Remove:
			c.option("-H", Literal(h.Name+":"))
		case h.Value == "":
			c.option("-H", Literal(h.Name+";"))
		default:
			c.option("-H", Literal(h.Name)+": "+h.Value)
		}
	}
	if len(r.Body.Data) > 0 && !slices.ContainsFunc(r.Headers, func(h Header) bool { return strings.EqualFold(h.Name, "Content-Type") }) {
		c.option("-H", "Content-Type:") // curl would add one
	}
	if n := len(r.Body.Data); n > 1 && slices.ContainsFunc(r.Body.Data[1:], func(d Data) bool { return d.Kind == JSON }) &&
		!slices.ContainsFunc(r.Headers, func(h Header) bool { return strings.EqualFold(h.Name, "Accept") }) {
		c.option("-H", "Accept: */*") // --json, which joins them, would add another
	}
	for _, d := range r.Query {
		switch {
		case !hasBody:
			c.data(d, false)
		case d.Kind == Encoded:
			c.option("--url-query", d.encodedValue())
		default: // never a file: only -G gives one, and then there is no body
			c.option("--url-query", "+"+d.Value)
		}
	}
	if f := r.Body.Fields; len(f) > 0 {
		c.data(Data{Value: FieldsText(f)}, false)
	}
	for i, d := range r.Body.Data {
		c.data(d, i > 0)
	}
	for _, p := range r.Body.Form {
		c.part(p)
	}
	c.option("-T", r.Body.Upload)

	c.option("-u", r.User)
	c.option("--oauth2-bearer", r.Bearer)
	c.flag(r.Netrc == NetrcOptional, "--netrc-optional")
	c.flag(r.Netrc == NetrcRequired && r.NetrcFile == "", "-n")
	c.option("--netrc-file", r.NetrcFile)
	for _, b := range r.Cookies {
		c.words = append(c.words, "-b", quote(b))
	}
	c.option("-c", r.CookieJar)

	c.flag(r.Follow, "-L")
	if r.MaxRedirects != DefaultMaxRedirects {
		c.words = append(c.words, "--max-redirs", strconv.Itoa(r.MaxRedirects))
	}
	c.flag(r.Compressed, "--compressed")
	c.flag(r.HTTP == HTTP1, "--http1.1")
	c.flag(r.HTTP == HTTP2, "--http2")
	c.flag(r.HTTP == HTTP2Prior, "--http2-prior-knowledge")
	c.flag(r.IP == 4, "-4")
	c.flag(r.IP == 6, "-6")
	for _, s := range r.Resolve {
		c.option("--resolve", Literal(s))
	}
	c.option("--unix-socket", r.UnixSocket)
	c.option("-x", r.Proxy)
	c.option("-U", r.ProxyUser)
	if r.NoProxy != nil {
		c.words = append(c.words, "--noproxy", quote(*r.NoProxy))
	}

	c.flag(r.Insecure, "-k")
	c.option("--cacert", r.CACert)
	c.option("--cert", r.Cert)
	c.option("--key", r.Key)
	if r.MinTLS != TLSAny {
		c.words = append(c.words, "--tlsv1."+strconv.Itoa(int(r.MinTLS-TLS10)))
	}
	if r.MaxTLS != TLSAny {
		c.words = append(c.words, "--tls-max", "1."+strconv.Itoa(int(r.MaxTLS-TLS10)))
	}

	c.seconds("-m", r.Timeout)
	c.seconds("--connect-timeout", r.ConnectTimeout)
	if r.Retry.Max > 0 {
		c.words = append(c.words, "--retry", strconv.Itoa(r.Retry.Max))
	}
	c.seconds("--retry-delay", r.Retry.Delay)
	c.seconds("--retry-max-time", r.Retry.MaxTime)
	c.flag(r.Retry.Refused, "--retry-connrefused")
	c.flag(r.Retry.EveryFailed, "--retry-all-errors")

	c.option("-o", r.Output)
	c.flag(r.RemoteName, "-O")
	c.flag(r.Resume, "-C -")
	return strings.Join(c.words, " ")
}

type command struct{ words []string }

func (c *command) flag(on bool, name string) {
	if on {
		c.words = append(c.words, name)
	}
}

// option adds an option that has a value, unless that is empty.
func (c *command) option(name string, value Text) {
	if value != "" {
		c.words = append(c.words, name, quote(value))
	}
}

func (c *command) seconds(name string, d time.Duration) {
	if d > 0 {
		c.words = append(c.words, name, strconv.FormatFloat(d.Seconds(), 'f', -1, 64))
	}
}

// data adds a piece of a body, or with -G of the query. joined is whether
// something comes before it.
func (c *command) data(d Data, joined bool) {
	name, value := "-d", d.Value
	switch {
	case d.Kind == Encoded:
		name, value = "--data-urlencode", d.encodedValue()
	case d.File != "":
		name = map[DataKind]string{Plain: "-d", Binary: "--data-binary", JSON: "--data-binary"}[d.Kind]
		if d.Kind == JSON && joined {
			name = "--json"
		}
		value = "@" + d.File
	case d.Kind == JSON && joined: // joined without a "&"
		name = "--json"
	case strings.HasPrefix(string(value), "@") || startsWithVar(value): // which may hold one
		name = "--data-raw"
	}
	c.words = append(c.words, name, quote(value))
}

// encodedValue is the opposite of encoded.
func (d Data) encodedValue() Text {
	if d.File != "" {
		return d.Name + "@" + d.File
	}
	return d.Name + "=" + d.Value
}

func (c *command) part(p Part) {
	simple := p.File == "" && p.Type == "" && p.Filename == ""
	if v := formValue(p.Value); simple && (v != p.Value || startsWithVar(v)) {
		c.words = append(c.words, "--form-string", quote(p.Name+"="+p.Value))
		return
	}
	s := p.Name + "="
	switch {
	case p.Inline:
		s += "<" + formValue(p.File)
	case p.File != "":
		s += "@" + formValue(p.File)
	default:
		s += formValue(p.Value)
	}
	if p.Type != "" {
		s += ";type=" + p.Type
	}
	if p.Filename != "" {
		s += ";filename=" + formValue(p.Filename)
	}
	c.words = append(c.words, "-F", quote(s))
}

// FieldsText is the JSON object with its variables still in it.
func FieldsText(fields []Field) Text {
	var b strings.Builder
	for i, f := range fields {
		b.WriteString(map[bool]string{true: "{", false: ","}[i == 0])
		b.WriteString(string(Literal(jsonString(f.Name))) + ":")
		if f.JSON {
			b.WriteString(string(f.Value))
			continue
		}
		b.WriteByte('"')
		f.Value.each(func(s string) {
			s = jsonString(s)
			b.WriteString(string(Literal(s[1 : len(s)-1])))
		}, func(n string) { b.WriteString(string(variable(n))) })
		b.WriteByte('"')
	}
	b.WriteString("}")
	return Text(b.String())
}
