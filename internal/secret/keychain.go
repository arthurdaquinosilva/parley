package secret

import (
	"errors"
	"fmt"
	"runtime"
	"strings"
	"sync"

	"github.com/zalando/go-keyring"
)

// Service is the keychain service parley's secrets are filed under.
const Service = "parley"

// ErrNotFound means the keychain holds no secret of that name.
var ErrNotFound = errors.New("no such secret in the keychain")

// Store gets and keeps secrets by the name of their variable.
type Store interface {
	Get(name string) (string, error)
	Set(name, value string) error
	Delete(name string) error
}

// System is the system's keychain: the macOS Keychain, or the Secret
// Service (GNOME Keyring, KWallet) on Linux. Without one every call fails,
// and says what to use instead; nothing falls back to plain text.
var System Store = system{}

type system struct{}

func (system) Get(name string) (string, error) {
	pw, err := keyring.Get(Service, name)
	return pw, explain(err)
}

func (system) Set(name, value string) error { return explain(keyring.Set(Service, name, value)) }

func (system) Delete(name string) error { return explain(keyring.Delete(Service, name)) }

// errLocked is macOS's keychain locked where it cannot ask to be
// unlocked: security(1) exits 36, "User interaction is not allowed".
var errLocked = errors.New("the macOS keychain is locked, and cannot ask to be unlocked from this terminal " +
	"(tmux and ssh sessions run outside the desktop): run security unlock-keychain here, " +
	"or use an environment variable or an ignored .env file")

// explain turns a keyring error into one that says what to do. It never
// includes the secret: go-keyring's errors do not carry it.
func explain(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, keyring.ErrNotFound):
		return ErrNotFound
	case errors.Is(err, keyring.ErrUnsupportedPlatform):
		return fmt.Errorf("no keychain on %s: use an environment variable or an ignored .env file", runtime.GOOS)
	}
	msg := err.Error()
	if runtime.GOOS == "darwin" && strings.Contains(msg, "exit status 36") {
		return errLocked
	}
	if runtime.GOOS == "linux" && (strings.Contains(msg, "org.freedesktop.secrets") || strings.Contains(msg, "dbus") || strings.Contains(msg, "DBus")) {
		return fmt.Errorf("no Secret Service to keep secrets in (install and unlock gnome-keyring or KWallet, or use an environment variable or an ignored .env file): %v", err)
	}
	return fmt.Errorf("keychain: %v", err)
}

// Memory is a keychain in memory, for tests.
type Memory struct {
	mu sync.Mutex
	m  map[string]string
	// Err, when set, is what every call fails with: a missing keychain.
	Err error
}

func (k *Memory) Get(name string) (string, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.Err != nil {
		return "", k.Err
	}
	pw, ok := k.m[name]
	if !ok {
		return "", ErrNotFound
	}
	return pw, nil
}

func (k *Memory) Set(name, value string) error {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.Err != nil {
		return k.Err
	}
	if k.m == nil {
		k.m = map[string]string{}
	}
	k.m[name] = value
	return nil
}

func (k *Memory) Delete(name string) error {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.Err != nil {
		return k.Err
	}
	if _, ok := k.m[name]; !ok {
		return ErrNotFound
	}
	delete(k.m, name)
	return nil
}
