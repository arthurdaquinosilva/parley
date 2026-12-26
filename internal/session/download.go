package session

import (
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path"
	"strconv"
	"strings"

	"github.com/arthurdaquinosilva/parley/internal/clean"
	"github.com/arthurdaquinosilva/parley/internal/exchange"
	"github.com/arthurdaquinosilva/parley/internal/request"
	"github.com/arthurdaquinosilva/parley/internal/secret"
	"github.com/arthurdaquinosilva/parley/internal/show"
)

// WriteError is output that could not be written: a full disk, say.
type WriteError struct{ Err error }

func (e WriteError) Error() string { return e.Err.Error() }

// Writer marks the errors of writing, to tell them from those of reading,
// which the client explains.
type Writer struct{ io.Writer }

func (w Writer) Write(p []byte) (int, error) {
	n, err := w.Writer.Write(p)
	if err != nil {
		err = WriteError{err}
	}
	return n, err
}

// OnlyWrites is err if it comes from a Writer, and nil otherwise.
func OnlyWrites(err error) error {
	var w WriteError
	if errors.As(err, &w) {
		return w
	}
	return nil
}

// Download is a response that goes to a file: curl's -o, -O and -C -.
type Download struct {
	Say      func(format string, a ...any)
	Progress func(n, total int64) // total is -1 when it is not known; may be nil

	Path     string // "": standard output
	Size     int64  // of the file, when something was written
	Complete bool   // nothing was missing
	have     int64  // of an earlier try
}

// Prepare finds the file, and returns the header that asks for the rest of
// it, if there is a start.
func (d *Download) Prepare(r *request.Request, env request.Env) ([]exchange.Header, error) {
	full, err := r.FullURL(env)
	if err != nil {
		return nil, err
	}
	if d.Path, err = r.Output.Expand(env.Lookup); err != nil {
		return nil, err
	}
	if r.RemoteName {
		u, err := url.Parse(full)
		if err != nil {
			return nil, errors.New("the URL is not valid")
		}
		d.Path = path.Base(u.EscapedPath())
		if d.Path == "." || d.Path == "/" || d.Path == ".." || strings.HasSuffix(u.Path, "/") {
			return nil, errors.New("-O: the URL has no file name in it: use -o FILE")
		}
	}
	if d.Path == "-" { // standard output
		d.Path = ""
		return nil, nil
	}
	if r.Resume {
		switch st, err := os.Stat(d.Path); {
		case errors.Is(err, os.ErrNotExist):
		case err != nil:
			return nil, err
		case !st.Mode().IsRegular():
			return nil, errors.New("-C: " + d.Path + " is not an ordinary file")
		default:
			d.have = st.Size()
		}
	}
	if d.have > 0 {
		return []exchange.Header{{Name: "Range", Value: fmt.Sprintf("bytes=%d-", d.have)}}, nil
	}
	return nil, nil
}

// Save writes the response to the file, unless it is an error.
func (d *Download) Save(e *exchange.Exchange, body io.Reader, mask *secret.Mask) error {
	h := e.Last()
	if h.Status == 416 && d.have > 0 && h.Header("Content-Range") == "bytes */"+strconv.FormatInt(d.have, 10) {
		d.Complete = true
		return nil
	}
	if h.Status >= 400 {
		start, _ := io.ReadAll(io.LimitReader(body, 2000)) // the client keeps the error
		if len(start) > 0 && show.KindOf(h.Header("Content-Type"), start) != show.Binary {
			d.Say("%s", strings.Join(clean.Lines(mask.Text(string(start))), "\n"))
		}
		d.Say("%s was not written, because the response is an error", d.Path)
		return nil
	}
	mode := os.O_CREATE | os.O_WRONLY | os.O_TRUNC
	have := int64(0)
	if d.have > 0 {
		if h.Status == 206 {
			if !strings.HasPrefix(h.Header("Content-Range"), fmt.Sprintf("bytes %d-", d.have)) {
				return errors.New("-C: the server sent another part of the file than the one asked for; nothing was written")
			}
			mode, have = os.O_WRONLY|os.O_APPEND, d.have
		} else {
			d.Say("the server cannot go on in the middle of a file, so the download starts again")
		}
	}
	f, err := os.OpenFile(d.Path, mode, 0o644)
	if err != nil {
		return err
	}
	total := int64(-1)
	if n, err := strconv.ParseInt(h.Header("Content-Length"), 10, 64); err == nil {
		total = have + n
	}
	d.Size = have
	_, err = io.Copy(Writer{f}, io.TeeReader(body, counter{d, total}))
	if e := f.Close(); err == nil && e != nil {
		err = WriteError{e}
	}
	return OnlyWrites(err)
}

type counter struct {
	d     *Download
	total int64
}

func (c counter) Write(p []byte) (int, error) {
	c.d.Size += int64(len(p))
	if c.d.Progress != nil {
		c.d.Progress(c.d.Size, c.total)
	}
	return len(p), nil
}
