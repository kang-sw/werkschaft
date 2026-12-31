// agent_spawn.go holds agent spawn, child control, and listing.
package wsagent

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"syscall"
	"time"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsgit"
	"github.com/kang-sw/devenv/internal/wsstate"
)

// AgentSpawn starts a child of caller (agent.spawn).
func (r *Runner) AgentSpawn(caller AgentCaller, req AgentSpawnRequest) (AgentSpawnResult, error) {
	return r.agentSpawn(caller, req, nil, nil)
}

func (r *Runner) agentSpawn(caller AgentCaller, req AgentSpawnRequest, playbook *agentPlaybookLaunch, member *collectionMember) (res AgentSpawnResult, retErr error) {
	if member != nil {
		defer func() {
			if retErr != nil {
				member.discard()
			}
		}()
	}
	tool := "agent.spawn"
	if playbook != nil {
		tool = AgentSpawnPlaybookTool
	}
	webResearch := playbook != nil && isWebResearchPlaybook(playbook.ref)
	if r.IsRouterExplore(caller.Parent.ReplyID) {
		return AgentSpawnResult{}, errClosed
	}
	if strings.TrimSpace(req.Prompt) == "" {
		return AgentSpawnResult{}, badRequest("%s: prompt is required", tool)
	}
	level := PermissionLevel(strings.TrimSpace(req.Authority))
	if level == "" {
		return AgentSpawnResult{}, badRequest("%s: authority is required: read-only, workdir-write, or full", tool)
	}
	if level.rank() == 0 {
		return AgentSpawnResult{}, badRequest("%s: authority must be read-only, workdir-write, or full; got %q", tool, req.Authority)
	}
	if req.SystemPrompt != "" && req.SystemPromptPath != "" {
		return AgentSpawnResult{}, badRequest("%s: give system_prompt or system_prompt_path, not both", tool)
	}
	if !webResearch && strings.TrimSpace(req.Cwd) != "" && strings.TrimSpace(req.Worktree) != "" {
		return AgentSpawnResult{}, badRequest("%s: give cwd or worktree, not both", tool)
	}
	depth := 0
	if h := caller.holder; h != nil {
		d, ok := r.depth(*h)
		if !ok {
			return AgentSpawnResult{}, &requestError{status: http.StatusForbidden, msg: fmt.Sprintf("%s: this conversation's spawn chain cannot be traced to its lead, so its depth is unknown and it spawns no subagent", tool)}
		}
		depth = d
	}
	if depth+1 > MaxSpawnDepth {
		return AgentSpawnResult{}, depthRefusal(tool, depth)
	}
	if err := r.checkExploreDelegation(caller, tool, level, playbook, member); err != nil {
		return AgentSpawnResult{}, err
	}
	var harness, bare string
	var webResearchAccountSlotID string
	var tierBundle bundleOrigin
	var mapping wsconfig.AgentTier
	lastTier := ""
	resolve := func(tier string) (string, error) {
		lastTier = tier
		var err error
		if playbook != nil && (webResearch || strings.HasPrefix(strings.ToLower(tier), WebResearchTierRole+":")) {
			target, resolveErr := r.ResolveWebResearchTarget(caller, tier, playbook.ref)
			if webResearch {
				webResearchAccountSlotID = target.accountSlotID
			}
			harness, bare, mapping, tierBundle, err = target.Harness, target.Size, target.Binding, bundleOrigin{target.TierBundle, target.TierBundleTier}, resolveErr
		} else {
			harness, bare, mapping, tierBundle, err = r.resolveTierWithBundle(caller, tier)
		}
		if err != nil {
			return "", err
		}
		if err := disabledHarnessError(caller.Config, harness); err != nil {
			return "", fmt.Errorf("tier %q: %w", tier, err)
		}
		if err := checkSpawnTier(caller, tool, bare); err != nil {
			return "", err
		}
		if err := checkExploreDelegateSize(caller, tool, bare); err != nil {
			return "", err
		}
		return harness, nil
	}
	if playbook == nil {
		if r.rejectBareSpawnTier(caller) {
			if norm := wsconfig.NormalizedTier(req.Tier); norm != "" {
				return AgentSpawnResult{}, badRequest("agent.spawn: bare tier %q is rejected by agent.reject_bare_spawn_tier; use explore:*, triage:*, implement:*, orchestrate:*, review:*, critique:*, design:*, ops:*, or a playbook role / bundle from agent.tiers; explicit harness prefixes: codex.*, claude.*, agy.*, werk.*, @lead.*; for the root lead's harness use @lead.%s", strings.TrimSpace(req.Tier), norm)
			}
		}
		if _, err := resolve(req.Tier); err != nil {
			return AgentSpawnResult{}, err
		}
	}
	var inline *AgentPlaybook
	if playbook != nil {
		rendered, err := playbook.render(caller, playbook.ref, resolve)
		if err != nil {
			var refusal *requestError
			if errors.As(err, &refusal) {
				return AgentSpawnResult{}, err
			}
			return AgentSpawnResult{}, badRequest("%s: %v", tool, err)
		}
		if harness == "" || rendered.Bind == nil {
			return AgentSpawnResult{}, badRequest("%s: playbook renderer did not prepare a launch", tool)
		}
		if rendered.WebResearchOnly && !webResearch {
			webResearch = true
			if _, err := resolve(lastTier); err != nil {
				return AgentSpawnResult{}, err
			}
			// Metadata aliases may change harness once the web-only identity is known.
			// Render again through the guarded resolver so the chosen overlay agrees.
			rendered, err = playbook.render(caller, playbook.ref, resolve)
			if err != nil {
				return AgentSpawnResult{}, badRequest("%s: %v", tool, err)
			}
		}
		if rendered.Bind == nil {
			return AgentSpawnResult{}, badRequest("%s: playbook renderer did not prepare a launch", tool)
		}
		rendered.WebResearchOnly = webResearch
		inline = &rendered
	}

	if webResearch {
		// Validate the requested authority above, then clamp before any ceiling check.
		level = PermissionReadOnly
		req.Cwd, req.Worktree = "", ""
	}
	ceiling, err := r.agentCeiling(caller.Parent, true)
	if err != nil {
		return AgentSpawnResult{}, &requestError{status: http.StatusForbidden, msg: fmt.Sprintf("%s: permission admission: %v", tool, err)}
	}
	if level.rank() > ceiling.rank() {
		return AgentSpawnResult{}, &requestError{status: http.StatusForbidden, msg: fmt.Sprintf("%s: authority %s is above this session's own level %s, which caps its children; pick %s or lower", tool, level, ceiling, ceiling)}
	}
	system := req.SystemPrompt

	if path := strings.TrimSpace(req.SystemPromptPath); path != "" {
		if !filepath.IsAbs(path) {
			path = filepath.Join(caller.base(), path)
		}
		raw, err := readBounded(path, maxSystemPrompt)
		if err != nil {
			return AgentSpawnResult{}, badRequest("%s: system_prompt_path: %v", tool, err)
		}
		system = string(raw)
	}
	// Display identity never participates in credential or permission admission.
	// Inline playbooks use the prepared ref, even if their body claims another role.
	var playbookStem, playbookRole string
	if inline != nil {
		playbookStem, playbookRole = playbook.ref.Stem, inline.Role
	} else {
		playbookStem, playbookRole, _ = ParsePlaybookMeta(system)
	}
	root, cwd := caller.Root, strings.TrimSpace(req.Cwd)
	if wt := strings.TrimSpace(req.Worktree); wt != "" {
		if !filepath.IsAbs(wt) {
			wt = filepath.Join(caller.base(), wt)
		}
		wt = filepath.Clean(wt)
		if _, err := os.Lstat(filepath.Join(wt, ".git")); err != nil {
			return AgentSpawnResult{}, badRequest("%s: worktree %s is not a git worktree root (no .git entry)", tool, wt)
		}
		// An early check for the refusal that names re-acquiring; the create
		// below holds the reservation itself until the child is registered.
		unlockWorktree, err := wsgit.ReserveWorktreeSpawn(wt)
		if err != nil {
			if errors.Is(err, wsgit.ErrWorktreeReleasing) {
				return AgentSpawnResult{}, conflict("%s: worktree %s is currently being released; wait for release to finish and re-acquire before spawning", tool, wt)
			}
			return AgentSpawnResult{}, badRequest("%s: reserve worktree %s: %v", tool, wt, err)
		}
		unlockWorktree()
		root, cwd = wt, wt
	} else if cwd == "" {
		cwd = caller.base()
	} else if !filepath.IsAbs(cwd) {
		cwd = filepath.Join(caller.base(), cwd)
	}

	label := req.Label
	if strings.TrimSpace(label) == "" {
		label = req.Prompt
	}
	parent := caller.Parent
	claimWidth, releaseWidth, err := r.reserveSpawnWidth(parent)
	if err != nil {
		return AgentSpawnResult{}, err
	}
	defer releaseWidth()
	var owned *OwnedTurn
	if playbook != nil {
		owned = playbook.owned
	}
	st, err := r.Spawn(SpawnSpec{
		owned:                    owned,
		WebResearchOnly:          webResearch,
		Profile:                  r.opts.Backends[harness].WorkerProfile,
		Root:                     root,
		Cwd:                      cwd,
		Model:                    mapping.Model,
		provider:                 mapping.Provider,
		Effort:                   mapping.Effort,
		Tier:                     bare,
		TierBundle:               tierBundle.slug,
		TierBundleTier:           tierBundle.slot,
		Prompt:                   req.Prompt,
		Label:                    label,
		Parent:                   &parent,
		PermissionLevel:          level,
		delegatedAuthority:       true,
		SystemPrompt:             system,
		Playbook:                 playbookStem,
		Role:                     playbookRole,
		claimWidth:               claimWidth,
		spawnerBackend:           caller.VerifiedBackend,
		rootLeadHarness:          r.RootLeadHarness(caller),
		rootLeadTierBundle:       r.RootLeadTierBundle(caller),
		parentWorkflowMode:       effectiveParentWorkflowMode(caller),
		policyKey:                caller.PolicyKey,
		inlinePlaybook:           inline,
		webResearchAccountSlotID: webResearchAccountSlotID,
		collectionMember:         member,
	})
	if err != nil {
		return AgentSpawnResult{}, err
	}
	// A close of a holder that ran meanwhile listed its descendants before
	// this child existed: the child closes with it here.
	if h := caller.holder; h != nil {
		if c := r.resident(h.ReplyID); c == nil || c.isClosed() {
			_, _ = r.CloseConversation(st.ID)
			return AgentSpawnResult{}, errClosed
		}
	}
	// The warning classifies the effective root/cwd pair (a supplied
	// worktree sets both, so it never warns); classifyCwdMismatch probes
	// for a .git entry only for an outside-root cwd, at spawn time.
	warnings := spawnCwdMismatchWarnings(root, cwd, webResearch)
	return AgentSpawnResult{Address: AgentAddress(st.ID), Status: AgentStatus(st), Warnings: warnings}, nil
}

func checkSpawnTier(caller AgentCaller, tool, bare string) error {
	if h := caller.holder; h != nil {
		if h.Tier == "" {
			return &requestError{status: http.StatusForbidden, msg: fmt.Sprintf("%s: this conversation has no recorded tier, so no tier cap for its subagents can be set; it spawns none", tool)}
		}
		if tierRank(bare) > tierRank(h.Tier) {
			return &requestError{status: http.StatusForbidden, msg: fmt.Sprintf("%s: tier %q is above this conversation's own tier %q, which caps its subagents' tier; pick %q or lower", tool, bare, h.Tier, h.Tier)}
		}
	}
	return nil
}

// reserveBoundWorktrees takes the spawn reservation of every worktree root at
// or above each of paths, once per root, until the returned unlock runs.
// worktree.release counts a conversation as bound when its canonical root or
// effective cwd lies anywhere within the worktree
// (ActiveChildrenInWorktree), so every conversation create reserves each
// worktree that could count it: the walk starts from the canonical path, so
// a symlink from outside still reserves the worktree it resolves into, and it
// does not stop at a nested repo or submodule, whose enclosing worktree counts
// the conversation too. A path outside any worktree reserves nothing. A
// reservation that cannot be taken refuses like a release in progress
// (ErrWorktreeReleasing) does: an unreserved create could slip in beside a
// release that already holds the lock (boundReservationRefusal).
func reserveBoundWorktrees(paths ...string) (func(), error) {
	var unlocks []func()
	unlockAll := func() {
		for i := len(unlocks) - 1; i >= 0; i-- {
			unlocks[i]()
		}
	}
	seen := map[string]bool{}
	for _, path := range paths {
		dirs, err := enclosingWorktreeRoots(path)
		if err != nil {
			unlockAll()
			return nil, err
		}
		for _, dir := range dirs {
			if seen[dir] {
				continue
			}
			seen[dir] = true
			unlock, err := wsgit.ReserveWorktreeSpawn(dir)
			if err != nil {
				unlockAll()
				if errors.Is(err, wsgit.ErrWorktreeReleasing) {
					return nil, err
				}
				return nil, fmt.Errorf("could not take the release reservation of worktree %s: %w", dir, err)
			}
			unlocks = append(unlocks, unlock)
		}
	}
	return unlockAll, nil
}

// boundReservationRefusal is the conflict a create answers when
// reserveBoundWorktrees refuses it.
func boundReservationRefusal(err error) error {
	if errors.Is(err, wsgit.ErrWorktreeReleasing) {
		return conflict("%v; wait for the release to finish before opening a conversation there", err)
	}
	return conflict("%v; no conversation opens there unreserved, since a concurrent worktree.release could miss it; try again", err)
}

// enclosingWorktreeRoots returns every directory at or above path's
// canonical form (the EvalSymlinks form release compares) that holds a .git
// entry, innermost first. Only definite absence (not found, or a path
// component that is no directory) means no worktree there: a path that does
// not exist (yet, or any more) is walked as written, as canonicalWorktreePath
// does. Any other error, resolving the path or looking for an entry, could
// hide a worktree, so it is returned and the create refuses.
func enclosingWorktreeRoots(path string) ([]string, error) {
	path = strings.TrimSpace(path)
	if path == "" {
		return nil, nil
	}
	path = filepath.Clean(path)
	if resolved, err := resolveWorktreeAlias(path); err == nil {
		path = filepath.Clean(resolved)
	} else if !pathAbsent(err) {
		return nil, fmt.Errorf("could not resolve %s to look for its worktree: %w", path, err)
	}
	var roots []string
	for dir := path; ; {
		dotGit := filepath.Join(dir, ".git")
		_, err := os.Lstat(dotGit)
		switch {
		case err == nil:
			roots = append(roots, dir)
		case pathAbsent(err):
		default:
			return nil, fmt.Errorf("could not check %s for a worktree: %w", dotGit, err)
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return roots, nil
		}
		dir = parent
	}
}

// resolveWorktreeAlias is filepath.EvalSymlinks; a test replaces it to stand
// in for a resolution error the kernel would not also raise at the first
// .git lookup (a Windows reparse point or ACL, say).
var resolveWorktreeAlias = filepath.EvalSymlinks

// pathAbsent reports whether err says definitely that no such path exists.
func pathAbsent(err error) bool {
	return errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR)
}

func readBounded(path string, limit int64) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a regular file", path)
	}
	if info.Size() > limit {
		return nil, fmt.Errorf("%s is larger than %d bytes", path, limit)
	}
	return os.ReadFile(path)
}

// ownAgent is address's conversation id when it is caller's direct child,
// else an ownership error.
func (r *Runner) ownAgent(tool string, caller AgentCaller, address string) (string, error) {
	id := agentID(address)
	if rec, ok := r.memoryRecordOf(id); ok && rec.Parent != nil && *rec.Parent == caller.Parent {
		return id, nil
	}
	return "", &requestError{status: http.StatusNotFound, msg: fmt.Sprintf("%s: %s is not an agent this session spawned (agent.list lists them)", tool, address)}
}

// AgentInterrupt interrupts caller's child's running turn and hands back
// the messages it had not taken yet; the child stays.
func (r *Runner) AgentInterrupt(caller AgentCaller, address string) (AgentInterruptResult, error) {
	id, err := r.ownAgent("agent.interrupt", caller, address)
	if err != nil {
		return AgentInterruptResult{}, err
	}
	st, returned, err := r.Interrupt(id)
	if err != nil {
		return AgentInterruptResult{}, err
	}
	if returned == nil {
		returned = []string{}
	}
	return AgentInterruptResult{Address: AgentAddress(id), Status: AgentStatus(st), Returned: returned}, nil
}

// BoundWorktreeChild identifies a conversation bound to a worktree: a
// non-closed one, or a closed one whose process is still live.
// BoundBeforeRelease marks a spawned conversation bound before the worktree's
// most recent completed release: that release ended its binding, so it never
// launches, wakes or resumes there, and release ignores it. Live marks one
// the runner holds a live process for (a running turn, background work, an
// awake idle process, or a holder whose process may still run); acquisition
// keeps a worktree busy while a pre-release conversation is live. Both
// fields are additive: an older reader ignores them and counts every child.
// Holder and PID name the session holder and the harness process the
// runner knows the conversation by, when it knows them (occupant
// diagnostics, e.g. worktree.remove's refusal); additive like the rest.
type BoundWorktreeChild struct {
	Address            string `json:"address"`
	State              string `json:"state"`
	Cwd                string `json:"cwd,omitempty"`
	BoundBeforeRelease bool   `json:"bound_before_release,omitempty"`
	Live               bool   `json:"live,omitempty"`
	Holder             string `json:"holder,omitempty"`
	PID                int    `json:"pid,omitempty"`
}

type retiredPiBinding struct {
	root, cwd, createdAt string
	unresolved           bool // raw record paths until an explicit occupancy query
	child                BoundWorktreeChild
}

func (r *Runner) rememberRetiredPiBinding(rec Record) {
	r.mu.Lock()
	if r.retiredPiBindings == nil {
		r.retiredPiBindings = make(map[string]retiredPiBinding)
	}
	r.retiredPiBindings[rec.HolderID] = retiredPiBinding{
		root: rec.Root, cwd: rec.workDir(), createdAt: rec.CreatedAt, unresolved: true,
		// Occupancy describes the process. The historical record stays ended.
		child: BoundWorktreeChild{Address: AgentAddress(rec.ReplyID), State: AgentRunning, Cwd: rec.Cwd, Live: true, Holder: rec.HolderID, PID: rec.HostPID},
	}
	r.mu.Unlock()
}

func (r *Runner) boundRetiredPiHolders(target string) (matches []retiredPiBinding, complete bool) {
	if r.opts.Holders == nil {
		return nil, true
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	complete = r.scanDone()
	listed := r.opts.Holders.List()
	complete = complete && !listed.Incomplete
	alive := make(map[string]bool, len(listed.Holders))
	for _, info := range listed.Holders {
		alive[info.ID] = info.Child == nil || info.Child.State != "exited"
		if !alive[info.ID] {
			continue
		}
		if _, known := r.retiredPiBindings[info.ID]; known {
			continue
		}
		var meta holderSession
		if json.Unmarshal(info.Session, &meta) != nil || !meta.retiredPi() ||
			!wsdashboard.ValidReplyID(meta.ReplyID) || !filepath.IsAbs(meta.Cwd) {
			continue
		}
		if r.retiredPiBindings == nil {
			r.retiredPiBindings = make(map[string]retiredPiBinding)
		}
		r.retiredPiBindings[info.ID] = retiredPiBinding{
			cwd:       canonicalWorktreePath(meta.Cwd),
			createdAt: time.UnixMilli(info.StartedAt).UTC().Format(time.RFC3339),
			child:     BoundWorktreeChild{Address: AgentAddress(meta.ReplyID), State: AgentRunning, Cwd: meta.Cwd, Live: true, Holder: info.ID},
		}
	}
	for id, binding := range r.retiredPiBindings {
		live, known := alive[id]
		if !live && (known || complete) {
			delete(r.retiredPiBindings, id)
			continue
		}
		if binding.unresolved {
			// A removed or inaccessible path keeps canonicalWorktreePath's cleaned
			// raw fallback, so an unresolved holder never disappears from occupancy.
			if binding.cwd == binding.root {
				binding.root = canonicalWorktreePath(binding.root)
				binding.cwd = binding.root
			} else {
				binding.root, binding.cwd = canonicalWorktreePath(binding.root), canonicalWorktreePath(binding.cwd)
			}
			binding.unresolved = false
			r.retiredPiBindings[id] = binding
		}
		if worktreePathContains(target, binding.root) || worktreePathContains(target, binding.cwd) {
			matches = append(matches, binding)
		}
	}
	return matches, complete
}

// WorktreePiOccupied reports live retired Pi holders and treats an
// incomplete holder inventory as occupied for dashboard checkout deletion.
func (r *Runner) WorktreePiOccupied(worktree string) bool {
	matches, complete := r.boundRetiredPiHolders(canonicalWorktreePath(worktree))
	return !complete || len(matches) != 0
}

// ActiveChildrenInWorktree returns every conversation in the runner whose
// canonical root equals worktree or whose canonical working directory is
// worktree or within it, oldest first then by address: each non-closed one,
// a closed one whose process the runner still holds (a close marks the
// conversation closed before it stops the process), and surviving holders
// of retired Pi conversations. It reads memory only, apart from worktree's
// release marker and the first explicit resolution of retained holder paths.
func (r *Runner) ActiveChildrenInWorktree(worktree string) []BoundWorktreeChild {
	target := canonicalWorktreePath(worktree)
	if target == "" {
		return nil
	}
	release := r.readCheckoutRelease(target)
	type match struct {
		createdAt string
		child     BoundWorktreeChild
	}
	var matches []match
	retired, _ := r.boundRetiredPiHolders(target)
	for _, binding := range retired {
		matches = append(matches, match{createdAt: binding.createdAt, child: binding.child})
	}
	for _, binding := range r.boundDeadProcesses(target, release) {
		matches = append(matches, match{createdAt: binding.createdAt, child: binding.child})
	}
	for _, c := range r.boundConvs(target) {
		st := c.memoryState()
		c.mu.Lock()
		rec := c.rec
		// Live while the runner holds a process, whatever the status says,
		// while a start that passed the release check is still under way,
		// and while it owns observed live exec jobs (st.LiveExec).
		live := c.proc != nil || c.starting || c.turn || c.bgTasks != 0 || rec.HolderID != "" || st.LiveExec
		known := c.releasedLocked()
		c.mu.Unlock()
		if (st.Status == StatusClosed || st.Status == StatusHandedOff) && !live {
			continue
		}
		before := releaseBound(rec) && (release.ok && wsgit.BoundBeforeRelease(rec.CreatedAt, rec.CreatedUnixNano, release.at) ||
			sameWorktreePath(known, target))
		matches = append(matches, match{
			createdAt: st.CreatedAt,
			child: BoundWorktreeChild{
				Address:            AgentAddress(st.ID),
				State:              AgentStatus(st),
				Cwd:                st.Cwd,
				BoundBeforeRelease: before,
				Live:               live,
				Holder:             rec.HolderID,
				PID:                rec.HostPID,
			},
		})
	}
	sort.Slice(matches, func(i, j int) bool {
		if matches[i].createdAt != matches[j].createdAt {
			return matches[i].createdAt < matches[j].createdAt
		}
		return matches[i].child.Address < matches[j].child.Address
	})
	out := make([]BoundWorktreeChild, len(matches))
	for i, m := range matches {
		out[i] = m.child
	}
	return out
}

func canonicalWorktreePath(p string) string {
	path, _ := resolveWorktreePath(p)
	return path
}

// resolveWorktreePath is canonicalWorktreePath that also reports whether
// EvalSymlinks resolved p. An unresolved path keeps its cleaned spelling,
// which must never be retained across queries: worktree provisioning may
// create that path later under a symlinked or junction ancestor, whose
// canonical form then differs.
func resolveWorktreePath(p string) (string, bool) {
	p = strings.TrimSpace(p)
	if p == "" {
		return "", false
	}
	p = filepath.Clean(p)
	if resolved, err := wsstate.EvalSymlinks(p); err == nil {
		return filepath.Clean(resolved), true
	}
	return p, false
}

// memoizeResolvedWorktreePath memoizes canonicalWorktreePath for one
// occupancy query. Only resolved paths are memoized; a failed lookup is
// retried, since the path may be created meanwhile.
func memoizeResolvedWorktreePath() func(string) string {
	resolved := map[string]string{}
	return func(p string) string {
		key := strings.TrimSpace(p)
		if key == "" {
			return ""
		}
		key = filepath.Clean(key)
		if path, ok := resolved[key]; ok {
			return path
		}
		path, ok := resolveWorktreePath(key)
		if ok {
			resolved[key] = path
		}
		return path
	}
}

// CanonicalWorktreePath and WorktreePathContains expose the path comparison
// ActiveChildrenInWorktree uses, so worktree.release judges a hosted exec job's
// cwd against its target the same way it judges a bound conversation.
func CanonicalWorktreePath(p string) string { return canonicalWorktreePath(p) }

// WorktreePathContains reports whether path is root or lies under it; both
// are expected canonical (CanonicalWorktreePath).
func WorktreePathContains(root, path string) bool { return worktreePathContains(root, path) }

func worktreePathContains(root, path string) bool {
	if root == "" || path == "" {
		return false
	}
	if runtime.GOOS == "windows" {
		root, path = strings.ToLower(root), strings.ToLower(path)
	}
	if root == path {
		return true
	}
	rel, err := filepath.Rel(root, path)
	if err != nil {
		return false
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(os.PathSeparator)) && !filepath.IsAbs(rel)
}

// AgentList lists caller's direct children, oldest first.
func (r *Runner) AgentList(caller AgentCaller) []AgentChild {
	return r.agentList(r.Children(caller.Parent), false)
}

// agentList keeps the standard child projection for both callers. Only the
// plain explorer's owning-Lead read excludes internal silent workers.
func (r *Runner) agentList(states []State, excludeSilent bool) []AgentChild {
	out := make([]AgentChild, 0, len(states))
	for _, st := range states {
		rec, present := r.memoryRecordOf(st.ID)
		// A silent loop may disappear after Children snapshots its state.
		// Do not project that stale state without its authoritative marker.
		if excludeSilent && (!present || rec.silent != nil) {
			continue
		}
		activity := &AgentChildActivity{LastActiveAt: rec.LastActiveAt}
		if closed, err := time.Parse(time.RFC3339, rec.ClosedAt); err == nil && closed.After(lastActive(rec)) {
			activity.LastActiveAt = rec.ClosedAt
		}
		child := AgentChild{
			ActiveExecJobs: 0,
			Address:        AgentAddress(st.ID),
			Label:          rec.Label,
			Tier:           st.Backend,
			Authority:      r.childLevel(st.ID, wsdashboard.SessionDir(r.opts.Dir, st.ID)),
			State:          AgentStatus(st),
			Model:          st.Model,
			Effort:         st.Effort,
			Cwd:            rec.workDir(),
			Held:           st.Held,
			Error:          st.Error,
			CreatedAt:      st.CreatedAt,
			Activity:       activity,
		}
		// Report observed counts, not execLive's conservative startup sentinel.
		child.ActiveExecJobs = r.observedExecLive(st.ID)
		child.Grants = r.grantViews(rec, wsdashboard.SessionDir(r.opts.Dir, st.ID))
		subtree := r.subtreeSummary(st.ID)
		child.SubtreeGrants, child.SubtreeGrantsMore = subtree.grants, subtree.grantsMore
		activity.HasActiveDescendant = subtree.activeDescendant
		if rec.Tier != "" {
			child.Tier = st.Backend + "." + rec.Tier
		}
		activity.AwaitingReport, activity.SettledInterruptError = r.childReportActivity(st, rec)
		out = append(out, child)
	}
	return out
}

// childReportActivity reports whether a listed child's parent awaits a report
// from it, and whether its State.Error is a settled interruption's reason.
// Memory only; shared by AgentList and the subtree active-descendant predicate
// (subtreeSummary).
func (r *Runner) childReportActivity(st State, rec Record) (awaiting, settledInterrupt bool) {
	if summary, closed := r.closedActivity(st.ID); closed {
		return summary.awaitingReport, summary.settledInterruptError
	}
	awaiting = st.Status != StatusClosed && st.Status != StatusHandedOff && rec.TurnOpen
	if last := rec.LastTurn; last != nil {
		// A settled interruption may leave its reason in State.Error.
		settledInterrupt = last.Result.Status == TurnInterrupted && st.Error != ""
	}
	return awaiting, settledInterrupt
}
