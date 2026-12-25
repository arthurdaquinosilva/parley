// Command parley sends HTTP requests, shows the responses, and explains
// them.
package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
)

var version = "dev"

// The exit codes are an API: scripts depend on them.
const (
	exitOK    = 0 // a response below 400
	exitUsage = 3 // a mistake in the command
)

const usageText = `parley: send HTTP requests, see the responses, and learn why they are slow, wrong or silent

usage:
  parley --version

flags:
`

func main() { os.Exit(run(os.Args[1:], os.Stdout, os.Stderr)) }

func run(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("parley", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() {
		fmt.Fprint(fs.Output(), usageText)
		fs.PrintDefaults()
	}
	showVersion := fs.Bool("version", false, "print the version and exit")
	switch err := fs.Parse(args); {
	case errors.Is(err, flag.ErrHelp):
		return exitOK
	case err != nil:
		return exitUsage
	case *showVersion:
		fmt.Fprintln(stdout, "parley", version)
		return exitOK
	}
	fs.Usage()
	return exitUsage
}
