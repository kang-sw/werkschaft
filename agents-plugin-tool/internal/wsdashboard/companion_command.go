package wsdashboard

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"strconv"
	"strings"
	"sync"
	"time"
)

// CompanionCommand is one agent-director or Puppeteer instruction for the
// companion of the session it names. The daemon broadcasts it on every rail
// stream; each shell acts only on the session it shows (or "*" for Brain /
// wildcard commands) and validates every ID against its active pack, dropping
// an unknown field. Quip text is rendered as text only.
type CompanionCommand struct {
	Epoch          string                `json:"epoch,omitempty"`
	Seq            int64                 `json:"seq,omitempty"`
	Priority       string                `json:"priority,omitempty"`
	Source         string                `json:"source,omitempty"`
	SessionID      string                `json:"sessionId"`
	Clip           string                `json:"clip,omitempty"`
	Section        string                `json:"section,omitempty"`
	Overlay        string                `json:"overlay,omitempty"`
	Gaze           string                `json:"gaze,omitempty"`
	Pop            *CompanionPop         `json:"pop,omitempty"`
	Scenario       string                `json:"scenario,omitempty"`
	Expression     string                `json:"expression,omitempty"`
	Gesture        string                `json:"gesture,omitempty"`
	Prop           string                `json:"prop,omitempty"`
	FX             string                `json:"fx,omitempty"`
	Quip           string                `json:"quip,omitempty"`
	Breakout       string                `json:"breakout,omitempty"`
	BreakoutTarget string                `json:"breakout_target,omitempty"`
	Mood           *CompanionMoodPayload `json:"mood,omitempty"`
	TTLms          int                   `json:"ttl_ms"`
}

// CompanionPop is one preset or pack sticker, optionally at a curated anchor.
type CompanionPop struct {
	ID string `json:"id"`
	At string `json:"at,omitempty"`
}

const (
	CompanionCommandMinTTL  = 1000
	CompanionCommandMaxTTL  = 15000
	CompanionQuipMaxRunes   = 140
	companionCommandEvent   = "companion-command"
	companionCommandIDLimit = 64
)

// Retain recent original commands so each rail stream can drain its own backlog.
const companionCommandRingCap = 64

type companionCommandHub struct {
	mu         sync.Mutex
	seq        uint64
	seqCounter int64
	ring       [companionCommandRingCap][]byte
	wake       chan struct{}
}

func (h *companionCommandHub) current() (uint64, []byte, <-chan struct{}) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.wake == nil {
		h.wake = make(chan struct{})
	}
	return h.seq, h.ring[h.seq%companionCommandRingCap], h.wake
}

func (h *companionCommandHub) since(after uint64) (uint64, [][]byte, <-chan struct{}) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.wake == nil {
		h.wake = make(chan struct{})
	}
	if after >= h.seq {
		return h.seq, nil, h.wake
	}
	if h.seq-after > companionCommandRingCap {
		after = h.seq - companionCommandRingCap
	}
	out := make([][]byte, 0, h.seq-after)
	for seq := after + 1; seq <= h.seq; seq++ {
		out = append(out, h.ring[seq%companionCommandRingCap])
	}
	return h.seq, out, h.wake
}

func (h *companionCommandHub) publish(cmd CompanionCommand) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if cmd.Seq <= 0 {
		h.seqCounter++
		cmd.Seq = h.seqCounter
	}
	payload, err := json.Marshal(cmd)
	if err != nil {
		return false
	}
	h.seq++
	h.ring[h.seq%companionCommandRingCap] = payload
	if h.wake != nil {
		close(h.wake)
	}
	h.wake = make(chan struct{})
	return true
}

// companionEpoch returns a process-instance identifier minted once per Daemon
// so open browser tabs can detect a same-binary daemon restart when monotonic
// companion seq counters reset to 1.
func (d *Daemon) companionEpoch() string {
	if d == nil {
		return ""
	}
	d.companionEpochOnce.Do(func() {
		var b [8]byte
		if _, err := rand.Read(b[:]); err == nil {
			d.companionEpochID = hex.EncodeToString(b[:])
			return
		}
		d.companionEpochID = strconv.FormatInt(time.Now().UnixNano(), 16)
	})
	return d.companionEpochID
}

// PublishCompanionCommand clamps the TTL, bounds the quip, stamps the daemon
// epoch and a monotonic sequence number, and broadcasts the command to every
// open shell rail stream. A command without a session is dropped.
func (d *Daemon) PublishCompanionCommand(cmd CompanionCommand) bool {
	if cmd.Mood == nil {
		cmd.Mood = d.companionMoodPayload()
	}
	cmd, ok := normalizeCompanionCommand(cmd)
	if !ok {
		return false
	}
	if cmd.Epoch == "" {
		cmd.Epoch = d.companionEpoch()
	}
	return d.companionCommands.publish(cmd)
}

// normalizeCompanionCommand applies the payload bounds the shell enforces
// again: TTL within 1-15 s, a quip of at most 140 code points, normalized
// priority/source/breakout tags, bounded ID strings (an overlong ID drops that
// field), and clamped additive mood payload.
func normalizeCompanionCommand(cmd CompanionCommand) (CompanionCommand, bool) {
	if cmd.SessionID == "" {
		return cmd, false
	}
	cmd.TTLms = min(max(cmd.TTLms, CompanionCommandMinTTL), CompanionCommandMaxTTL)
	switch strings.ToLower(strings.TrimSpace(cmd.Priority)) {
	case "high", "normal", "low":
		cmd.Priority = strings.ToLower(strings.TrimSpace(cmd.Priority))
	default:
		cmd.Priority = ""
	}
	cmd.Source = strings.TrimSpace(cmd.Source)
	if len(cmd.Source) > companionCommandIDLimit {
		cmd.Source = ""
	}
	switch strings.ToLower(strings.TrimSpace(cmd.Breakout)) {
	case "bleed", "roam":
		cmd.Breakout = strings.ToLower(strings.TrimSpace(cmd.Breakout))
	default:
		cmd.Breakout = ""
	}
	cmd.BreakoutTarget = strings.TrimSpace(cmd.BreakoutTarget)
	if cmd.Breakout == "" || len(cmd.BreakoutTarget) > companionCommandIDLimit {
		cmd.BreakoutTarget = ""
	}
	if cmd.Mood != nil {
		cmd.Mood = normalizeCompanionMoodPayload(cmd.Mood)
	}
	for _, id := range []*string{&cmd.Scenario, &cmd.Expression, &cmd.Gesture, &cmd.Prop, &cmd.FX, &cmd.Clip, &cmd.Section, &cmd.Overlay, &cmd.Gaze} {
		if len(*id) > companionCommandIDLimit {
			*id = ""
		}
	}
	if cmd.Pop != nil {
		pop := *cmd.Pop
		if len(pop.ID) > companionCommandIDLimit {
			pop.ID = ""
		}
		if len(pop.At) > companionCommandIDLimit {
			pop.At = ""
		}
		if pop.ID == "" {
			cmd.Pop = nil
		} else {
			cmd.Pop = &pop
		}
	}
	if runes := []rune(cmd.Quip); len(runes) > CompanionQuipMaxRunes {
		cmd.Quip = string(runes[:CompanionQuipMaxRunes])
	}
	return cmd, true
}
