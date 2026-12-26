package session

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/arthurdaquinosilva/parley/internal/clean"
	"github.com/arthurdaquinosilva/parley/internal/expect"
	"github.com/arthurdaquinosilva/parley/internal/httpfile"
)

// Check sends one request of a .http file, unless another needed it
// already, and compares the response with what the file expects: a status
// below 400 when it says nothing. The case has no secrets in it. mistake is
// whether the file, and not the server, is at fault.
func (s *Session) Check(ctx context.Context, run *httpfile.Runner, q *httpfile.Request) (c expect.Case, res *httpfile.Result, mistake bool) {
	mask := s.Mask.Closed()
	safe := func(text string) string { return clean.Text(mask.Text(text)) }
	if q.Name != "" {
		res = run.Result(q.Name)
	}
	var err error
	if res == nil {
		res, err = run.Run(ctx, q)
	}
	mask = s.Mask.Closed() // it may have learned more
	c = expect.Case{Name: safe(q.Label()), Line: q.Line}
	var needs *httpfile.NeedsError
	switch {
	case errors.As(err, &needs):
		c.Skipped = safe("not sent: " + needs.Error())
		return c, nil, false
	case err != nil:
		c.Error = safe(err.Error())
		return c, nil, true
	}
	e := res.Exchange
	c.Took = e.Total
	if e.Failure != nil {
		c.Error = safe("no response: " + e.Failure.Message)
		return c, res, false
	}
	c.Status = safe(strings.TrimSpace(fmt.Sprintf("%d %s", e.Status(), e.Last().Reason)))
	expected := q.Expect
	if len(expected) == 0 {
		usual, err := expect.Parse("status < 400")
		if err != nil {
			panic(err) // it is a constant
		}
		usual.Line = q.Line
		expected = []expect.Expectation{usual}
	}
	c.Checks = len(expected)
	for _, x := range expected {
		if got := x.Check(e, res.Body); got != "" {
			c.Failures = append(c.Failures, safe(fmt.Sprintf("line %d: %s: %s", x.Line, x.Text, got)))
		}
	}
	return c, res, false
}
