package expect

import (
	"encoding/xml"
	"fmt"
	"io"
	"strings"
	"time"
)

// Suite is the result of a file's tests.
type Suite struct {
	File  string
	Cases []Case
}

// Case is the result of one request.
type Case struct {
	Name     string
	Line     int
	Status   string // "200 OK"
	Took     time.Duration
	Checks   int
	Failures []string // expectations that did not hold
	Error    string   // there was no response to check
	Skipped  string   // why it was not sent
}

// OK reports whether nothing went wrong.
func (c Case) OK() bool { return len(c.Failures) == 0 && c.Error == "" && c.Skipped == "" }

// JUnit writes the results as the XML that CI systems read. Its text must
// already be without secrets.
func JUnit(w io.Writer, suites []Suite) error {
	type message struct {
		Message string `xml:"message,attr"`
		Text    string `xml:",chardata"`
	}
	type testcase struct {
		Name      string    `xml:"name,attr"`
		Classname string    `xml:"classname,attr"`
		File      string    `xml:"file,attr"`
		Line      int       `xml:"line,attr"`
		Time      string    `xml:"time,attr"`
		Failures  []message `xml:"failure"`
		Error     *message  `xml:"error"`
		Skipped   *message  `xml:"skipped"`
	}
	type testsuite struct {
		Name     string     `xml:"name,attr"`
		Tests    int        `xml:"tests,attr"`
		Failures int        `xml:"failures,attr"`
		Errors   int        `xml:"errors,attr"`
		Skipped  int        `xml:"skipped,attr"`
		Time     string     `xml:"time,attr"`
		Cases    []testcase `xml:"testcase"`
	}
	doc := struct {
		XMLName xml.Name    `xml:"testsuites"`
		Suites  []testsuite `xml:"testsuite"`
	}{}
	seconds := func(d time.Duration) string { return fmt.Sprintf("%.3f", d.Seconds()) }
	for _, s := range suites {
		out := testsuite{Name: valid(s.File), Tests: len(s.Cases)}
		var total time.Duration
		for _, c := range s.Cases {
			total += c.Took
			t := testcase{Name: valid(c.Name), Classname: valid(s.File), File: valid(s.File), Line: c.Line, Time: seconds(c.Took)}
			for _, f := range c.Failures {
				first, _, _ := strings.Cut(f, "\n")
				t.Failures = append(t.Failures, message{valid(first), valid(f)})
			}
			if len(c.Failures) > 0 {
				out.Failures++
			}
			if c.Error != "" {
				t.Error = &message{valid(c.Error), valid(c.Error)}
				out.Errors++
			}
			if c.Skipped != "" {
				t.Skipped = &message{Message: valid(c.Skipped)}
				out.Skipped++
			}
			out.Cases = append(out.Cases, t)
		}
		out.Time = seconds(total)
		doc.Suites = append(doc.Suites, out)
	}
	if _, err := io.WriteString(w, xml.Header); err != nil {
		return err
	}
	e := xml.NewEncoder(w)
	e.Indent("", "  ")
	if err := e.Encode(doc); err != nil {
		return err
	}
	_, err := io.WriteString(w, "\n")
	return err
}

// valid drops what XML cannot hold.
func valid(s string) string {
	return strings.Map(func(r rune) rune {
		if r < 0x20 && r != '\n' && r != '\t' || r == 0xfffe || r == 0xffff {
			return -1
		}
		return r
	}, s)
}
