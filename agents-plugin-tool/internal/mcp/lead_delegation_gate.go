package mcp

import (
	"fmt"
	"path/filepath"
	"strings"
	"sync"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wsstate"
)

const leadGateSessionCap = 1024
const leadGateAnchorCap = 128

// LeadDelegationGate owns disposable, bounded RAM shared by every daemon
// connection. Compaction counts are read only from the resident runner.
type LeadDelegationGate struct {
	mu       sync.Mutex
	reader   AgentCompactionReader
	sessions map[string]*leadGateSession
	anchors  map[string]leadGateAnchor
	clock    uint64
	// resolveAnchor is a test seam configured before the gate is shared.
	resolveAnchor func(string) (string, error)
}

type leadGateSession struct {
	epoch    int
	hasEpoch bool
	fired    bool
	used     uint64
}

type leadGateAnchor struct {
	path string
	used uint64
}

// HotfixPostureReader is an optional extension of the gate's reader. It
// reports, from daemon RAM only, whether replyID is its worktree's Squad
// Leader while that worktree's checkout is on hotfix/<orig>. The relaxation is
// a derived overlay: it is never written to configuration, and a reader
// without this method (standalone servers, older hosts) never relaxes.
type HotfixPostureReader interface {
	HotfixRelaxed(replyID string) bool
}

func NewLeadDelegationGate(reader AgentCompactionReader) *LeadDelegationGate {
	return &LeadDelegationGate{reader: reader, sessions: map[string]*leadGateSession{}, anchors: map[string]leadGateAnchor{}}
}

var fallbackLeadDelegationGate = NewLeadDelegationGate(nil)

// refresh runs under mu, including the resident lookup. A changed epoch in
// either direction re-arms the session; restarting a resident counter is valid.
func (g *LeadDelegationGate) refresh(key string) (*leadGateSession, bool) {
	if g.reader == nil {
		return nil, false
	}
	epoch, ok := g.reader.CompactionCount(key)
	if !ok {
		return nil, false
	}
	st := g.sessions[key]
	if st == nil {
		if g.sessions == nil {
			g.sessions = map[string]*leadGateSession{}
		}
		if len(g.sessions) >= leadGateSessionCap {
			var oldest string
			used := ^uint64(0)
			for key, candidate := range g.sessions {
				if candidate.used < used {
					oldest, used = key, candidate.used
				}
			}
			delete(g.sessions, oldest)
		}
		st = &leadGateSession{}
		g.sessions[key] = st
	}
	g.clock++
	st.used = g.clock
	if !st.hasEpoch || st.epoch != epoch {
		st.epoch, st.hasEpoch, st.fired = epoch, true, false
	}
	return st, true
}

// hotfixRelaxed does not arm or consume a compaction window.
func (g *LeadDelegationGate) hotfixRelaxed(key string) bool {
	if g == nil {
		return false
	}
	reader, ok := g.reader.(HotfixPostureReader)
	return ok && reader.HotfixRelaxed(key)
}

func (g *LeadDelegationGate) armed(key string) (int, bool) {
	if g == nil {
		g = fallbackLeadDelegationGate
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	st, ok := g.refresh(key)
	if !ok {
		return 0, false
	}
	return st.epoch, !st.fired
}

// consume rechecks the epoch while holding the same lock used by armed.
// Stale classifications cannot consume a newer window, and only one call wins.
func (g *LeadDelegationGate) consume(key string, epoch int) bool {
	if g == nil {
		g = fallbackLeadDelegationGate
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	st, ok := g.refresh(key)
	if !ok || st.epoch != epoch || st.fired {
		return false
	}
	st.fired = true
	return true
}

// canonicalAnchor caches only successful resolutions. Missing directories may
// be created by a later artifact write, so an error must not poison the cache.
// Disk work is confined to the armed, lexically allowlisted branch.
func (g *LeadDelegationGate) canonicalAnchor(root string) (string, error) {
	g.mu.Lock()
	g.clock++
	if anchor, ok := g.anchors[root]; ok {
		anchor.used = g.clock
		g.anchors[root] = anchor
		g.mu.Unlock()
		return anchor.path, nil
	}
	resolve := g.resolveAnchor
	g.mu.Unlock()

	// A slow worktree must not block other sessions' RAM-only epoch checks.
	// Duplicate concurrent resolutions are harmless; the first publisher wins.
	if resolve == nil {
		resolve = filepath.EvalSymlinks
	}
	canonical, err := resolve(root)
	if err != nil {
		return "", err
	}

	g.mu.Lock()
	defer g.mu.Unlock()
	g.clock++
	if anchor, ok := g.anchors[root]; ok {
		anchor.used = g.clock
		g.anchors[root] = anchor
		return anchor.path, nil
	}
	if g.anchors == nil {
		g.anchors = map[string]leadGateAnchor{}
	}
	if len(g.anchors) >= leadGateAnchorCap {
		var oldest string
		used := ^uint64(0)
		for key, candidate := range g.anchors {
			if candidate.used < used {
				oldest, used = key, candidate.used
			}
		}
		delete(g.anchors, oldest)
	}
	g.anchors[root] = leadGateAnchor{path: canonical, used: g.clock}
	return canonical, nil
}

// Connection identity is immutable once resolved. Existing dispatch checks
// still enforce revocation and authority; this snapshot only decides nudges.
type leadGateIdentity struct {
	mu       sync.Mutex
	known    bool
	eligible bool
}

func (s *Server) leadGateEligible() bool {
	id := &s.leadGateIdentity
	id.mu.Lock()
	defer id.mu.Unlock()
	if !id.known {
		entry, ok := s.hostedSessionEntry()
		if !ok {
			return false
		}
		id.known, id.eligible = true, entry.isTopLevelLead() && entry.companionRole == ""
	}
	return id.eligible
}

type leadGateRoots struct {
	repo, attachments, cache string
}

type leadGateArtifacts struct {
	once  sync.Once
	roots leadGateRoots
}

func (s *Server) leadGateRoots(root string) leadGateRoots {
	a := &s.leadGateArtifacts
	a.once.Do(func() {
		if inbox, err := s.sessionInboxDir(s.hostedSessionKey()); err == nil {
			a.roots.attachments = wsinbox.AttachmentsDir(inbox)
		}
		a.roots.cache, _ = wsstate.CacheRoot(s.stateOptions())
	})
	roots := a.roots
	roots.repo = root
	return roots
}

func leadGateRelative(root, target string) (string, bool) {
	if root == "" {
		return "", false
	}
	rel, err := filepath.Rel(filepath.Clean(root), filepath.Clean(target))
	return rel, err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// allowlistAnchor selects the base to canonicalize, without filesystem calls.
// ai-docs itself is allowed; the repository root and general scans are not.
// Retained name check: CLAUDE.md is an external workflow instruction filename
// kept directly readable (TestLeadDelegationAllowlist).
func (r leadGateRoots) allowlistAnchor(target string) string {
	if rel, ok := leadGateRelative(r.repo, target); ok {
		parts := strings.Split(rel, string(filepath.Separator))
		if parts[0] == "ai-docs" || rel == "AGENTS.md" || rel == "CLAUDE.md" {
			return r.repo
		}
	}
	if _, ok := leadGateRelative(r.attachments, target); ok {
		return r.attachments
	}
	if rel, ok := leadGateRelative(r.cache, target); ok {
		parts := strings.Split(rel, string(filepath.Separator))
		if len(parts) >= 3 && parts[0] == "proj" && parts[1] != "" && parts[1] != "." {
			switch parts[2] {
			case "prompt-paths", "review-paths", "report-paths":
				return r.cache
			}
		}
	}
	return ""
}

func (g *LeadDelegationGate) allows(target string, roots leadGateRoots) bool {
	anchor := roots.allowlistAnchor(target)
	if anchor == "" {
		return false
	}
	canonical, err := g.canonicalAnchor(anchor)
	if err != nil {
		return false
	}
	resolved, err := fsEvalWithMissingLeaf(target)
	if err != nil {
		return false
	}
	// Canonicalize the selected base only: unrelated attachment directories
	// need not exist when reading a repository workflow file.
	var realRoots leadGateRoots
	switch anchor {
	case roots.repo:
		realRoots.repo = canonical
	case roots.attachments:
		realRoots.attachments = canonical
	case roots.cache:
		realRoots.cache = canonical
	}
	return realRoots.allowlistAnchor(resolved) != ""
}

const leadDelegationNudge = "%[1]s: lead delegation check. This is a top-level orchestration session: keep its context for coordination and delegate reading, searching, and editing project source to subagents (%[2]s/agent.spawn_playbook, /lead-delegate, /lead-run). Tell the user now that you are switching to delegation mode and will delegate most of the remaining work to subagents. Workflow artifacts (ai-docs/, AGENTS.md, CLAUDE.md, session attachments, generated artifact paths) stay directly accessible. If direct access to this path is genuinely required (the user asked for it, a playbook calls for it, or you are a delegated sub-context sharing this connection), retry the same call: it will succeed for the rest of this compaction window."

func (s *Server) leadDelegationRefusal(name string, args, meta map[string]any) string {
	if !isFSReadTool(name) && !isFSWriteTool(name) {
		return ""
	}
	raw, _ := args["path"].(string)
	if name == "fs.glob" && raw == "" {
		raw = "."
	}
	if strings.TrimSpace(raw) == "" || s.conversation == "" || !s.leadGateEligible() {
		return ""
	}
	gate := s.leadDelegationGate
	if gate == nil {
		gate = fallbackLeadDelegationGate
	}
	if gate.hotfixRelaxed(s.conversation) {
		return ""
	}
	// conversation is already a reply ID, not a session key.
	epoch, armed := gate.armed(s.conversation)
	if !armed {
		return ""
	}
	resolver := wsconfig.NewResolver(s.configOptions(), builtinConfigDefaults(), nil, nil)
	preference, err := resolver.Get("", wsconfig.ItemWorkflowPreferSubagent)
	if err == nil && strings.EqualFold(strings.TrimSpace(preference.Value), "off") {
		return ""
	}
	root, _, err := s.resolveToolRootEntry(args, meta)
	if err != nil {
		return ""
	}
	if gate.allows(fsResolvePath(root, raw), s.leadGateRoots(root)) {
		return ""
	}
	if gate.consume(s.conversation, epoch) {
		return fmt.Sprintf(leadDelegationNudge, name, s.runtimeNamespace())
	}
	return ""
}
