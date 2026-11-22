// turn_gate.go is the daemon's agent turn semaphore: a per-harness count of
// model-active turns, with a first-in-first-out queue for the worker turns
// that would exceed their session's cap. All of it lives in memory under one
// lock (turnGate.mu), which no code holds across a wait, a file access, or a
// call into a conversation: a conversation is woken through its slotC
// channel after the lock is released.
package wsagent

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/kang-sw/devenv/internal/wsconfig"
)

// turnReacquireWait bounds how long a ws MCP tool result waits for a slot
// before it is returned anyway (the cap may then be exceeded).
var turnReacquireWait = 20 * time.Second

// turnCapKey is the layered config key holding harness's cap on concurrent
// model-active turns; "" for a harness with none (unlimited).
func turnCapKey(backend string) string {
	if backend == BackendAgy {
		return wsconfig.ItemAgyMaxConcurrentTurns
	}
	return ""
}

type waiterState int

const (
	waiterWaiting waiterState = iota
	waiterGranted
	waiterCancelled
	// waiterForced: a tool-result wait ended by its bound or a cancellation
	// and counted the turn without a slot.
	waiterForced
)

// turnWaiter is one queued claim on a slot. A worker turn admission has
// gen 0 and is granted to the conversation loop (slot.pending); a tool
// result's re-acquire carries the turn generation it belongs to and a
// toolGroup, and is granted to the goroutine waiting on ch.
type turnWaiter struct {
	c       *conv
	harness string
	cap     int
	gen     uint64
	state   waiterState
	ch      chan struct{}
}

// toolGroup is the ws MCP calls in flight on one turn generation. Its first
// call releases the turn's slot; the first ready result takes it again; the
// group lasts until its last call ends.
type toolGroup struct {
	n        int
	released bool
	w        *turnWaiter
}

// turnSlot is a conversation's share of the gate. Every field is guarded by
// turnGate.mu.
type turnSlot struct {
	harness string
	lead    bool
	// live: a turn runs (as the loop last synced it); gen counts live
	// turns, so a late callback of an ended turn is told apart.
	live bool
	gen  uint64
	// procGen is the generation of the process (its MCP token) the live
	// turn runs on; a ws MCP call is counted only when it carries it.
	procGen uint64
	// counted: the conversation holds one unit of its harness's count. A
	// counted slot that is not live is a reservation for a send about to
	// happen.
	counted bool
	pending *turnWaiter
	group   *toolGroup
	// cap is the conversation's last resolved cap (0: unlimited).
	cap int
	// closed: the conversation's loop has ended (closeSlot); nothing counts
	// for it any more.
	closed bool
}

type turnGate struct {
	mu    sync.Mutex
	count map[string]int
	fifo  map[string][]*turnWaiter
}

func (r *Runner) turnGate() *turnGate {
	r.gateOnce.Do(func() { r.gate = newTurnGate() })
	return r.gate
}

func newTurnGate() *turnGate {
	return &turnGate{count: map[string]int{}, fifo: map[string][]*turnWaiter{}}
}

// canAdmitLocked: a new claim passes when nothing waits ahead of it and the
// count is under its cap; cap 0 is unlimited.
func (g *turnGate) canAdmitLocked(h string, cap int) bool {
	return cap == 0 || (len(g.fifo[h]) == 0 && g.count[h] < cap)
}

func (g *turnGate) removeLocked(w *turnWaiter) {
	q := g.fifo[w.harness]
	for i, have := range q {
		if have == w {
			g.fifo[w.harness] = append(q[:i:i], q[i+1:]...)
			return
		}
	}
}

// drainLocked grants the queue: the first waiting claim while its own cap
// admits it, and any waiting claim whose cap is 0 (unlimited) wherever it
// stands, since a claim that needs no slot does not wait behind one that
// does. It returns the conversations whose wait changed (granted, or moved
// up).
func (g *turnGate) drainLocked(h string) []*conv {
	var wake []*conv
	for {
		q := g.fifo[h]
		live := q[:0:0]
		for _, w := range q {
			if w.state == waiterWaiting {
				live = append(live, w)
			}
		}
		g.fifo[h] = live
		pick := -1
		for i, w := range live {
			if w.cap == 0 || (i == 0 && g.count[h] < w.cap) {
				pick = i
				break
			}
		}
		if pick < 0 {
			break
		}
		w := live[pick]
		g.fifo[h] = append(live[:pick:pick], live[pick+1:]...)
		s := &w.c.slot
		if w.gen != 0 {
			grp := s.group
			if !s.live || s.gen != w.gen || grp == nil || grp.w != w {
				w.state = waiterCancelled
				close(w.ch)
				continue
			}
			grp.w, grp.released = nil, false
		}
		g.count[h]++
		s.counted = true
		w.state = waiterGranted
		close(w.ch)
		wake = append(wake, w.c)
	}
	for _, w := range g.fifo[h] {
		if w.gen == 0 {
			wake = append(wake, w.c)
		}
	}
	return wake
}

func nudge(convs []*conv) {
	for _, c := range convs {
		c.signalSlot()
	}
}

func (g *turnGate) releaseLocked(h string) []*conv {
	if g.count[h] > 0 {
		g.count[h]--
	}
	return g.drainLocked(h)
}

// endTurnLocked closes the conversation's turn accounting: the tool group
// and its re-acquire wait end, and a counted slot is released, once.
func (g *turnGate) endTurnLocked(c *conv) []*conv {
	s := &c.slot
	if grp := s.group; grp != nil {
		if w := grp.w; w != nil && w.state == waiterWaiting {
			g.removeLocked(w)
			w.state = waiterCancelled
			close(w.ch)
		}
		s.group = nil
	}
	if s.counted {
		s.counted = false
		return g.releaseLocked(s.harness)
	}
	return g.drainLocked(s.harness)
}

// sync reconciles the conversation's accounting with whether its turn runs
// (live). A turn that begins is counted, without waiting, unless a
// reservation already counts it; a turn that ends releases its slot; a
// reservation nothing used is returned.
func (g *turnGate) sync(c *conv, live bool, capHint int, procGen uint64) {
	g.mu.Lock()
	s := &c.slot
	var wake []*conv
	switch {
	case live && !s.live:
		s.live = true
		s.gen++
		s.procGen = procGen
		if capHint >= 0 {
			s.cap = capHint
		}
		if !s.counted {
			s.counted = true
			g.count[s.harness]++
		}
		// A turn that starts on its own (an unsolicited wake) while the
		// conversation waits for a slot is counted once, as running: its
		// queued claim goes, and the input it held asks again at the turn's
		// end. A grant it already took is the unit this turn now holds.
		if w := s.pending; w != nil {
			s.pending = nil
			if w.state == waiterWaiting {
				g.removeLocked(w)
				w.state = waiterCancelled
				close(w.ch)
				wake = g.drainLocked(s.harness)
			}
		}
	case !live && s.live:
		s.live = false
		wake = g.endTurnLocked(c)
	case !live && s.counted && s.pending == nil:
		s.counted = false
		wake = g.releaseLocked(s.harness)
	}
	g.mu.Unlock()
	nudge(wake)
}

// admit decides whether the conversation may send a new turn now. A running
// turn is reused. A worker over its cap queues (false); its grant is taken
// by a later admit. cap 0 and a lead admit at once, and are counted when the
// turn starts.
func (g *turnGate) admit(c *conv, cap int) bool {
	g.mu.Lock()
	var wake []*conv
	defer func() {
		g.mu.Unlock()
		nudge(wake)
	}()
	s := &c.slot
	s.cap = cap
	if s.live {
		return true
	}
	if w := s.pending; w != nil {
		if w.state == waiterGranted {
			s.pending = nil
			if cap != 0 && w.cap != cap && g.count[s.harness] > cap {
				// The grant was taken under a cap this process no longer has
				// (it ended and read the config again) and the count with
				// this unit is over the new one: the claim goes back to the
				// queue's tail as a new one. A grant under the cap the
				// conversation still has stands, whatever the total is: the
				// queue granted it in order.
				s.counted = false
				g.count[s.harness]--
				wake = g.drainLocked(s.harness)
				nw := &turnWaiter{c: c, harness: s.harness, cap: cap, ch: make(chan struct{})}
				s.pending = nw
				g.fifo[s.harness] = append(g.fifo[s.harness], nw)
				return false
			}
			return true
		}
		if w.cap != cap {
			// The conversation's cap changed while it waited (0 admits it).
			w.cap = cap
			wake = g.drainLocked(s.harness)
		}
		return false
	}
	if s.lead || cap == 0 || s.counted {
		return true
	}
	if g.canAdmitLocked(s.harness, cap) {
		g.count[s.harness]++
		s.counted = true
		return true
	}
	w := &turnWaiter{c: c, harness: s.harness, cap: cap, ch: make(chan struct{})}
	s.pending = w
	g.fifo[s.harness] = append(g.fifo[s.harness], w)
	return false
}

// cancelWait ends the conversation's queued admission, if any; a grant it
// already took is returned.
func (g *turnGate) cancelWait(c *conv) {
	g.mu.Lock()
	s := &c.slot
	w := s.pending
	if w == nil {
		g.mu.Unlock()
		return
	}
	s.pending = nil
	var wake []*conv
	switch w.state {
	case waiterWaiting:
		g.removeLocked(w)
		w.state = waiterCancelled
		close(w.ch)
		wake = g.drainLocked(s.harness)
	case waiterGranted:
		if s.counted && !s.live {
			s.counted = false
			wake = g.releaseLocked(s.harness)
		}
	}
	g.mu.Unlock()
	nudge(wake)
}

// position is the conversation's place in its harness's queue (1 is next),
// 0 when it does not wait.
func (g *turnGate) position(c *conv) int {
	g.mu.Lock()
	defer g.mu.Unlock()
	w := c.slot.pending
	if w == nil || w.state != waiterWaiting {
		return 0
	}
	n := 0
	for _, have := range g.fifo[w.harness] {
		// A tool result waiting to take its turn's slot again holds a place
		// in the queue as a turn's admission does.
		if have.state != waiterWaiting {
			continue
		}
		n++
		if have == w {
			return n
		}
	}
	return 0
}

// groupReleased reports a tool group that gave the turn's slot up and has
// not taken it again: a notice that would replace the turn waits.
func (g *turnGate) groupReleased(c *conv) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	grp := c.slot.group
	return c.slot.live && grp != nil && grp.released
}

// Active is the harness's counted turns, for tests and diagnostics.
func (g *turnGate) active(h string) int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.count[h]
}

// MCPCall is one ws MCP tools/call in flight on a hosted conversation's
// turn. The server begins it at ingress and calls Ready before it writes
// any reply for the call, whatever that reply is.
type MCPCall struct {
	g     *turnGate
	c     *conv
	gen   uint64
	grp   *toolGroup
	mu    sync.Mutex
	ready bool
	ended bool
}

// MCPCallAccounting is what a hosted MCP server needs of the runner: the
// accounting of the ws MCP calls its conversation's model has in flight.
type MCPCallAccounting interface {
	// BeginMCPCall starts counting a call for conversation (the trusted
	// binding of the connection) made over the process generation the
	// connection's token named when it resolved (wsdashboard.ProxyHello
	// ProcessGen). A call of any other generation is not counted. It never
	// returns nil.
	BeginMCPCall(conversation string, processGen uint64) *MCPCall
}

// BeginMCPCall releases the conversation's turn slot for as long as its
// calls are in flight (the model waits on them), once for an overlapping
// group. A conversation with no running turn, or none known, leaves turn
// accounting alone.
func (r *Runner) BeginMCPCall(conversation string, processGen uint64) *MCPCall {
	c := r.conv(conversation)
	if c == nil {
		return &MCPCall{}
	}
	// The process's current generation, read outside the gate's lock.
	current := r.mcpGen(conversation)
	g := r.turnGate()
	g.mu.Lock()
	s := &c.slot
	if s.live && s.procGen == 0 && processGen != 0 && processGen == current {
		// The turn was synced live before its process's token existed (a
		// rejoined worker restores its token after the replay's turn state
		// counts): the first call of the process that runs now is its
		// generation.
		s.procGen = processGen
	}
	if !s.live || s.procGen != processGen {
		// No turn runs, or the call comes from a process that is not the
		// one this turn runs on (an old connection's late request).
		g.mu.Unlock()
		return &MCPCall{}
	}
	grp := s.group
	if grp == nil {
		grp = &toolGroup{}
		s.group = grp
	}
	grp.n++
	var wake []*conv
	if grp.n == 1 && s.counted {
		s.counted = false
		grp.released = true
		wake = g.releaseLocked(s.harness)
	}
	call := &MCPCall{g: g, c: c, gen: s.gen, grp: grp}
	g.mu.Unlock()
	nudge(wake)
	return call
}

// Ready takes the turn's slot again before a result or an error reply
// returns to the model. The first ready call of a group takes it, waiting
// in the harness queue for at most turnReacquireWait (a lead counts without
// waiting); the others wait on the same outcome. The end of ctx, a client's
// cancellation, stops the wait at once and counts the turn without a slot.
// A call of an ended or replaced turn does nothing.
func (m *MCPCall) Ready(ctx context.Context) {
	if m == nil || m.c == nil {
		return
	}
	m.mu.Lock()
	again := m.ready
	m.ready = true
	m.mu.Unlock()
	if again {
		return
	}
	g, c, grp := m.g, m.c, m.grp
	g.mu.Lock()
	s := &c.slot
	if s.group != grp || !s.live || s.gen != m.gen || !grp.released {
		g.mu.Unlock()
		return
	}
	w := grp.w
	if w == nil {
		if s.lead || g.canAdmitLocked(s.harness, s.cap) {
			g.count[s.harness]++
			s.counted = true
			grp.released = false
			g.mu.Unlock()
			c.signalInbox()
			return
		}
		w = &turnWaiter{c: c, harness: s.harness, cap: s.cap, gen: m.gen, ch: make(chan struct{})}
		grp.w = w
		g.fifo[s.harness] = append(g.fifo[s.harness], w)
	}
	g.mu.Unlock()
	timer := time.NewTimer(turnReacquireWait)
	select {
	case <-w.ch:
	case <-timer.C:
	case <-ctx.Done():
	}
	timer.Stop()
	g.mu.Lock()
	var wake []*conv
	if w.state == waiterWaiting {
		g.removeLocked(w)
		w.state = waiterForced
		close(w.ch)
		if s.group == grp && s.live && s.gen == m.gen {
			grp.w, grp.released = nil, false
			g.count[s.harness]++
			s.counted = true
		}
		wake = g.drainLocked(s.harness)
	}
	g.mu.Unlock()
	nudge(wake)
	c.signalInbox()
}

// Cancel is the call's cancellation (the client abandoned the request): the
// turn counts again at once if the call's group gave the slot up, whether or
// not the handler has reached Ready, and an overlapping call that waits for
// the slot stops waiting (its context may not end with this one's). A later
// Ready of this call does nothing.
func (m *MCPCall) Cancel() {
	if m == nil || m.c == nil {
		return
	}
	m.mu.Lock()
	again := m.ready
	m.ready = true
	m.mu.Unlock()
	if again {
		return
	}
	g, c, grp := m.g, m.c, m.grp
	g.mu.Lock()
	s := &c.slot
	var wake []*conv
	if s.group == grp && s.live && s.gen == m.gen && grp.released {
		// An overlapping call's wait for the slot ends with it: the
		// cancellation counts the turn at once, whoever waited.
		if w := grp.w; w != nil {
			if w.state == waiterWaiting {
				g.removeLocked(w)
				w.state = waiterForced
				close(w.ch)
			}
			grp.w = nil
		}
		g.count[s.harness]++
		s.counted = true
		grp.released = false
		wake = g.drainLocked(s.harness)
	}
	g.mu.Unlock()
	nudge(wake)
	c.signalInbox()
}

// End finishes the call; it is idempotent. The last call of a group ends
// the group, and a turn still without its slot (no reply took it) counts.
func (m *MCPCall) End() {
	if m == nil || m.c == nil {
		return
	}
	m.mu.Lock()
	done := m.ended
	m.ended = true
	m.mu.Unlock()
	if done {
		return
	}
	g, c, grp := m.g, m.c, m.grp
	g.mu.Lock()
	grp.n--
	var wake []*conv
	if grp.n == 0 && c.slot.group == grp {
		s := &c.slot
		s.group = nil
		if w := grp.w; w != nil && w.state == waiterWaiting {
			g.removeLocked(w)
			w.state = waiterForced
			close(w.ch)
		}
		if grp.released && s.live && s.gen == m.gen && !s.counted {
			s.counted = true
			g.count[s.harness]++
		}
		wake = g.drainLocked(s.harness)
	}
	g.mu.Unlock()
	nudge(wake)
	c.signalInbox()
}

// --- conversation side (runs in the conversation's loop) ---

func (c *conv) signalSlot() {
	select {
	case c.slotC <- struct{}{}:
	default:
	}
}

// turnLive reports whether the conversation's model works now: a turn runs,
// its compact command does, or a prompt is being sent for one (the harness
// may already work on it while the send returns).
func (c *conv) turnLive() bool { return c.turn || c.compactCommand || c.slotSending }

// syncSlot reconciles turn accounting with the conversation's state. It
// takes no lock when nothing changed.
func (c *conv) syncSlot() {
	if c.slotWaiting && (c.closed || c.hidden || c.quitting) {
		// A conversation that ends or is archived leaves the queue.
		c.cancelTurnWait()
	}
	// A worker whose rejoin failed counts while its holder may still run a
	// turn (rejoinFailed, until the first scan ends or finds it gone).
	live := c.turnLive() || c.rejoinFailed
	assumed := c.slotAssumed.Load()
	if assumed && !live && c.replayUnresolved() {
		// Counted as running until the replay says otherwise (assumeRunning).
		return
	}
	if live == c.slotWasLive && !c.slotReserved && !assumed {
		return
	}
	if assumed {
		c.slotAssumed.Store(false)
	}
	capHint := -1
	var procGen uint64
	if live && !c.slotWasLive {
		if !c.rec.Lead {
			capHint = c.turnCap()
		}
		procGen = c.r.mcpGen(c.rec.ReplyID)
	}
	c.slotWasLive = live
	c.slotReserved = false
	c.r.turnGate().sync(c, live, capHint, procGen)
}

// turnCap is the conversation's concurrent-turn cap from its layered config
// (0: unlimited). It is read once for each process the conversation runs,
// by the first admission or turn start after the process started or ended
// (dropTurnCap), and kept: no later admission, retry or turn start reads a
// file.
func (c *conv) turnCap() int {
	if !c.turnCapLoaded {
		c.loadTurnCap()
	}
	return c.turnCapValue
}

// dropTurnCap forgets the cached cap at a process boundary, so the next
// admission reads the layered config again.
func (c *conv) dropTurnCap() { c.turnCapLoaded = false }

// replayUnresolved: the conversation's rejoined process still replays its
// holder's records, which are what shows whether its turn runs. A rejoin
// that found no process (proc nil), or one being retired, runs no turn.
func (c *conv) replayUnresolved() bool {
	return c.replaying && c.proc != nil && !c.workerRetiring
}

// closeSlot ends the conversation's share of the gate for good: what it
// counts goes back, and no later assumeRunning counts it again.
func (g *turnGate) closeSlot(c *conv) {
	g.mu.Lock()
	c.slot.closed = true
	g.mu.Unlock()
	g.sync(c, false, -1, 0)
}

// assumeRunning counts a conversation whose holder replay has not yet shown
// whether its turn runs, as running: the unit it holds stays until the
// replay ends (syncSlot) or its turn begins. A conversation whose loop has
// ended counts nothing: no loop remains to give the unit back.
func (g *turnGate) assumeRunning(c *conv) {
	g.mu.Lock()
	s := &c.slot
	if !s.closed && !s.counted && !s.live && s.pending == nil {
		s.counted = true
		g.count[s.harness]++
		c.slotAssumed.Store(true)
	}
	g.mu.Unlock()
}

func (c *conv) loadTurnCap() {
	c.turnCapValue, c.turnCapLoaded = 0, true
	key := turnCapKey(c.rec.Backend)
	if key == "" || c.r.opts.Keys == nil {
		return
	}
	cfg := c.r.opts.Config
	cfg.RepoRoot = c.rec.Root
	if roots, ok := c.r.opts.Keys.(interface{ Root(string) (string, bool) }); ok {
		if root, found := roots.Root(c.rec.WSKey); found {
			cfg.RepoRoot = root
		}
	}
	reader, _ := c.r.opts.Keys.(wsconfig.SessionReader)
	r := wsconfig.NewResolver(cfg, map[string]string{key: "0"}, reader, nil)
	rv, err := r.Get(c.rec.WSKey, key)
	if err != nil {
		fmt.Fprintf(c.r.opts.Log, "agent %s: %s: %v\n", c.rec.ReplyID, key, err)
		return
	}
	n, perr := strconv.Atoi(strings.TrimSpace(rv.Value))
	if perr != nil || n < 0 {
		fmt.Fprintf(c.r.opts.Log, "agent %s: %s: invalid value %q; using 0\n", c.rec.ReplyID, key, rv.Value)
		return
	}
	c.turnCapValue = n
}

// admitHoldHook, when set, runs where admitTurn has read the startup hold set
// (a test).
var admitHoldHook func()

// admitTurn gates a new turn of the conversation: true when it may send now.
// A queued worker returns false before anything is drained, persisted, or
// timed; the grant wakes the loop through slotC.
func (c *conv) admitTurn() bool {
	if c.rec.Lead {
		return true
	}
	if c.turnLive() {
		return true
	}
	cap := c.turnCap()
	if cap != 0 {
		// Marked before the hold is read: the open clears the hold and then
		// wakes the marked, so a turn admission that read the hold set is
		// always woken.
		c.countHeldBack.Store(true)
		if c.r.countsHeld() {
			// The first holder scan of this daemon has not finished
			// rebuilding the turns that run: no finite-cap turn starts, and
			// none queues, until it has (openCounts wakes it). An unlimited
			// worker's turn waits for no count.
			if admitHoldHook != nil {
				admitHoldHook()
			}
			c.slotWaiting = false
			return false
		}
		c.countHeldBack.Store(false)
	}
	ok := c.r.turnGate().admit(c, cap)
	c.slotWaiting = !ok
	if ok {
		c.slotReserved = true
		return true
	}
	c.watched()
	return false
}

// cancelTurnWait drops a queued admission whose input is gone or whose
// conversation is ending; pending input stays where it is.
func (c *conv) cancelTurnWait() {
	c.slotWaiting = false
	c.r.turnGate().cancelWait(c)
}

// slotChanged runs after a grant or a queue move: the head sends, the rest
// refresh their position.
func (c *conv) slotChanged() {
	c.syncSlot()
	if c.closed || c.hidden || c.quitting {
		c.cancelTurnWait()
		return
	}
	c.kick()
	c.watched()
}

// releaseSlot returns whatever the conversation holds as its loop ends.
func (c *conv) releaseSlot() {
	c.cancelTurnWait()
	c.slotWasLive = false
	c.r.turnGate().closeSlot(c)
}

// slotReleasedForTool reports a ws tool call in flight whose reply has not
// taken the turn's slot again (see holdsNotices).
func (c *conv) slotReleasedForTool() bool { return c.r.turnGate().groupReleased(c) }

// dropIdleReservation returns a slot admitted for a send that did not start
// a turn (nothing to send, a failed start or send).
func (c *conv) dropIdleReservation() {
	if !c.slotReserved || c.turnLive() {
		return
	}
	c.syncSlot()
}
