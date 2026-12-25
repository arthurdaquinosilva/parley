package client

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

// jar keeps cookies (RFC 6265) and reads and writes curl's cookie files,
// which Go's own jar cannot.
type jar struct{ cookies []cookie }

type cookie struct {
	name, value, domain, path string
	hostOnly, secure, http    bool
	expires                   time.Time // zero: until the end of the session
	// from is the scheme and port that set it; "" for one from a file.
	// Unlike a browser, parley sends a cookie to no other port of the
	// host, and none from https to http.
	from string
}

// maxCookies limits what a server can make a jar hold.
const maxCookies = 3000

func (j *jar) set(c cookie) {
	j.cookies = slices.DeleteFunc(j.cookies, func(o cookie) bool { return o.name == c.name && o.domain == c.domain && o.path == c.path })
	if len(j.cookies) < maxCookies {
		j.cookies = append(j.cookies, c)
	}
}

// store keeps the cookies of a response from u.
func (j *jar) store(u *url.URL, lines []string, now time.Time) {
	host := strings.ToLower(u.Hostname())
	for _, line := range lines {
		h, err := http.ParseSetCookie(line)
		if err != nil {
			continue
		}
		c := cookie{name: h.Name, value: h.Value, domain: host, hostOnly: true, path: h.Path, secure: h.Secure, http: h.HttpOnly, expires: h.Expires, from: u.Scheme + ":" + port(u)}
		if d := strings.ToLower(strings.TrimPrefix(h.Domain, ".")); d != "" && d != host {
			if !strings.HasSuffix(host, "."+d) || isIP(host) || !registrable(d) {
				continue // a server may not set cookies for others
			}
			c.domain = d
			c.hostOnly = false
		} else if d != "" {
			c.hostOnly = isIP(host)
		}
		if c.secure && u.Scheme != "https" {
			continue
		}
		if !strings.HasPrefix(c.path, "/") {
			c.path = "/"
			if i := strings.LastIndexByte(u.EscapedPath(), '/'); i > 0 {
				c.path = u.EscapedPath()[:i]
			}
		}
		if h.MaxAge > 0 {
			c.expires = now.Add(time.Duration(h.MaxAge) * time.Second)
		}
		if h.MaxAge < 0 || !c.expires.IsZero() && !c.expires.After(now) {
			c.expires = time.Unix(1, 0) // gone: forURL and write skip it
		}
		j.set(c)
	}
}

func isIP(host string) bool {
	_, err := netip.ParseAddr(host)
	return err == nil
}

// registrable guesses that d is a site's own domain, not one that many
// share, such as com or co.uk. It is a rule of thumb: the full list of such
// domains is not in parley.
func registrable(d string) bool {
	labels := strings.Split(d, ".")
	n := len(labels)
	return n > 2 || n == 2 && !(len(labels[1]) == 2 && len(labels[0]) <= 3)
}

// forURL are the cookies to send to u, the longest path first.
func (j *jar) forURL(u *url.URL, now time.Time) []cookie {
	host, path := strings.ToLower(u.Hostname()), u.EscapedPath()
	if path == "" {
		path = "/"
	}
	var out []cookie
	for _, c := range j.cookies {
		switch {
		case c.domain != host && (c.hostOnly || !strings.HasSuffix(host, "."+c.domain)),
			c.path != path && !(strings.HasPrefix(path, c.path) && (strings.HasSuffix(c.path, "/") || path[len(c.path)] == '/')),
			c.secure && u.Scheme != "https",
			!mayFollow(c.from, u),
			!c.expires.IsZero() && !c.expires.After(now):
			continue
		}
		out = append(out, c)
	}
	slices.SortStableFunc(out, func(a, b cookie) int { return len(b.path) - len(a.path) })
	return out
}

// mayFollow reports whether a cookie set at from, a scheme and port, may go
// to u: to the same place, or from the usual port of http to that of https.
func mayFollow(from string, u *url.URL) bool {
	to := u.Scheme + ":" + port(u)
	return from == "" || from == to || from == "http:80" && to == "https:443"
}

// read adds a file's cookies: Netscape's format, as curl and browser
// extensions write it. As in curl, a file that is not there is an empty one.
func (j *jar) read(name string, open func(string) (io.ReadCloser, error)) error {
	b, err := readAll(open, name)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	lines := bufio.NewScanner(bytes.NewReader(b))
	lines.Buffer(nil, 1<<20)
	for lines.Scan() {
		line, httpOnly := strings.CutPrefix(lines.Text(), "#HttpOnly_")
		f := strings.Split(strings.TrimRight(line, "\r"), "\t")
		if strings.HasPrefix(line, "#") || len(f) != 7 {
			continue
		}
		expires, err := strconv.ParseInt(f[4], 10, 64)
		if err != nil || strings.ContainsAny(f[5]+f[6], "\x00;") {
			continue
		}
		c := cookie{domain: strings.ToLower(strings.TrimPrefix(f[0], ".")), hostOnly: f[1] != "TRUE", path: f[2],
			secure: f[3] == "TRUE", name: f[5], value: f[6], http: httpOnly}
		if expires > 0 {
			c.expires = time.Unix(expires, 0)
		}
		j.set(c)
	}
	return lines.Err()
}

// saveCookies writes the jar where -c asks.
func (s *sender) saveCookies() error {
	if s.r.CookieJar == "" {
		return nil
	}
	name, err := s.r.CookieJar.Expand(s.o.Env.Lookup)
	if err != nil {
		return err
	}
	var b strings.Builder
	b.WriteString("# Netscape HTTP Cookie File\n# Written by parley. It holds logins: keep it to yourself.\n\n")
	upper := map[bool]string{true: "TRUE", false: "FALSE"}
	for _, c := range s.jar.cookies {
		expires := int64(0)
		if !c.expires.IsZero() {
			if !c.expires.After(time.Now()) {
				continue
			}
			expires = c.expires.Unix()
		}
		prefix, domain := "", c.domain
		if c.http {
			prefix = "#HttpOnly_"
		}
		if !c.hostOnly {
			domain = "." + domain
		}
		fmt.Fprintf(&b, "%s%s\t%s\t%s\t%s\t%d\t%s\t%s\n", prefix, domain, upper[!c.hostOnly], c.path, upper[c.secure], expires, c.name, c.value)
	}
	return WriteFile(name, []byte(b.String()))
}

// WriteFile replaces a file that only the user may read, at once: a crash
// leaves the old one or the new one.
func WriteFile(name string, content []byte) error {
	f, err := os.CreateTemp(filepath.Dir(name), ".parley-*") // mode 0600
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(content); err == nil {
		err = f.Sync()
	}
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), name)
}
