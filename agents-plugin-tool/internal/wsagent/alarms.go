package wsagent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"time"

	"github.com/kang-sw/devenv/internal/wslive"
)

// Lead lifecycle callbacks run on the conversation loop. They must not block
// or re-enter the runner's conversation loop.
type LeadTurnSnapshot struct {
	AlarmCheckOnly bool
	DaemonInternal bool
	TurnReply      string
	RingDir        string
	Root           string
}

type LeadIdleSnapshot struct {
	AlarmCheckOnly bool
	DaemonInternal bool
	TurnReply      string
	RingDir        string
	Root           string
	Harness        string
	ActivityGen    uint64
}

type ActiveChildSummary struct {
	ReplyID string
	Label   string
	State   string
}

var ErrAlarmLeadBusy = errors.New("alarm lead is busy or unavailable")

func (c *conv) notifyLeadBusy() {
	if c.rec.Lead && c.rec.Parent == nil && !c.replaying {
		c.alarmActivityGen++
		if c.r.opts.OnLeadBusy != nil {
			c.r.opts.OnLeadBusy(c.rec.ReplyID)
		}
	}
}

func (c *conv) notifyLeadTurnSettled(snap LeadTurnSnapshot) {
	if c.rec.Lead && c.rec.Parent == nil && !c.replaying && c.r.opts.OnLeadTurnSettled != nil {
		c.r.opts.OnLeadTurnSettled(c.rec.ReplyID, snap)
	}
}

func (c *conv) notifyLeadIdle(snap LeadTurnSnapshot) {
	if c.rec.Lead && c.rec.Parent == nil && !c.replaying && !c.closed &&
		!c.turn && !c.compacting && !c.compactCommand && !c.hasPendingKick() && c.r.opts.OnLeadIdle != nil {
		c.r.opts.OnLeadIdle(c.rec.ReplyID, LeadIdleSnapshot{
			AlarmCheckOnly: snap.AlarmCheckOnly, DaemonInternal: snap.DaemonInternal,
			TurnReply: snap.TurnReply, RingDir: snap.RingDir, Root: snap.Root,
			Harness: c.rec.Backend, ActivityGen: c.alarmActivityGen,
		})
	}
}

func (c *conv) leadTurnSnapshot(alarmOnly, internal bool, reply string) LeadTurnSnapshot {
	return LeadTurnSnapshot{AlarmCheckOnly: alarmOnly, DaemonInternal: internal,
		TurnReply: reply, RingDir: wslive.RingDir(c.dir), Root: c.rec.Root}
}

// finishAlarmCompactionBoundary covers command/rotation completions that have
// no model turn to settle. Call before kick so a queued input cannot hide it.
func (c *conv) finishAlarmCompactionBoundary() {
	if c.turn || c.compacting || c.compactCommand || !c.turnDaemonInternal {
		return
	}
	c.turnDaemonInternal = false
	c.notifyLeadTurnSettled(c.leadTurnSnapshot(false, true, ""))
}

// DeliverAlarmCheck admits only a resident hosted top-level lead at the exact
// idle generation evaluated by the watcher. Parked children are never loaded.
func (r *Runner) DeliverAlarmCheck(replyID string, expectedGen uint64, text string) error {
	c := r.resident(replyID)
	if c == nil {
		return ErrAlarmLeadBusy
	}
	err := ErrAlarmLeadBusy
	c.do(func() {
		if r.migrationAdmissionError(replyID) != nil || c.closed || !c.rec.Lead || c.rec.Parent != nil || c.rec.handedOff() || c.turn ||
			c.compacting || c.compactCommand || c.hasPendingKick() || c.alarmActivityGen != expectedGen {
			return
		}
		c.alarmCheckPending, c.alarmCheckReport = true, text
		c.alarmActivityGen++
		c.takeSteer(text, 0)
		err = nil
	})
	return err
}

// ActiveChildrenSummary reads resident RAM only, including descendants behind
// an inactive direct child. Record/status snapshots use the reader mutex;
// loop-owned pending-kick fields are deliberately not read across loops.
func (r *Runner) ActiveChildrenSummary(leadReplyID string) []ActiveChildSummary {
	type child struct {
		parent  string
		active  bool
		summary ActiveChildSummary
	}
	all := make(map[string]child)
	r.mu.Lock()
	for id, c := range r.convs {
		c.mu.Lock()
		if c.rec.Parent != nil {
			state := ""
			switch {
			case c.turn:
				state = "running"
			case c.bgTasks > 0 || c.ownsLiveExec():
				state = "background"
			case c.holding || c.rec.TurnOpen || len(c.rec.PendingReports) > 0:
				state = "awaiting-report"
			case c.held > 0 || len(c.rec.Queued) > 0 || len(c.rec.Mail) > 0 || len(c.rec.Reports) > 0 || c.rec.DurableTurn != nil || c.spawnPending || c.kickDeferred.Load():
				state = "pending"
			}
			all[id] = child{parent: c.rec.Parent.ReplyID, active: !c.closed && !c.parkedOut && state != "", summary: ActiveChildSummary{ReplyID: id, Label: c.rec.Label, State: state}}
		}
		c.mu.Unlock()
	}
	r.mu.Unlock()
	var out []ActiveChildSummary
	for id, v := range all {
		if !v.active {
			continue
		}
		seen := map[string]bool{id: true}
		for parent := v.parent; parent != "" && !seen[parent]; parent = all[parent].parent {
			if parent == leadReplyID {
				out = append(out, v.summary)
				break
			}
			seen[parent] = true
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ReplyID < out[j].ReplyID })
	return out
}

// RunAlarmWatcher resolves the same small-tier routing and provider admission
// as whiteboard audits, with isolated one-shot attribution and a 60s budget.
func (r *Runner) RunAlarmWatcher(ctx context.Context, pool SupervisorPool, root, replyID, harness, prompt, system string, schema json.RawMessage) (string, error) {
	if pool == nil {
		return "", errors.New("alarm watcher pool is unavailable")
	}
	cfg := r.opts.Config
	cfg.RepoRoot = root
	caller := AgentCaller{Config: cfg, Parent: ParentRef{ReplyID: replyID}, Harness: harness}
	graph, err := r.tierGraph(caller)
	if err != nil {
		return "", err
	}
	routed, err := graph.Resolve("small", harness, r.RootLeadHarness(caller))
	if err != nil {
		return "", err
	}
	target := TierRuntimeHarness(routed.Harness)
	if target == "" || !pool.SupportsHarness(target) {
		return "", fmt.Errorf("alarm watcher resolves to %q, which the ephemeral pool cannot run", target)
	}
	binding, err := NewTierBindingResolver(cfg, r.opts.Backends).Routed(routed)
	if err != nil {
		return "", err
	}
	if why := r.workerProviderGap(target, binding.Provider); why != "" {
		return "", errors.New(why)
	}
	return pool.Execute(ctx, EphemeralRequest{
		Acquire: AcquireSpec{Harness: target, Model: binding.Model, Effort: binding.Effort,
			Provider: binding.Provider, Mode: PureOneShot, SystemPrompt: system},
		Prompt: prompt, ResponseSchema: schema, Timeout: 60 * time.Second,
		Attribution: EphemeralAttribution{Role: "alarm-watcher", Tier: "small", Session: replyID},
	})
}

// TopLevelLeadTarget inspects only resident state. In particular it must not
// call conv, which rehydrates parked children before their lead check.
func (r *Runner) TopLevelLeadTarget(id string) (root, ringDir string, ok bool) {
	c := r.resident(id)
	if c == nil {
		return "", "", false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed || !c.rec.Lead || c.rec.Parent != nil || c.rec.handedOff() {
		return "", "", false
	}
	return c.rec.Root, wslive.RingDir(c.dir), true
}
