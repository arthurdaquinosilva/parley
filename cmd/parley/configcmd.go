package main

import (
	"errors"
	"fmt"
	"os"

	"github.com/arthurdaquinosilva/parley/internal/config"
)

// runConfig is parley config: where the settings and the session are, or
// with --init, a settings file to edit.
func (a *app) runConfig() int {
	if len(a.args) > 0 {
		a.say("parley config takes no argument, only --init and --config FILE")
		return exitUsage
	}
	if a.init {
		err := config.WriteTemplate(a.config)
		switch {
		case errors.Is(err, os.ErrExist):
			a.say("%s already exists; edit it, or remove it first", a.config)
			return exitUsage
		case err != nil:
			a.say("%v", err)
			return exitUsage
		}
		fmt.Fprintf(a.out, "wrote %s\n", a.config)
		return exitOK
	}
	cfg, err := config.Load(a.config)
	status, code := "not created yet (parley config --init writes one)", exitOK
	if _, serr := os.Stat(a.config); serr == nil {
		status = "ok"
	}
	if err != nil {
		status, code = "invalid: "+err.Error(), exitUsage
	}
	fmt.Fprintf(a.out, "settings  %s\n          %s\n", a.config, status)
	state := "nothing remembered yet"
	if st, ok := config.LoadState(config.StatePath()); ok {
		state = "view " + or(st.Tab, config.Tabs[0])
	}
	if !cfg.ShouldRemember() {
		state = "disabled (remember = false)"
	}
	fmt.Fprintf(a.out, "session   %s\n          %s\n", config.StatePath(), state)
	kept := fmt.Sprintf("the last %d requests", cfg.HistorySize())
	if cfg.HistorySize() == 0 {
		kept = "disabled (history = 0)"
	}
	fmt.Fprintf(a.out, "history   %s\n          %s\n", historyPath(), kept)
	return code
}

func or(s, def string) string {
	if s == "" {
		return def
	}
	return s
}
