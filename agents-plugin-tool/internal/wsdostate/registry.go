package wsdostate

import (
	"errors"
	"fmt"
	"path/filepath"
	"sync"
)

// DoStateStores lazily holds one store per canonical project directory.
type DoStateStores struct {
	mu     sync.Mutex
	opts   Options
	stores map[string]*Store
	closed bool
}

func NewDoStateStores(opts Options) *DoStateStores {
	return &DoStateStores{opts: opts, stores: make(map[string]*Store)}
}

func canonicalDir(projectDir string) (string, error) {
	if projectDir == "" {
		return "", fmt.Errorf("wsdostate: empty project directory")
	}
	dir, err := filepath.Abs(projectDir)
	if err != nil {
		return "", err
	}
	return filepath.Clean(dir), nil
}

func (r *DoStateStores) GetOrOpen(projectDir string) (*Store, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return nil, ErrClosed
	}
	dir, err := canonicalDir(projectDir)
	if err != nil {
		return nil, err
	}
	if s := r.stores[dir]; s != nil {
		s.mu.RLock()
		closed := s.closed
		s.mu.RUnlock()
		if !closed {
			return s, nil
		}
	}
	s, err := Open(dir, r.opts)
	if err != nil {
		return nil, err
	}
	r.stores[dir] = s
	return s, nil
}

// Existing only inspects the registry; it never probes the filesystem.
func (r *DoStateStores) Existing(projectDir string) *Store {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return nil
	}
	dir, err := canonicalDir(projectDir)
	if err != nil {
		return nil
	}
	s := r.stores[dir]
	if s == nil {
		return nil
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.closed {
		return nil
	}
	return s
}

func (r *DoStateStores) Close() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return nil
	}
	r.closed = true
	var errs []error
	for _, s := range r.stores {
		if err := s.Close(); err != nil {
			errs = append(errs, err)
		}
	}
	r.stores = nil
	return errors.Join(errs...)
}
