package wsagent

import (
	"context"
	"errors"
	"io"
	"strings"
	"time"

	"github.com/kang-sw/devenv/internal/wslive"
)

// ephemeralTurnActivity excludes startup/reset metadata and independent status
// traffic; only turn-scoped activity starts the inference completion budget.
func ephemeralTurnActivity(ev Event) bool {
	return ev.TurnStart || ev.ModelContent || ev.Retry != nil ||
		(ev.Live != nil && ev.Live.Kind != wslive.KindStatus) || ev.TurnEnd || ev.Fatal != nil
}

// finishTurn records the audit outcome and consumed tokens before slot recovery
// can take ownership. Build outbound deltas from slot metadata so mapper session
// and project identity never escape an isolated pool call.
func (p *EphemeralPool) finishTurn(callID string, slot *ephemeralSlot, modelUsage map[string]EphemeralCallUsage, spec ephemeralFinishSpec) {
	p.callLog.finish(callID, spec)
	if p.onTokenUsage == nil || len(modelUsage) == 0 {
		return
	}
	// Source-event usage was already delivered at event granularity; never
	// add a second per-model aggregate for the same call.
	if slot.lifecycle.SourceEventTokenUsage {
		return
	}
	at := p.now()
	for model, usage := range modelUsage {
		p.onTokenUsage(TokenUsageDelta{
			Harness:    slot.key.harness,
			AccountKey: storedAccountSlotID(slot.key.accountSlotID),
			Model:      model,
			At:         at,
			Input:      usage.Input,
			Output:     usage.Output,
			CacheRead:  usage.CacheRead,
			CacheWrite: usage.CacheWrite,
		})
	}
}

// emitEphemeralPiTokenUsage delivers one source event's usage through the
// pool's callback. It builds identity only from slot metadata so mapper
// reply/session and project identity cannot leak out of an isolated ephemeral
// call.
func (p *EphemeralPool) emitEphemeralPiTokenUsage(slot *ephemeralSlot, d TokenUsageDelta) {
	if p.onTokenUsage == nil {
		return
	}
	d.ProjectRoot = ""
	d.ReplyID = ""
	d.RootReplyID = ""
	d.AgentID = ""
	d.ParentID = ""
	d.SourceEventTokenUsage = true
	d.Harness = slot.key.harness
	d.AccountKey = storedAccountSlotID(slot.key.accountSlotID)
	if strings.TrimSpace(d.Model) == "" {
		d.Model = slot.key.model
	}
	if strings.TrimSpace(d.Provider) == "" {
		d.Provider = slot.key.provider
	}
	if d.At.IsZero() {
		d.At = p.now()
	}
	// Ephemeral OpenRouter Werk events keep their compatibility detail so
	// derived legacy rows can subtract overlap on reload; other ephemeral
	// providers never had legacy rows and stay detail-free.
	if strings.TrimSpace(d.Provider) != "openrouter" {
		d.Werk = nil
	}
	if norm, ok := normalizeTokenUsageDelta(d); ok {
		p.onTokenUsage(norm)
	}
}

func (p *EphemeralPool) runTurn(ctx context.Context, slot *ephemeralSlot, req EphemeralRequest) (string, *EphemeralCallUsage, map[string]EphemeralCallUsage, bool, error) {
	if err := ctx.Err(); err != nil {
		return "", nil, nil, false, ephemeralStartError{err}
	}
	// Clear any trailing buffered events from a prior turn (including
	// BoundedRotation turns where Reset did not run) before sending.
	slot.drainPendingEvents()
	twoPhase := req.ResponseStartTimeout > 0 || req.InferenceTimeout > 0
	var phaseTimer ephemeralPhaseTimer
	var phaseC <-chan time.Time
	phaseStarted := false
	armPhase := func(d time.Duration) {
		if phaseTimer != nil {
			phaseTimer.Stop()
		}
		phaseC = nil
		if d > 0 {
			phaseTimer = p.newPhaseTimer(d)
			phaseC = phaseTimer.C()
		}
	}
	defer func() {
		if phaseTimer != nil {
			phaseTimer.Stop()
		}
	}()
	proc := slot.proc
	sourceEventUsage := slot.lifecycle.SourceEventTokenUsage
	onTurnActivity := req.OnTurnActivity
	earlyEvents := twoPhase || onTurnActivity != nil
	var events <-chan Event
	if earlyEvents {
		// Activity may precede the transport's return. Single-phase calls
		// without OnTurnActivity retain their original ordering and read events
		// only after Send.
		events = proc.Events()
		if twoPhase {
			armPhase(req.ResponseStartTimeout)
		}
	}
	sent := make(chan error, 1)
	slot.pendingSend = sent
	// A wedged Send must not retain the request's per-call callbacks.
	prompt := req.Prompt
	go func() { sent <- proc.Send(prompt) }()
	var finalParts []string
	var lastPartial string
	var usage EphemeralCallUsage
	var modelUsage map[string]EphemeralCallUsage
	if p.onTokenUsage != nil {
		modelUsage = make(map[string]EphemeralCallUsage)
	}
	var hasUsage bool
	usagePtr := func() *EphemeralCallUsage {
		if !hasUsage {
			return nil
		}
		cp := usage
		return &cp
	}
	consumeUsage := func(ev Event) {
		if split := ev.acpOutput; split != nil {
			usage.ThoughtTokens = &split.thought
			usage.VisibleOutputTokens = &split.visible
			hasUsage = true
		}
		for _, delta := range ev.TokenUsages {
			if norm, ok := normalizeTokenUsageDelta(delta); ok {
				usage.Input += norm.Input
				usage.Output += norm.Output
				usage.CacheRead += norm.CacheRead
				usage.CacheWrite += norm.CacheWrite
				hasUsage = true
				if sourceEventUsage {
					p.emitEphemeralPiTokenUsage(slot, norm)
				} else if modelUsage != nil {
					model := norm.Model
					if model == "" {
						model = slot.key.model
					}
					total := modelUsage[model]
					total.Input += norm.Input
					total.Output += norm.Output
					total.CacheRead += norm.CacheRead
					total.CacheWrite += norm.CacheWrite
					modelUsage[model] = total
				}
			}
		}
	}
	terminal := false
	var terminalReply string
	var terminalErr error
	for {
		if terminal && slot.pendingSend == nil {
			return terminalReply, usagePtr(), modelUsage, false, terminalErr
		}
		select {
		case err := <-slot.pendingSend:
			slot.pendingSend = nil
			if err != nil {
				return "", usagePtr(), modelUsage, false, err
			}
			if !earlyEvents {
				events = proc.Events()
			}
		case <-phaseC:
			if phaseStarted {
				return "", usagePtr(), modelUsage, true, ErrInferenceTimeout
			}
			return "", usagePtr(), modelUsage, true, ErrResponseStartTimeout
		case ev, ok := <-events:
			if !ok {
				terminal, terminalErr, events = true, io.ErrClosedPipe, nil
				continue
			}
			if ephemeralTurnActivity(ev) {
				if twoPhase && !phaseStarted {
					phaseStarted = true
					armPhase(req.InferenceTimeout)
				}
				if onTurnActivity != nil {
					cb := onTurnActivity
					onTurnActivity = nil
					cb()
				}
			}
			if ev.SessionID != "" {
				slot.sessionID = ev.SessionID
			}
			consumeUsage(ev)
			if ev.degeneration != nil {
				// The marker/trip already sits at the head of the queue while a
				// separately queued usage report (message_end/compaction_end) may
				// follow it. Drain only events already buffered before teardown
				// discards them, without waiting for settlement or more network I/O.
			drain:
				for {
					select {
					case queued, ok := <-events:
						if !ok {
							break drain
						}
						if queued.SessionID != "" {
							slot.sessionID = queued.SessionID
						}
						consumeUsage(queued)
					default:
						break drain
					}
				}
				return "", usagePtr(), modelUsage, false, errors.New(degenerationAbortedError)
			}
			if ev.Live != nil {
				if status := ev.Live.Context; status != nil && status.Window > 0 {
					// An OpenRouter observation must belong to this acquisition,
					// even if a late status straddled a model change.
					if pi, ok := proc.(*pirpcProcess); !ok || pi.matchesWindow(req.Acquire, status.Window) {
						p.windows.Observe(summaryWindowKey(req.Acquire), status.Window)
					}
				}
				switch ev.Live.Kind {
				case wslive.KindReply:
					if ev.Live.Final {
						if t := strings.TrimSpace(ev.Live.Text); t != "" {
							finalParts = append(finalParts, t)
						}
					} else if t := strings.TrimSpace(ev.Live.Text); t != "" {
						lastPartial = t
					}
				case wslive.KindStatus:
					if ev.Live.Context != nil && ev.Live.Context.Tokens != nil {
						slot.tokens = *ev.Live.Context.Tokens
					}
				}
			}
			if ev.Fatal != nil {
				terminal, terminalErr, events = true, ev.Fatal, nil
				continue
			}
			if ev.TurnEnd {
				terminal, events = true, nil
				switch {
				case ev.TurnErrorVal != nil || ev.TurnError != "" || ev.ModelFailure != "":
					terminalErr = ephemeralTurnError(ev)
				case ev.TurnReason == wslive.TurnAborted:
					terminalErr = errors.New("ephemeral pool: turn aborted")
				case len(finalParts) > 0:
					terminalReply = strings.Join(finalParts, "\n")
				default:
					terminalReply = lastPartial
				}
			}
		case <-ctx.Done():
			return "", usagePtr(), modelUsage, true, ctx.Err()
		}
	}
}
