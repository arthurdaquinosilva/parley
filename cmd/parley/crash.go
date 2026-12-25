package main

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"runtime/debug"
	"strings"
	"time"

	"github.com/arthurdaquinosilva/parley/internal/config"
	"github.com/arthurdaquinosilva/parley/internal/secret"
)

// crashed reports a panic of the command line.
func (a *app) crashed() {
	r := recover()
	if r == nil {
		return
	}
	path := writeCrash(r, debug.Stack(), a.mask())
	fmt.Fprintln(a.err, "parley crashed.")
	a.sayCrash(path)
	os.Exit(exitNoResponse)
}

func (a *app) mask() *secret.Mask {
	if a.session == nil {
		return &secret.Mask{}
	}
	return a.session.Mask.Closed()
}

func (a *app) sayCrash(path string) {
	if path != "" {
		fmt.Fprintf(a.err, "What led to it is in %s: please attach it to a bug report, after a look at what it says.\n", path)
	}
}

var quoted = regexp.MustCompile(`"(?:[^"\\]|\\.)*"`)

// writeCrash keeps what is needed to find a crash's cause, and returns
// where; "" when it could not be written. A panic may quote what it choked
// on, so what is in quotes is left out, and the rest is masked.
func writeCrash(r any, stack []byte, mask *secret.Mask) string {
	dir := config.StateDir()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return ""
	}
	now := time.Now()
	path := filepath.Join(dir, "crash-"+now.Format("20060102-150405")+".txt")
	what := mask.Text(quoted.ReplaceAllString(fmt.Sprint(r), `"…"`))
	// The stack's first lines repeat the panic's value.
	trace := string(stack)
	if i := strings.Index(trace, "\npanic("); i >= 0 {
		trace = trace[i+1:]
	}
	report := fmt.Sprintf("parley %s, %s, %s/%s, %s\n\npanic: %s\n\n%s", version, runtime.Version(), runtime.GOOS, runtime.GOARCH,
		now.Format(time.RFC3339), what, mask.Text(trace))
	if err := os.WriteFile(path, []byte(report), 0o600); err != nil {
		return ""
	}
	return path
}
