package wsstate

import (
	"errors"
	"path/filepath"
	"sync"
)

var cloneRoots struct {
	sync.Mutex
	ids map[string]string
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
	cloneRoots.Lock()
	id, ok := cloneRoots.ids[key]
	if !ok {
		_, commonRoot, _, resolveErr := gitIdentity(opts.Env, abs)
		if resolveErr != nil {
			cloneRoots.Unlock()
			return "", resolveErr
		}
		id = shortHash(commonRoot)
		if cloneRoots.ids == nil {
			cloneRoots.ids = make(map[string]string)
		}
		cloneRoots.ids[key] = id
	}
	cloneRoots.Unlock()
	cacheRoot, err := CacheRoot(opts)
	if err != nil {
		return "", err
	}
	return layoutFor(cacheRoot, id, id).ProjectDir, nil
}
