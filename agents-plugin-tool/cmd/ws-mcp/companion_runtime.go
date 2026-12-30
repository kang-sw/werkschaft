package main

import (
	"fmt"
	"io"
	"strings"
	"sync"
	"time"

	"github.com/kang-sw/devenv/internal/mcp"
	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsmailbox"
)

const (
	companionTierBody = "small"
	companionTierWork = "medium"
)

type companionLaunchSpec struct {
	Direct   bool
	Backend  string
	Model    string
	Effort   string
	Provider string
}

// companionRuntime coordinates the persistent Mobile Full Lead (Brain,
// companion-work) lifecycle in the 3-tier Companion architecture: lazy attach
// and launch via GET /api/companion/brain, cross-harness/model/effort handoffs
// with CompanionHandoffCheckpoint, startup reattach of any surviving Brain
// session, and startup teardown of any pre-upgrade persistent companion-body
// sessions.
type companionRuntime struct {
	dir  string
	root string
	// workspace is the dedicated workspace's canonical path, resolved once at
	// construction (companion_workspace.go); "" with an explicit root.
	workspace string
	agents    *wsagent.Runner
	daemon    func() *wsdashboard.Daemon
	logw      io.Writer
	nowFunc   func() time.Time

	// Test seam: overrides harness/tier resolution when non-nil.
	resolveLaunch func(role string) (companionLaunchSpec, bool)
	// Test seam: wraps the durable bind boundary, before publication.
	bindHandoff func(prior, next string) (func(), error)
	// configOpts locates the config the companion tier settings and
	// agents.tier read; zero (the default homes) outside tests.
	configOpts wsconfig.Options

	// Lifecycle locks precede mu. Release mu before calling the runner: its
	// actor may synchronously invoke OnCompanionClose.
	bodyLaunchMu   sync.Mutex
	workLaunchMu   sync.Mutex
	studioLaunchMu sync.Mutex
	studioClosed   map[string]bool
	studioJobs     map[string]*companionStudioJob
	studioNotify   func(replyID string) error

	mu sync.Mutex

	workHandoff          *companionHandoff
	workReplyID          string
	workWSKey            string
	workPrevID           string
	workHandoffs         int
	workSeededFromLegacy bool
	// Explicit reset suppresses legacy Messenger seed on the next successful launch.
	workSkipLegacySeed bool
	closedWorkKeys     map[string]struct{}

	// Counter for observability/testing.
	workLaunches int

	// Single-flight coalescing state for asynchronous Brain persona refresh
	// triggered by Daemon.SetCompanionPersonaChanged. Guarded by mu.
	personaRefreshRunning bool
	personaRefreshAgain   bool

	stopOnce      sync.Once
	stopCh        chan struct{}
	closedRuntime bool
	wg            sync.WaitGroup
}

func newCompanionRuntime(dir, root string, agents *wsagent.Runner, daemon func() *wsdashboard.Daemon, logw io.Writer) *companionRuntime {
	if logw == nil {
		logw = io.Discard
	}
	r := &companionRuntime{
		dir:            dir,
		root:           root,
		agents:         agents,
		daemon:         daemon,
		logw:           logw,
		closedWorkKeys: map[string]struct{}{},
		stopCh:         make(chan struct{}),
	}
	if root == "" {
		r.workspace = companionCanonicalPath(companionWorkspacePath(dir))
	}
	if agents != nil {
		// Every Brain launch and persona refresh reads the live persona through
		// this source (companion_brain_persona.go).
		agents.SetCompanionPromptSource(r)
	}
	return r
}

func (r *companionRuntime) now() time.Time {
	if r.nowFunc != nil {
		return r.nowFunc()
	}
	return time.Now()
}

// spawn launches fn tracked by r.wg unless Close has already begun, ensuring
// background runtime tasks drain cleanly before Close returns.
func (r *companionRuntime) spawn(fn func()) {
	r.mu.Lock()
	if r.closedRuntime {
		r.mu.Unlock()
		return
	}
	r.wg.Add(1)
	r.mu.Unlock()
	go func() {
		defer r.wg.Done()
		fn()
	}()
}

// Start reattaches surviving Brains when enabled, or stops their processes
// with history intact when disabled, and closes pre-upgrade companion bodies.
func (r *companionRuntime) Start() {
	r.spawn(func() {
		if d := r.liveDaemon(); d != nil && r.agents != nil {
			r.installLiveHook(d)
			r.workLaunchMu.Lock()
			if !d.CompanionConfig().MessengerActive() {
				r.stopWorkSessionsLocked()
			} else {
				r.mu.Lock()
				attached := r.workReplyID != "" || r.workPrevID != "" || r.workHandoff != nil
				r.mu.Unlock()
				if attached || len(r.agents.CompanionSessions(mcp.CompanionRoleWork)) != 0 {
					if _, err := r.ensureBrainLocked(d); err != nil {
						fmt.Fprintf(r.logw, "companion runtime: restore companion-work brain: %v\n", err)
					}
				}
			}
			r.workLaunchMu.Unlock()
			r.bodyLaunchMu.Lock()
			r.teardownLegacyBodiesLocked()
			r.bodyLaunchMu.Unlock()
		}
	})
}

// Close stops background runtime tasks and waits for them to drain.
func (r *companionRuntime) Close() {
	r.stopOnce.Do(func() {
		r.workLaunchMu.Lock()
		r.mu.Lock()
		r.closedRuntime = true
		h := r.workHandoff
		if h != nil {
			h.cancel()
		}
		r.mu.Unlock()
		if h != nil {
			r.agents.CancelCompanionHandoff(h.source)
		}
		close(r.stopCh)
		r.workLaunchMu.Unlock()
	})
	r.wg.Wait()
	if d := r.liveDaemon(); d != nil {
		d.SetSquadChanged(nil)
	}
}

// IsHolderAlive reports whether holder currently names a live hosted
// conversation. Retained for T0 CompanionPhoneStore CAS compatibility.
func (r *companionRuntime) IsHolderAlive(holder string) bool {
	holder = strings.TrimSpace(holder)
	if holder == "" {
		return false
	}
	if r.agents != nil {
		replyID := wsmailbox.ReplyID(holder)
		if r.agents.IsConversationOpen(replyID) {
			return true
		}
		if _, known := r.agents.CompanionRecord(replyID); known {
			return false
		}
	}
	return true
}

// OnUserWake is retained as a T0-safe callback hook; in the 3-tier
// architecture Messenger communicates directly with Brain (companion-work)
// via the embedded compact frame and Puppeteer observes Brain directly.
func (r *companionRuntime) OnUserWake(reason string) {
	_ = reason
}

// OnMessengerClosed is retained as a T0-safe callback hook; Messenger closing
// now pauses the compact Brain iframe stream directly via wsHideFrame.
func (r *companionRuntime) OnMessengerClosed(holder string) {
	_ = holder
}

// OnCompanionActivity is a runner callback hook kept for interface parity.
func (r *companionRuntime) OnCompanionActivity(role, replyID, wsKey string) {
	_, _, _ = role, replyID, wsKey
}

// OnCompanionTurnEnd is a runner callback hook kept for interface parity.
func (r *companionRuntime) OnCompanionTurnEnd(role, replyID, wsKey, status, errText string) {
	if role == mcp.CompanionRoleRigStudio {
		r.OnCompanionFilesWritten(role, replyID, wsKey)
	}
}

// OnCompanionClose handles conversation close or unexpected crash for
// companion-work (Brain). Must not block on the runner loop.
func (r *companionRuntime) OnCompanionClose(role, replyID, wsKey, reason string) {
	if role == mcp.CompanionRoleRigStudio {
		r.mu.Lock()
		if reason == "close" {
			delete(r.studioClosed, replyID)
		} else {
			if r.studioClosed == nil {
				r.studioClosed = map[string]bool{}
			}
			r.studioClosed[replyID] = true
		}
		r.mu.Unlock()
		return
	}
	if role != mcp.CompanionRoleWork {
		return
	}
	r.mu.Lock()
	// This callback runs on the source actor, including Commit's own close.
	// Never acquire workLaunchMu or enter another actor from here.
	if h := r.workHandoff; h != nil && !h.published && reason == "close" &&
		(replyID == h.source || replyID == h.target) {
		h.cancel()
		r.workHandoff = nil
	}
	if wsKey != "" && (reason == "close" || reason == "crash") {
		r.closedWorkKeys[wsKey] = struct{}{}
	}
	clearDaemonID := ""
	// A crashed Brain remains the pending predecessor until replaced or reset.
	// Stale closes must never reset a replacement Brain.
	if replyID != "" && (replyID == r.workReplyID ||
		(reason == "close" && r.workReplyID == "" && replyID == r.workPrevID)) {
		switch reason {
		case "crash":
			r.workPrevID = replyID
			r.workReplyID, r.workWSKey = "", ""
		case "close":
			r.workReplyID, r.workWSKey, r.workPrevID = "", "", ""
			r.workSeededFromLegacy = false
			r.workSkipLegacySeed = true
			clearDaemonID = replyID
		}
	}
	r.mu.Unlock()
	if clearDaemonID != "" {
		if d := r.liveDaemon(); d != nil {
			d.ClearCompanionBrainReplyIDIf(clearDaemonID)
		}
	}
}

// OnCompanionDisabled cancels handoff intent immediately without blocking the
// config hook. History-preserving Stop stays serialized with launch.
func (r *companionRuntime) OnCompanionDisabled() {
	if r == nil || r.agents == nil {
		return
	}
	r.mu.Lock()
	if h := r.workHandoff; h != nil {
		h.cancel()
		r.workHandoff = nil
	}
	r.mu.Unlock()
	r.spawn(func() {
		r.workLaunchMu.Lock()
		defer r.workLaunchMu.Unlock()
		if d := r.liveDaemon(); d != nil && d.CompanionConfig().MessengerActive() {
			return
		}
		r.stopWorkSessionsLocked()
	})
}

// stopWorkSessionsLocked retains every open Brain's history, including stale
// duplicates at disabled startup. The caller holds workLaunchMu.
func (r *companionRuntime) stopWorkSessionsLocked() {
	ids := map[string]struct{}{}
	r.mu.Lock()
	if r.workReplyID != "" {
		ids[r.workReplyID] = struct{}{}
	}
	if r.workPrevID != "" {
		ids[r.workPrevID] = struct{}{}
	}
	if h := r.workHandoff; h != nil {
		h.cancel()
		ids[h.source] = struct{}{}
		if h.target != "" {
			ids[h.target] = struct{}{}
		}
		r.workHandoff = nil
	}
	r.mu.Unlock()
	for _, rec := range r.agents.CompanionSessions(mcp.CompanionRoleWork) {
		ids[rec.ReplyID] = struct{}{}
	}
	for id := range ids {
		r.agents.CancelCompanionHandoff(id)
		if target, ok := r.agents.CompanionHandoffDestination(id); ok {
			r.agents.CancelCompanionHandoff(target.ReplyID)
			if _, err := r.agents.Stop(target.ReplyID); err != nil {
				fmt.Fprintf(r.logw, "companion runtime: stop staged companion-work %s: %v\n", target.ReplyID, err)
			}
		}
		if _, err := r.agents.Stop(id); err != nil {
			fmt.Fprintf(r.logw, "companion runtime: stop companion-work %s: %v\n", id, err)
		}
	}
}

// companionSpecMatches reports whether rec runs on spec. Direct choices
// require exact values, including empty fields. Presets retain legacy wildcard
// matching for empty fields (harness defaults).
func companionSpecMatches(rec wsagent.Record, spec companionLaunchSpec) bool {
	if spec.Direct {
		return rec.Backend == spec.Backend && rec.Model == spec.Model && rec.Effort == spec.Effort && rec.Provider == spec.Provider
	}
	eq := func(have, want string) bool { return want == "" || have == want }
	return eq(rec.Backend, spec.Backend) && eq(rec.Model, spec.Model) && eq(rec.Effort, spec.Effort) && eq(rec.Provider, spec.Provider)
}

// companionHandoffPreamble introduces the checkpoint a replacement Brain
// session inherits from the session it replaces.
const companionHandoffPreamble = "[companion handoff]\nYou are continuing as the same companion after a session handoff (a model/harness change or a restart). The checkpoint below carries the previous session's conversation; treat it as your own memory and continue naturally without announcing the handoff."

// teardownLegacyBodiesLocked gracefully closes any surviving pre-upgrade
// persistent companion-body hosted sessions left open by an earlier daemon.
// The caller holds bodyLaunchMu.
func (r *companionRuntime) teardownLegacyBodiesLocked() {
	if r.agents == nil {
		return
	}
	recs := r.agents.CompanionSessions(mcp.CompanionRoleBody)
	for _, rec := range recs {
		if _, err := r.agents.CloseConversation(rec.ReplyID); err != nil {
			fmt.Fprintf(r.logw, "companion runtime: close legacy companion-body %s: %v\n", rec.ReplyID, err)
		}
	}
}

// reattachWorkLocked adopts the newest open companion-work Brain session that
// is not known closed, closes any stale duplicates, and registers Brain's
// replyID on the daemon so Puppeteer immediately observes it. The caller holds
// workLaunchMu.
func (r *companionRuntime) reattachWorkLocked(d *wsdashboard.Daemon) (string, string) {
	if r.agents == nil {
		return "", ""
	}
	recs := r.agents.CompanionSessions(mcp.CompanionRoleWork)
	for i, rec := range recs {
		if rec.CompanionHandoffSource != "" {
			if source, ok := r.agents.CompanionRecord(rec.CompanionHandoffSource); ok {
				recs[i] = source
			}
		}
	}
	r.mu.Lock()
	currentID, currentKey := r.workReplyID, r.workWSKey
	chosenID, chosenKey := currentID, currentKey
	var stale []wsagent.Record
	for _, rec := range recs {
		if rec.ReplyID == currentID {
			continue
		}
		_, closedKey := r.closedWorkKeys[rec.WSKey]
		if chosenID == "" && rec.WSKey != "" && !closedKey {
			chosenID, chosenKey = rec.ReplyID, rec.WSKey
			continue
		}
		// Keep the crash predecessor until launchWorkLocked has copied its
		// history and published the replacement. Closing it here would invoke
		// the explicit-reset callback before recovery can consume it.
		if rec.ReplyID == r.workPrevID {
			continue
		}
		stale = append(stale, rec)
	}
	for _, rec := range stale {
		if rec.WSKey != "" {
			r.closedWorkKeys[rec.WSKey] = struct{}{}
		}
	}
	adopted := currentID == "" && chosenID != ""
	if adopted {
		r.workReplyID, r.workWSKey = chosenID, chosenKey
	}
	r.mu.Unlock()
	if adopted {
		fmt.Fprintf(r.logw, "companion runtime: reattached companion-work brain %s\n", chosenID)
	}
	if chosenID != "" && d != nil {
		d.SetCompanionBrainReplyID(chosenID)
	}
	for _, rec := range stale {
		if _, err := r.agents.CloseConversation(rec.ReplyID); err != nil {
			fmt.Fprintf(r.logw, "companion runtime: close stale companion-work %s: %v\n", rec.ReplyID, err)
		}
	}
	return chosenID, chosenKey
}

// BrainEndpoint serves GET /api/companion/brain by lazily ensuring or
// reattaching the Mobile Full Lead (Brain) session.
func (r *companionRuntime) BrainEndpoint() (wsdashboard.CompanionBrainInfo, error) {
	return r.EnsureBrainSession(r.liveDaemon())
}

// EnsureBrainSession lazily attaches, launches, or cleanly hands off the
// persistent Mobile Full Lead (Brain, companion-work) hosted session.
func (r *companionRuntime) EnsureBrainSession(d *wsdashboard.Daemon) (wsdashboard.CompanionBrainInfo, error) {
	if r.agents == nil {
		return wsdashboard.CompanionBrainInfo{Ready: false}, fmt.Errorf("agent runner unavailable")
	}
	r.workLaunchMu.Lock()
	defer r.workLaunchMu.Unlock()
	return r.ensureBrainLocked(d)
}

// ensureBrainLocked is EnsureBrainSession for a caller holding workLaunchMu.
func (r *companionRuntime) ensureBrainLocked(d *wsdashboard.Daemon) (wsdashboard.CompanionBrainInfo, error) {
	r.mu.Lock()
	closed := r.closedRuntime
	r.mu.Unlock()
	if closed {
		return wsdashboard.CompanionBrainInfo{}, fmt.Errorf("companion runtime is closed")
	}
	if d != nil && !d.CompanionConfig().MessengerActive() {
		r.stopWorkSessionsLocked()
		return wsdashboard.CompanionBrainInfo{}, fmt.Errorf("companion is disabled")
	}
	r.mu.Lock()
	existingID, existingKey := r.workReplyID, r.workWSKey
	seeded := r.workSeededFromLegacy
	r.mu.Unlock()
	if existingID == "" {
		existingID, existingKey = r.reattachWorkLocked(d)
	}

	personaName := "Companion"
	if d != nil {
		if name := strings.TrimSpace(d.CompanionResolvedPersona().Sheet.Name); name != "" {
			personaName = name
		}
	}

	spec, resolution, ok := r.pickLaunchResolution(mcp.CompanionRoleWork)
	tierLabel := companionTierWork
	if spec.Direct {
		tierLabel = ""
	} else if r.resolveLaunch == nil && r.agents != nil {
		if res := resolution; strings.TrimSpace(res.Tier) != "" {
			tierLabel = strings.TrimSpace(res.Tier)
		} else if strings.TrimSpace(res.Configured) != "" {
			tierLabel = strings.TrimSpace(res.Configured)
		}
	}

	if info, err, handled := r.continueHandoffLocked(d, tierLabel, personaName); handled {
		return info, err
	}
	if existingID != "" {
		if rec, found := r.agents.CompanionRecord(existingID); found {
			if rec.CompanionHandoffSource != "" {
				source, _ := r.agents.CompanionRecord(rec.CompanionHandoffSource)
				return r.launchWorkLocked(d, spec, tierLabel, personaName, rec.CompanionHandoffSource, source.WSKey)
			}
			if rec.CompanionHandoffTarget != "" {
				if target, found := r.agents.CompanionRecord(rec.CompanionHandoffTarget); found && target.CompanionHandoffSource != "" {
					return r.launchWorkLocked(d, spec, tierLabel, personaName, existingID, existingKey)
				}
			}
		}
		if r.agents.IsCompanionHandoffHeld(existingID) {
			return r.launchWorkLocked(d, spec, tierLabel, personaName, existingID, existingKey)
		}
	}
	if existingID != "" && existingKey != "" && r.agents.IsConversationOpen(existingID) {
		rec, known := r.agents.CompanionRecord(existingID)
		obsolete := ok && known && wsdashboard.CompanionBrainPromptObsolete(rec.CompanionSystemPrompt)
		misplaced := ok && known && r.rootMisplaced(rec.Root)
		reuse := !ok || !known || companionSpecMatches(rec, spec)
		if obsolete {
			fmt.Fprintf(r.logw, "companion runtime: companion-work brain %s carries an obsolete system prompt; handing off\n", existingID)
		} else if misplaced {
			fmt.Fprintf(r.logw, "companion runtime: companion-work brain %s runs in %s, not the companion workspace; handing off\n", existingID, rec.Root)
		} else if reuse {
			if known {
				// A persona, preset, pack, soul, or language change since
				// launch: persist the fresh head so the next launch carries it.
				r.agents.RefreshCompanionPrompt(existingID)
			}
			if d != nil {
				d.SetCompanionBrainReplyID(existingID)
			}
			return wsdashboard.CompanionBrainInfo{
				ReplyID:          existingID,
				WSKey:            existingKey,
				Harness:          rec.Backend,
				Model:            rec.Model,
				Tier:             tierLabel,
				PersonaName:      personaName,
				Ready:            true,
				SeededFromLegacy: seeded,
			}, nil
		} else {
			fmt.Fprintf(r.logw, "companion runtime: companion-work brain spec changed (%s/%s -> %s/%s); handing off\n", rec.Backend, rec.Model, spec.Backend, spec.Model)
		}
	}
	if !ok {
		return wsdashboard.CompanionBrainInfo{
			PersonaName: personaName,
			Tier:        tierLabel,
			Ready:       false,
		}, fmt.Errorf("no available harness backend for companion-work")
	}
	if existingID == "" {
		r.mu.Lock()
		existingID = r.workPrevID
		r.mu.Unlock()
	}
	return r.launchWorkLocked(d, spec, tierLabel, personaName, existingID, existingKey)
}

// launchWorkLocked launches a new Mobile Full Lead (Brain, companion-work)
// session on spec. When prevID names an earlier Brain (cross-harness/model/
// effort handoff or crash recovery), a wired pool freezes the predecessor and
// folds off the actor and launch lock. Unwired replacements retain synchronous
// mechanical carry. Both seed bounded chat history before publication and
// retire prevID only after the successor is ready. On a brand-new Brain with no
// prior Brain checkpoint, it performs a single read-only check of legacy
// companion-messenger/seg-*.jsonl to preserve recent conversational continuity.
// The caller holds workLaunchMu.
func (r *companionRuntime) launchWorkLocked(d *wsdashboard.Daemon, spec companionLaunchSpec, tierLabel, personaName, prevID, prevKey string) (wsdashboard.CompanionBrainInfo, error) {
	if prevID != "" {
		if info, err, handled := r.beginHandoffLocked(d, tierLabel, personaName, prevID, prevKey); handled {
			return info, err
		}
	}
	r.mu.Lock()
	skipLegacySeed := r.workSkipLegacySeed
	r.mu.Unlock()
	var legacySeed string
	if d != nil && prevID == "" && !skipLegacySeed {
		legacySeed = d.CompanionLegacyMessengerSeed(10, 4096)
	}
	seeded := legacySeed != ""
	root := r.launchRoot()
	var prompt string
	if d != nil {
		// workflow.lang resolves against the launch root: the dedicated
		// non-git companion workspace resolves to the global layer, and an
		// explicit test root may still carry a repo-scoped language.
		var name string
		prompt, name = d.CompanionBrainLaunchPrompt(r.scopedWorkflowLang(d, root), legacySeed)
		if name != "" {
			personaName = name
		}
	} else {
		prompt = wsdashboard.BuildCompanionBrainSystemPrompt(wsdashboard.CharacteristicSheet{}, "", legacySeed)
	}
	var carry []wslive.RingRecord
	if prevID != "" {
		// One read of prevID's ring yields both the checkpoint the new
		// process reads and the chat rows its Messenger view shows.
		if checkpoint, hist, err := r.agents.CompanionHandoffCarry(prevID, ""); err == nil {
			prompt += "\n\n" + companionHandoffPreamble + "\n\n" + checkpoint
			carry = hist
		} else {
			fmt.Fprintf(r.logw, "companion runtime: handoff checkpoint from companion-work %s: %v\n", prevID, err)
		}
	}
	st, err := r.agents.CreateLead(spec.Backend, root, wsagent.LeadOptions{
		CompanionRole:         mcp.CompanionRoleWork,
		CompanionSystemPrompt: prompt,
		CompanionWorkDirect:   spec.Direct,
		Model:                 spec.Model,
		Provider:              spec.Provider,
		Effort:                spec.Effort,
	})
	if err != nil {
		return wsdashboard.CompanionBrainInfo{PersonaName: personaName, Tier: tierLabel, Ready: false}, err
	}
	rec, ok := r.agents.CompanionRecord(st.ID)
	if !ok || rec.WSKey == "" {
		_, _ = r.agents.CloseConversation(st.ID)
		return wsdashboard.CompanionBrainInfo{PersonaName: personaName, Tier: tierLabel, Ready: false}, fmt.Errorf("companion-work session %s has no minted key", st.ID)
	}
	// Before the new replyID is published, so the Messenger's first page of
	// /s/<replyID> already shows the conversation. Transcript only: the
	// rows reach the ring, never the new process (it has the checkpoint).
	if _, err := r.agents.SeedCompanionRing(st.ID, carry); err != nil {
		_, _ = r.agents.CloseConversation(st.ID)
		return wsdashboard.CompanionBrainInfo{PersonaName: personaName, Tier: tierLabel}, err
	}
	if d != nil {
		release, err := d.BeginCompanionBrainRemoteHandoff(prevID, st.ID)
		if err != nil {
			_, _ = r.agents.CloseConversation(st.ID)
			return wsdashboard.CompanionBrainInfo{PersonaName: personaName, Tier: tierLabel, Ready: false}, fmt.Errorf("companion remote binding handoff: %w", err)
		}
		defer release()
	}
	r.mu.Lock()
	r.workReplyID = st.ID
	r.workWSKey = rec.WSKey
	r.workPrevID = ""
	r.workSeededFromLegacy = seeded
	r.workSkipLegacySeed = false
	r.workLaunches++
	if prevKey != "" {
		r.closedWorkKeys[prevKey] = struct{}{}
	}
	if prevID != "" {
		r.workHandoffs++
	}
	r.mu.Unlock()
	if d != nil {
		d.SetCompanionBrainReplyID(st.ID)
	}
	if prevID != "" && r.agents.IsConversationOpen(prevID) {
		if _, err := r.agents.CloseConversation(prevID); err != nil {
			fmt.Fprintf(r.logw, "companion runtime: close handed-off companion-work %s: %v\n", prevID, err)
		}
	}
	return wsdashboard.CompanionBrainInfo{
		ReplyID:          st.ID,
		WSKey:            rec.WSKey,
		Harness:          rec.Backend,
		Model:            rec.Model,
		Tier:             tierLabel,
		PersonaName:      personaName,
		Ready:            true,
		SeededFromLegacy: seeded,
	}, nil
}

func (r *companionRuntime) ensureWorkSession(d *wsdashboard.Daemon) (string, error) {
	info, err := r.EnsureBrainSession(d)
	if err != nil {
		return "", err
	}
	return info.ReplyID, nil
}

func (r *companionRuntime) liveDaemon() *wsdashboard.Daemon {
	if r.daemon == nil {
		return nil
	}
	return r.daemon()
}

// OnPersonaChanged schedules a coalesced background refresh and pooled
// rotation of the active Brain session after a persona, preset, soul, pack,
// or language change. Non-blocking: safe to call from HTTP handlers and config
// hooks.
func (r *companionRuntime) OnPersonaChanged() {
	if r == nil || r.agents == nil {
		return
	}
	r.mu.Lock()
	if r.closedRuntime {
		r.mu.Unlock()
		return
	}
	if r.personaRefreshRunning {
		r.personaRefreshAgain = true
		r.mu.Unlock()
		return
	}
	r.personaRefreshRunning = true
	r.wg.Add(1)
	r.mu.Unlock()
	go func() {
		defer r.wg.Done()
		for {
			if err := r.RefreshBrainPersona(); err != nil {
				fmt.Fprintf(r.logw, "companion runtime: refresh companion-work brain persona: %v\n", err)
			}
			r.mu.Lock()
			if r.closedRuntime || !r.personaRefreshAgain {
				r.personaRefreshRunning = false
				r.personaRefreshAgain = false
				r.mu.Unlock()
				return
			}
			r.personaRefreshAgain = false
			r.mu.Unlock()
		}
	}()
}

// RefreshBrainPersona refreshes the active companion-work Brain's persisted
// persona head and triggers a bounded pooled rotation when a live process
// is running and the rendered head actually changed. No-op when no Brain is
// open or when the prompt fingerprint is unchanged.
func (r *companionRuntime) RefreshBrainPersona() error {
	if r == nil || r.agents == nil {
		return nil
	}
	r.workLaunchMu.Lock()
	defer r.workLaunchMu.Unlock()
	r.mu.Lock()
	replyID, closed, held := r.workReplyID, r.closedRuntime, r.workHandoff != nil
	r.mu.Unlock()
	if closed || held {
		return nil
	}
	if d := r.liveDaemon(); d != nil && !d.CompanionConfig().MessengerActive() {
		return nil
	}
	if replyID == "" {
		if recs := r.agents.CompanionSessions(mcp.CompanionRoleWork); len(recs) > 0 {
			replyID = recs[0].ReplyID
		}
	}
	if replyID == "" || r.agents.IsCompanionHandoffHeld(replyID) {
		return nil
	}
	if rec, ok := r.agents.CompanionRecord(replyID); ok && (rec.CompanionHandoffSource != "" ||
		r.brainPromptObsolete(replyID) || r.brainMisplaced(replyID)) {
		return nil
	}
	_, err := r.agents.RefreshAndRotateCompanionPrompt(replyID)
	return err
}

func (r *companionRuntime) launchCounts() (body, work int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return 0, r.workLaunches
}
