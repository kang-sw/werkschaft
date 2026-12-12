package wsstate

import (
	"errors"
	"path/filepath"
	"sync"
)

var cloneRoots struct {
	sync.Mutex
	ids      map[string]string
	inflight map[string]*cloneRootFlight
}

// CloneProjectDir returns <CacheRoot>/proj/<rootID> for root's clone, using
// the same common-root key as Manager.Resolve. A plain folder is its own clone.
// It creates no directory. Identity is memoized per GIT_* environment and clean
// absolute anchor for the process lifetime, without revalidating .git on hits.
func CloneProjectDir(opts Options, root string) (string, error) {
	if root == "" {
		return "", errors.New("empty clone root")
	}
	abs, err := filepath.Abs(root)
	if err != nil {
		return "", err
	}
	key := gitIdentityKey(opts.Env, filepath.Clean(abs))
	id, err := cloneRootID(key, func() (string, error) {
		_, commonRoot, _, err := gitIdentity(opts.Env, abs)
		return shortHash(commonRoot), err
	})
	if err != nil {
		return "", err
	}
	cacheRoot, err := CacheRoot(opts)
	if err != nil {
		return "", err
	}
	return layoutFor(cacheRoot, id, id).ProjectDir, nil
}

// Results are published by closing done. Failed resolutions are not cached.
type cloneRootFlight struct {
	done    chan struct{}
	waiters int
	id      string
	err     error
}

func cloneRootID(key string, resolve func() (string, error)) (string, error) {
	cloneRoots.Lock()
	if id, ok := cloneRoots.ids[key]; ok {
		cloneRoots.Unlock()
		return id, nil
	}
	if flight := cloneRoots.inflight[key]; flight != nil {
		flight.waiters++
		cloneRoots.Unlock()
		<-flight.done
		return flight.id, flight.err
	}
	flight := &cloneRootFlight{done: make(chan struct{}), err: errors.New("clone identity resolution panicked")}
	if cloneRoots.inflight == nil {
		cloneRoots.inflight = make(map[string]*cloneRootFlight)
	}
	cloneRoots.inflight[key] = flight
	cloneRoots.Unlock()
	defer func() {
		cloneRoots.Lock()
		defer cloneRoots.Unlock()
		if flight.err == nil {
			if cloneRoots.ids == nil {
				cloneRoots.ids = make(map[string]string)
			}
			cloneRoots.ids[key] = flight.id
		}
		delete(cloneRoots.inflight, key)
		close(flight.done)
	}()
	flight.id, flight.err = resolve()
	return flight.id, flight.err
}
