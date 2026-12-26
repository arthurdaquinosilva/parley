// Command parley sends HTTP requests, shows the responses, and explains
// them.
package main

import (
	_ "github.com/arthurdaquinosilva/tuikit/termsetup" // first: see its doc

	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"slices"
	"strings"
	"syscall"

	"github.com/charmbracelet/x/term"

	"github.com/arthurdaquinosilva/parley/internal/clean"
	"github.com/arthurdaquinosilva/parley/internal/config"
	"github.com/arthurdaquinosilva/parley/internal/demo"
	"github.com/arthurdaquinosilva/parley/internal/history"
	"github.com/arthurdaquinosilva/parley/internal/request"
	"github.com/arthurdaquinosilva/parley/internal/secret"
	"github.com/arthurdaquinosilva/parley/internal/session"
	"github.com/arthurdaquinosilva/tuikit/style"
)

var version = "dev"

// The exit codes are an API: scripts depend on them.
const (
	exitOK         = 0 // a response below 400
	exitBad        = 1 // a response of 400 or more, or a failed expectation
	exitNoResponse = 2 // no response, or not a whole one
	exitUsage      = 3 // a mistake in the command, or in a file it names
)

const usageText = `parley: send HTTP requests, see the responses, and learn why they are slow, wrong or silent

usage:
  parley                                   the UI
  parley [flags] [METHOD] URL [ITEM...]    send a request: parley POST :8000/login user=ada age:=36
  parley [flags] curl ...                  send what a pasted curl command says
  parley why [flags] REQUEST               send it, and explain the answer and the way to the server
  parley run [flags] FILE [NAME]           send a request saved in a .http file
  parley test [flags] FILE...              send all requests of .http files, and check what they expect
  parley history [WORD...]                 past requests; also: show N, send N, diff N M, clear
  parley secret set|check|delete NAME      keep the value of $NAME in the system's keychain
  parley doctor                            what parley finds on this machine, sending nothing
  parley config [--init]                   show where settings live, or create the file
  parley completion SHELL                  print a completion script: bash, zsh or fish

ITEM is name=value or name:=json for a JSON body, name==value for the query, Name:value for a header.
Most of curl's options work: -H, -d, -F, -u, -L, -k, -x, -o, -m... See parley(1).
A server named like a command needs its method: parley GET test/path.

exit codes: 0 a response below 400, 1 a response of 400 or more or a failed expectation,
            2 no response, 3 a mistake in the command

flags:
`

// flagSpec is a flag of parley's own; every other option is curl's.
type flagSpec struct {
	name string
	arg  string // what its value is; "": it takes none
	help string
	subs string // the commands it is for; "" is a request that is typed
	set  func(o *options, v string)
}

func on(b func(o *options) *bool) func(*options, string) {
	return func(o *options, _ string) { *b(o) = true }
}

const everywhere = "* "

var flags = []flagSpec{
	{"json", "", "print the whole exchange, with its timings, as JSON", " send why run history ", on(func(o *options) *bool { return &o.json })},
	{"body", "", "print only the body, also on a terminal", " send run history ", on(func(o *options) *bool { return &o.body })},
	{"sent", "", "also print what was sent (to stderr)", " send run ", on(func(o *options) *bool { return &o.sent })},
	{"show-secrets", "", "do not hide passwords, tokens and cookies", " send why run test ui ", on(func(o *options) *bool { return &o.showSecrets })},
	{"curl", "", "print the request as a curl command, and send nothing", " send run history ", on(func(o *options) *bool { return &o.curl })},
	{"save", "FILE:NAME", "add the request to a .http file, and send nothing", " send ", func(o *options, v string) { o.save = v }},
	{"env", "NAME", "the environment of the .http files", " run test ui ", func(o *options, v string) { o.env = v }},
	{"yes", "", "write to an environment marked as production without asking", " run test ", on(func(o *options) *bool { return &o.yes })},
	{"junit", "FILE", "also write the results as JUnit XML", " test ", func(o *options, v string) { o.junit = v }},
	{"no-history", "", "do not keep this request", " send why run history ui ", on(func(o *options) *bool { return &o.noHistory })},
	{"demo", "", "ask a made-up server: parley --demo shop.example/users/7", " send why run test history ui ", on(func(o *options) *bool { return &o.demo })},
	{"ui", "", "start the UI with this request, without sending it", " send ", on(func(o *options) *bool { return &o.ui })},
	{"tab", "VIEW", "view at startup: request, history, saved, why, learn", " ui ", func(o *options, v string) { o.tab = v }},
	{"theme", "NAME", "colours: dark, light, colorblind, mono", " send why run test history ui ", func(o *options, v string) { o.theme = v }},
	{"cards", "STYLE", "bordered, or filled (a background instead of a border)", " ui ", func(o *options, v string) { o.cards = v }},
	{"no-mouse", "", "leave the mouse to the terminal", " ui ", on(func(o *options) *bool { return &o.noMouse })},
	{"no-state", "", "neither restore nor save the view", " ui ", on(func(o *options) *bool { return &o.noState })},
	{"init", "", "create the settings file, with every setting explained", " config ", on(func(o *options) *bool { return &o.init })},
	{"config", "FILE", "settings file", everywhere, func(o *options, v string) { o.config = v }},
	{"version", "", "print the version and exit", " send ui ", on(func(o *options) *bool { return &o.version })},
	{"help", "", "print this and exit", everywhere, on(func(o *options) *bool { return &o.help })},
}

var commands = []string{"why", "run", "test", "history", "secret", "doctor", "config", "completion"}

// options are what the command line asks for, and then, where it says
// nothing, the settings file.
type options struct {
	sub  string   // send, ui, or one of commands
	args []string // the request, or the command's operands

	json, body, sent, showSecrets, curl, noHistory, demo, ui bool
	yes, noMouse, noState, init, version, help               bool
	save, env, junit, tab, theme, cards, config              string
	given                                                    map[string]bool
	file                                                     config.Config
}

// parseArgs tells parley's own flags from the request. They may stand
// anywhere before a --; what follows the word curl is all curl's.
func parseArgs(args []string) (options, error) {
	o := options{config: config.Path(), given: map[string]bool{}}
	request1 := true
	for i := 0; i < len(args); i++ {
		a := args[i]
		if o.sub == "" && len(o.args) == 0 && slices.Contains(commands, a) {
			o.sub, request1 = a, a == "why"
			continue
		}
		if a == "--" || a == "curl" && len(o.args) == 0 && request1 {
			o.args = append(o.args, args[i:]...)
			break
		}
		if a == "-h" {
			a = "--help"
		}
		name, value, attached := strings.Cut(strings.TrimPrefix(a, "--"), "=")
		at := slices.IndexFunc(flags, func(f flagSpec) bool { return strings.HasPrefix(a, "--") && f.name == name })
		if at < 0 {
			o.args = append(o.args, a)
			if n := request.OptionWidth(a); request1 && n > 0 && i+n < len(args) {
				o.args = append(o.args, args[i+1])
				i++
			} else if !request1 && len(a) > 1 && a[0] == '-' {
				return o, fmt.Errorf("%s has no flag %s (see parley --help)", o.sub, strings.SplitN(a, "=", 2)[0])
			}
			continue
		}
		f := flags[at]
		switch {
		case f.arg == "" && attached:
			return o, fmt.Errorf("--%s takes no value", name)
		case f.arg != "" && !attached:
			if i+1 == len(args) {
				return o, fmt.Errorf("--%s needs a value: %s", name, f.arg)
			}
			i++
			value = args[i]
		}
		f.set(&o, value)
		o.given[name] = true
	}
	if o.sub == "" {
		o.sub = "send"
		if len(o.args) == 0 || o.ui {
			o.sub = "ui"
			delete(o.given, "ui")
		}
	}
	if o.help || o.version {
		return o, nil
	}
	for _, f := range flags {
		if o.given[f.name] && f.subs != everywhere && !strings.Contains(f.subs, " "+o.sub+" ") {
			where := strings.Join(strings.Fields(f.subs), ", ")
			return o, fmt.Errorf("--%s does not go with this: it is for %s", f.name, strings.NewReplacer("send", "a request", "ui", "the UI").Replace(where))
		}
	}
	if o.json && (o.body || o.sent) {
		return o, errors.New("--json has everything in it: leave out --body and --sent")
	}
	if o.tab != "" && !slices.Contains(config.Tabs, o.tab) {
		return o, fmt.Errorf("--tab is one of %s", strings.Join(config.Tabs, ", "))
	}
	return o, nil
}

func usage(w io.Writer) {
	fmt.Fprint(w, usageText)
	for _, f := range flags {
		fmt.Fprintf(w, "  %-22s %s\n", strings.TrimSpace("--"+f.name+" "+f.arg), f.help)
	}
}

// app is a run of the command, with what a test replaces.
type app struct {
	options
	ctx           context.Context
	in            io.Reader
	out, err      io.Writer
	inTTY, outTTY bool
	errTTY        bool
	session       *session.Session
	demoServer    *demo.Server
	readPassword  func(prompt string) (string, error)
	store         secret.Store // of parley secret; nil: the system\'s keychain
}

func main() { os.Exit(realMain()) }

func realMain() int {
	// ctrl+c stops the request, and what came until then is still shown;
	// a second one stops parley.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	context.AfterFunc(ctx, stop)
	a := &app{ctx: ctx, in: os.Stdin, out: os.Stdout, err: os.Stderr,
		inTTY: term.IsTerminal(os.Stdin.Fd()), outTTY: term.IsTerminal(os.Stdout.Fd()), errTTY: term.IsTerminal(os.Stderr.Fd())}
	a.readPassword = a.askTerminal
	return a.run(os.Args[1:])
}

// say writes a message to stderr, without secrets and safe to draw.
func (a *app) say(format string, args ...any) {
	s := fmt.Sprintf(format, args...)
	if a.session != nil {
		s = a.session.Mask.Text(s)
	}
	fmt.Fprintln(a.err, "parley: "+strings.Join(clean.Lines(s), "\n        "))
}

func (a *app) run(args []string) int {
	defer a.crashed()
	o, err := parseArgs(args)
	a.options = o
	switch {
	case o.help:
		usage(a.out)
		return exitOK
	case o.version:
		fmt.Fprintln(a.out, "parley", version)
		return exitOK
	case err != nil:
		a.say("%v", err)
		return exitUsage
	case o.sub == "completion":
		return a.runCompletion()
	case o.sub == "config":
		return a.runConfig()
	}
	if err := a.settle(); err != nil {
		a.say("%v", err)
		return exitUsage
	}
	switch o.sub {
	case "secret":
		return a.runSecret()
	case "doctor":
		return a.runDoctor()
	}
	if err := a.open(); err != nil {
		a.say("%v", err)
		return exitUsage
	}
	switch o.sub {
	case "run":
		return a.runFile()
	case "test":
		return a.runTest()
	case "history":
		return a.runHistory()
	case "ui":
		return a.runUI()
	}
	r, err := request.ParseArgs(o.args)
	if err != nil {
		a.say("%v", err)
		return exitUsage
	}
	switch {
	case o.sub == "why":
		return a.runWhy(r)
	case o.save != "":
		return a.runSave(r)
	}
	return a.send(r, a.session.Env())
}

// settle fills in from the settings file what the command line left out.
func (a *app) settle() error {
	if a.given["config"] {
		if _, err := os.Stat(a.config); err != nil {
			return err
		}
	}
	f, err := config.Load(a.config)
	if err != nil {
		return err
	}
	a.file = f
	if !a.given["theme"] && os.Getenv("NO_COLOR") == "" {
		a.theme = f.Theme
	}
	if !a.given["cards"] {
		a.cards = f.Cards
	}
	if f.Mouse != nil && !*f.Mouse {
		a.noMouse = true
	}
	if err := style.SetCards(a.cards); err != nil {
		return err
	}
	return style.Configure(a.theme)
}

// open makes the session.
func (a *app) open() error {
	dir, err := os.Getwd()
	if err != nil {
		return err
	}
	keep := a.file.HistorySize()
	if a.noHistory || a.demo {
		keep = 0
	}
	s, warnings, err := session.New(version, dir, history.Store{Path: historyPath(), Max: keep})
	if err != nil {
		return err
	}
	s.Client.Timeout = a.file.TimeLimit()
	s.Vars.Keychain = a.keychain()
	s.Problem = func(err error) { a.say("%v", err) }
	s.Mask.Show(a.showSecrets)
	if a.demo {
		if a.demoServer == nil {
			a.demoServer = &demo.Server{Wait: true}
		}
		s.Layers = demo.Why
		s.Send, s.Vars.Environ, s.Vars.Keychain, s.Vars.Dotenv = a.demoServer.Send, demo.Lookup, nil, nil
		warnings = nil
	}
	a.session = s
	for _, w := range warnings {
		a.say("%s", w)
	}
	return nil
}
