package client

import (
	"errors"
	"io"
	"strings"
)

// machine is an entry of a .netrc file; host "" is its default.
type machine struct{ host, login, password string }

func readNetrc(path string, open func(string) (io.ReadCloser, error)) ([]machine, error) {
	if path == "" {
		return nil, errors.New("no .netrc: there is no home folder")
	}
	b, err := readAll(open, path)
	if err != nil {
		return nil, err
	}
	return parseNetrc(string(b)), nil
}

func parseNetrc(s string) []machine {
	var list []machine
	var words []string
	macro := false
	for line := range strings.Lines(s) {
		if macro { // a macro ends at an empty line
			macro = strings.TrimSpace(line) != ""
			continue
		}
		w := netrcWords(line)
		for i, x := range w {
			if x == "macdef" {
				macro = true
				w = w[:i]
				break
			}
		}
		words = append(words, w...)
	}
	for i := 0; i < len(words); i++ {
		if words[i] == "default" {
			list = append(list, machine{})
			continue
		}
		if i+1 == len(words) {
			break
		}
		i++
		switch key, value := words[i-1], words[i]; {
		case key == "machine":
			list = append(list, machine{host: strings.ToLower(value)})
		case len(list) == 0:
		case key == "login":
			list[len(list)-1].login = value
		case key == "password":
			list[len(list)-1].password = value
		}
	}
	return list
}

// netrcWords splits a line. As in curl, a word may be in double quotes,
// with \" and \\ in them, and a # starts a comment only as a line's start.
func netrcWords(line string) []string {
	line = strings.TrimSpace(line)
	if strings.HasPrefix(line, "#") {
		return nil
	}
	var words []string
	for line != "" {
		var b strings.Builder
		i := 0
		if line[0] == '"' {
			for i = 1; i < len(line) && line[i] != '"'; i++ {
				if line[i] == '\\' && i+1 < len(line) {
					i++
				}
				b.WriteByte(line[i])
			}
			i = min(i+1, len(line))
		} else {
			for i < len(line) && line[i] != ' ' && line[i] != '\t' {
				b.WriteByte(line[i])
				i++
			}
		}
		words = append(words, b.String())
		line = strings.TrimLeft(line[i:], " \t")
	}
	return words
}

// findMachine is the entry for a host, or the default.
func findMachine(list []machine, host string) (machine, bool) {
	for _, m := range list {
		if m.host == strings.ToLower(host) || m.host == "" {
			return m, m.login != "" || m.password != ""
		}
	}
	return machine{}, false
}
