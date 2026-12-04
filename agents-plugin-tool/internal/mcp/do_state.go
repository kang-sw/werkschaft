package mcp

import (
	"context"
	"errors"
	"fmt"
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
// lookup: rejected calls and scripts without state access never touch the store.
type doStateBridge struct {
	server    *Server
	callerKey string
	caller    sessionEntry
	once      sync.Once
	store     *wsdostate.Store
	err       error
}

var _ wsdo.StateBridge = (*doStateBridge)(nil)

func (b *doStateBridge) Authority() wsdo.StateAuthority {
	return b.server.doStateAuthority(b.caller)
}

func (b *doStateBridge) resolve(scope string, write bool) (*wsdostate.Store, string, string, error) {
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
		return nil, "", "", errors.New("state authority does not permit this operation")
	}
	b.once.Do(func() {
		var projectDir string
		projectDir, b.err = wsstate.CloneProjectDir(b.server.stateOptions(), b.caller.root)
		if b.err == nil {
			b.store, b.err = b.server.doStateStores().GetOrOpen(projectDir)
		}
	})
	return b.store, dbScope, scopeID, b.err
}

func doStateError(err error) error {
	if errors.Is(err, wsdostate.ErrCASConflict) {
		return fmt.Errorf("%w: %v", wsdo.ErrStateCASConflict, err)
	}
	return err
}

func (b *doStateBridge) Get(ctx context.Context, scope, key string) (string, int64, bool, error) {
	store, scope, id, err := b.resolve(scope, false)
	if err != nil {
		return "", 0, false, err
	}
	return store.Get(ctx, scope, id, key)
}

func (b *doStateBridge) Set(ctx context.Context, scope, key, valueJSON string, expectedRev *int64) (int64, error) {
	store, scope, id, err := b.resolve(scope, true)
	if err != nil {
		return 0, err
	}
	rev, err := store.Set(ctx, scope, id, key, valueJSON, expectedRev)
	return rev, doStateError(err)
}

func (b *doStateBridge) Delete(ctx context.Context, scope, key string, expectedRev *int64) (bool, error) {
	store, scope, id, err := b.resolve(scope, true)
	if err != nil {
		return false, err
	}
	deleted, err := store.Delete(ctx, scope, id, key, expectedRev)
	return deleted, doStateError(err)
}

func (b *doStateBridge) Keys(ctx context.Context, scope, prefix string) ([]string, error) {
	store, scope, id, err := b.resolve(scope, false)
	if err != nil {
		return nil, err
	}
	return store.Keys(ctx, scope, id, prefix)
}

func (b *doStateBridge) Clear(ctx context.Context, scope string) (int64, error) {
	store, scope, id, err := b.resolve(scope, true)
	if err != nil {
		return 0, err
	}
	return store.Clear(ctx, scope, id)
}
