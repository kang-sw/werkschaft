package wslive

import (
	"math"
	"sort"
	"strings"
	"sync"
)

// The active-context token breakdown: an estimate of what fills the current
// context window (since the last landed compaction), split by source. It is
// RAM-only and incremental (performance.md): an accumulator per pinned ring
// is seeded once from the ring records already loaded in RAM
// (seedCtxBreakdown), folds each appended entry in O(1) through the ring
// observer, resets on a landed RingCompact, and subtracts an entry the ring
// evicts. No path here reads the disk.
//
// Bytes are the estimate's input: tool call input+output bytes (ToolSummary
// batches' CallArgs), message text, mail body bytes. A turn entry that
// carries an exact AddedTokens calibrates the entries since the previous
// turn: their estimates are scaled to sum to it (within ctxScaleMin..Max; a
// turn above the max keeps the raw estimate, the rest being thinking, a
// native/harness restore overhead, reasoning, or other unrecorded context
// left in Base). Ws-managed carryover is attributed separately to Compaction
// through CompactionBytes.
// Without AddedTokens an entry counts (bytes+2)/4 tokens. A received mail line
// and the mail wake that delivered it carry one body: they count once.

// Context breakdown categories.
const (
	ctxWS = iota
	ctxFile
	ctxExec
	ctxAgent
	ctxMailbox
	ctxOther
	ctxCatN
)

// ctxScaleMax is the densest believable token-per-estimate ratio: dense JSON,
// code, and CJK text run about 1-3x the bytes/4 estimate. A turn whose added
// tokens exceed est*ctxScaleMax carried context no entry recorded (the
// native/harness restore overhead or a long reasoning block): its calibration
// is untrustworthy, so entries keep their raw estimate. Ws-managed carryover
// is attributed to Compaction via CompactionBytes; unrecorded excess stays
// in Base rather than inflating the categories.
//
// ctxPairScan bounds how far back a mail wake looks for the received-mail line
// of the same delivery (Drain writes the line just before the wake).
const (
	ctxScaleMin = 0.125
	ctxScaleMax = 3.0
	ctxPairScan = 64
)

// ContextBreakdown is the estimated token split of the active context window
// (T0 additive field of UsageContext; absent when there is no byte telemetry,
// e.g. an external adapter session). Base is the unattributed rest: system
// prompt, tool schemas, reasoning, images, restored checkpoints.
type ContextBreakdown struct {
	// WSPrompt is attributed at serve time from resident launch metadata.
	WSPrompt int64 `json:"ws_prompt,omitempty"`
	// Compaction is the ws-built post-compaction carryover resident in the
	// window (RingEntry.CompactionBytes, estimated as tokens), capped against
	// the unattributed rest after WSPrompt (T0 additive field).
	Compaction int64 `json:"compaction,omitempty"`
	// HasData reports that any tracked bytes exist; false means the total is
	// the only figure.
	HasData bool  `json:"hasData"`
	WS      int64 `json:"ws,omitempty"`
	File    int64 `json:"file,omitempty"`
	Exec    int64 `json:"exec,omitempty"`
	Agent   int64 `json:"agent,omitempty"`
	Mailbox int64 `json:"mailbox,omitempty"`
	Other   int64 `json:"other,omitempty"`
	Base    int64 `json:"base,omitempty"`
}

// ctxItem is one folded entry of the active window.
type ctxItem struct {
	name    string
	turn    bool
	settled bool
	// recv marks a received-mail line not yet paired with its delivery wake
	// (peer is its sender); the wake carries the same body, so a pair counts once.
	recv bool
	peer string
	raw  [ctxCatN]int64
	tok  [ctxCatN]float64
}

type ctxAcc struct {
	compactionBytes int64
	compactionName  string // latest carryover update; duplicate folds cannot roll it back
	mu              sync.Mutex
	floor           string    // newest landed compaction's name; older entries are ignored
	items           []ctxItem // ascending by name, the active window only
	raw             [ctxCatN]int64
	tok             [ctxCatN]float64
}

var (
	ctxMu   sync.Mutex
	ctxAccs = map[string]*ctxAcc{}
)

func init() { RegisterRingObserver(observeCtxBreakdown) }

func ctxAccFor(dir string, create bool) *ctxAcc {
	key := normPathKey(dir)
	ctxMu.Lock()
	defer ctxMu.Unlock()
	a := ctxAccs[key]
	if a == nil && create {
		a = &ctxAcc{}
		ctxAccs[key] = a
	}
	return a
}

// seedCtxBreakdown seeds (once per pinned ring load) the accumulator from the
// records the ring already holds in RAM.
// It replaces any prior entry for the dir (a stale one of a closed ring) and
// returns the new handle, the owner token for dropCtxBreakdown.
func seedCtxBreakdown(dir string, records []RingRecord) *ctxAcc {
	a := &ctxAcc{}
	a.apply(records, nil)
	ctxMu.Lock()
	ctxAccs[normPathKey(dir)] = a
	ctxMu.Unlock()
	return a
}

// dropCtxBreakdown forgets a ring's accumulator when its pin closes, only if
// owner is still the dir's entry: a re-pin of the same dir may have replaced
// it while the old ring was closing.
func dropCtxBreakdown(dir string, owner *ctxAcc) {
	key := normPathKey(dir)
	ctxMu.Lock()
	if owner != nil && ctxAccs[key] == owner {
		delete(ctxAccs, key)
	}
	ctxMu.Unlock()
}

func observeCtxBreakdown(dir string, added []RingRecord, evicted []string) {
	if a := ctxAccFor(dir, false); a != nil {
		a.apply(added, evicted)
	}
}

// ContextBreakdownFor is the ring's active-window breakdown against the
// reported context size (nil or non-positive total: the sum itself); nil when
// the ring is not tracked (not pinned), so no estimate exists.
func ContextBreakdownFor(dir string, total *int64) *ContextBreakdown {
	a := ctxAccFor(dir, false)
	if a == nil {
		return nil
	}
	var t int64
	if total != nil {
		t = *total
	}
	return a.breakdown(t)
}

func (a *ctxAcc) apply(added []RingRecord, evicted []string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, rec := range added {
		a.fold(rec)
	}
	for _, name := range evicted {
		a.remove(name)
	}
}

func (a *ctxAcc) find(name string) (int, bool) {
	i := sort.Search(len(a.items), func(i int) bool { return a.items[i].name >= name })
	return i, i < len(a.items) && a.items[i].name == name
}

func (a *ctxAcc) fold(rec RingRecord) {
	e := rec.RingEntry
	if rec.Name == "" || rec.Name <= a.floor {
		return
	}
	if e.Kind == RingCompact {
		if !e.CompactFailed {
			a.reset(rec.Name)
			a.compactionBytes = max(e.CompactionBytes, 0)
			a.compactionName = rec.Name
		}
		return
	}
	if e.CompactionBytes > 0 && rec.Name > a.compactionName {
		a.compactionBytes = e.CompactionBytes
		a.compactionName = rec.Name
	}
	it := ctxItem{name: rec.Name, turn: e.Kind == RingTurn}
	if !it.turn {
		it.raw = ctxEntryBytes(e)
		if it.raw == ([ctxCatN]int64{}) {
			return
		}
		for c, b := range it.raw {
			it.tok[c] = float64((b + 2) / 4)
		}
		it.recv = e.Kind == RingMail && e.Direction == MailRecv
		if it.recv {
			it.peer = e.Peer
		}
	}
	i, dup := a.find(rec.Name)
	if dup {
		return
	}
	a.items = append(a.items, ctxItem{})
	copy(a.items[i+1:], a.items[i:])
	a.items[i] = it
	for c := range it.raw {
		a.raw[c] += it.raw[c]
		a.tok[c] += it.tok[c]
	}
	if it.turn {
		a.settle(i, e.AddedTokens)
	} else if e.Kind == RingWake && e.Cause == "mail" {
		if peer, ok := ctxWakeMailPeer(e.Text); ok {
			a.pairMail(i, peer)
		}
	}
}

// pairMail zeroes the newest unpaired received-mail line from peer before the
// mail wake at i: the wake's text is what the model read (envelope included),
// the line only records the same body. A wake without such a line counts as is.
func (a *ctxAcc) pairMail(i int, peer string) {
	if peer == "unknown" { // anonymous mail: the wake says unknown, the line system
		peer = "system"
	}
	for j := i - 1; j >= 0 && j >= i-ctxPairScan; j-- {
		m := &a.items[j]
		if !m.recv || m.peer != peer {
			continue
		}
		a.sub(*m)
		m.raw, m.tok, m.recv = [ctxCatN]int64{}, [ctxCatN]float64{}, false
		a.clamp()
		return
	}
}

// ctxWakeMailPeer is the sender handle of the "mail from <handle> (<sent_at>):"
// envelope line of a mail wake's text, which may open with the batch head and
// the sender legend. Each RingWake holds one submitted envelope
// (wsagent/runner_conv_input.go), so the first envelope line is its sender.
func ctxWakeMailPeer(text string) (string, bool) {
	const prefix = "mail from "
	rest, ok := strings.CutPrefix(text, prefix)
	if !ok {
		i := strings.Index(text, "\n\n"+prefix)
		if i < 0 {
			return "", false
		}
		rest = text[i+2+len(prefix):]
	}
	line, _, _ := strings.Cut(rest, "\n")
	line = strings.TrimSuffix(line, ":")
	if open := strings.LastIndex(line, " ("); open >= 0 && strings.HasSuffix(line, ")") {
		line = line[:open]
	}
	return line, line != ""
}

// settle calibrates the unsettled entries before the turn marker at i.
func (a *ctxAcc) settle(i int, added int64) {
	lo := i
	for lo > 0 && !a.items[lo-1].turn {
		lo--
	}
	var est float64
	for j := lo; j < i; j++ {
		for _, b := range a.items[j].raw {
			est += float64(b) / 4
		}
	}
	scale := 1.0
	calibrated := added > 0 && est > 0
	if calibrated {
		if scale = float64(added) / est; scale > ctxScaleMax {
			// Unrecorded context dominates the turn; see ctxScaleMax.
			scale = 1
		}
		scale = math.Max(scale, ctxScaleMin)
	}
	for j := lo; j < i; j++ {
		it := &a.items[j]
		if it.settled {
			continue
		}
		it.settled = true
		if !calibrated {
			continue
		}
		for c, b := range it.raw {
			next := float64(b) / 4 * scale
			a.tok[c] += next - it.tok[c]
			it.tok[c] = next
		}
	}
	a.clamp()
}

func (a *ctxAcc) remove(name string) {
	i, ok := a.find(name)
	if !ok {
		return
	}
	a.sub(a.items[i])
	a.items = append(a.items[:i], a.items[i+1:]...)
	a.clamp()
}

func (a *ctxAcc) sub(it ctxItem) {
	for c := range it.raw {
		a.raw[c] -= it.raw[c]
		a.tok[c] -= it.tok[c]
	}
}

// reset starts a new window after the landed compaction named name.
func (a *ctxAcc) reset(name string) {
	a.floor = name
	k := sort.Search(len(a.items), func(i int) bool { return a.items[i].name > name })
	for _, it := range a.items[:k] {
		a.sub(it)
	}
	a.items = append(a.items[:0], a.items[k:]...)
	a.clamp()
}

// clamp keeps the sums non-negative and exactly zero for an empty window.
func (a *ctxAcc) clamp() {
	for c := range a.raw {
		if a.raw[c] < 0 || len(a.items) == 0 {
			a.raw[c] = 0
		}
		if a.tok[c] < 1e-6 || len(a.items) == 0 {
			a.tok[c] = 0
		}
	}
}

// breakdown scales the categorized tokens down to total when they exceed it,
// else leaves the remainder as Base; total <= 0 means unknown (Base 0).
func (a *ctxAcc) breakdown(total int64) *ContextBreakdown {
	a.mu.Lock()
	var raw int64
	var tok [ctxCatN]float64
	var sum float64
	for c := range a.raw {
		raw += a.raw[c]
		tok[c] = a.tok[c]
		sum += tok[c]
	}
	compactionBytes := a.compactionBytes
	a.mu.Unlock()
	b := &ContextBreakdown{HasData: raw > 0 || compactionBytes > 0}
	if !b.HasData {
		return b
	}
	if total > 0 && sum > float64(total) {
		f := float64(total) / sum
		for c := range tok {
			tok[c] *= f
		}
	}
	var out [ctxCatN]int64
	var used int64
	for c := range tok {
		out[c] = int64(math.Floor(tok[c] + 0.5))
		used += out[c]
	}
	if total > 0 && used > total {
		// Rounding overshoot: trim the largest slice.
		big := 0
		for c := range out {
			if out[c] > out[big] {
				big = c
			}
		}
		out[big] -= used - total
		used = total
	}
	b.WS, b.File, b.Exec, b.Agent, b.Mailbox, b.Other = out[ctxWS], out[ctxFile], out[ctxExec], out[ctxAgent], out[ctxMailbox], out[ctxOther]
	b.Compaction = (compactionBytes + 2) / 4
	if total > 0 {
		b.Compaction = min(b.Compaction, max(total-used, 0))
		b.Base = max(total-used-b.Compaction, 0)
	}
	return b
}

// ctxEntryBytes is an entry's estimated bytes per category.
func ctxEntryBytes(e RingEntry) (raw [ctxCatN]int64) {
	switch e.Kind {
	case RingUser, RingReply:
		raw[ctxAgent] = int64(max(e.BodyBytes, len(e.Text)))
	case RingMail, RingWake:
		raw[ctxMailbox] = int64(max(e.BodyBytes, len(e.Text)))
	case RingTools:
		s := e.Tools
		if s == nil {
			return
		}
		var listed int
		for _, b := range s.Batches {
			listed += b.InBytes + b.OutBytes
			for _, c := range b.CallArgs {
				if cat := ctxToolCategory(c.Name); cat >= 0 {
					raw[cat] += int64(max(c.InBytes, 0) + max(c.OutBytes, 0))
				}
			}
		}
		// Batches past the summary's list only count in its totals.
		raw[ctxOther] += int64(max(s.InBytes+s.OutBytes-listed, 0))
	}
	return
}

var (
	ctxWSPrefixes   = []string{"mcp__wsflow__", "mcp__ws__", "mcp_wsflow_", "mcp_ws_", "ws/", "ws."}
	ctxExecTools    = map[string]bool{"bash": true, "bashoutput": true, "shell": true, "local_shell": true, "run_command": true, "exec_command": true, "write_stdin": true, "killshell": true}
	ctxFileTools    = map[string]bool{"read": true, "read_file": true, "view_file": true, "view_file_outline": true, "view_code_item": true, "notebookread": true, "read_many_files": true}
	ctxMailboxStart = "mailbox"
)

// ctxToolCategory is a tool's category, or -1 for a tool whose bytes another
// category already counts (mailbox tools: the mail entries carry the body).
// Order matters: mailbox, then exec (before the ws prefix, so the ws exec
// tools are exec output), then ws, then file, then other.
func ctxToolCategory(name string) int {
	base := strings.ToLower(strings.TrimSpace(name))
	isWS := false
	for _, p := range ctxWSPrefixes {
		if strings.HasPrefix(base, p) {
			base, isWS = strings.TrimPrefix(base, p), true
			break
		}
	}
	switch {
	case strings.HasPrefix(base, ctxMailboxStart):
		return -1
	case ctxExecTools[base] || strings.HasPrefix(base, "exec_") || strings.HasPrefix(base, "exec."):
		return ctxExec
	case isWS:
		return ctxWS
	case ctxFileTools[base]:
		return ctxFile
	}
	return ctxOther
}
