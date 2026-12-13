package holderhub

import (
	"context"
	"encoding/json"

	"github.com/kang-sw/devenv/internal/wsholder"
	core "github.com/kang-sw/devenv/internal/wsholdergo"
)

type connectionRole uint8

const (
	harnessRole connectionRole = iota
	execRole
	roleCount
)

// The zero role deliberately covers old, absent, and malformed session metadata.
// PTY holders never need a second connection.
func childRole(kind string, session json.RawMessage) connectionRole {
	var v struct {
		Kind string `json:"kind"`
	}
	if kind != "pty" && json.Unmarshal(session, &v) == nil && v.Kind == "exec" {
		return execRole
	}
	return harnessRole
}

// All client-slot reads, including this accessor, require Hub.mu.
func (e *entry) clientLocked() *core.Client { return e.generation.clients[e.role] }

func (g *generation) liveClientLocked() *core.Client {
	for _, c := range g.clients {
		if c != nil && c.Err() == nil {
			return c
		}
	}
	return nil
}

// roleClient requires the generation setup guard. Never dial while holding mu:
// the authenticated reader's event handler takes eventMu -> mu.
func (h *Hub) roleClient(ctx context.Context, g *generation, role connectionRole) (*core.Client, error) {
	h.mu.Lock()
	c := g.clients[role]
	endpointClient := g.clients[harnessRole]
	unavailable := h.closed || g.retiring || h.generations[g.record.ID] != g
	h.mu.Unlock()
	if unavailable {
		return nil, wsholder.ErrDetached
	}
	if c != nil && c.Err() == nil {
		return c, nil
	}
	if role == harnessRole || endpointClient == nil {
		return nil, wsholder.ErrDetached
	}
	dial := h.dialRole
	if dial == nil {
		dial = func(ctx context.Context, ep core.Endpoint) (*core.Client, error) { return core.Dial(ctx, ep) }
	}
	c, err := dial(ctx, endpointClient.Endpoint())
	if err != nil {
		return nil, err
	}
	h.adoptRole(g, c, role)
	h.mu.Lock()
	installed := g.clients[role] == c && h.generations[g.record.ID] == g
	h.mu.Unlock()
	if !installed {
		return nil, wsholder.ErrDetached
	}
	if c.Err() != nil {
		return nil, c.Err()
	}
	return c, nil
}
