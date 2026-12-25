package expect

import (
	"bytes"
	"encoding/xml"
	"strings"
	"testing"
	"time"

	"github.com/arthurdaquinosilva/parley/internal/exchange"
)

var response = &exchange.Exchange{Total: 143 * time.Millisecond, Hops: []exchange.Hop{{Status: 201, Reason: "Created",
	Headers: []exchange.Header{{Name: "Content-Type", Value: "application/json; charset=utf-8"}, {Name: "X-Left", Value: "59"}}}}}

const body = `{"id": 7, "price": 1.50, "name": "Ada", "tags": ["a", "b", 3], "gone": null, "o": {"x": 1, "y": 2}, "a b": true}`

func TestCheck(t *testing.T) {
	for text, want := range map[string]string{
		"status 201": "", "status == 201": "", "status 2xx": "", "status < 400": "", "status != 5xx": "", "status 200": "it is 201 Created", "status 4xx": "it is 201 Created",
		"header Content-Type contains json": "", "header content-type": "", "header X-Left > 50": "", "header X-Left <= 5": "it is 59",
		"header ETag exists": "there is no such header", "header ETag missing": "", "header X-Left missing": "it is there: 59",
		`header Content-Type == "text/html"`: "it is application/json; charset=utf-8",
		"json $.id == 7":                     "", "json $.id == 7.0": "", "json $.price == 1.5": "", "json $.id > 7": "it is 7", `json $.id == "7"`: "it is 7",
		`json $.name == "Ada"`: "", `json $.name == "Bob"`: `it is "Ada"`, "json $.name contains da": "", "json $.name matches ^A": "", "json $.name > 3": "it is a string: Ada",
		"json $.tags contains \"a\"": "", "json $.tags contains b": "", "json $.tags contains 3": "", "json $.tags contains c": `it is ["a","b",3]`, "json $.tags.length() == 3": "",
		"json $.gone == null": "", "json $.gone exists": "", "json $.nope exists": `$ has no "nope"`, "json $.nope missing": "", "json $.id missing": "it is 7",
		`json $.o == {"y": 2, "x": 1.0}`: "", `json $['a b'] == true`: "", `json $.tags != ["a"]`: "",
		`body contains "Ada"`: "", "body matches (?i)ADA": "", "time < 500ms": "", "time < 0.1s": "it took 143ms",
	} {
		e, err := Parse(text)
		if err != nil {
			t.Errorf("%s: %v", text, err)
			continue
		}
		if got := e.Check(response, []byte(body)); got != want {
			t.Errorf("%s: %q, want %q", text, got, want)
		}
	}
	e, _ := Parse("json $.a == 1")
	if got := e.Check(response, []byte("<html>")); got != "the body is not JSON" {
		t.Errorf("%q", got)
	}
	if got := e.Check(&exchange.Exchange{Failure: &exchange.Failure{}, Hops: response.Hops}, nil); got == "" {
		t.Error("held without a response")
	}
}

func TestParseErrors(t *testing.T) {
	for _, bad := range []string{"", "statsu 200", "status", "status ok", "status > 2xx", "header", "header X ~ y", "header X exists y", "json $.. == 1", "json $.a == Ada",
		"json $.a < true", "json $.a ==", "body", "body exists", "body < 3", "time", "time 500ms", "time > 1s", "time < fast", "body matches (", "json $.a > 1e999999999"} {
		if e, err := Parse(bad); err == nil {
			t.Errorf("%q: %+v", bad, e)
		}
	}
}

func TestJUnit(t *testing.T) {
	var b bytes.Buffer
	err := JUnit(&b, []Suite{{File: "a.http", Cases: []Case{{Name: "fine", Line: 1, Took: time.Second, Checks: 2},
		{Name: "bad <&> \x00", Failures: []string{"status 200: it is 500", "time < 1s: it took 2s"}}, {Name: "none", Error: "refused"}, {Name: "not sent", Skipped: "login failed"}}}})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`<testsuite name="a.http" tests="4" failures="1" errors="1" skipped="1" time="1.000">`, `<failure message="status 200: it is 500">`,
		`<error message="refused">`, `name="bad &lt;&amp;&gt; "`, `<skipped message="login failed">`} {
		if !strings.Contains(b.String(), want) {
			t.Errorf("no %s in\n%s", want, b.String())
		}
	}
	if err := xml.Unmarshal(b.Bytes(), new(struct{})); err != nil {
		t.Error(err)
	}
}

func FuzzExpect(f *testing.F) {
	f.Add("json $.tags contains 3", body)
	f.Add("status 2xx", "")
	f.Fuzz(func(t *testing.T, text, body string) {
		if e, err := Parse(text); err == nil {
			_ = e.Check(response, []byte(body))
		}
	})
}
