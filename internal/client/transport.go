package client

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/arthurdaquinosilva/parley/internal/exchange"
	"github.com/arthurdaquinosilva/parley/internal/request"
)

func (s *sender) newTransport() (*http.Transport, error) {
	r := s.r
	connect := r.ConnectTimeout
	if connect == 0 {
		connect = DefaultConnectTimeout
	}
	conf, err := s.tlsConfig()
	if err != nil {
		return nil, err
	}
	dial, err := s.dialer(connect)
	if err != nil {
		return nil, err
	}
	protocols := new(http.Protocols)
	switch r.HTTP {
	case request.HTTP1:
		protocols.SetHTTP1(true)
	case request.HTTP2Prior:
		protocols.SetHTTP2(true)
		protocols.SetUnencryptedHTTP2(true)
	default:
		protocols.SetHTTP1(true)
		protocols.SetHTTP2(true)
	}
	return &http.Transport{
		Proxy: func(req *http.Request) (*url.URL, error) {
			u := *req.URL
			u.Opaque = ""
			return s.proxies.forURL(&u), nil
		},
		OnProxyConnectResponse: func(_ context.Context, _ *url.URL, _ *http.Request, resp *http.Response) error {
			if resp.StatusCode == http.StatusOK {
				return nil
			}
			return proxyError{resp.StatusCode}
		},
		DialContext:            dial,
		TLSClientConfig:        conf,
		TLSHandshakeTimeout:    connect,
		Protocols:              protocols,
		DisableCompression:     true, // what is shown is what was received
		MaxResponseHeaderBytes: 1 << 20,
		IdleConnTimeout:        time.Minute,
	}, nil
}

// proxyError is a proxy that answered, and did not connect.
type proxyError struct{ status int }

func (e proxyError) Error() string {
	msg := fmt.Sprintf("the proxy refused to connect: it answered %d %s", e.status, http.StatusText(e.status))
	if e.status == http.StatusProxyAuthRequired {
		msg += ". Its login goes in -U user:password"
	}
	return msg
}

func (s *sender) dialer(timeout time.Duration) (func(context.Context, string, string) (net.Conn, error), error) {
	d := &net.Dialer{Timeout: timeout}
	if s.r.UnixSocket != "" {
		path, err := s.r.UnixSocket.Expand(s.o.Env.Lookup)
		if err != nil {
			return nil, err
		}
		return func(ctx context.Context, _, _ string) (net.Conn, error) { return d.DialContext(ctx, "unix", path) }, nil
	}
	resolve := map[string][]string{} // host:port to addresses
	for _, entry := range s.r.Resolve {
		f := strings.SplitN(strings.TrimPrefix(entry, "+"), ":", 3)
		var addrs []string
		for a := range strings.SplitSeq(f[2], ",") {
			ip, err := netip.ParseAddr(strings.Trim(a, "[]"))
			if err != nil {
				return nil, errors.New("--resolve expects host:port:address, with an IP address")
			}
			addrs = append(addrs, net.JoinHostPort(ip.String(), f[1]))
		}
		resolve[strings.ToLower(net.JoinHostPort(f[0], f[1]))] = addrs
	}
	network := map[int]string{0: "tcp", 4: "tcp4", 6: "tcp6"}[s.r.IP]
	return func(ctx context.Context, _, addr string) (net.Conn, error) {
		addrs := resolve[strings.ToLower(addr)]
		if addrs == nil {
			return d.DialContext(ctx, network, addr)
		}
		var first error
		for _, a := range addrs {
			c, err := d.DialContext(ctx, network, a)
			if err == nil {
				return c, nil
			}
			if first == nil {
				first = err
			}
		}
		return nil, first
	}, nil
}

func (s *sender) tlsConfig() (*tls.Config, error) {
	r, look := s.r, s.o.Env.Lookup
	versions := map[request.TLSVersion]uint16{request.TLS10: tls.VersionTLS10, request.TLS11: tls.VersionTLS11,
		request.TLS12: tls.VersionTLS12, request.TLS13: tls.VersionTLS13}
	conf := &tls.Config{InsecureSkipVerify: r.Insecure, MinVersion: versions[r.MinTLS], MaxVersion: versions[r.MaxTLS]}
	if r.CACert != "" {
		pem, err := s.readFile(r.CACert)
		if err != nil {
			return nil, err
		}
		conf.RootCAs = x509.NewCertPool()
		if !conf.RootCAs.AppendCertsFromPEM(pem) {
			return nil, errors.New("--cacert: there is no PEM certificate in that file")
		}
	}
	if r.Cert == "" {
		if r.Key != "" {
			return nil, errors.New("--key needs a certificate: name it with --cert")
		}
		return conf, nil
	}
	cert, err := s.readFile(r.Cert)
	if err != nil {
		if name, _ := r.Cert.Expand(look); strings.Contains(name, ":") {
			return nil, errors.New("--cert: no such file (keys with a password are not supported: decrypt it with openssl first)")
		}
		return nil, err
	}
	key := cert
	if r.Key != "" {
		if key, err = s.readFile(r.Key); err != nil {
			return nil, err
		}
	}
	pair, err := tls.X509KeyPair(cert, key)
	if err != nil {
		return nil, fmt.Errorf("--cert: %s", strings.TrimPrefix(err.Error(), "tls: "))
	}
	conf.Certificates = []tls.Certificate{pair}
	return conf, nil
}

func (s *sender) readFile(name request.Text) ([]byte, error) {
	path, err := name.Expand(s.o.Env.Lookup)
	if err != nil {
		return nil, err
	}
	return readAll(s.o.Env.Open, path)
}

// readAll reads a file that must be small, such as a certificate.
func readAll(open func(string) (io.ReadCloser, error), path string) ([]byte, error) {
	if open == nil {
		return nil, errors.New("files cannot be read here")
	}
	f, err := open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(io.LimitReader(f, 16<<20))
}

func (s *sender) tlsInfo(st *tls.ConnectionState) *exchange.TLS {
	info := &exchange.TLS{Version: tls.VersionName(st.Version), Cipher: tls.CipherSuiteName(st.CipherSuite), ALPN: st.NegotiatedProtocol,
		Verified: !s.r.Insecure, Chain: chain(st.PeerCertificates)}
	if s.r.Insecure && len(st.PeerCertificates) > 0 {
		// Not verified; but say what verifying would have found.
		pool := x509.NewCertPool()
		for _, c := range st.PeerCertificates[1:] {
			pool.AddCert(c)
		}
		_, err := st.PeerCertificates[0].Verify(x509.VerifyOptions{DNSName: st.ServerName, Intermediates: pool, Roots: s.transport.TLSClientConfig.RootCAs})
		if err != nil {
			info.Problem = certProblem(err)
		}
	}
	return info
}

// proxies picks the proxy for a URL: the one asked for, or the ones that
// the environment names. Go's own rules never use one for localhost.
type proxies struct {
	http, https *url.URL
	none        []string
}

func (s *sender) readProxies() (proxies, error) {
	var p proxies
	r, look := s.r, s.o.Env.Lookup
	env := func(names ...string) string {
		for _, n := range names {
			if s.o.Environ != nil && s.o.Environ(n) != "" {
				return s.o.Environ(n)
			}
		}
		return ""
	}
	none := env("no_proxy", "NO_PROXY")
	if r.NoProxy != nil {
		var err error
		if none, err = r.NoProxy.Expand(look); err != nil {
			return p, err
		}
	}
	p.none = strings.FieldsFunc(none, func(c rune) bool { return c == ',' || c == ' ' })
	login, err := r.ProxyUser.Expand(look)
	if err != nil {
		return p, err
	}
	parse := func(v string) (*url.URL, error) {
		if v == "" {
			return nil, nil
		}
		if !strings.Contains(v, "://") {
			v = "http://" + v
		}
		u, err := url.Parse(v)
		if err != nil || u.Hostname() == "" {
			return nil, errors.New("the proxy's address is not valid: write http://host:port")
		}
		switch u.Scheme {
		case "http", "https", "socks5", "socks5h":
		default:
			return nil, fmt.Errorf("a %s:// proxy is not supported: use http, https, socks5 or socks5h", u.Scheme)
		}
		if u.Port() == "" && u.Scheme != "https" {
			u.Host = net.JoinHostPort(u.Hostname(), "1080") // curl's default
		}
		if login != "" {
			name, pw, _ := strings.Cut(login, ":")
			u.User = url.UserPassword(name, pw)
		}
		if pw, ok := u.User.Password(); ok {
			s.o.Secret(pw)
			s.o.Secret(strings.TrimPrefix(basicHeader(u.User.Username()+":"+pw), "Basic "))
		}
		return &url.URL{Scheme: u.Scheme, Host: u.Host, User: u.User}, nil
	}
	if r.Proxy != "" {
		v, err := r.Proxy.Expand(look)
		if err != nil {
			return p, err
		}
		p.http, err = parse(v)
		p.https = p.http
		return p, err
	}
	if r.UnixSocket != "" {
		return proxies{}, nil
	}
	// As in curl, HTTP_PROXY in capitals is not used: a web server sets it
	// from a visitor's "Proxy:" header.
	if p.http, err = parse(env("http_proxy", "all_proxy", "ALL_PROXY")); err != nil {
		return p, fmt.Errorf("http_proxy: %w", err)
	}
	if p.https, err = parse(env("https_proxy", "HTTPS_PROXY", "all_proxy", "ALL_PROXY")); err != nil {
		return p, fmt.Errorf("https_proxy: %w", err)
	}
	return p, nil
}

func (p proxies) forURL(u *url.URL) *url.URL {
	host := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	ip, _ := netip.ParseAddr(host)
	for _, n := range p.none {
		n = strings.ToLower(strings.TrimPrefix(strings.TrimPrefix(n, "*."), "."))
		if n == "*" || n == host || strings.HasSuffix(host, "."+n) {
			return nil
		}
		if net, err := netip.ParsePrefix(n); err == nil && ip.IsValid() && net.Contains(ip.Unmap()) {
			return nil
		}
	}
	if u.Scheme == "https" {
		return p.https
	}
	return p.http
}

// OpenFile opens a file, or standard input for "-": what request.Env.Open
// is on a real machine.
func OpenFile(name string) (io.ReadCloser, error) {
	if name == "-" {
		return io.NopCloser(os.Stdin), nil
	}
	return os.Open(name)
}
