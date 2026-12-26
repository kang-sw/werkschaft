package execjob

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"sync"

	"github.com/kang-sw/devenv/internal/wslock"
	"github.com/kang-sw/devenv/internal/wslockremote"
	"github.com/kang-sw/devenv/internal/wsracegroup"
)

// hostedRace is Hosted's exec.locked race_group state: one coordinator for
// every (owner, race_group) group, and one loopback grant server started on
// the first race_group launch, so a daemon that never races opens no
// listener.
//
// Lock order: h.mu -> coordinator mutex. Terminal settlement calls
// Coordinator.End under h.mu; Grant (which blocks for the tie-break window)
// is never called under h.mu, and the coordinator's OnLose callback
// (h.raceLose) never takes h.mu synchronously.
//
// Grant tokens are memory-only. A daemon restart forgets them and the
// coordinator's groups: a restored sibling's controller fails closed at its
// gate (dial failure or unknown token) and never runs ungated.
type hostedRace struct {
	coord *wsracegroup.Coordinator

	// srvMu guards server and closed; never held with h.mu.
	srvMu  sync.Mutex
	server *wsracegroup.Server
	closed bool

	// tokens maps a running sibling's grant secret to its exec id;
	// reserved holds exec ids drawn and admitted to the coordinator before
	// the job itself is admitted (approval waits in between). Both under
	// h.mu.
	tokens   map[string]string
	reserved map[string]struct{}
}

// raceTokenBytes is the random grant secret's size (hex doubles it).
const raceTokenBytes = 16

// validateRaceGroup checks the race_group envelope before approval. Every
// rejection names the race_group field (decision (8090)).
func validateRaceGroup(req *HostedLaunch, spec *LockSpec) error {
	if spec.RaceGroup == "" {
		return nil
	}
	if err := wsracegroup.ValidateToken(spec.RaceGroup); err != nil {
		return fmt.Errorf("exec.locked: %w", err)
	}
	if spec.Mode == wslockremote.ModeHold {
		return errors.New(`exec.locked: race_group forbids mode "hold"`)
	}
	if !req.Async {
		return errors.New("exec.locked: race_group requires async: true")
	}
	if n := spec.RaceGroupMax; n != 0 && (n < wsracegroup.MinMaxSiblings || n > wsracegroup.MaxMaxSiblings) {
		return fmt.Errorf("exec.locked: race_group cap must be from %d to %d (got %d)", wsracegroup.MinMaxSiblings, wsracegroup.MaxMaxSiblings, n)
	}
	return nil
}

func newHostedRace(h *Hosted) hostedRace {
	opts := wsracegroup.Options{Clock: h.opts.RaceClock, OnLose: h.raceLose}
	if score := h.opts.RaceScore; score != nil {
		opts.Score = func(c wsracegroup.Candidate) float64 { return score(c.Profile, c.Lane) }
	}
	return hostedRace{coord: wsracegroup.NewCoordinator(opts), tokens: map[string]string{}, reserved: map[string]struct{}{}}
}

// raceAdmission is a race_group launch's coordinator admission, taken before
// approval under an exec id reserved for the job.
type raceAdmission struct {
	id     string
	late   bool
	winner string
}

// raceAdmit reserves the job's exec id and admits it to its group. Cap and
// resolved-token rejections return here, before any approval wait.
func (h *Hosted) raceAdmit(owner string, spec *LockSpec) (*raceAdmission, error) {
	id, err := h.reserveRaceID(owner, spec.RaceGroup)
	if err != nil {
		return nil, err
	}
	max := spec.RaceGroupMax
	if max == 0 {
		max = wsracegroup.DefaultMaxSiblings
	}
	res, err := h.race.coord.Admit(wsracegroup.Key{Session: owner, Group: spec.RaceGroup}, wsracegroup.Candidate{ExecID: id, Profile: spec.Profile, Lane: spec.Lane}, max)
	if err != nil {
		h.unreserveRaceID(id)
		return nil, fmt.Errorf("exec.locked: %w", err)
	}
	return &raceAdmission{id: id, late: res.LateLost, winner: res.Winner}, nil
}

// raceAbandon releases an admission whose job never reached admission: the
// sibling ends as a pre-acquire failure so its cap slot frees.
func (h *Hosted) raceAbandon(a *raceAdmission, cause error) {
	if a == nil {
		return
	}
	h.race.coord.End(a.id, h.opts.LiveTokens.Mask("failed to start: "+cause.Error()))
	h.unreserveRaceID(a.id)
}

// reserveRaceID draws an unused exec id and reserves it against every other
// draw until the job is admitted under it (or the admission is abandoned).
// A token whose (owner, race_group) a restored row still carries is refused
// as resolved: the coordinator's memory-only state did not survive the
// restart, and a pre-restart winner may still run under its holder
// (decision (8081), best effort while the row is retained).
func (h *Hosted) reserveRaceID(owner, group string) (string, error) {
	for i := 0; i < 16; i++ {
		id, err := h.newID(false)
		if err != nil {
			return "", err
		}
		h.mu.Lock()
		if h.raceRestoredLocked(owner, group) {
			h.mu.Unlock()
			return "", fmt.Errorf("exec.locked: %w", &wsracegroup.ResolvedError{Group: group})
		}
		_, taken := h.jobs[id]
		_, pending := h.deleting[id]
		_, reserved := h.race.reserved[id]
		if !taken && !pending && !reserved && h.retiring[id] == 0 {
			h.race.reserved[id] = struct{}{}
			h.mu.Unlock()
			return id, nil
		}
		h.mu.Unlock()
	}
	return "", errors.New("exec: could not draw an unused exec id")
}

// raceRestoredLocked reports whether a row loaded at daemon start (running
// or terminal) belongs to owner's race_group token. h.mu is held.
func (h *Hosted) raceRestoredLocked(owner, group string) bool {
	for _, j := range h.jobs {
		if (j.restored || j.restoredTerminal) && j.row.RaceGroup == group && j.row.Owner == owner {
			return true
		}
	}
	return false
}

func (h *Hosted) unreserveRaceID(id string) {
	h.mu.Lock()
	delete(h.race.reserved, id)
	h.mu.Unlock()
}

// raceArm gives a non-late sibling its grant secret and makes sure the
// grant server listens. The returned address and token go to the lock
// controller's argv.
func (h *Hosted) raceArm(j *hostedJob) error {
	address, err := h.raceServerAddress()
	if err != nil {
		return fmt.Errorf("exec.locked: start the race_group grant server: %w", err)
	}
	var b [raceTokenBytes]byte
	if _, err := rand.Read(b[:]); err != nil {
		return fmt.Errorf("exec.locked: draw a race_group grant token: %w", err)
	}
	token := hex.EncodeToString(b[:])
	h.mu.Lock()
	defer h.mu.Unlock()
	if j.row.Terminal() {
		return nil
	}
	j.raceToken, j.raceAddress = token, address
	h.race.tokens[token] = j.row.ID
	return nil
}

// raceServerAddress starts the grant server once and returns its address.
func (h *Hosted) raceServerAddress() (string, error) {
	h.race.srvMu.Lock()
	defer h.race.srvMu.Unlock()
	if h.race.closed {
		return "", errors.New("exec: the daemon is shutting down")
	}
	if h.race.server == nil {
		server, err := wsracegroup.Listen(h.raceResolve)
		if err != nil {
			return "", err
		}
		h.race.server = server
	}
	return h.race.server.Address(), nil
}

// closeRace stops the grant server (if any). Called without h.mu: the
// server waits for in-flight resolvers, which take h.mu briefly.
func (h *Hosted) closeRace() error {
	h.race.srvMu.Lock()
	h.race.closed = true
	server := h.race.server
	h.race.srvMu.Unlock()
	if server == nil {
		return nil
	}
	return server.Close()
}

// raceResolve answers one grant request. An unknown token, or one whose job
// already ended, fails closed.
func (h *Hosted) raceResolve(ctx context.Context, token string) (wsracegroup.Decision, error) {
	h.mu.Lock()
	id, ok := h.race.tokens[token]
	if ok {
		if j := h.jobs[id]; j == nil || j.row.Terminal() || j.raceToken != token {
			ok = false
		}
	}
	h.mu.Unlock()
	if !ok {
		return wsracegroup.Decision{}, wsracegroup.ErrUnknownSibling
	}
	return h.race.coord.Grant(ctx, id)
}

// raceLose is the coordinator's OnLose: another sibling won while execID had
// not reached its gate. It runs inside Grant or End call chains (End under
// h.mu), so it only dispatches; the stop runs as tracked background work.
func (h *Hosted) raceLose(execID, winner string) {
	go h.goBackground(func() { h.raceStopLoser(execID, winner) })
}

// raceStopLoser marks execID lost and stops it with a non-user stop: no
// user-stop notice, and its completion notice is suppressed by its race
// disposition. Its controller, if it still reaches its gate, is answered
// lost by the coordinator, so the stop can never start a payload.
func (h *Hosted) raceStopLoser(execID, winner string) {
	h.mu.Lock()
	j := h.jobs[execID]
	if j == nil || j.row.Terminal() || j.row.RaceGroup == "" {
		h.mu.Unlock()
		return
	}
	if j.raceLostWinner == "" {
		j.raceLostWinner = winner
	}
	h.hudTouchLocked(j)
	h.mu.Unlock()
	h.hudChanged()
	if err := h.stop(j, stopByAgent); err != nil {
		h.logf("stop race_group loser %s: %v", execID, err)
	}
}

// settleRaceLocked records a race_group member's terminal transition with
// the coordinator once and applies its race outcome to the row. It runs from
// settleLockOutcomeLocked, after the lock outcome is computed. h.mu is held.
func (h *Hosted) settleRaceLocked(j *hostedJob) {
	row := &j.row
	if row.RaceGroup == "" {
		return
	}
	if !j.raceEnded {
		j.raceEnded = true
		j.raceDisp = h.race.coord.End(row.ID, h.shownEnd(*row))
		if j.raceToken != "" {
			delete(h.race.tokens, j.raceToken)
			j.raceToken = ""
		}
	}
	d := j.raceDisp
	switch {
	case d.Outcome == wsracegroup.OutcomeLost || j.raceLostWinner != "":
		winner := j.raceLostWinner
		if winner == "" {
			winner = d.Winner
		}
		row.LockOutcome = wslock.OutcomeCancelled
		row.LockNotice = mergeLockNotice(row.LockNotice, wsracegroup.LostNotice(winner))
		row.RaceOutcome = wsracegroup.OutcomeLost
	case d.Outcome == wsracegroup.OutcomeWinner:
		row.RaceOutcome = wsracegroup.OutcomeWinner
	}
}

// raceView fills a running member's live race outcome so exec.list
// shows the grant as soon as it is made. It takes only the coordinator
// mutex, so it is safe with or without h.mu held.
func (h *Hosted) raceView(v HostedView) HostedView {
	if v.RaceGroup == "" || h.race.coord == nil {
		return v
	}
	if v.RaceOutcome == wsracegroup.OutcomeLost {
		// The closed enum is reused for a lost sibling (decision (8085)).
		v.LockOutcome = wslock.OutcomeCancelled
		return v
	}
	if v.Terminal() || v.RaceOutcome != "" {
		return v
	}
	if _, outcome, winner, ok := h.race.coord.Outcome(v.ID); ok {
		v.RaceOutcome = outcome
		if outcome == wsracegroup.OutcomeLost && winner != "" {
			v.LockNotice = mergeLockNotice(v.LockNotice, wsracegroup.LostNotice(winner))
		}
	}
	return v
}

// raceLateLost records a sibling that arrived after its group's winner was
// granted: a terminal row with no holder and no process, lock_outcome
// cancelled, lock_notice race_lost and no mail.
func (h *Hosted) raceLateLost(j *hostedJob, winner string) HostedView {
	h.mu.Lock()
	j.holderPinned = false
	if j.row.Terminal() {
		// OnLose's stop ended the still-starting job first: its End and
		// settlement already ran once, so it is not ended again.
		h.mu.Unlock()
		return h.view(j, OutcomeAsync)
	}
	j.raceLostWinner = winner
	j.row.State = HostedStopped
	if j.row.StartedAt == 0 {
		j.row.StartedAt = h.opts.Now().UnixMilli()
	}
	cleanup := h.endLocked(j)
	row, rev := h.snapLocked(j)
	h.mu.Unlock()
	h.finishScriptCleanup(cleanup)
	h.save(j, row, rev)
	h.runningChanged()
	return h.view(j, OutcomeAsync)
}
