package main

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"regexp"
	"strings"

	"github.com/arthurdaquinosilva/parley/internal/secret"
)

var variableName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// runSecret is parley secret set|check|delete NAME. It never prints a
// value.
func (a *app) runSecret() int {
	fail := func(err error) int {
		a.say("%v", err)
		return exitUsage
	}
	if len(a.args) != 2 {
		return fail(errors.New("expected parley secret set|check|delete NAME (the value is asked for, or read from standard input)"))
	}
	what, name := a.args[0], a.args[1]
	if !variableName.MatchString(name) {
		return fail(errors.New("a name has letters, digits and _, as in API_TOKEN (without the $)"))
	}
	switch what {
	case "set":
		value := ""
		if a.inTTY {
			v, err := a.readPassword("Value of " + name + " (it is not shown): ")
			if err != nil {
				return fail(err)
			}
			value = v
		} else {
			line, err := bufio.NewReader(a.in).ReadString('\n')
			if err != nil && line == "" {
				return fail(errors.New("standard input is empty"))
			}
			value = strings.TrimRight(line, "\r\n")
		}
		if value == "" {
			return fail(errors.New("the value is empty; nothing was kept"))
		}
		if err := a.keychain().Set(name, value); err != nil {
			return fail(err)
		}
		fmt.Fprintf(a.out, "$%s is in the keychain now\n", name)
	case "delete":
		if err := a.keychain().Delete(name); err != nil {
			return fail(err)
		}
		fmt.Fprintf(a.out, "$%s is gone from the keychain\n", name)
	case "check":
		vars := &secret.Vars{Environ: os.LookupEnv, Keychain: a.keychain(), Mask: &secret.Mask{}}
		if dir, err := os.Getwd(); err == nil {
			if path := secret.FindDotenv(dir); path != "" {
				if vars.Dotenv, _, err = secret.LoadDotenv(path); err != nil {
					return fail(err)
				}
			}
		}
		_, from, ok := vars.Find(name)
		if !ok {
			return fail(vars.Explain(fmt.Errorf("$%s is not set: not in the environment, .env or the keychain", name)))
		}
		fmt.Fprintf(a.out, "$%s is set, from %s\n", name, from)
	default:
		return fail(fmt.Errorf("parley secret has set, check and delete, not %s", what))
	}
	return exitOK
}

// keychain is the system's, unless a test replaced it.
func (a *app) keychain() secret.Store {
	if a.store != nil {
		return a.store
	}
	return secret.System
}
