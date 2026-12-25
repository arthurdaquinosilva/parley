package secret

import (
	"strings"
	"testing"

	"github.com/arthurdaquinosilva/parley/internal/exchange"
)

func TestNames(t *testing.T) {
	for _, n := range []string{"Authorization", "Proxy-Authorization", "Cookie", "Set-Cookie", "X-Api-Key", "x-auth-token", "access_token", "clientSecret", "password", "key", "X-Amz-Signature", "api_key", "sessionId"} {
		if !Name(n) {
			t.Errorf("%s is shown", n)
		}
	}
	for _, n := range []string{"Content-Type", "WWW-Authenticate", "author", "max_tokens", "monkey", "keyboard", "X-Request-Id", "Host", "total_tokens"} {
		if Name(n) {
			t.Errorf("%s is hidden", n)
		}
	}
	for n, want := range map[string]bool{"TOKEN": true, "DB_PWD": true, "X": true, "HOME": false, "API_URL": false, "PORT": false, "AUTH_URL": true, "PWD": false} {
		if Variable(n) != want {
			t.Errorf("$%s: %v", n, !want)
		}
	}
}

func TestMask(t *testing.T) {
	m := &Mask{}
	m.Add(`s3cr"t/x y`)
	m.Add("abc") // too short to look for
	for in, want := range map[string]string{
		`a s3cr"t/x y b`: "a " + Hidden + " b", `s3cr\"t/x y`: Hidden, "s3cr%22t%2Fx+y": Hidden, "s3cr%22t%2Fx%20y": Hidden, "czNjciJ0L3ggeQ==": Hidden,
		"abc": "abc", "https://ada:pw@a.dev/": "https://ada:" + Hidden + "@a.dev/",
	} {
		if got := m.Text(in); got != want {
			t.Errorf("Text(%s) = %s, want %s", in, got, want)
		}
	}
	for in, want := range map[string]string{
		"https://a.dev/?api_key=1&q=2#f":  "https://a.dev/?api_key=" + Hidden + "&q=2#f",
		"https://a.dev/?access%5Ftoken=1": "https://a.dev/?access%5Ftoken=" + Hidden,
	} {
		if got := m.URL(in); got != want {
			t.Errorf("URL(%s) = %s", in, got)
		}
	}
	for _, c := range [][3]string{
		{"Authorization", "Bearer x", "Bearer " + Hidden}, {"X-Api-Key", "x", Hidden}, {"Cookie", "a=1; b=2", "a=" + Hidden + "; b=" + Hidden},
		{"Set-Cookie", "a=1; Path=/; HttpOnly", "a=" + Hidden + "; Path=/; HttpOnly"}, {"Accept", "*/*", "*/*"},
		{"Location", "/x?token=1", "/x?token=" + Hidden},
	} {
		if got := m.Value(c[0], c[1]); got != c[2] {
			t.Errorf("%s: %s = %s, want %s", c[0], c[1], got, c[2])
		}
	}
	for in, want := range map[string]string{
		`{"access_token": "x\"y", "expires": 3, "pin_password":12}`: `{"access_token": "` + Hidden + `", "expires": 3, "pin_password":"` + Hidden + `"}`,
		"user=ada&password=x":  "user=ada&password=" + Hidden,
		`{"token":"cut off he`: `{"token":"` + Hidden + `"`,
	} {
		if got := m.Body(in); got != want {
			t.Errorf("Body(%s) = %s, want %s", in, got, want)
		}
	}
	e := &exchange.Exchange{Hops: []exchange.Hop{{URL: "https://a.dev/?token=t0k", Sent: []exchange.Header{{Name: "Authorization", Value: "Basic b64b64"}},
		Failure: &exchange.Failure{Message: `s3cr"t/x y`}}}}
	c := m.Exchange(e)
	if h := c.Hops[0]; strings.Contains(h.URL+h.Sent[0].Value+h.Failure.Message, "t0k") || h.Sent[0].Value != "Basic "+Hidden || h.Failure.Message != Hidden {
		t.Errorf("%+v", h)
	}
	if e.Hops[0].Sent[0].Value != "Basic b64b64" {
		t.Error("the original was changed")
	}
	m.Show(true)
	if m.Text(`s3cr"t/x y`) != `s3cr"t/x y` || m.Value("Cookie", "a=1") != "a=1" {
		t.Error("Show hides")
	}
}

func FuzzMask(f *testing.F) {
	f.Add("https://a:b@c/?token=x#y", "secret")
	f.Fuzz(func(t *testing.T, s, v string) {
		m := &Mask{}
		m.Add(v)
		_, _, _ = m.URL(s), m.Body(s), m.Value("Set-Cookie", s)
		if len(v) >= minLength && !strings.Contains(Hidden, v) && !strings.Contains(Hidden+":@", v) && strings.Contains(strings.ReplaceAll(m.Text(s), Hidden, "\x00"), v) {
			t.Fatalf("%q still has %q", m.Text(s), v)
		}
	})
}
