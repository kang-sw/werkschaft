package wsracegroup

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/kang-sw/devenv/internal/wslockremote"
)

const (
	// defaultResolvedRetention bounds remembered resolved tokens when
	// Options.ResolvedRetention is not positive.
	defaultResolvedRetention = 4096
	// endedRetention bounds remembered final dispositions of ended siblings
	// (End idempotency and post-End Outcome reads).
	endedRetention = 4096
	// maxWindow is the hard ceiling of the tie-break window (decision (8088)).
	maxWindow = 250 * time.Millisecond
)

// errRoundAbandoned fails a grant closed if its collection round ended with
// no decision while the request was still pending. It should be unreachable:
// a round is abandoned only when it has no remaining requesters.
var errRoundAbandoned = errors.New("race_group: grant round ended without a decision")

type sibState int

const (
	stLive       sibState = iota // admitted, not requesting, no decision
	stRequesting                 // waiting inside a collection round
	stWinner
	stLost
	stFailed // ended before its gate while no winner existed
)

type sibling struct {
	cand    Candidate
	group   *group
	state   sibState
	ended   bool
	summary string
	// pending counts in-flight Grant calls; reqSeq orders the first of them.
	pending int
	reqSeq  uint64
	endCh   chan struct{} // closed by End to wake its own blocked Grant calls
}

type group struct {
	key      Key
	members  []*sibling // admission order
	winner   string
	resolved bool
	round    *round
	nextSeq  uint64
}

// round is one collection window; done closes on decision or abandonment.
type round struct {
	done         chan struct{}
	closed       bool
	timerStarted bool
}

type endedEntry struct {
	group string
	disp  Disposition
}

// Coordinator holds every group's state. It is concurrency-safe.
type Coordinator struct {
	opts      Options
	window    time.Duration
	retention int

	mu            sync.Mutex
	groups        map[Key]*group
	execs         map[string]*sibling // live (not yet ended) members
	resolved      map[Key]struct{}
	resolvedOrder []Key
	ended         map[string]endedEntry
	endedOrder    []string
}

// NewCoordinator returns an empty coordinator.
func NewCoordinator(opts Options) *Coordinator {
	w := TieBreakWindow
	if opts.Window > 0 {
		w = opts.Window
	}
	if w > maxWindow {
		w = maxWindow
	}
	r := opts.ResolvedRetention
	if r <= 0 {
		r = defaultResolvedRetention
	}
	return &Coordinator{
		opts:      opts,
		window:    w,
		retention: r,
		groups:    map[Key]*group{},
		execs:     map[string]*sibling{},
		resolved:  map[Key]struct{}{},
		ended:     map[string]endedEntry{},
	}
}

// Admit registers cand under key with cap max (already validated).
func (c *Coordinator) Admit(key Key, cand Candidate, max int) (AdmitResult, error) {
	if cand.ExecID == "" {
		return AdmitResult{}, errors.New("race_group: sibling exec id is empty")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, dup := c.execs[cand.ExecID]; dup {
		return AdmitResult{}, fmt.Errorf("race_group: exec id %q is already registered", cand.ExecID)
	}
	if _, dup := c.ended[cand.ExecID]; dup {
		return AdmitResult{}, fmt.Errorf("race_group: exec id %q is already registered", cand.ExecID)
	}
	if _, done := c.resolved[key]; done {
		return AdmitResult{}, &ResolvedError{Group: key.Group}
	}
	g := c.groups[key]
	if g != nil && g.winner != "" {
		// (8093): late arrivals short-circuit to race_lost before the cap.
		s := &sibling{cand: cand, group: g, state: stLost, ended: true, endCh: make(chan struct{})}
		close(s.endCh)
		g.members = append(g.members, s)
		c.rememberEnded(cand.ExecID, endedEntry{group: key.Group, disp: Disposition{
			Member: true, Suppress: true, Outcome: OutcomeLost, Winner: g.winner,
		}})
		return AdmitResult{LateLost: true, Winner: g.winner}, nil
	}
	if live := g.liveCount(); live >= max {
		return AdmitResult{}, &CapError{Group: key.Group, Max: max}
	}
	if g == nil {
		g = &group{key: key}
		c.groups[key] = g
	}
	s := &sibling{cand: cand, group: g, state: stLive, endCh: make(chan struct{})}
	g.members = append(g.members, s)
	c.execs[cand.ExecID] = s
	return AdmitResult{}, nil
}

// Grant blocks for at most the tie-break window (or ctx) and decides whether
// execID may proceed past its gate. An unknown or ended execID returns
// ErrUnknownSibling. A ctx cancelled before the decision withdraws the
// request; the sibling stays live until End.
func (c *Coordinator) Grant(ctx context.Context, execID string) (Decision, error) {
	c.mu.Lock()
	s := c.execs[execID]
	if s == nil || s.ended {
		c.mu.Unlock()
		return Decision{}, ErrUnknownSibling
	}
	g := s.group
	if g.winner != "" {
		c.mu.Unlock()
		return Decision{Win: g.winner == execID, Winner: g.winner}, nil
	}
	if err := ctx.Err(); err != nil {
		c.mu.Unlock()
		return Decision{}, err
	}
	if g.round == nil {
		g.round = &round{done: make(chan struct{})}
	}
	r := g.round
	if s.pending == 0 {
		s.state = stRequesting
		s.reqSeq = g.nextSeq
		g.nextSeq++
	}
	s.pending++
	var losers []string
	if g.allLiveRequesting() {
		losers = c.decideLocked(g)
	} else if !r.timerStarted {
		r.timerStarted = true
		c.startWindow(g, r)
	}
	winner := g.winner
	c.mu.Unlock()
	c.notifyLosers(losers, winner)

	select {
	case <-r.done:
	case <-s.endCh:
	case <-ctx.Done():
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	if g.winner != "" && !s.ended {
		// A decision taken before (or racing with) cancellation stands.
		s.pending--
		return Decision{Win: g.winner == execID, Winner: g.winner}, nil
	}
	if s.ended {
		return Decision{}, ErrUnknownSibling
	}
	s.pending--
	if s.pending == 0 && s.state == stRequesting {
		s.state = stLive
	}
	if err := ctx.Err(); err != nil {
		return Decision{}, err
	}
	return Decision{}, errRoundAbandoned
}

// startWindow arms the collection timer for r. Its goroutine exits when the
// timer fires or the round closes.
func (c *Coordinator) startWindow(g *group, r *round) {
	t := wslockremote.NewTimer(c.opts.Clock, c.window)
	go func() {
		select {
		case <-t.C():
		case <-r.done:
			t.Stop()
			return
		}
		c.mu.Lock()
		if r.closed || g.round != r {
			c.mu.Unlock()
			return
		}
		var losers []string
		if g.requesterCount() > 0 {
			losers = c.decideLocked(g)
		} else {
			// Every requester withdrew: no decision; the next request
			// starts a fresh round.
			r.close()
			g.round = nil
		}
		winner := g.winner
		c.mu.Unlock()
		c.notifyLosers(losers, winner)
	}()
}

// decideLocked picks the winner among the current requesters, marks every
// other live sibling lost and closes the round. It returns the live siblings
// that had not requested (OnLose targets), to be notified after unlock.
func (c *Coordinator) decideLocked(g *group) []string {
	var best *sibling
	var bestScore float64
	for _, s := range g.members {
		if s.ended || s.state != stRequesting {
			continue
		}
		score := 0.0
		if c.opts.Score != nil {
			score = c.opts.Score(s.cand)
		}
		if best == nil || score < bestScore || (score == bestScore && s.reqSeq < best.reqSeq) {
			best, bestScore = s, score
		}
	}
	if best == nil {
		return nil
	}
	best.state = stWinner
	g.winner = best.cand.ExecID
	var losers []string
	for _, s := range g.members {
		if s == best || s.ended {
			continue
		}
		switch s.state {
		case stRequesting:
			s.state = stLost
		case stLive:
			s.state = stLost
			losers = append(losers, s.cand.ExecID)
		}
	}
	if g.round != nil {
		g.round.close()
		g.round = nil
	}
	return losers
}

// notifyLosers runs OnLose outside the coordinator lock so the owner may
// cancel jobs (and re-enter End) from the callback.
func (c *Coordinator) notifyLosers(losers []string, winner string) {
	if c.opts.OnLose == nil || len(losers) == 0 {
		return
	}
	for _, id := range losers {
		c.opts.OnLose(id, winner)
	}
}

// End records execID's terminal transition. summary briefly describes how it
// ended (e.g. "exited with code 3") for the winner or all-fail notice. End is
// idempotent: repeated calls return the first Disposition (retained for a
// bounded number of recent ends).
func (c *Coordinator) End(execID, summary string) Disposition {
	summary = oneLine(summary)
	c.mu.Lock()
	if e, ok := c.ended[execID]; ok {
		c.mu.Unlock()
		return e.disp
	}
	s := c.execs[execID]
	if s == nil {
		c.mu.Unlock()
		return Disposition{}
	}
	g := s.group
	delete(c.execs, execID)
	s.ended = true
	s.summary = summary
	close(s.endCh)

	var d Disposition
	var losers []string
	switch {
	case s.state == stWinner:
		d = Disposition{Member: true, Outcome: OutcomeWinner, Winner: execID, Extra: cancelledLine(g, s)}
		c.resolveLocked(g)
	case s.state == stLost || g.winner != "":
		s.state = stLost
		d = Disposition{Member: true, Suppress: true, Outcome: OutcomeLost, Winner: g.winner}
	default:
		// Ended before its gate with no winner: leave the group (8086).
		s.state = stFailed
		if g.liveCount() > 0 {
			d = Disposition{Member: true, Suppress: true}
			if g.round != nil && g.allLiveRequesting() {
				losers = c.decideLocked(g)
			}
		} else {
			d = Disposition{Member: true, Extra: failedLine(g)}
			c.resolveLocked(g)
		}
	}
	c.rememberEnded(execID, endedEntry{group: g.key.Group, disp: d})
	winner := g.winner
	c.mu.Unlock()
	c.notifyLosers(losers, winner)
	return d
}

// Outcome reports execID's group token and current race outcome ("" while
// undecided or after a pre-acquire failure) for views; ok is false when
// execID is not a member. After End it reports the final cached outcome
// while that sibling's disposition is retained.
func (c *Coordinator) Outcome(execID string) (group, outcome, winner string, ok bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if s := c.execs[execID]; s != nil {
		switch s.state {
		case stWinner:
			outcome = OutcomeWinner
		case stLost:
			outcome = OutcomeLost
		}
		return s.group.key.Group, outcome, s.group.winner, true
	}
	if e, found := c.ended[execID]; found {
		return e.group, e.disp.Outcome, e.disp.Winner, true
	}
	return "", "", "", false
}

// resolveLocked retires g: its token joins the bounded resolved set and the
// group map entry is dropped. Members that are lost but not yet ended keep
// their exec entry (pointing at g) until their own End.
func (c *Coordinator) resolveLocked(g *group) {
	if g.resolved {
		return
	}
	g.resolved = true
	if g.round != nil {
		g.round.close()
		g.round = nil
	}
	if c.groups[g.key] == g {
		delete(c.groups, g.key)
	}
	if _, ok := c.resolved[g.key]; !ok {
		c.resolved[g.key] = struct{}{}
		c.resolvedOrder = append(c.resolvedOrder, g.key)
		for len(c.resolvedOrder) > c.retention {
			delete(c.resolved, c.resolvedOrder[0])
			c.resolvedOrder = c.resolvedOrder[1:]
		}
	}
	// Drop ended members so a retained lost sibling does not pin them.
	kept := g.members[:0]
	for _, m := range g.members {
		if !m.ended {
			kept = append(kept, m)
		}
	}
	clear(g.members[len(kept):])
	g.members = kept
}

func (c *Coordinator) rememberEnded(execID string, e endedEntry) {
	c.ended[execID] = e
	c.endedOrder = append(c.endedOrder, execID)
	for len(c.endedOrder) > endedRetention {
		delete(c.ended, c.endedOrder[0])
		c.endedOrder = c.endedOrder[1:]
	}
}

func (r *round) close() {
	if !r.closed {
		r.closed = true
		close(r.done)
	}
}

// liveCount counts siblings that occupy a cap slot before a winner: not
// ended and not lost. A nil group has none.
func (g *group) liveCount() int {
	if g == nil {
		return 0
	}
	n := 0
	for _, s := range g.members {
		if !s.ended && (s.state == stLive || s.state == stRequesting) {
			n++
		}
	}
	return n
}

func (g *group) requesterCount() int {
	n := 0
	for _, s := range g.members {
		if !s.ended && s.state == stRequesting {
			n++
		}
	}
	return n
}

// allLiveRequesting reports whether at least one live sibling exists and
// every live sibling is requesting.
func (g *group) allLiveRequesting() bool {
	n := 0
	for _, s := range g.members {
		if s.ended {
			continue
		}
		switch s.state {
		case stLive:
			return false
		case stRequesting:
			n++
		}
	}
	return n > 0
}

// cancelledLine lists every other sibling for the winner's notice.
func cancelledLine(g *group, winner *sibling) string {
	var parts []string
	for _, s := range g.members {
		if s == winner {
			continue
		}
		switch s.state {
		case stLost:
			parts = append(parts, s.cand.ExecID+" race_lost")
		case stFailed:
			parts = append(parts, s.cand.ExecID+" failed ("+s.summary+")")
		}
	}
	if len(parts) == 0 {
		return ""
	}
	return "race_cancelled: " + strings.Join(parts, "; ") + "\n"
}

// failedLine is the single all-fail notice.
func failedLine(g *group) string {
	var parts []string
	for _, s := range g.members {
		if s.state == stFailed {
			parts = append(parts, s.cand.ExecID+" ("+s.summary+")")
		}
	}
	return fmt.Sprintf("race_failed: all %d siblings failed before acquiring: %s\n", len(parts), strings.Join(parts, "; "))
}

func oneLine(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return "ended"
	}
	return strings.Join(strings.Fields(s), " ")
}
