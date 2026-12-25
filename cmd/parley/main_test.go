package main

import (
	"bytes"
	"strings"
	"testing"
)

func TestRun(t *testing.T) {
	for _, c := range []struct {
		args           string
		code           int
		stdout, stderr string
	}{
		{"--version", 0, "parley dev\n", ""},
		{"--help", 0, "", "usage:"},
		{"", 3, "", "usage:"},
		{"--bogus", 3, "", "-bogus"},
	} {
		var out, errs bytes.Buffer
		code := run(strings.Fields(c.args), &out, &errs)
		if code != c.code || out.String() != c.stdout || !strings.Contains(errs.String(), c.stderr) {
			t.Errorf("parley %s: exit %d, stdout %q, stderr %q", c.args, code, out.String(), errs.String())
		}
	}
}
