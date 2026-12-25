package client

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"strings"

	"github.com/arthurdaquinosilva/parley/internal/request"
)

// body is what is sent after the headers, to be opened again for a redirect
// or a retry.
type body struct {
	open        func() (io.ReadCloser, error) // nil: no body
	size        int64                         // -1: not known, sent in chunks
	once        bool                          // it comes from standard input
	contentType string                        // for multipart, with its boundary
}

func makeBody(r *request.Request, env request.Env) (body, error) {
	switch b := r.Body; {
	case b.IsZero():
		return body{}, nil
	case b.Upload != "":
		name, err := b.Upload.Expand(env.Lookup)
		if err != nil {
			return body{}, err
		}
		size, err := fileSize(env, name)
		if err != nil {
			return body{}, err
		}
		return body{open: func() (io.ReadCloser, error) { return env.Open(name) }, size: size, once: name == "-"}, nil
	case len(b.Form) > 0:
		return multipartBody(b.Form, env)
	}
	content, err := r.Payload(env)
	if err != nil {
		return body{}, err
	}
	return body{open: func() (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(content)), nil }, size: int64(len(content))}, nil
}

// fileSize is the size of a regular file; -1 for a pipe, whose end is not
// known. It fails early when there is no such file.
func fileSize(env request.Env, name string) (int64, error) {
	if env.Open == nil {
		return 0, errors.New("files cannot be read here")
	}
	f, err := env.Open(name)
	if err != nil {
		return 0, err
	}
	if name == "-" {
		return -1, nil
	}
	defer f.Close()
	if st, ok := f.(interface{ Stat() (fs.FileInfo, error) }); ok {
		info, err := st.Stat()
		switch {
		case err != nil:
			return 0, err
		case info.IsDir():
			return 0, fmt.Errorf("%s is a folder", name)
		case info.Mode().IsRegular():
			return info.Size(), nil
		}
	}
	return -1, nil
}

// multipartBody writes a form as curl does. The files are read when it is
// sent, not into memory.
func multipartBody(parts []request.Part, env request.Env) (body, error) {
	random := make([]byte, 16)
	_, _ = rand.Read(random) // never fails
	boundary := "parley-" + hex.EncodeToString(random)
	b := body{contentType: "multipart/form-data; boundary=" + boundary}
	type piece struct {
		text string
		file string
	}
	var pieces []piece
	quote := strings.NewReplacer(`"`, "%22", "\r", "%0D", "\n", "%0A")
	for _, p := range parts {
		var err error
		get := func(t request.Text) string {
			s, e := t.Expand(env.Lookup)
			if err == nil {
				err = e
			}
			return s
		}
		name, value, file, kind, filename := get(p.Name), get(p.Value), get(p.File), get(p.Type), get(p.Filename)
		if err != nil {
			return body{}, err
		}
		if strings.ContainsAny(kind, "\r\n") {
			return body{}, errors.New("-F: a line break in ;type=")
		}
		if file != "" && !p.Inline {
			if filename == "" {
				filename = path.Base(file)
			}
			if kind == "" {
				kind = typeOf(filename)
			}
		}
		head := "--" + boundary + "\r\nContent-Disposition: form-data; name=\"" + quote.Replace(name) + "\""
		if filename != "" {
			head += "; filename=\"" + quote.Replace(filename) + "\""
		}
		if kind != "" {
			head += "\r\nContent-Type: " + kind
		}
		pieces = append(pieces, piece{text: head + "\r\n\r\n" + value})
		b.size += int64(len(head) + 4 + len(value) + 2)
		if file != "" {
			n, err := fileSize(env, file)
			if err != nil {
				return body{}, err
			}
			pieces = append(pieces, piece{file: file})
			b.once = b.once || file == "-"
			if n < 0 {
				b.size = -1 << 60 // stays below 0 whatever is added
			}
			b.size += n
		}
		pieces = append(pieces, piece{text: "\r\n"})
	}
	end := "--" + boundary + "--\r\n"
	pieces = append(pieces, piece{text: end})
	b.size = max(b.size+int64(len(end)), -1)
	b.open = func() (io.ReadCloser, error) {
		var m multi
		for _, p := range pieces {
			if p.file == "" {
				m.readers = append(m.readers, strings.NewReader(p.text))
				continue
			}
			f, err := env.Open(p.file)
			if err != nil {
				m.Close()
				return nil, err
			}
			m.readers, m.files = append(m.readers, f), append(m.files, f)
		}
		m.Reader = io.MultiReader(m.readers...)
		return &m, nil
	}
	return b, nil
}

type multi struct {
	io.Reader
	readers []io.Reader
	files   []io.Closer
}

func (m *multi) Close() error {
	for _, f := range m.files {
		f.Close()
	}
	return nil
}

// typeOf is the type of an uploaded file: curl's short list, which is the
// same on every machine.
func typeOf(name string) string {
	switch strings.ToLower(path.Ext(name)) {
	case ".gif":
		return "image/gif"
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".png":
		return "image/png"
	case ".svg":
		return "image/svg+xml"
	case ".txt":
		return "text/plain"
	case ".htm", ".html":
		return "text/html"
	case ".pdf":
		return "application/pdf"
	case ".xml":
		return "application/xml"
	}
	return "application/octet-stream"
}
