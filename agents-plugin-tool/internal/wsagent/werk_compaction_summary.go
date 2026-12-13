package wsagent

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/kang-sw/devenv/internal/werk"
	"github.com/kang-sw/devenv/internal/wscompact"
	"github.com/kang-sw/devenv/internal/wscred"
)

// Keep the pooled ladder inside the ten-minute command watchdog, leaving time
// for the checkpoint commit.
var (
	werkPooledSummaryResponseStartBudget = 30 * time.Second
	werkPooledSummaryInferenceBudget     = 3 * time.Minute
)

// compactionSummaryFunc keeps the adapter request type behind the backend seam.
type compactionSummaryFunc = func(context.Context, werk.CompactionSummaryRequest) ([]string, bool, error)

func (c *conv) werkCompactionSummarizer() func(context.Context, werk.CompactionSummaryRequest) ([]string, bool, error) {
	return func(ctx context.Context, req werk.CompactionSummaryRequest) ([]string, bool, error) {
		snap := c.summarySnapshot.Load()
		w := c.r.compactionSummaryWiring()
		rec := c.record()
		if snap == nil || !snap.mode[rec.Backend] || !snap.wired || w.Pool == nil {
			return nil, false, nil
		}
		key := summaryTargetKey{rec.Backend, summaryTierCeiling(rec.Tier)}
		spec, ok := snap.targets[key]
		if !ok {
			return nil, false, nil
		}
		bindSlot := func(spec *AcquireSpec) {
			if wscred.SupportedSlotHarness(spec.Harness) && c.r.opts.AccountSlots != nil {
				slot, _ := c.r.effectiveHarnessSlotTarget(spec.Harness)
				if slot == "" {
					slot = c.r.opts.AccountSlots.ActiveSlot(spec.Harness).ID
				}
				spec.AccountSlotID = wscred.NormalizeAccountSlotID(slot)
			}
		}
		bindSlot(&spec)
		var large *AcquireSpec
		if largeSpec, ok := snap.large[rec.Backend]; ok {
			bindSlot(&largeSpec)
			large = &largeSpec
		}
		state := ""
		if w.State != nil {
			state = wscompact.BoundedText(wscompact.Scrub(w.State(rec.WSKey), rec.WSKey), 16<<10)
		}
		// Pool startup/queueing has a separate budget. Bound the entire werk
		// ladder as well so it cannot consume the compaction watchdog's headroom.
		pooledCtx, cancel := context.WithTimeout(ctx, werkPooledSummaryResponseStartBudget+werkPooledSummaryInferenceBudget)
		defer cancel()
		result := runSummaryLadder(pooledCtx, summaryLadder{
			Primary: &spec, Large: large, Prior: req.PriorSummary,
			Render: func(share int) (string, *wscompact.OmittedRange) {
				return werkSummaryPrompt(req, state, rec.WSKey, werkShareRetainPercent(share)), nil
			},
			Log: func(step, class string) {
				fmt.Fprintf(c.r.opts.Log, "agent %s: werk compaction summary: %s: %s\n", rec.ReplyID, step, class)
			},
			Attempt: func(ctx context.Context, target AcquireSpec, prompt, role string) (string, error) {
				return w.Pool.Execute(ctx, EphemeralRequest{
					Acquire: target, Prompt: prompt, ResponseSchema: append(json.RawMessage(nil), w.Stage.Schema...),
					ResponseStartTimeout: werkPooledSummaryResponseStartBudget, InferenceTimeout: werkPooledSummaryInferenceBudget,
					Attribution: EphemeralAttribution{Role: role, Tier: werkSummaryTier(snap, key, role), Session: rec.ReplyID},
				})
			},
		})
		summary, accepted, err, class := result.Summary, result.Accepted, result.Err, result.Class
		if ctx.Err() != nil {
			return nil, true, ctx.Err()
		}
		if !accepted || summary == nil {
			if err == nil {
				err = fmt.Errorf("pooled compaction summary: %s", class)
			}
			return nil, true, err
		}
		return summary.Prose, true, nil
	}
}

// Render from the captured request for each retained body percentage. This is
// pure formatting: the callback runs off the conversation actor and must not
// resolve actor-owned tuples or reread config/worktree files.
func werkSummaryPrompt(req werk.CompactionSummaryRequest, state, secret string, retainPercent int) string {
	var priorSnap *wscompact.SummarySnapshot
	if req.PriorSummary != nil {
		priorSnap = wscompact.SnapshotFromSummary(&wscompact.LeadSummary{Prose: req.PriorSummary.Prose}, secret)
	}
	return wscompact.SummaryInput(struct {
		PriorSummary *wscompact.SummarySnapshot `json:"prior_summary,omitempty"`
		Task         werkSummaryTask            `json:"task"`
		State        string                     `json:"state"`
		RereadPaths  []string                   `json:"reread_paths"`
	}{PriorSummary: priorSnap,
		Task:        werkSummaryTask{wscompact.Scrub(req.Ticket, secret), wscompact.Scrub(req.Phase, secret), wscompact.Scrub(req.Playbook, secret)},
		State:       new(wscompact.MailProjection).Project(wscompact.EscapeFramingCloseTags(wscompact.Scrub(state, secret))),
		RereadPaths: []string{},
	}, req.Transcript.Stream(retainPercent))
}

type werkSummaryTask struct {
	Ticket   string `json:"ticket,omitempty"`
	Phase    string `json:"phase,omitempty"`
	Playbook string `json:"playbook,omitempty"`
}

// werkShareRetainPercent maps a ladder share onto Werk's retained tool-body
// percentage until Werk adopts the unified flattener.
func werkShareRetainPercent(share int) int {
	if share <= 1 {
		return 100
	}
	return 100 / share
}

func werkSummaryTier(snap *compactionSummaryCache, key summaryTargetKey, role string) string {
	if role == summaryRoleLarge {
		if tier := snap.largeTiers[key.harness]; tier != "" {
			return tier
		}
		return "large"
	}
	return snap.tiers[key]
}
