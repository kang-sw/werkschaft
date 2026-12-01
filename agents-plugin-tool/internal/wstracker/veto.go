package wstracker

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/kang-sw/devenv/internal/wsledger"
)

// leadsNobody is (209): a removed member must lead nobody, so removing one
// who is still some live member's lead is refused until their followers are
// moved with roles.set_lead.
func (s *state) leadsNobody(target string) rejection {
	var followers []string
	for _, id := range s.morder {
		if m := s.members[id]; m.removed == nil && m.lead() == target {
			followers = append(followers, id)
		}
	}
	if len(followers) == 0 {
		return ""
	}
	return rejection(target + " still leads " + strings.Join(followers, ", ") +
		"; a removed member must lead nobody (move them with roles.set_lead first)")
}

// Veto returns the tracker's protocol veto hook for a store with this
// genesis roles.json: it flags a roles.remove_member of a member who still
// leads someone (209). Leads are the domain's: genesis leads plus the
// roles.set_lead events the domain applies in the removal's causal past.
//
// wsledger.VetoFunc receives no genesis, and genesis leads cannot be
// derived from the past events alone. Tracker constructors bind the veto
// when the ledger loads verified genesis.
func Veto(genesis json.RawMessage) wsledger.VetoFunc {
	return func(ev wsledger.Event, past []wsledger.Event) error {
		if ev.Type != wsledger.TypeRemoveMember {
			return nil
		}
		var p wsledger.MemberPayload
		if json.Unmarshal(ev.Payload, &p) != nil {
			return nil // the protocol flags a malformed payload itself
		}
		r := replayRoles(past, genesis, newCausal(past).Concurrent)
		if rej := r.S.leadsNobody(p.Member); rej != "" {
			return errors.New(string(rej))
		}
		return nil
	}
}

// Open opens a store with the tracker veto evaluated before the caller veto.
func Open(ctx context.Context, opts wsledger.Options) (*wsledger.Ledger, error) {
	opts.GenesisVeto = Veto
	return wsledger.Open(ctx, opts)
}

// Create makes a new local store with the tracker veto installed.
func Create(ctx context.Context, opts wsledger.Options) (*wsledger.Ledger, error) {
	opts.GenesisVeto = Veto
	return wsledger.Create(ctx, opts)
}

// Join joins a local store with the tracker veto installed.
func Join(ctx context.Context, opts wsledger.Options) (*wsledger.Ledger, error) {
	opts.GenesisVeto = Veto
	return wsledger.Join(ctx, opts)
}

// Register creates or joins a remote store with the tracker veto installed.
func Register(ctx context.Context, opts wsledger.Options, url string) (*wsledger.Ledger, error) {
	opts.GenesisVeto = Veto
	return wsledger.Register(ctx, opts, url)
}
