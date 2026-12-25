package secret

import (
	"bufio"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
)

// Vars finds the values of variables: in the environment, then in a .env
// file, then in the keychain.
type Vars struct {
	Environ  func(name string) (string, bool)
	Dotenv   map[string]string
	Keychain Store // nil: not looked at
	Mask     *Mask // hears of every secret that is found
	// Problem is why the keychain could not be asked, if it could not.
	Problem error
}

// Lookup is for request.Env.
func (v *Vars) Lookup(name string) (string, bool) {
	value, _, ok := v.Find(name)
	return value, ok
}

// Find is Lookup, and says where the value is from.
func (v *Vars) Find(name string) (value, from string, ok bool) {
	if v.Environ != nil {
		if s, ok := v.Environ(name); ok {
			if Variable(name) {
				v.Mask.Add(s)
			}
			return s, "the environment", true
		}
	}
	if s, ok := v.Dotenv[name]; ok {
		if Variable(name) {
			v.Mask.Add(s)
		}
		return s, ".env", true
	}
	if v.Keychain != nil {
		s, err := v.Keychain.Get(name)
		if err == nil {
			v.Mask.Add(s) // whatever its name: it was put there to be hidden
			return s, "the keychain", true
		}
		if !errors.Is(err, ErrNotFound) {
			v.Problem = err
		}
	}
	return "", "", false
}

// Explain adds to an error about a variable why the keychain was no help.
func (v *Vars) Explain(err error) error {
	if err == nil || v.Problem == nil || !strings.Contains(err.Error(), "is not set") {
		return err
	}
	return fmt.Errorf("%w; %v", err, v.Problem)
}

// FindDotenv is the .env file for a folder: there, or in one above it, up to
// the root of its git repository. "" when there is none.
func FindDotenv(dir string) string {
	dir, err := filepath.Abs(dir)
	if err != nil {
		return ""
	}
	for {
		p := filepath.Join(dir, ".env")
		if st, err := os.Stat(p); err == nil && st.Mode().IsRegular() {
			return p
		}
		_, err := os.Stat(filepath.Join(dir, ".git"))
		up := filepath.Dir(dir)
		if err == nil || up == dir {
			return ""
		}
		dir = up
	}
}

// LoadDotenv reads a .env file. The warning is "" unless git would commit
// the file, secrets and all.
func LoadDotenv(path string) (vars map[string]string, warning string, err error) {
	if path == "" {
		return nil, "", nil
	}
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, "", nil
	}
	if err != nil {
		return nil, "", err
	}
	vars, err = ParseDotenv(string(b))
	if err != nil {
		return nil, "", fmt.Errorf("%s: %w", path, err)
	}
	if !ignored(path) {
		warning = path + " holds secrets, and git does not ignore it: add .env to .gitignore"
	}
	return vars, warning, nil
}

// ignored reports whether a file is safe from git: ignored, or in no
// repository.
func ignored(path string) bool {
	cmd := exec.Command("git", "check-ignore", "-q", "--", filepath.Base(path))
	cmd.Dir = filepath.Dir(path)
	var exit *exec.ExitError
	return !(errors.As(cmd.Run(), &exit) && exit.ExitCode() == 1) // 128: no repository
}

var dotenvName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_.-]*$`)

// ParseDotenv reads NAME=value lines: with an optional export, comments,
// and quotes. In double quotes \n, \" and \\ are understood. Nothing is
// expanded.
func ParseDotenv(s string) (map[string]string, error) {
	vars := map[string]string{}
	sc := bufio.NewScanner(strings.NewReader(s))
	sc.Buffer(nil, 1<<20)
	for n := 1; sc.Scan(); n++ {
		line := strings.TrimSpace(strings.TrimPrefix(sc.Text(), "\ufeff"))
		if line == "" || line[0] == '#' {
			continue
		}
		line = strings.TrimSpace(strings.TrimPrefix(line, "export "))
		name, value, ok := strings.Cut(line, "=")
		name, value = strings.TrimSpace(name), strings.TrimSpace(value)
		if !ok || !dotenvName.MatchString(name) {
			return nil, fmt.Errorf("line %d: expected NAME=value", n) // without quoting it
		}
		if value != "" && (value[0] == '"' || value[0] == '\'') {
			end := closingQuote(value)
			if end < 0 {
				return nil, fmt.Errorf("line %d: a quote is not closed", n)
			}
			inner := value[1:end]
			if value[0] == '"' {
				inner = strings.NewReplacer(`\\`, `\`, `\n`, "\n", `\"`, `"`, `\$`, `$`).Replace(inner)
			}
			value = inner
		} else if i := strings.Index(value, " #"); i >= 0 {
			value = strings.TrimSpace(value[:i])
		}
		vars[name] = value
	}
	return vars, sc.Err()
}

func closingQuote(s string) int {
	for i := 1; i < len(s); i++ {
		switch {
		case s[i] == '\\' && s[0] == '"':
			i++
		case s[i] == s[0]:
			return i
		}
	}
	return -1
}
