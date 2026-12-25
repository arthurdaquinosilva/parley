package history

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/arthurdaquinosilva/parley/internal/exchange"
	"github.com/arthurdaquinosilva/parley/internal/request"
	"github.com/arthurdaquinosilva/parley/internal/secret"
)

func entry(t *testing.T, command, body string) Entry {
	t.Helper()
	r, err := request.Parse(command)
	if err != nil {
		t.Fatal(err)
	}
	m := &secret.Mask{}
	m.AddRequest(r)
	m.Show(true) // the screen's setting must not matter
	return New(r, &exchange.Exchange{Started: time.Now(), Hops: []exchange.Hop{{Method: r.Method, URL: string(r.URL), Status: 200, Reason: "OK",
		Sent: []exchange.Header{{Name: "Authorization", Value: "Bearer s3cret"}}}}, Body: exchange.Body{Text: body}}, m)
}

func TestStore(t *testing.T) {
	s := Store{Path: filepath.Join(t.TempDir(), "a", "history.jsonl"), Max: 8}
	if list, err := s.Load(); err != nil || len(list) != 0 {
		t.Fatalf("%v %v", list, err)
	}
	var wg sync.WaitGroup
	for i := range 30 {
		wg.Go(func() {
			if err := s.Add(entry(t, fmt.Sprintf("POST a.dev/%d password=s3cret", i), `{"access_token":"fr0m server","echo":"s3cret"}`)); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	b, err := os.ReadFile(s.Path)
	if err != nil || strings.Contains(string(b), "s3cret") || strings.Contains(string(b), "fr0m server") {
		t.Errorf("secrets on disk: %s %v", b, err)
	}
	if n := strings.Count(string(b), "\n"); n < 8 || n > 10 {
		t.Errorf("%d lines", n)
	}
	if st, _ := os.Stat(s.Path); st.Mode().Perm() != 0o600 {
		t.Errorf("mode %v", st.Mode())
	}
	if err := os.WriteFile(s.Path, append(b, `{"cut": "sho`...), 0o600); err != nil {
		t.Fatal(err)
	}
	list, err := s.Load()
	if err != nil || len(list) != 8 || !list[0].Hidden {
		t.Errorf("%d entries, %v", len(list), err)
	}
	if !list[0].Match("post 200") || !list[0].Match("2xx ok") || list[0].Match("post nowhere") {
		t.Error("Match")
	}
	if err := s.Clear(); err != nil {
		t.Fatal(err)
	}
	if list, _ := s.Load(); len(list) != 0 {
		t.Error("Clear left something")
	}
	off := Store{Path: s.Path, Max: 0}
	if err := off.Add(list[0]); err != nil {
		t.Error(err)
	}
	if _, err := os.Stat(s.Path); err == nil {
		t.Error("a history that is off was written")
	}
}

func TestLargeBody(t *testing.T) {
	e := entry(t, "a.dev", strings.Repeat("é", MaxBody))
	if len(e.Exchange.Body.Text) > MaxBody || !e.Exchange.Body.Cut {
		t.Errorf("%d bytes kept", len(e.Exchange.Body.Text))
	}
}
