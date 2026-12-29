// Package secret keeps credentials out of OpenBar's JSON files: in the macOS
// Keychain, sealed with Windows DPAPI, or in Linux's Secret Service. Every
// backend is pure Go or an OS tool fed through stdin, so nothing needs cgo
// and no secret ever appears in a process's arguments.
package secret

import (
	"errors"
	"regexp"
	"sync"
)

// ErrNotFound is Get's error for a key the store does not hold.
var ErrNotFound = errors.New("credential not found")

// Store holds secrets by key. A nil Store means no protected store is
// available: callers then keep the secret in their own 0600 file.
type Store interface {
	Get(key string) (string, error)
	Set(key, value string) error
	Delete(key string) error
	// BackendName is the store's kind as the files record it: "keychain",
	// "dpapi", "secret-service", "memory", or a phone's "device".
	BackendName() string
	// IsOSProtected is whether the operating system guards the secrets.
	IsOSProtected() bool
}

// The service every OS store files OpenBar's secrets under.
const service = "OpenBar"

var validKey = regexp.MustCompile(`^[A-Za-z0-9:._-]{1,200}$`)

func checkKey(key string) error {
	if !validKey.MatchString(key) {
		return errors.New("invalid credential key")
	}
	return nil
}

// System is the operating system's store, its DPAPI file kept in dir on
// Windows; nil when none works on this machine.
func System(dir string) Store { return system(dir) }

// Memoize is s, asked for each secret once.
func Memoize(s Store) Store { return &memo{inner: s, known: map[string]*string{}} }

// memo spares a store that runs a process per call the calls whose answer
// it already knows: settings are saved on every change, the password rarely.
type memo struct {
	mu    sync.Mutex
	inner Store
	known map[string]*string // nil value: known absent
}

func (m *memo) Get(key string) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if v, ok := m.known[key]; ok {
		if v == nil {
			return "", ErrNotFound
		}
		return *v, nil
	}
	v, err := m.inner.Get(key)
	switch {
	case err == nil:
		m.known[key] = &v
	case errors.Is(err, ErrNotFound):
		m.known[key] = nil
	}
	return v, err
}

func (m *memo) Set(key, value string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if v := m.known[key]; v != nil && *v == value {
		return nil
	}
	if err := m.inner.Set(key, value); err != nil {
		delete(m.known, key)
		return err
	}
	m.known[key] = &value
	return nil
}

func (m *memo) Delete(key string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if v, ok := m.known[key]; ok && v == nil {
		return nil
	}
	err := m.inner.Delete(key)
	if err == nil || errors.Is(err, ErrNotFound) {
		m.known[key] = nil
		return nil
	}
	delete(m.known, key)
	return err
}

func (m *memo) BackendName() string { return m.inner.BackendName() }
func (m *memo) IsOSProtected() bool { return m.inner.IsOSProtected() }

// Memory is a Store in memory standing in for the OS one in tests.
type Memory struct {
	mu sync.Mutex
	m  map[string]string
}

func NewMemory() *Memory { return &Memory{m: map[string]string{}} }

func (s *Memory) Get(key string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, ok := s.m[key]
	if !ok {
		return "", ErrNotFound
	}
	return v, nil
}

func (s *Memory) Set(key, value string) error {
	if err := checkKey(key); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.m[key] = value
	return nil
}

func (s *Memory) Delete(key string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.m, key)
	return nil
}

// Keys are the keys held, for tests to see what is left.
func (s *Memory) Keys() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []string
	for k := range s.m {
		out = append(out, k)
	}
	return out
}

func (s *Memory) BackendName() string { return "memory" }
func (s *Memory) IsOSProtected() bool { return true }
