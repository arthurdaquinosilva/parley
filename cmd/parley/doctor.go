package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/arthurdaquinosilva/parley/internal/config"
	"github.com/arthurdaquinosilva/parley/internal/httpfile"
	"github.com/arthurdaquinosilva/parley/internal/secret"
)

// runDoctor says what parley finds on this machine. It sends nothing.
func (a *app) runDoctor() int {
	fmt.Fprintf(a.out, "parley %s on %s/%s\n\n", version, runtime.GOOS, runtime.GOARCH)
	line := func(mark, name, detail string) { fmt.Fprintf(a.out, "  %s %-14s %s\n", mark, name, detail) }
	const fine, none, bad = "●", "–", "◆"

	switch _, err := os.Stat(a.config); {
	case err == nil:
		line(fine, "settings", a.config)
	default:
		line(none, "settings", "none yet: parley config --init writes "+a.config)
	}
	switch n := a.file.HistorySize(); {
	case n == 0:
		line(none, "history", "off (history = 0)")
	default:
		path := historyPath()
		detail := fmt.Sprintf("the last %d requests, without secrets, in %s", n, path)
		mark := fine
		if st, err := os.Stat(path); err == nil && st.Mode().Perm()&0o077 != 0 {
			mark, detail = bad, path+" can be read by others: chmod 600 it"
		}
		line(mark, "history", detail)
	}
	// Reading a name that nobody has shows whether the keychain answers.
	switch _, err := a.keychain().Get("PARLEY_DOCTOR"); {
	case err == nil, errors.Is(err, secret.ErrNotFound):
		line(fine, "keychain", "answers: parley secret set NAME keeps a value for $NAME")
	default:
		line(bad, "keychain", err.Error())
	}
	dir, err := os.Getwd()
	if err != nil {
		dir = "."
	}
	if path := secret.FindDotenv(dir); path == "" {
		line(none, ".env", "none for this folder")
	} else if vars, warning, err := secret.LoadDotenv(path); err != nil {
		line(bad, ".env", err.Error())
	} else if warning != "" {
		line(bad, ".env", warning)
	} else {
		line(fine, ".env", fmt.Sprintf("%d variables in %s", len(vars), path))
	}
	switch files, err := httpfile.List(dir); {
	case err != nil:
		line(bad, ".http files", err.Error())
	case len(files) == 0:
		line(none, ".http files", "none below this folder")
	default:
		line(fine, ".http files", fmt.Sprintf("%d below this folder", len(files)))
	}
	switch envs, warning, err := httpfile.LoadEnvironments(dir); {
	case err != nil:
		line(bad, "environments", err.Error())
	case warning != "":
		line(bad, "environments", warning)
	case len(envs) == 0:
		line(none, "environments", "none: they are in "+httpfile.EnvFile)
	default:
		var names []string
		for _, e := range envs {
			n := e.Name
			if e.Production {
				n += " (production)"
			}
			names = append(names, n)
		}
		line(fine, "environments", strings.Join(names, ", "))
	}
	proxies := []string{}
	for _, n := range []string{"http_proxy", "https_proxy", "HTTPS_PROXY", "all_proxy", "ALL_PROXY", "no_proxy", "NO_PROXY"} {
		if os.Getenv(n) != "" {
			proxies = append(proxies, n)
		}
	}
	if len(proxies) == 0 {
		line(none, "proxy", "none in the environment")
	} else {
		line(fine, "proxy", "set by "+strings.Join(proxies, ", "))
	}
	if home, err := os.UserHomeDir(); err == nil {
		if _, err := os.Stat(filepath.Join(home, ".netrc")); err == nil {
			line(fine, ".netrc", "used with -n")
		} else {
			line(none, ".netrc", "none")
		}
	}
	if path, err := exec.LookPath("plumb"); err == nil {
		line(fine, "plumb", path+", for the way to the server")
	} else {
		line(none, "plumb", "not installed: brew install arthurdaquinosilva/tap/plumb (all else works without it)")
	}
	line(fine, "state", config.StateDir())
	fmt.Fprintln(a.out, "\nNothing was sent.")
	return exitOK
}
