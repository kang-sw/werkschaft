package mcp

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsgit"
	"github.com/kang-sw/devenv/internal/wsmailbox"
)

// AgentKeyStore mints and keeps the ws session keys of the dashboard
// daemon's agent conversations (internal/wsagent). Ordinary worker keys
// have delegate scope. Inline playbook children may carry a role and parent.
// Both remain subject to process authority and the worker's tool allowlist.
type AgentKeyStore struct {
	store                  *sessionStore
	compactionSnapshotRoot atomic.Value
}

// NewAgentKeyStore returns a store over this machine's key directory. The
// daemon supplies its held board store for hosted session-state rendering.
func NewAgentKeyStore(boards ...*WhiteboardStores) *AgentKeyStore {
	store := newSessionStore()
	if len(boards) > 0 {
		store.boards = boards[0]
	}
	return &AgentKeyStore{store: store}
}

// Root is the identity root config.get uses for this key's repo layer.
// In particular it preserves a child's recorded cwd binding across resumes.
func (a *AgentKeyStore) Root(key string) (string, bool) {
	entry, ok := a.store.lookup(key)
	return entry.root, ok
}

// GetOverride exposes the same layered session migration reads as config.get.
// The runner uses it only at process start, never per usage observation.
func (a *AgentKeyStore) GetOverride(key, item string) (string, bool) {
	return (sessionConfigAdapter{s: a.store}).GetOverride(key, item)
}

// Mint creates a new agent key rooted at root.
func (a *AgentKeyStore) Mint(root string) (string, error) {
	return a.store.mint(root, roleDelegate, "")
}

// MintChild creates a new agent key rooted at root that inherits
// session-scope overrides (review_phase, the sage knobs) from parentKey, the
// ws key of the lead or worker that spawned it. The key stays parentless for
// authority purposes: Ensure and scope checks are unchanged.
func (a *AgentKeyStore) MintChild(root, parentKey string) (string, error) {
	return a.store.mintWithPolicyParent(root, roleDelegate, "", parentKey)
}

// MintPlaybookChild grants the playbook role only to children of lead-scoped keys.
func (a *AgentKeyStore) MintPlaybookChild(root, parentKey, role string) (string, wsagent.PlaybookCredential, error) {
	parent, ok := a.store.lookup(parentKey)
	if !ok {
		return "", wsagent.PlaybookCredential{}, fmt.Errorf("unknown spawning session key")
	}
	credential := wsagent.PlaybookCredential{Scope: string(roleDelegate), SpawnerKey: parentKey}
	var credentialParent string
	if parent.scope == roleLead {
		if scope, ok := childRoleForPlaybookRole(role); ok {
			credential.Scope = string(scope)
			credential.Parented = true
			credentialParent = parentKey
		}
	}
	key, err := a.store.mintWithPolicyParent(root, toolRole(credential.Scope), credentialParent, parentKey)
	return key, credential, err
}

// MintBoardSidecarChild publishes a worker key only after its private
// marker is in place. The subsequent Admit still has to bind the lead.
func (a *AgentKeyStore) MintBoardSidecarChild(root, parentKey string) (string, wsagent.PlaybookCredential, error) {
	parent, ok := a.store.lookup(parentKey)
	if !ok || !parent.isTopLevelLead() || parent.companionRole != "" {
		return "", wsagent.PlaybookCredential{}, fmt.Errorf("whiteboard executor requires a top-level lead")
	}
	key, err := a.store.mintSession(root, roleLead, parentKey, parentKey, "", parentKey)
	if err != nil {
		return "", wsagent.PlaybookCredential{}, fmt.Errorf("could not mint private whiteboard executor")
	}
	return key, wsagent.PlaybookCredential{Scope: string(roleLead), SpawnerKey: parentKey, Parented: true}, nil
}

// EnsurePlaybookChild restores the launch-time scope and lineage of a pruned
// key. The conversation's record owns that identity even if the caller's key
// was pruned as well.
func (a *AgentKeyStore) EnsurePlaybookChild(root, key string, credential wsagent.PlaybookCredential) error {
	scope := toolRole(credential.Scope)
	if !sessionKeyFilenamePattern.MatchString(credential.SpawnerKey) || credential.SpawnerKey == key ||
		(scope != roleDelegate && !(credential.Parented && (scope == roleLead || scope == roleLeaf))) {
		return fmt.Errorf("invalid inline playbook credential")
	}
	return a.ensure(root, key, scope, "", &credential)
}

// MintLead creates a parent-less lead key at root's canonical setup root (its
// git root, or a plain folder's canonical path; canonicalSetupRoot), the
// record a top-lead ferrule mint writes, so the session's later ferrule
// re-login at the same root accepts it. The daemon mints a hosted lead
// session's key with it and passes it as WS_HOSTED_SESSION_KEY; the key is
// never written into the dashboard registry, which records only its
// reply-id.
func (a *AgentKeyStore) MintLead(root string) (string, error) {
	canonical, err := canonicalSetupRoot(wsgit.ExecRunner{}, root)
	if err != nil {
		return "", err
	}
	return a.store.mint(canonical, roleLead, "")
}

// Ensure keeps key usable for root: an existing record (in sessions.db, or
// imported on demand from legacy layouts while migration is incomplete) rooted
// at root is touched, a missing one is inserted into sessions.db, and a record
// rooted elsewhere or of another scope is an error.
func (a *AgentKeyStore) Ensure(root, key string) error {
	return a.ensure(root, key, roleDelegate, "", nil)
}

// LeadRoot is root's canonical setup root, the root MintLead records: its git
// root, or a plain folder's canonical path when Git explicitly reports no
// repository. Any other Git failure stays an error.
func (a *AgentKeyStore) LeadRoot(root string) (string, error) {
	return canonicalSetupRoot(wsgit.ExecRunner{}, root)
}

// EnsureLead is Ensure for a hosted lead session's key: canonical is the
// root MintLead recorded (LeadRoot).
func (a *AgentKeyStore) EnsureLead(canonical, key string) error {
	return a.ensure(canonical, key, roleLead, "", nil)
}

// MintCompanionLead creates a parent-less lead key carrying a companion
// capability marker ("companion-body" or "companion-work"). Unlike MintLead,
// root may be any directory (the daemon state directory or a workspace root);
// when root is inside a git worktree it normalizes to its canonical git root.
func (a *AgentKeyStore) MintCompanionLead(root, role string) (string, error) {
	if role != CompanionRoleBody && role != CompanionRoleWork && role != CompanionRoleRigStudio && role != wsagent.CompanionRoleMiniAssistant {
		return "", fmt.Errorf("invalid companion role %q", role)
	}
	canonical := root
	if role != CompanionRoleRigStudio {
		if gitRoot, err := canonicalSetupRoot(wsgit.ExecRunner{}, root); err == nil && gitRoot != "" {
			canonical = gitRoot
		}
	}
	return a.store.mintWithCompanionRole(canonical, roleLead, "", "", role)
}

// EnsureCompanionLead keeps a companion session key usable with its marker.
func (a *AgentKeyStore) EnsureCompanionLead(canonical, key, role string) error {
	if role != CompanionRoleBody && role != CompanionRoleWork && role != CompanionRoleRigStudio && role != wsagent.CompanionRoleMiniAssistant {
		return fmt.Errorf("invalid companion role %q", role)
	}
	if role != CompanionRoleRigStudio {
		if root, err := canonicalSetupRoot(wsgit.ExecRunner{}, canonical); err == nil && root != "" {
			canonical = root
		}
	}
	return a.ensure(canonical, key, roleLead, role, nil)
}

// LeadSession finds the parent-less lead key rooted at root whose reply-id
// is replyID, with the harness conversation its last login recorded
// (recordHarnessSession). It queries sessions.db's indexed reply_id column
// (with legacy read-through on miss while import is incomplete).
func (a *AgentKeyStore) LeadSession(root, replyID string) (wsagent.LeadSession, bool) {
	if a == nil || a.store == nil || strings.TrimSpace(replyID) == "" {
		return wsagent.LeadSession{}, false
	}
	d, err := a.store.dirs()
	if err != nil {
		return wsagent.LeadSession{}, false
	}
	keys, err := a.store.keysForReply(d, replyID)
	if err != nil {
		return wsagent.LeadSession{}, false
	}
	for _, key := range keys {
		if wsmailbox.ReplyID(key) != replyID {
			continue
		}
		record, ok := a.store.readRecord(d, key, partKey)
		if !ok || record.Root != root || record.Scope != string(roleLead) || record.Parent != "" || record.CompanionRole != "" {
			continue
		}
		return wsagent.LeadSession{Key: key, Root: record.Root, Harness: record.Harness, Session: record.HarnessSession, Cwd: record.HarnessCwd}, true
	}
	return wsagent.LeadSession{}, false
}

// CopyAgenda copies the agenda part from sourceKey to targetKey through
// sessions.db, preserving targetKey's identity and other parts and updating
// any primed compaction summary snapshot before releasing targetKey's lock.
func (a *AgentKeyStore) CopyAgenda(sourceKey, targetKey string) error {
	if a == nil || a.store == nil {
		return errors.New("agent key store is nil")
	}
	if !sessionKeyFilenamePattern.MatchString(sourceKey) {
		return fmt.Errorf("session key not found: %s", sourceKey)
	}
	if !sessionKeyFilenamePattern.MatchString(targetKey) {
		return fmt.Errorf("session key not found: %s", targetKey)
	}
	d, err := a.store.dirs()
	if err != nil {
		return err
	}
	src, err := a.readAgendaForCopy(d, sourceKey)
	if err != nil {
		return err
	}
	if sourceKey == targetKey {
		return nil
	}
	var cloned map[string]json.RawMessage
	if len(src.Agenda) > 0 {
		cloned = make(map[string]json.RawMessage, len(src.Agenda))
		for name, value := range src.Agenda {
			cloned[name] = append(json.RawMessage(nil), value...)
		}
	}
	return a.store.mutateRecord(targetKey, partAgenda, func(r *sessionRecord) error {
		r.Agenda = cloned
		return nil
	})
}

func (a *AgentKeyStore) readAgendaForCopy(d sessionDirs, sourceKey string) (sessionRecord, error) {
	unlock := a.store.lockSessionKey(d, sourceKey)
	defer unlock()
	return a.store.loadRecordWithBoard(d, sourceKey, partAgenda, nil, nil)
}

func (a *AgentKeyStore) ensure(root, key string, scope toolRole, companionRole string, credential *wsagent.PlaybookCredential) error {
	if a == nil || a.store == nil {
		return errors.New("agent key store is nil")
	}
	if !sessionKeyFilenamePattern.MatchString(key) {
		return fmt.Errorf("malformed session key")
	}
	d, err := a.store.dirs()
	if err != nil {
		return err
	}
	var parent, policyParent string
	if credential != nil {
		policyParent = credential.SpawnerKey
		if credential.Parented {
			parent = policyParent
		}
	}
	// Use exact equality because sessionUnreadableError.Is matches
	// errSessionNotFound; unreadable or storage errors must never trigger claim.
	record, err := a.store.loadRecordWithBoard(d, key, partKey, nil, nil)
	if err == nil {
		return a.verifyAndTouchEnsured(d, key, record, root, scope, parent, policyParent, companionRole)
	}
	if err != errSessionNotFound {
		return err
	}
	payload, err := json.Marshal(sessionKeyRecord{
		SchemaVersion: sessionRecordSchemaVersion,
		Root:          root,
		Scope:         string(scope),
		Parent:        parent,
		CompanionRole: companionRole,
	})
	if err != nil {
		return err
	}
	claimed, err := a.store.claimKeyWithPolicyParent(d, key, payload, policyParent)
	if err != nil {
		return err
	}
	if !claimed {
		// A concurrent ensure may have claimed the same key after our miss.
		record, rerr := a.store.loadRecordWithBoard(d, key, partKey, nil, nil)
		if rerr == nil {
			return a.verifyAndTouchEnsured(d, key, record, root, scope, parent, policyParent, companionRole)
		}
		if rerr != errSessionNotFound {
			return fmt.Errorf("session key record exists but is unreadable: %w", rerr)
		}
		return fmt.Errorf("session key record exists but is unreadable")
	}
	a.store.rememberCompanionRole(key, companionRole)
	return nil
}

func (a *AgentKeyStore) verifyAndTouchEnsured(
	d sessionDirs,
	key string,
	record sessionRecord,
	root string,
	scope toolRole,
	parent, policyParent, companionRole string,
) error {
	matches := record.Scope == string(scope) && record.Parent == parent
	if matches && policyParent != "" {
		policy, ok := a.store.policyParentOf(d, key)
		matches = ok && policy == policyParent
	}
	if record.Root != root || !matches || record.CompanionRole != companionRole {
		return fmt.Errorf("session key record is not this conversation's (root %s, scope %s)", record.Root, record.Scope)
	}
	a.store.touch(d, key)
	a.store.rememberCompanionRole(key, companionRole)
	return nil
}
