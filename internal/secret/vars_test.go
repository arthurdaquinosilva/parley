package secret

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/arthurdaquinosilva/parley/internal/request"
)

func TestLockedMacKeychainIsExplained(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("macOS's security(1)")
	}
	if err := explain(errors.New("exit status 36")); err != errLocked {
		t.Errorf("got %v", err)
	}
}

func TestVars(t *testing.T) {
	k := &Memory{}
	if err := k.Set("C", "from keychain"); err != nil {
		t.Fatal(err)
	}
	v := &Vars{Mask: &Mask{}, Keychain: k, Dotenv: map[string]string{"A": "wrong", "B": "from dotenv"},
		Environ: func(n string) (string, bool) { return "from env", n == "A" }}
	for name, want := range map[string]string{"A": "from env", "B": "from dotenv", "C": "from keychain"} {
		if s, ok := v.Lookup(name); !ok || s != want {
			t.Errorf("%s: %q", name, s)
		}
		if v.Mask.Text(want) != Hidden {
			t.Errorf("%s is not hidden", name)
		}
	}
	missing := errors.New("$D is not set")
	if _, ok := v.Lookup("D"); ok || v.Explain(missing) != missing {
		t.Error("D")
	}
	k.Err = errors.New("no keychain")
	if _, ok := v.Lookup("D"); ok || !strings.Contains(v.Explain(missing).Error(), "no keychain") {
		t.Error("a missing keychain is not explained")
	}
}

func TestDotenv(t *testing.T) {
	vars, err := ParseDotenv("# c\nA=1\nexport B = two words # note\nC=\"x\\ny \\\"q\\\" #no\"\nD='$a\\n'\nE=\nF=a#b\r\n")
	if err != nil {
		t.Fatal(err)
	}
	for n, want := range map[string]string{"A": "1", "B": "two words", "C": "x\ny \"q\" #no", "D": `$a\n`, "E": "", "F": "a#b"} {
		if vars[n] != want {
			t.Errorf("%s = %q, want %q", n, vars[n], want)
		}
	}
	for _, bad := range []string{"s3cret", "A=\"s3cret", "1 s3cret=2"} {
		if _, err := ParseDotenv(bad); err == nil || strings.Contains(err.Error(), "s3cret") {
			t.Errorf("%q: %v", bad, err)
		}
	}

	dir := t.TempDir()
	sub := filepath.Join(dir, "a", "b")
	if err := os.MkdirAll(sub, 0o700); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, ".env")
	if err := os.WriteFile(file, []byte("A=1"), 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("git", "init", "-q", dir).CombinedOutput(); err != nil {
		t.Skipf("no git: %s", out)
	}
	if got := FindDotenv(sub); got != file {
		t.Errorf("found %q", got)
	}
	if _, warning, err := LoadDotenv(file); err != nil || !strings.Contains(warning, ".gitignore") {
		t.Errorf("not ignored: %q %v", warning, err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".gitignore"), []byte(".env\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if vars, warning, err := LoadDotenv(file); err != nil || warning != "" || vars["A"] != "1" {
		t.Errorf("ignored: %v %q %v", vars, warning, err)
	}
	if err := os.Mkdir(filepath.Join(sub, ".git"), 0o700); err != nil {
		t.Fatal(err)
	}
	if got := FindDotenv(sub); got != "" {
		t.Errorf("looked outside the repository: %q", got)
	}
}

func TestMaskRequest(t *testing.T) {
	const s = "s3cret"
	for in, hidden := range map[string]bool{
		"curl a.dev -H 'Authorization: Bearer s3cret'":      true,
		"curl a.dev -H 'Authorization: Bearer $T'":          false,
		"curl a.dev -H 'X-Api-Key: s3cret' -b 'sid=s3cret'": true,
		"curl a.dev -b 'sid=$T' -u 'ada:$T'":                false,
		"curl a.dev -b cookies.txt":                         false,
		"curl a.dev -u ada:s3cret -U me:s3cret -x p.dev":    true,
		"curl https://ada:s3cret@a.dev/":                    true,
		"curl 'https://ada:$T@a.dev/?token=$T'":             false,
		"curl 'a.dev/?access_token=s3cret'":                 true,
		"POST a.dev password=s3cret":                        true,
		"POST a.dev password=$T name=ada":                   false,
		"POST a.dev pin_token:=12345678":                    true,
		`curl a.dev -d '{"password":"s3cret"}'`:             true,
		`curl a.dev -d "{\"password\":\"$T\"}"`:             false,
		"curl a.dev -d 'user=ada&password=s3cret'":          true,
		"curl a.dev --data-urlencode password=s3cret":       true,
		"curl a.dev -F token=s3cret -F file=@x":             true,
		"curl a.dev --oauth2-bearer s3cret":                 true,
		"a.dev api_key==s3cret":                             true,
		"a.dev q==ada X-Name:ada":                           false,
		"curl a.dev -H 'X-Echo: s3cret' -u a:s3cret":        true,
	} {
		r, err := request.Parse(in)
		if err != nil {
			t.Fatal(err)
		}
		m := &Mask{}
		m.AddRequest(r)
		before := r.Curl()
		masked, h := m.Request(r)
		if out := masked.Curl(); strings.Contains(out, s) || h != hidden || !hidden && out != before {
			t.Errorf("%s: %v %s", in, h, out)
		}
		if r.Curl() != before {
			t.Errorf("%s: the original was changed", in)
		}
		if strings.Contains(in, s) && !strings.Contains(m.Text("x s3cret y"), Hidden) {
			t.Errorf("%s: the mask does not know the secret", in)
		}
	}
}
