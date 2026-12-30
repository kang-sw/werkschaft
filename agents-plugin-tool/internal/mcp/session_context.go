package mcp

import (
	"errors"
	"fmt"
	"strings"
)

// sessionContext is an in-process projection, not a new stored or wire shape.
// Stored identities come only from the key store. A silent worker has only
// its connection-local identity and never participates in adoption.
type sessionContext struct {
	key           string
	scope         toolRole
	parent        string
	root          string
	companionRole string
	cwd           string // recorded launch cwd; empty is unknown (fail-open)
	hosted        bool
	found         bool
	transient     bool // cached activity inspection could not read the record
}

type sessionAccessMode string

const (
	sessionAccessIdentity     sessionAccessMode = "identity"
	sessionAccessIntake       sessionAccessMode = "intake"
	sessionAccessActive       sessionAccessMode = "active"
	sessionAccessMintIdentity sessionAccessMode = "mint-identity"
	sessionAccessLookup       sessionAccessMode = "lookup"
	sessionAccessBootstrap    sessionAccessMode = "bootstrap"
	sessionAccessRelogin      sessionAccessMode = "relogin"
	sessionAccessManual       sessionAccessMode = "manual"
	sessionAccessMint         sessionAccessMode = "mint"
)

type sessionAccess struct {
	confirmPrepare bool   // opt in to prepare evaluation for mint-identity only
	prepareProfile string // proven playbook name for a fresh render mint only
	mode           sessionAccessMode
	key            string
	root           string // already canonicalized by the caller, preserving its error order
	scope          toolRole
	parent         string
	cwd            string // launch cwd to record on mint modes; empty is unknown
}

// resolveSession is the shared adoption core. It deliberately owns no storage
// selector, delivery loop, or render side effects, so a card bootstrap can wrap
// it without acquiring a second authority source. Mint callers retain their
// existing timing (manual renders and validates before it mints).
func (s *Server) resolveSession(in sessionAccess) (sessionContext, error) {
	// Already-keyed consumers retain exact matching and lookup's activity touch.
	// Unlike adoption, they neither normalize the key nor inspect hosted entry
	// or harness metadata. In particular, a missing key never adopts the host.
	switch in.mode {
	case sessionAccessMintIdentity:
		// The caller supplies root and lineage. Unless it requests confirmation,
		// keep the insert store-only, without probing the host or reading a parent.
		key, err := s.sessions.mintSessionCwdWithPrepare(in.root, in.scope, in.parent, "", "", "", in.cwd, s, in.prepareProfile, in.confirmPrepare)
		if err != nil {
			return sessionContext{}, err
		}
		return contextForEntry(key, sessionEntry{root: in.root, scope: in.scope, parent: in.parent, cwd: storedHarnessCwd(in.cwd)}, true), nil
	case sessionAccessIdentity:
		entry, found := s.sessions.lookup(in.key)
		return contextForEntry(in.key, entry, found), nil
	case sessionAccessIntake:
		entry, found := s.sessions.intakeLookup(in.key)
		return contextForEntry(in.key, entry, found), nil
	case sessionAccessActive:
		entry, found, transient := s.sessions.intakeInspect(in.key)
		out := contextForEntry(in.key, entry, found)
		out.transient = transient
		return out, nil
	}
	// Preserve each adoption caller's normalization. Mint used the store
	// directly, which keeps the caller-selected parent byte-for-byte.
	switch in.mode {
	case sessionAccessBootstrap, sessionAccessRelogin:
		in.key, in.parent = strings.TrimSpace(in.key), strings.TrimSpace(in.parent)
	case sessionAccessManual, sessionAccessLookup:
		in.key = strings.TrimSpace(in.key)
	}
	hosted := s.hostedSessionKey() // validates registration.host_pid once
	switch in.mode {
	case sessionAccessBootstrap:
		if hosted != "" && in.parent == "" && in.scope == roleLead {
			if reason := s.leadKeyRefusal(hosted, in.root); reason != "" {
				return sessionContext{}, fmt.Errorf("session bootstrap: this session is hosted and its session key is fixed, but %s %q %s", envHostedSessionKey, hosted, reason)
			}
			in.key = hosted
		} else {
			if in.parent != "" {
				if _, ok := s.sessions.lookup(in.parent); !ok {
					return sessionContext{}, fmt.Errorf("session bootstrap: parent_session_key %q is not a known session key", in.parent)
				}
			}
			key, err := s.mintConfirmedSessionCwd(in.root, in.scope, in.parent, in.cwd, in.prepareProfile)
			if err != nil {
				return sessionContext{}, err
			}
			in.key = key
		}
	case sessionAccessRelogin:
		if hosted != "" && in.key != hosted {
			return sessionContext{}, hostedKeyRefusal("session bootstrap", hosted, in.key)
		}
		if in.parent != "" {
			return sessionContext{}, errors.New("session bootstrap: relogin_session_key cannot be combined with parent_session_key")
		}
		if in.scope != roleLead {
			return sessionContext{}, errors.New("session bootstrap: relogin_session_key requires lead capability")
		}
		if reason := s.leadKeyRefusal(in.key, in.root); reason != "" {
			return sessionContext{}, fmt.Errorf("session bootstrap: relogin_session_key %q %s", in.key, reason)
		}
		if err := s.hostedLoginGuard(in.key, in.root); err != nil {
			return sessionContext{}, err
		}
	case sessionAccessManual:
		// The connection's own key, or a descendant session's
		// (hostedSessionKeyRule, which callTool already applied).
		if hosted != "" && in.key != hosted {
			descendant, err := s.hostedDescendant(hosted, in.key)
			if err != nil {
				return sessionContext{}, fmt.Errorf("workflow_manual: %w", err)
			}
			if !descendant {
				return sessionContext{}, hostedDescendantRefusal("workflow_manual", hosted, in.key)
			}
		}
	case sessionAccessMint:
		key, err := s.mintConfirmedSessionCwd(in.root, in.scope, in.parent, in.cwd, in.prepareProfile)
		if err != nil {
			return sessionContext{}, err
		}
		in.key = key
	}
	out := sessionContext{key: in.key, hosted: hosted != "" && in.key == hosted}
	// Read identity and touch under the same mutex, so mutations cannot
	// slip between validation and the read that owns the activity touch.
	entry, found, transient := s.sessions.inspectAndTouch(in.key)
	out.found, out.transient = found, transient
	if found {
		out.root, out.scope, out.parent, out.companionRole, out.cwd = entry.root, entry.scope, entry.parent, entry.companionRole, entry.cwd
	}
	return out, nil
}

func contextForEntry(key string, entry sessionEntry, found bool) sessionContext {
	return sessionContext{key: key, root: entry.root, scope: entry.scope, parent: entry.parent, companionRole: entry.companionRole, cwd: entry.cwd, found: found}
}

// lookupSession adapts existing identity-only consumers to the shared resolver
// without widening their reads or changing their refusal and error ordering.
func (s *Server) lookupSession(key string) (sessionEntry, bool) {
	if s.routerExplore {
		if key != s.connectionSessionKey() {
			return sessionEntry{}, false
		}
		return s.routerExploreSession()
	}
	resolved, _ := s.resolveSession(sessionAccess{mode: sessionAccessIdentity, key: key})
	return resolved.entry(), resolved.found
}

func (c sessionContext) entry() sessionEntry {
	return sessionEntry{root: c.root, scope: c.scope, parent: c.parent, companionRole: c.companionRole, cwd: c.cwd}
}

// intakeSession preserves the adapter-only cache and its bounded revocation.
func (s *Server) intakeSession(key string) (sessionEntry, bool) {
	resolved, _ := s.resolveSession(sessionAccess{mode: sessionAccessIntake, key: key})
	return resolved.entry(), resolved.found
}

// activeSession is the timer's non-touching view of the same cache. A transient
// read is distinct from revocation so it cannot discard an in-flight turn.
func (s *Server) activeSession(key string) (sessionEntry, bool, bool) {
	resolved, _ := s.resolveSession(sessionAccess{mode: sessionAccessActive, key: key})
	return resolved.entry(), resolved.found, resolved.transient
}
