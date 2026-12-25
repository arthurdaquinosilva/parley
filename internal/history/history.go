// Package history keeps past requests and the start of their responses, in
// a file that only the user can read. What it is given is already without
// secrets: see secret.Mask.
package history

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/arthurdaquinosilva/parley/internal/exchange"
	"github.com/arthurdaquinosilva/parley/internal/request"
	"github.com/arthurdaquinosilva/parley/internal/secret"
)

const (
	// MaxBody is how much of a response is kept.
	MaxBody = 64 << 10
	maxLine = 1 << 20
	maxFile = 32 << 20
)

// Entry is a past request.
type Entry struct {
	Time time.Time `json:"time"`
	// Request is a curl command, with variables as names.
	Request string `json:"request"`
	// Hidden is whether a secret was written out in the request. It is not
	// kept, so the request cannot be sent again as it is.
	Hidden   bool               `json:"hidden,omitempty"`
	Exchange *exchange.Exchange `json:"exchange"`
}

// New makes the entry for an exchange, without its secrets, whatever the
// mask shows on the screen.
func New(r request.Request, e *exchange.Exchange, m *secret.Mask) Entry {
	m = m.Closed()
	safe := m.Exchange(e)
	safe.Body.Base64 = nil
	if len(safe.Body.Text) > MaxBody {
		safe.Body.Text, safe.Body.Cut = strings.ToValidUTF8(safe.Body.Text[:MaxBody], ""), true
	}
	safe.Body.Text = m.Body(safe.Body.Text)
	masked, hidden := m.Request(r)
	return Entry{Time: e.Started, Request: masked.Curl(), Hidden: hidden, Exchange: safe}
}

// Store is the file. Several parleys may use it at once.
type Store struct {
	Path string
	Max  int // how many entries to keep; 0 keeps none
}

// Add appends an entry, and now and then drops the oldest ones.
func (s Store) Add(e Entry) error {
	if s.Max <= 0 {
		return nil
	}
	line, err := json.Marshal(e)
	if err != nil {
		return err
	}
	if len(line) > maxLine { // huge headers, say
		e.Exchange.Body.Text, e.Exchange.Body.Cut = "", true
		if line, err = json.Marshal(e); err != nil || len(line) > maxLine {
			return err
		}
	}
	return s.locked(func() error {
		f, err := os.OpenFile(s.Path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
		if err != nil {
			return err
		}
		// A file from elsewhere may be open to others.
		err = f.Chmod(0o600)
		if err == nil {
			_, err = f.Write(append(line, '\n'))
		}
		if e := f.Close(); err == nil {
			err = e
		}
		if err != nil {
			return err
		}
		return s.trim()
	})
}

// trim keeps the newest entries, once there are a quarter too many.
func (s Store) trim() error {
	lines, size, err := s.lines()
	if err != nil || len(lines) <= s.Max+s.Max/4 && size <= maxFile {
		return err
	}
	from, kept := len(lines), 0
	for from > 0 && len(lines)-from < s.Max && kept+len(lines[from-1])+1 <= maxFile*3/4 {
		from--
		kept += len(lines[from]) + 1
	}
	f, err := os.CreateTemp(filepath.Dir(s.Path), ".history-*") // mode 0600
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	w := bufio.NewWriter(f)
	for _, l := range lines[from:] {
		_, _ = w.WriteString(l + "\n") // Flush reports it
	}
	err = w.Flush()
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), s.Path)
}

func (s Store) lines() ([]string, int, error) {
	f, err := os.Open(s.Path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, 0, nil
	}
	if err != nil {
		return nil, 0, err
	}
	defer f.Close()
	var lines []string
	size := 0
	sc := bufio.NewScanner(f)
	sc.Buffer(nil, 2*maxLine)
	for sc.Scan() {
		lines = append(lines, sc.Text())
		size += len(sc.Bytes()) + 1
	}
	return lines, size, sc.Err()
}

// Load reads the entries, the newest first. A line that is not one, such as
// a write that a crash cut short, is skipped.
func (s Store) Load() ([]Entry, error) {
	lines, _, err := s.lines()
	if err != nil {
		return nil, err
	}
	var list []Entry
	for i := len(lines) - 1; i >= 0 && len(list) < s.Max; i-- {
		var e Entry
		if json.Unmarshal([]byte(lines[i]), &e) == nil && e.Exchange != nil && len(e.Exchange.Hops) > 0 {
			list = append(list, e)
		}
	}
	return list, nil
}

// Clear forgets everything.
func (s Store) Clear() error {
	return s.locked(func() error {
		err := os.Remove(s.Path)
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return err
	})
}

func (s Store) locked(f func() error) error {
	if err := os.MkdirAll(filepath.Dir(s.Path), 0o700); err != nil {
		return err
	}
	lock, err := os.OpenFile(s.Path+".lock", os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	defer lock.Close() // and with it the lock
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		return err
	}
	return f()
}

// Match reports whether an entry has every word of query in its request or
// its status.
func (e Entry) Match(query string) bool {
	text := strings.ToLower(e.Request + " " + e.Exchange.Last().Method + " " + e.Exchange.Last().URL + " " + statusText(e.Exchange))
	for w := range strings.FieldsSeq(strings.ToLower(query)) {
		if !strings.Contains(text, w) {
			return false
		}
	}
	return true
}

func statusText(e *exchange.Exchange) string {
	if e.Failure != nil {
		return "failed " + string(e.Failure.Kind)
	}
	h := e.Last()
	return fmt.Sprintf("%dxx %d %s", h.Status/100, h.Status, h.Reason)
}
