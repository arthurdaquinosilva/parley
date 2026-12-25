package httpfile

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/arthurdaquinosilva/parley/internal/secret"
)

// The names of the environment files, as in JetBrains' editors.
const (
	EnvFile        = "http-client.env.json"
	PrivateEnvFile = "http-client.private.env.json"
)

// Environment is a named set of variables, such as dev or production.
type Environment struct {
	Name string
	Vars map[string]string
	// Private are the variables from the private file: their values are
	// secrets, unless their name says otherwise.
	Private    map[string]bool
	Production bool // ask before anything that writes
}

var looksProduction = regexp.MustCompile(`(?i)^(prod|production|live)([-_.].*)?$`)

// LoadEnvironments reads the environment files for a folder: those in it,
// or in the nearest folder above that has one, up to the root of the git
// repository. The warning is "" unless git would commit the private file.
func LoadEnvironments(dir string) (envs []*Environment, warning string, err error) {
	dir, err = filepath.Abs(dir)
	if err != nil {
		return nil, "", err
	}
	for !exists(filepath.Join(dir, EnvFile)) && !exists(filepath.Join(dir, PrivateEnvFile)) {
		up := filepath.Dir(dir)
		if exists(filepath.Join(dir, ".git")) || up == dir {
			return nil, "", nil
		}
		dir = up
	}
	byName := map[string]*Environment{}
	marked := map[string]bool{} // whether $production says so
	for _, name := range []string{EnvFile, PrivateEnvFile} {
		path := filepath.Join(dir, name)
		b, err := os.ReadFile(path)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, "", err
		}
		var doc map[string]map[string]any
		if err := json.Unmarshal(b, &doc); err != nil {
			return nil, "", fmt.Errorf(`%s: expected {"dev": {"name": "value"}}: it is not valid`, path) // the error may quote a secret
		}
		private := name == PrivateEnvFile
		if private && !secret.Ignored(path) {
			warning = path + " holds secrets, and git does not ignore it: add it to .gitignore"
		}
		for env, vars := range doc {
			e := byName[env]
			if e == nil {
				e = &Environment{Name: env, Vars: map[string]string{}, Private: map[string]bool{}}
				byName[env] = e
			}
			for k, v := range vars {
				switch x := v.(type) {
				case string:
					e.Vars[k] = x
				case bool, float64:
					if k == "$production" {
						e.Production, marked[env] = x == true, true
						continue
					}
					e.Vars[k] = fmt.Sprint(x)
				default:
					continue // JetBrains keeps other settings here
				}
				e.Private[k] = private
			}
		}
	}
	// $shared is VS Code's: variables for every environment.
	shared := byName["$shared"]
	delete(byName, "$shared")
	for _, name := range slices.Sorted(maps.Keys(byName)) {
		e := byName[name]
		if shared != nil {
			for k, v := range shared.Vars {
				if _, ok := e.Vars[k]; !ok {
					e.Vars[k], e.Private[k] = v, shared.Private[k]
				}
			}
		}
		if !marked[name] {
			e.Production = looksProduction.MatchString(name)
		}
		envs = append(envs, e)
	}
	return envs, warning, nil
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// Pick is the environment of a name; none for "".
func Pick(envs []*Environment, name string) (*Environment, error) {
	if name == "" {
		return nil, nil
	}
	for _, e := range envs {
		if e.Name == name {
			return e, nil
		}
	}
	if len(envs) == 0 {
		return nil, fmt.Errorf("there is no environment %q: %s was not found", name, EnvFile)
	}
	return nil, fmt.Errorf("there is no environment %q: there are %s", name, names(envs))
}

func names(envs []*Environment) string {
	var list []string
	for _, e := range envs {
		list = append(list, e.Name)
	}
	return strings.Join(list, ", ")
}
