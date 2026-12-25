// Package request turns what was typed, a pasted curl command or the short
// form (POST :8000/login user=ada), into a Request, and a Request back into
// curl. It describes; it sends nothing, and reads files only through Env.
package request

import "time"

// Request is what the user asked for, before variables are filled in and
// files are read.
type Request struct {
	Method string
	URL    Text   // with a scheme, unless it starts with a variable
	Query  []Data // added to the URL's own query
	// Headers are the ones asked for, and those parley adds because of the
	// body, which are marked. The client adds the rest (Host, User-Agent).
	Headers []Header
	Body    Body

	User      Text // user:password, for basic authentication
	Bearer    Text
	Netrc     Netrc
	NetrcFile Text   // "" for ~/.netrc
	Cookies   []Text // curl's -b: name=value pairs, or, without a "=", a file
	CookieJar Text   // where to save the cookies at the end

	Follow       bool // redirects
	MaxRedirects int  // -1: no limit
	Compressed   bool // ask for a compressed response

	HTTP       HTTPVersion
	IP         int  // 4 or 6: only such addresses; 0: any
	Insecure   bool // do not verify the certificate
	CACert     Text
	Cert, Key  Text // PEM files; without a Key, it is in Cert
	MinTLS     TLSVersion
	MaxTLS     TLSVersion
	Resolve    []string // curl's --resolve: host:port:address[,address]
	UnixSocket Text

	Proxy     Text
	ProxyUser Text
	NoProxy   *Text // nil: what the environment says

	Timeout        time.Duration // for everything; 0: no limit asked for
	ConnectTimeout time.Duration
	Retry          Retry

	Output     Text // file to write the body to
	RemoteName bool // name that file after the URL
	Resume     bool // continue a partial download
}

// DefaultMaxRedirects is curl's.
const DefaultMaxRedirects = 50

// Header is one header line.
type Header struct {
	Name   string
	Value  Text
	Remove bool // send none, not even the one parley or HTTP would add
	Added  bool // by parley, not by the user
}

// Body is what is sent after the headers: at most one of its fields is set.
type Body struct {
	Fields []Field // name=value and name:=json: a JSON object
	Data   []Data  // -d and its relatives, joined
	Form   []Part  // -F: multipart/form-data
	Upload Text    // -T: a file, or "-" for standard input
}

// IsZero reports whether there is no body.
func (b Body) IsZero() bool {
	return len(b.Fields) == 0 && len(b.Data) == 0 && len(b.Form) == 0 && b.Upload == ""
}

// Field is a member of a JSON object.
type Field struct {
	Name  string
	Value Text
	JSON  bool // Value is JSON itself, not a string
}

// Data is a piece of a body or of a query.
type Data struct {
	Kind DataKind
	Name Text // for Encoded: put before the value as it is, with a "="
	// The content: Value, or what File holds ("-": standard input).
	Value Text
	File  Text
}

// DataKind says how a piece of data is read, encoded and joined.
type DataKind int

const (
	Plain   DataKind = iota // -d: as it is; a file loses its line breaks
	Binary                  // --data-binary: as it is, a file too
	JSON                    // --json: like Binary, and joined without "&"
	Encoded                 // --data-urlencode: percent-encoded
)

// Part is one part of a multipart form.
type Part struct {
	Name     Text
	Value    Text
	File     Text // the content comes from this file instead ("-": standard input)
	Inline   bool // curl's name=<file: sent as a value, not as a file
	Type     Text // the part's Content-Type; "": from the file's name
	Filename Text // "": the file's own
}

// Netrc says whether logins come from a .netrc file.
type Netrc int

const (
	NetrcOff      Netrc = iota
	NetrcOptional       // where the request has no login of its own
	NetrcRequired       // instead of the URL's login
)

// HTTPVersion is the version of HTTP asked for.
type HTTPVersion int

const (
	HTTPAny HTTPVersion = iota
	HTTP1
	HTTP2
	HTTP2Prior // HTTP/2 without asking first, also over plain http
)

// TLSVersion is a version of TLS, as a limit.
type TLSVersion int

const (
	TLSAny TLSVersion = iota
	TLS10
	TLS11
	TLS12
	TLS13
)

// Retry says when to send again. The zero value never does.
type Retry struct {
	Max         int
	Delay       time.Duration // 0: grows from one second, doubling
	MaxTime     time.Duration
	Refused     bool // also when the connection is refused
	EveryFailed bool // after any error
}

// Error is a mistake in a command. Its text never quotes a value, which may
// be a secret: Arg says where to look.
type Error struct {
	Arg int // the argument at fault, counted from 1; 0: the whole command
	Msg string
}

func (e *Error) Error() string { return e.Msg }
