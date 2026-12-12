package wsreview

import (
	"context"
	"path/filepath"
	"runtime"
	"strings"
	"sync"

	"github.com/kang-sw/devenv/internal/wsgit"
)

// Only active holders/waiters retain a lock: cold projects consume no registry
// space. The ledger is a type-5 Git-tracked file, still appended once per change.
var ledgerLocks = struct {
	sync.Mutex
	entries map[string]*ledgerLock
}{entries: make(map[string]*ledgerLock)}

type ledgerLock struct {
	sync.Mutex
	users int
}

// Private context hooks keep fixture scheduling local to one operation, with
// no global hook races. waiting runs after TryLock has proved contention.
type ledgerHooksKey struct{}
type ledgerHooks struct {
	waiting func()
	checked func()
}

func canonicalLedgerPath(root string) string {
	path, err := filepath.Abs(LedgerPath(root))
	if err != nil {
		path = filepath.Clean(LedgerPath(root))
	}
	// Resolve the nearest existing ancestor when the ledger/ai-docs is absent,
	// so creation cannot change the key for aliased checkout paths.
	ancestor := path
	var tail []string
	for {
		if resolved, err := filepath.EvalSymlinks(ancestor); err == nil {
			path = resolved
			for i := len(tail) - 1; i >= 0; i-- {
				path = filepath.Join(path, tail[i])
			}
			break
		}
		parent := filepath.Dir(ancestor)
		if parent == ancestor {
			break
		}
		tail = append(tail, filepath.Base(ancestor))
		ancestor = parent
	}
	path = filepath.Clean(path)
	if runtime.GOOS == "windows" {
		path = strings.ToLower(path)
	}
	return path
}

func lockLedger(ctx context.Context, root string) func() {
	key := canonicalLedgerPath(root)
	ledgerLocks.Lock()
	lock := ledgerLocks.entries[key]
	if lock == nil {
		lock = &ledgerLock{}
		ledgerLocks.entries[key] = lock
	}
	lock.users++
	ledgerLocks.Unlock()
	if !lock.TryLock() {
		if hooks, ok := ctx.Value(ledgerHooksKey{}).(ledgerHooks); ok && hooks.waiting != nil {
			hooks.waiting()
		}
		lock.Lock()
	}
	return func() {
		lock.Unlock()
		ledgerLocks.Lock()
		lock.users--
		if lock.users == 0 {
			delete(ledgerLocks.entries, key)
		}
		ledgerLocks.Unlock()
	}
}

// StampChecked validates and checks against the working-tree ledger while
// holding the same in-process lock as every other ledger writer. Branch guards
// belong to the caller and must run first. Exact duplicates perform no write.
func StampChecked(ctx context.Context, runner wsgit.Runner, root string, e Entry) (duplicate bool, err error) {
	if err := ValidateEntry(e); err != nil {
		return false, err
	}
	unlock := lockLedger(ctx, root)
	defer unlock()
	duplicate, err = CheckStampOrder(ctx, runner, root, e)
	if err != nil || duplicate {
		return duplicate, err
	}
	if hooks, ok := ctx.Value(ledgerHooksKey{}).(ledgerHooks); ok && hooks.checked != nil {
		hooks.checked()
	}
	return false, appendLocked(root, e)
}
