package wsstate

import (
	"errors"
	"path/filepath"
	"sync"
)

var worktreeHashes struct {
	sync.Mutex
	ids map[string]string
}

// WorktreeHash returns the eight-character worktree identity used by
// Manager.Resolve. Memoization uses the GIT_* environment and clean absolute
// anchor, performs no filesystem work on hits, and serializes cold resolutions.
func WorktreeHash(opts Options, root string) (string, error) {
	if root == "" {
		return "", errors.New("empty clone root")
	}
	abs, err := filepath.Abs(root)
	if err != nil {
		return "", err
	}
	key := gitIdentityKey(opts.Env, filepath.Clean(abs))
	worktreeHashes.Lock()
	id, ok := worktreeHashes.ids[key]
	if !ok {
		worktreeRoot, _, _, resolveErr := gitIdentity(opts.Env, abs)
		if resolveErr != nil {
			worktreeHashes.Unlock()
			return "", resolveErr
		}
		id = shortHash(worktreeRoot)
		if worktreeHashes.ids == nil {
			worktreeHashes.ids = make(map[string]string)
		}
		worktreeHashes.ids[key] = id
	}
	worktreeHashes.Unlock()
	return id, nil
}
