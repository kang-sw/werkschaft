package mcp

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/kang-sw/devenv/internal/wsdo"
	"github.com/kang-sw/devenv/internal/wsdostate"
	"github.com/kang-sw/devenv/internal/wsstate"
)

func (s *Server) existingDoStateStores() *wsdostate.DoStateStores {
	s.doStatesMu.Lock()
	defer s.doStatesMu.Unlock()
	return s.doStates
}

func (s *Server) doStateStores() *wsdostate.DoStateStores {
	s.doStatesMu.Lock()
	defer s.doStatesMu.Unlock()
	if s.doStates == nil {
		s.doStates = wsdostate.NewDoStateStores(wsdostate.Options{})
		s.doStatesOwned = true
	}
	return s.doStates
}

func (s *Server) doStateAuthority(caller sessionEntry) wsdo.StateAuthority {
	if caller.companionRole == CompanionRoleMiniAssistant {
		return wsdo.StateAuthority{}
	}
	if caller.companionRole != "" {
		return wsdo.StateAuthority{LocalRead: true, LocalWrite: caller.companionRole == CompanionRoleWork, GlobalRead: true}
	}
	switch caller.scope {
	case roleLeaf:
		return wsdo.StateAuthority{LocalRead: true, LocalWrite: true, GlobalRead: true}
	case roleLead, roleDelegate:
		return wsdo.StateAuthority{LocalRead: true, LocalWrite: true, GlobalRead: true, GlobalWrite: !s.readOnlyAuthority()}
	default:
		return wsdo.StateAuthority{}
	}
}

// Resolution is delayed until an authorized operation, including clone identity
// lookup: rejected calls, scripts without state access, and reads against an
// uninitialized project never create do-state.db or allocate a fallback store.
type doStateBridge struct {
	server     *Server
	callerKey  string
	caller     sessionEntry
	mu         sync.Mutex
	dirDone    bool
	projectDir string
	dirErr     error
	store      *wsdostate.Store
}

var _ wsdo.StateBridge = (*doStateBridge)(nil)

func (b *doStateBridge) Authority() wsdo.StateAuthority {
	return b.server.doStateAuthority(b.caller)
}

func (b *doStateBridge) resolve(scope string, write bool) (*wsdostate.Store, string, string, bool, error) {
	auth := b.Authority()
	var dbScope, scopeID string
	var allowed bool
	switch scope {
	case wsdo.StateScopeLocal:
		dbScope, scopeID = wsdostate.ScopeLocal, b.callerKey
		allowed = auth.LocalRead
		if write {
			allowed = auth.LocalWrite
		}
	case wsdo.StateScopeGlobal:
		dbScope, scopeID = wsdostate.ScopeGlobal, wsdostate.ScopeGlobal
		allowed = auth.GlobalRead
		if write {
			allowed = auth.GlobalWrite
		}
	}
	if !allowed || strings.TrimSpace(b.callerKey) == "" || strings.TrimSpace(b.caller.root) == "" {
		return nil, "", "", false, errors.New("state authority does not permit this operation")
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.dirDone {
		b.projectDir, b.dirErr = wsstate.CloneProjectDir(b.server.stateOptions(), b.caller.root)
		b.dirDone = true
	}
	if b.dirErr != nil {
		return nil, "", "", false, b.dirErr
	}
	if b.store != nil {
		return b.store, dbScope, scopeID, false, nil
	}
	if !write {
		if registry := b.server.existingDoStateStores(); registry != nil {
			if existing := registry.Existing(b.projectDir); existing != nil {
				b.store = existing
				return existing, dbScope, scopeID, false, nil
			}
		}
		if _, err := os.Stat(filepath.Join(b.projectDir, wsdostate.DBName)); err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				return nil, dbScope, scopeID, false, nil
			}
			return nil, "", "", false, err
		}
		if !auth.LocalWrite && !auth.GlobalWrite {
			ro, err := wsdostate.OpenReadOnly(b.projectDir)
			if err != nil {
				if errors.Is(err, fs.ErrNotExist) {
					return nil, dbScope, scopeID, false, nil
				}
				return nil, "", "", false, err
			}
			return ro, dbScope, scopeID, true, nil
		}
	}
	store, err := b.server.doStateStores().GetOrOpen(b.projectDir)
	if err != nil {
		return nil, "", "", false, err
	}
	b.store = store
	return b.store, dbScope, scopeID, false, nil
}

func doStateError(err error) error {
	if errors.Is(err, wsdostate.ErrCASConflict) {
		return fmt.Errorf("%w: %v", wsdo.ErrStateCASConflict, err)
	}
	return err
}

func (b *doStateBridge) Get(ctx context.Context, scope, key string) (string, int64, bool, error) {
	store, scope, id, ephemeral, err := b.resolve(scope, false)
	if err != nil {
		return "", 0, false, err
	}
	if store == nil {
		if err := wsdostate.ValidateKey(key); err != nil {
			return "", 0, false, err
		}
		return "", 0, false, ctx.Err()
	}
	if ephemeral {
		defer store.Close()
	}
	return store.Get(ctx, scope, id, key)
}

func (b *doStateBridge) Set(ctx context.Context, scope, key, valueJSON string, expectedRev *int64) (int64, error) {
	store, scope, id, _, err := b.resolve(scope, true)
	if err != nil {
		return 0, err
	}
	rev, err := store.Set(ctx, scope, id, key, valueJSON, expectedRev)
	return rev, doStateError(err)
}

func (b *doStateBridge) Delete(ctx context.Context, scope, key string, expectedRev *int64) (bool, error) {
	store, scope, id, _, err := b.resolve(scope, true)
	if err != nil {
		return false, err
	}
	deleted, err := store.Delete(ctx, scope, id, key, expectedRev)
	return deleted, doStateError(err)
}

func (b *doStateBridge) Keys(ctx context.Context, scope, prefix string) ([]string, error) {
	store, scope, id, ephemeral, err := b.resolve(scope, false)
	if err != nil {
		return nil, err
	}
	if store == nil {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		return []string{}, nil
	}
	if ephemeral {
		defer store.Close()
	}
	return store.Keys(ctx, scope, id, prefix)
}

func (b *doStateBridge) Clear(ctx context.Context, scope string) (int64, error) {
	store, scope, id, _, err := b.resolve(scope, true)
	if err != nil {
		return 0, err
	}
	return store.Clear(ctx, scope, id)
}
