package request

import (
	"math"
	"slices"
	"strconv"
	"strings"
	"time"
)

// option is a curl option parley understands: a flag, one with a value, or
// a quiet one, which may have a value too, to be skipped.
type option struct {
	short byte
	long  string
	flag  func(p *parser, on bool)
	value func(p *parser, w word) error
	quiet bool // changes only curl's own output: accepted without effect
}

// The options, in the order of the documentation. Anything that is not here
// is an error that names it.
var options = []option{
	{short: 'X', long: "request", value: func(p *parser, w word) error {
		if !isToken(w.raw) {
			return p.errorf("-X expects a method, such as PUT")
		}
		p.method = w.raw
		return nil
	}},
	{long: "url", value: func(p *parser, w word) error { return p.setURL(w) }},
	{long: "url-query", value: func(p *parser, w word) error {
		if raw, ok := strings.CutPrefix(string(w.text), "+"); ok {
			p.r.Query = append(p.r.Query, Data{Value: Text(raw)})
			return nil
		}
		p.r.Query = append(p.r.Query, encoded(w.text))
		return nil
	}},
	{short: 'g', long: "globoff", flag: func(p *parser, on bool) { p.globoff = on }},
	{long: "path-as-is", flag: func(p *parser, on bool) { p.pathAsIs = on }},
	{short: 'H', long: "header", value: (*parser).header},
	{short: 'A', long: "user-agent", value: func(p *parser, w word) error { return p.later("User-Agent", w.text) }},
	{short: 'e', long: "referer", value: func(p *parser, w word) error {
		if strings.HasSuffix(w.raw, ";auto") {
			return p.errorf("curl's ;auto in -e is not supported")
		}
		return p.later("Referer", w.text)
	}},
	{short: 'r', long: "range", value: func(p *parser, w word) error { return p.later("Range", "bytes="+w.text) }},
	{long: "compressed", flag: func(p *parser, on bool) { p.r.Compressed = on }},

	{short: 'd', long: "data", value: dataOption(Plain, true)},
	{long: "data-ascii", value: dataOption(Plain, true)},
	{long: "data-raw", value: dataOption(Plain, false)},
	{long: "data-binary", value: dataOption(Binary, true)},
	{long: "json", value: func(p *parser, w word) error {
		if !p.curl {
			return p.errorf("--json with data is curl's: start with curl, or use name=value or -d")
		}
		return dataOption(JSON, true)(p, w)
	}},
	{long: "data-urlencode", value: func(p *parser, w word) error {
		p.data = append(p.data, encoded(w.shell))
		return nil
	}},
	{short: 'G', long: "get", flag: func(p *parser, on bool) { p.get = on }},
	{short: 'I', long: "head", flag: func(p *parser, on bool) { p.head = on }},
	{short: 'F', long: "form", value: func(p *parser, w word) error {
		part, err := parsePart(w.shell)
		if err != nil {
			return p.errorf("%s", err)
		}
		p.r.Body.Form = append(p.r.Body.Form, part)
		return nil
	}},
	{long: "form-string", value: func(p *parser, w word) error {
		name, value, ok := strings.Cut(string(w.shell), "=")
		if !ok || name == "" {
			return p.errorf("--form-string expects name=value")
		}
		p.r.Body.Form = append(p.r.Body.Form, Part{Name: Text(name), Value: Text(value)})
		return nil
	}},
	{short: 'T', long: "upload-file", value: func(p *parser, w word) error {
		if w.raw == "" || w.raw == "." || p.r.Body.Upload != "" {
			return p.errorf("-T expects one file, or - for standard input")
		}
		p.r.Body.Upload = w.text
		return nil
	}},

	{short: 'u', long: "user", value: text(func(r *Request) *Text { return &r.User })},
	{long: "basic", flag: func(*parser, bool) {}}, // the only kind for -u, so it is what -u already means
	{long: "oauth2-bearer", value: text(func(r *Request) *Text { return &r.Bearer })},
	{short: 'n', long: "netrc", flag: func(p *parser, on bool) { p.netrc = on }},
	{long: "netrc-optional", flag: func(p *parser, on bool) { p.netrcOptional = on }},
	{long: "netrc-file", value: text(func(r *Request) *Text { return &r.NetrcFile })},
	{short: 'b', long: "cookie", value: func(p *parser, w word) error {
		p.r.Cookies = append(p.r.Cookies, w.text)
		return nil
	}},
	{short: 'c', long: "cookie-jar", value: text(func(r *Request) *Text { return &r.CookieJar })},

	{short: 'L', long: "location", flag: func(p *parser, on bool) { p.r.Follow = on }},
	{long: "max-redirs", value: func(p *parser, w word) error {
		n, err := strconv.Atoi(w.raw)
		if err != nil || n < -1 {
			return p.errorf("--max-redirs expects a number, or -1 for no limit")
		}
		p.r.MaxRedirects = n
		return nil
	}},

	{long: "http1.1", flag: choose(func(r *Request) *HTTPVersion { return &r.HTTP }, HTTP1)},
	{long: "http2", flag: choose(func(r *Request) *HTTPVersion { return &r.HTTP }, HTTP2)},
	{long: "http2-prior-knowledge", flag: choose(func(r *Request) *HTTPVersion { return &r.HTTP }, HTTP2Prior)},
	{short: '4', long: "ipv4", flag: choose(func(r *Request) *int { return &r.IP }, 4)},
	{short: '6', long: "ipv6", flag: choose(func(r *Request) *int { return &r.IP }, 6)},
	{long: "resolve", value: func(p *parser, w word) error {
		if f := strings.SplitN(w.raw, ":", 3); len(f) != 3 || f[0] == "" || f[1] == "" || f[2] == "" {
			return p.errorf("--resolve expects host:port:address")
		}
		p.r.Resolve = append(p.r.Resolve, w.raw)
		return nil
	}},
	{long: "unix-socket", value: text(func(r *Request) *Text { return &r.UnixSocket })},
	{short: 'x', long: "proxy", value: func(p *parser, w word) error {
		p.r.Proxy = w.text
		if w.raw == "" { // curl's way to use no proxy, whatever the environment says
			all := Text("*")
			p.r.NoProxy = &all
		}
		return nil
	}},
	{long: "socks5", value: socks("socks5://")},
	{long: "socks5-hostname", value: socks("socks5h://")},
	{short: 'U', long: "proxy-user", value: text(func(r *Request) *Text { return &r.ProxyUser })},
	{long: "noproxy", value: func(p *parser, w word) error { p.r.NoProxy = &w.text; return nil }},

	{short: 'k', long: "insecure", flag: func(p *parser, on bool) { p.r.Insecure = on }},
	{long: "cacert", value: text(func(r *Request) *Text { return &r.CACert })},
	{short: 'E', long: "cert", value: text(func(r *Request) *Text { return &r.Cert })},
	{long: "key", value: text(func(r *Request) *Text { return &r.Key })},
	{short: '1', long: "tlsv1", flag: minTLS(TLS10)},
	{long: "tlsv1.0", flag: minTLS(TLS10)},
	{long: "tlsv1.1", flag: minTLS(TLS11)},
	{long: "tlsv1.2", flag: minTLS(TLS12)},
	{long: "tlsv1.3", flag: minTLS(TLS13)},
	{long: "tls-max", value: func(p *parser, w word) error {
		i := slices.Index([]string{"default", "1.0", "1.1", "1.2", "1.3"}, w.raw)
		if i < 0 {
			return p.errorf("--tls-max expects 1.0, 1.1, 1.2 or 1.3")
		}
		p.r.MaxTLS = TLSVersion(i)
		return nil
	}},

	{short: 'm', long: "max-time", value: seconds(func(r *Request) *time.Duration { return &r.Timeout })},
	{long: "connect-timeout", value: seconds(func(r *Request) *time.Duration { return &r.ConnectTimeout })},
	{long: "retry", value: func(p *parser, w word) error {
		n, err := strconv.Atoi(w.raw)
		if err != nil || n < 0 {
			return p.errorf("--retry expects a number of times")
		}
		p.r.Retry.Max = n
		return nil
	}},
	{long: "retry-delay", value: seconds(func(r *Request) *time.Duration { return &r.Retry.Delay })},
	{long: "retry-max-time", value: seconds(func(r *Request) *time.Duration { return &r.Retry.MaxTime })},
	{long: "retry-connrefused", flag: func(p *parser, on bool) { p.r.Retry.Refused = on }},
	{long: "retry-all-errors", flag: func(p *parser, on bool) { p.r.Retry.EveryFailed = on }},

	{short: 'o', long: "output", value: text(func(r *Request) *Text { return &r.Output })},
	{short: 'O', long: "remote-name", flag: func(p *parser, on bool) { p.r.RemoteName = on }},
	{short: 'C', long: "continue-at", value: func(p *parser, w word) error {
		if w.raw != "-" {
			return p.errorf("-C expects -, to go on from the end of the file")
		}
		p.r.Resume = true
		return nil
	}},

	{short: 'f', long: "fail", quiet: true},
	{long: "fail-with-body", quiet: true},
	{short: 'i', long: "include", quiet: true},
	{short: 'v', long: "verbose", quiet: true},
	{short: 's', long: "silent", quiet: true},
	{short: 'S', long: "show-error", quiet: true},
	{short: 'N', long: "buffer", quiet: true}, // curl's --no-buffer
	{short: '#', long: "progress-bar", quiet: true},
	{long: "progress-meter", quiet: true}, // curl's --no-progress-meter
	{long: "styled-output", quiet: true},
	{long: "trace-time", quiet: true},
	{long: "trace-ids", quiet: true},
	{short: 'w', long: "write-out", quiet: true, value: func(*parser, word) error { return nil }},
}

var byLong, byShort = func() (map[string]*option, map[byte]*option) {
	long, short := map[string]*option{}, map[byte]*option{}
	for i := range options {
		o := &options[i]
		long[o.long] = o
		if o.short != 0 {
			short[o.short] = o
		}
	}
	return long, short
}()

// unsupported are curl's other options, as of curl 8.7, each with its short
// form: so that an error can tell one of them from a typing mistake.
var unsupported = strings.Fields(`
:abstract-unix-socket :alt-svc :anyauth a:append :aws-sigv4 :ca-native :capath :cert-status :cert-type
:ciphers :compressed-ssh K:config :connect-to :create-dirs :create-file-mode :crlf :crlfile :curves
:delegation :digest q:disable :disable-eprt :disable-epsv :disallow-username-in-url :dns-interface
:dns-ipv4-addr :dns-ipv6-addr :dns-servers :doh-cert-status :doh-insecure :doh-url D:dump-header :egd-file
:engine :etag-compare :etag-save :expect100-timeout :fail-early :false-start :form-escape :ftp-account
:ftp-alternative-to-user :ftp-create-dirs :ftp-method :ftp-pasv P:ftp-port :ftp-pret :ftp-skip-pasv-ip
:ftp-ssl-ccc :ftp-ssl-ccc-mode :ftp-ssl-control :happy-eyeballs-timeout-ms :haproxy-clientip :haproxy-protocol
h:help :hostpubmd5 :hostpubsha256 :hsts :http0.9 0:http1.0 :http3 :http3-only :ignore-content-length
:interface :ipfs-gateway j:junk-session-cookies :keepalive-time :key-type :krb :libcurl :limit-rate
l:list-only :local-port :location-trusted :login-options :mail-auth :mail-from :mail-rcpt
:mail-rcpt-allowfails M:manual :max-filesize :metalink :negotiate ::next :no-alpn :no-clobber :no-keepalive
:no-npn :no-sessionid :ntlm :ntlm-wb :output-dir Z:parallel :parallel-immediate :parallel-max :pass
:pinnedpubkey :post301 :post302 :post303 :preproxy :proto :proto-default :proto-redir :proxy-anyauth
:proxy-basic :proxy-ca-native :proxy-cacert :proxy-capath :proxy-cert :proxy-cert-type :proxy-ciphers
:proxy-crlfile :proxy-digest :proxy-header :proxy-http2 :proxy-insecure :proxy-key :proxy-key-type
:proxy-negotiate :proxy-ntlm :proxy-pass :proxy-pinnedpubkey :proxy-service-name :proxy-ssl-allow-beast
:proxy-ssl-auto-client-cert :proxy-tls13-ciphers :proxy-tlsauthtype :proxy-tlspassword :proxy-tlsuser
:proxy-tlsv1 :proxy1.0 p:proxytunnel :pubkey Q:quote :random-file :rate :raw J:remote-header-name
:remote-name-all R:remote-time :remove-on-error :request-target :sasl-authzid :sasl-ir :service-name :socks4
:socks4a :socks5-basic :socks5-gssapi :socks5-gssapi-nec :socks5-gssapi-service Y:speed-limit y:speed-time
:ssl :ssl-allow-beast :ssl-auto-client-cert :ssl-no-revoke :ssl-reqd :ssl-revoke-best-effort 2:sslv2 3:sslv3
:stderr :suppress-connect-headers :tcp-fastopen :tcp-nodelay t:telnet-option :tftp-blksize :tftp-no-options
z:time-cond :tls13-ciphers :tlsauthtype :tlspassword :tlsuser :tr-encoding :trace :trace-ascii :trace-config
B:use-ascii :variable V:version :xattr
`)

// why says more about an unsupported option than that it is one.
var why = map[string]string{
	"location-trusted": "a login never follows a redirect to another host",
	"config":           "write the options in the command",
	"next":             "parley sends one request at a time",
	"parallel":         "parley sends one request at a time",
	"http3":            "parley speaks HTTP/1.1 and HTTP/2",
	"http3-only":       "parley speaks HTTP/1.1 and HTTP/2",
	"http1.0":          "parley speaks HTTP/1.1 and HTTP/2",
	"digest":           "parley logs in with basic (-u) or bearer (--oauth2-bearer)",
	"ntlm":             "parley logs in with basic (-u) or bearer (--oauth2-bearer)",
	"negotiate":        "parley logs in with basic (-u) or bearer (--oauth2-bearer)",
	"anyauth":          "parley logs in with basic (-u) or bearer (--oauth2-bearer)",
}

// unknown is the error for an option that is not in options. name has its
// dashes.
func (p *parser) unknown(name string) error {
	for _, o := range unsupported {
		i := strings.LastIndexByte(o, ':') // the last: --next is -:
		short, long := o[:i], o[i+1:]
		if name == "--"+long || name == "--no-"+long || short != "" && name == "-"+short {
			if w := why[long]; w != "" {
				return p.errorf("curl's %s is not supported: %s", name, w)
			}
			return p.errorf("curl's %s is not supported", name)
		}
	}
	return p.errorf("unknown option %s", name)
}

func text(field func(*Request) *Text) func(*parser, word) error {
	return func(p *parser, w word) error {
		if w.raw == "" {
			return p.errorf("%s needs a value", p.option)
		}
		*field(&p.r) = w.text
		return nil
	}
}

func seconds(field func(*Request) *time.Duration) func(*parser, word) error {
	return func(p *parser, w word) error {
		s, err := strconv.ParseFloat(w.raw, 64)
		if err != nil || !(s >= 0 && s <= math.MaxInt32) {
			return p.errorf("%s expects seconds", p.option)
		}
		*field(&p.r) = time.Duration(math.Round(s * float64(time.Second)))
		return nil
	}
}

func socks(scheme string) func(*parser, word) error {
	return func(p *parser, w word) error {
		p.r.Proxy = Text(scheme) + w.text
		return nil
	}
}

func minTLS(v TLSVersion) func(*parser, bool) {
	return choose(func(r *Request) *TLSVersion { return &r.MinTLS }, v)
}

// choose is a flag that picks one of several values; its --no- form goes
// back to none of them.
func choose[T any](field func(*Request) *T, v T) func(*parser, bool) {
	return func(p *parser, on bool) {
		var value T
		if on {
			value = v
		}
		*field(&p.r) = value
	}
}

// dataOption is -d or a relative. With files, a value that starts with @
// names one.
func dataOption(kind DataKind, files bool) func(*parser, word) error {
	return func(p *parser, w word) error {
		d := Data{Kind: kind, Value: w.shell}
		if files && strings.HasPrefix(w.raw, "@") {
			if w.raw == "@" {
				return p.errorf("%s @ needs a file's name", p.option)
			}
			d = Data{Kind: kind, File: w.text[1:]}
		}
		p.data = append(p.data, d)
		return nil
	}
}

// encoded reads the value of --data-urlencode: content, =content,
// name=content, @file or name@file. As in curl, a "=" anywhere comes first.
func encoded(t Text) Data {
	if name, value, ok := strings.Cut(string(t), "="); ok {
		return Data{Kind: Encoded, Name: Text(name), Value: Text(value)}
	}
	if name, file, ok := strings.Cut(string(t), "@"); ok && file != "" {
		return Data{Kind: Encoded, Name: Text(name), File: Text(file)}
	}
	return Data{Kind: Encoded, Value: t}
}

// OptionNames are curl's options that parley understands, for completion.
func OptionNames() (out []string) {
	for _, o := range options {
		if o.short != 0 {
			out = append(out, "-"+string(o.short))
		}
		if o.long == "buffer" || o.long == "progress-meter" { // written with no-
			out = append(out, "--no-"+o.long)
			continue
		}
		out = append(out, "--"+o.long)
	}
	return out
}
