// Package config loads parley's settings file and remembers the last
// session, as pulse does.
//
// Two files, with different owners:
//
//	$XDG_CONFIG_HOME/parley/config.toml   written by the user, never by parley
//	$XDG_STATE_HOME/parley/state.json     written by parley on quit
//
// Settings in config.toml pin a value at startup. Anything not pinned is
// restored from the last session (the view), unless remember = false.
// Command-line flags override both.
//
// config.toml uses a small subset of TOML: one `key = value` per line,
// `#` comments, and strings, booleans, numbers and durations as values. parley has
// no tables or arrays to configure, so a full TOML parser (and dependency)
// would buy nothing.
package config

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Config is the content of config.toml. Pointer fields are nil when unset.
type Config struct {
	Theme    string
	Cards    string // bordered or filled
	Mouse    *bool
	Vi       *bool // vi keys in the editor
	Tab      string
	Remember *bool
	History  *int           // how many requests to keep; 0 keeps none
	Timeout  *time.Duration // for a whole exchange; 0 is none
	Env      string         // the environment of .http files to use
}

// Tabs are the values of tab, in the UI's order.
var Tabs = []string{"request", "history", "saved", "why", "learn"}

// DefaultHistory is how many requests are kept.
const DefaultHistory = 500

// MaxHistory is the most that may be asked for.
const MaxHistory = 10000

// HistorySize is how many requests to keep; 0 keeps none.
func (c Config) HistorySize() int {
	if c.History == nil {
		return DefaultHistory
	}
	return *c.History
}

// TimeLimit is how long an exchange may take when the request does not say;
// 0 is without limit.
func (c Config) TimeLimit() time.Duration {
	if c.Timeout == nil {
		return 0
	}
	return *c.Timeout
}

// ShouldRemember reports whether the last session should be restored and
// saved (the default).
func (c Config) ShouldRemember() bool { return c.Remember == nil || *c.Remember }

// Template is a commented config.toml listing every setting at its default.
const Template = `# parley configuration. Every setting is optional; command-line flags win.

# Colour theme: dark, light, colorblind or mono (no colour, also chosen by
# the NO_COLOR environment variable).
# theme = "dark"

# Cards: bordered, or filled (a background barely off the terminal's,
# instead of a border).
# cards = "bordered"

# Mouse support: click cards and tabs, scroll with the wheel.
# mouse = true

# vi keys in the request editor.
# vi = false

# View at startup: request, history, saved, why or learn. Left commented
# out, it is the one you left.
# tab = "request"

# Restore the last view at startup.
# remember = true

# How many requests to keep in the history, with the start of each response.
# Secrets are never written to it. 0 keeps none.
# history = 500

# The longest a request may take, redirects and download included, when it
# has no -m of its own; "0" is no limit. Connecting always has one.
# timeout = "0"

# The environment of .http files to use when --env does not name one.
# env = "dev"
`

// Path returns the default config file path. parley follows the XDG
// base-directory spec on every OS, macOS included: ~/.config is where
// terminal users look, not ~/Library/Application Support.
func Path() string { return filepath.Join(xdg("XDG_CONFIG_HOME", ".config"), "config.toml") }

// StateDir is where parley keeps the last session and crash reports.
func StateDir() string { return xdg("XDG_STATE_HOME", filepath.Join(".local", "state")) }

// StatePath returns the file where parley remembers the last session.
func StatePath() string { return filepath.Join(StateDir(), "state.json") }

func xdg(env, fallback string) string {
	if d := os.Getenv(env); filepath.IsAbs(d) {
		return filepath.Join(d, "parley")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return filepath.Join(os.TempDir(), "parley")
	}
	return filepath.Join(home, fallback, "parley")
}

// Load reads a config file. A missing file is not an error: it yields the
// zero Config.
func Load(path string) (Config, error) {
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return Config{}, nil
	}
	if err != nil {
		return Config{}, err
	}
	defer f.Close()
	c, err := Parse(f)
	if err != nil {
		return Config{}, fmt.Errorf("%s: %w", path, err)
	}
	return c, nil
}

// Parse reads config.toml content.
func Parse(r io.Reader) (Config, error) {
	var c Config
	sc := bufio.NewScanner(r)
	seen := map[string]int{}
	for n := 1; sc.Scan(); n++ {
		line := strings.TrimSpace(stripComment(sc.Text()))
		if line == "" {
			continue
		}
		key, raw, ok := strings.Cut(line, "=")
		if !ok {
			return c, fmt.Errorf("line %d: expected key = value", n)
		}
		key, raw = strings.TrimSpace(key), strings.TrimSpace(raw)
		if prev, dup := seen[key]; dup {
			return c, fmt.Errorf("line %d: %s already set on line %d", n, key, prev)
		}
		seen[key] = n
		if err := c.set(key, raw); err != nil {
			return c, fmt.Errorf("line %d: %w", n, err)
		}
	}
	return c, sc.Err()
}

// stripComment removes a # comment that is not inside a quoted string.
func stripComment(s string) string {
	var quote byte
	for i := 0; i < len(s); i++ {
		switch c := s[i]; {
		case quote != 0 && c == quote:
			quote = 0
		case quote == 0 && (c == '"' || c == '\''):
			quote = c
		case quote == 0 && c == '#':
			return s[:i]
		}
	}
	return s
}

func (c *Config) set(key, raw string) error {
	str := func(to *string, allowed []string) error {
		if len(raw) < 2 || (raw[0] != '"' && raw[0] != '\'') || raw[len(raw)-1] != raw[0] {
			return fmt.Errorf("%s: expected a quoted string, got %s", key, raw)
		}
		*to = raw[1 : len(raw)-1]
		if allowed != nil && !slices.Contains(allowed, *to) {
			return fmt.Errorf("%s: %q is not one of %s", key, *to, strings.Join(allowed, ", "))
		}
		return nil
	}
	boolean := func(to **bool) error {
		if raw != "true" && raw != "false" {
			return fmt.Errorf("%s: expected true or false, got %s", key, raw)
		}
		v := raw == "true"
		*to = &v
		return nil
	}
	duration := func() (d time.Duration, err error) {
		var s string
		if err = str(&s, nil); err != nil {
			return 0, err
		}
		if d, err = time.ParseDuration(s); err != nil {
			return 0, fmt.Errorf("%s: %q is not a duration, such as \"2s\"", key, s)
		}
		return d, nil
	}
	switch key {
	case "theme":
		return str(&c.Theme, nil) // style.Configure knows them
	case "cards":
		return str(&c.Cards, []string{"bordered", "filled"})
	case "tab":
		return str(&c.Tab, Tabs)
	case "env":
		return str(&c.Env, nil)
	case "mouse":
		return boolean(&c.Mouse)
	case "vi":
		return boolean(&c.Vi)
	case "remember":
		return boolean(&c.Remember)
	case "history":
		n, err := strconv.Atoi(raw)
		if err != nil || n < 0 || n > MaxHistory {
			return fmt.Errorf("history: expected a number from 0 to %d", MaxHistory)
		}
		c.History = &n
		return nil
	case "timeout":
		d, err := duration()
		if err == nil && d < 0 {
			err = errors.New("timeout must not be negative")
		}
		c.Timeout = &d
		return err
	}
	return fmt.Errorf("unknown setting %q", key)
}

// WriteTemplate creates path with Template, refusing to overwrite.
func WriteTemplate(path string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return err
	}
	if _, err := f.WriteString(Template); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

// State is what parley remembers between runs.
type State struct {
	Tab string `json:"tab,omitempty"`
	Env string `json:"env,omitempty"` // the environment chosen in Saved
}

// LoadState reads the remembered session; ok is false if there is none or
// it cannot be read (a corrupt state file is ignored, not fatal).
func LoadState(path string) (s State, ok bool) {
	b, err := os.ReadFile(path)
	if err != nil || json.Unmarshal(b, &s) != nil {
		return State{}, false
	}
	return s, true
}

// SaveState writes the session atomically: a crash mid-write leaves the
// previous file intact rather than a truncated one.
func SaveState(path string, s State) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	b, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".state-*.json")
	if err != nil {
		return err
	}
	_, err = tmp.Write(append(b, '\n'))
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(tmp.Name(), path)
	}
	if err != nil {
		os.Remove(tmp.Name())
	}
	return err
}
