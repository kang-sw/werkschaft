package wsdostate

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"sync"
)

// DoStateStores lazily holds one store per canonical project directory.
type DoStateStores struct {
	mu      sync.Mutex
	opts    Options
	stores  map[string]*Store
	closed  bool
	opening map[string]*openCall
}

func NewDoStateStores(opts Options) *DoStateStores {
	return &DoStateStores{opts: opts, stores: make(map[string]*Store), opening: make(map[string]*openCall)}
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

type openCall struct {
	done chan struct{}
}

func (r *DoStateStores) GetOrOpen(projectDir string) (*Store, error) {
	return r.getOrOpen(context.Background(), context.Background(), projectDir, func(dir string) (*Store, error) {
		return Open(dir, r.opts)
	})
}

// getOrOpen coordinates only callers for the same directory. Disk I/O and
// SQLite retries must never hold the registry mutex. waitCtx bounds waiting on
// another caller's in-flight open; openCtx bounds starting a self-owned open.
func (r *DoStateStores) getOrOpen(waitCtx, openCtx context.Context, projectDir string, open func(string) (*Store, error)) (*Store, error) {
	dir, err := canonicalDir(projectDir)
	if err != nil {
		return nil, err
	}
	for {
		r.mu.Lock()
		if r.closed {
			r.mu.Unlock()
			return nil, ErrClosed
		}
		if s := r.stores[dir]; s != nil {
			s.mu.RLock()
			closed := s.closed
			s.mu.RUnlock()
			if !closed {
				r.mu.Unlock()
				return s, nil
			}
		}
		if call := r.opening[dir]; call != nil {
			r.mu.Unlock()
			if err := waitCtx.Err(); err != nil {
				return nil, err
			}
			select {
			case <-call.done:
				continue
			case <-waitCtx.Done():
				return nil, waitCtx.Err()
			case <-openCtx.Done():
				return nil, openCtx.Err()
			}
		}
		if err := openCtx.Err(); err != nil {
			r.mu.Unlock()
			return nil, err
		}
		call := &openCall{done: make(chan struct{})}
		r.opening[dir] = call
		r.mu.Unlock()

		s, err := open(dir)
		r.mu.Lock()
		delete(r.opening, dir)
		closed := r.closed
		if err == nil && !closed {
			r.stores[dir] = s
		}
		close(call.done)
		r.mu.Unlock()
		if closed && err == nil {
			s.Close()
			return nil, ErrClosed
		}
		return s, err
	}
}

// Opening reports whether an open for projectDir is currently in flight.
func (r *DoStateStores) Opening(projectDir string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return false
	}
	dir, err := canonicalDir(projectDir)
	if err != nil {
		return false
	}
	return r.opening[dir] != nil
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
	if r.closed {
		r.mu.Unlock()
		return nil
	}
	r.closed = true
	stores := r.stores
	r.stores = nil
	r.mu.Unlock()
	var errs []error
	for _, s := range stores {
		if err := s.Close(); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}
