package wsdashboard

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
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

const (
	CompanionCommandMinTTL  = 1000
	CompanionCommandMaxTTL  = 15000
	CompanionQuipMaxRunes   = 140
	companionCommandEvent   = "companion-command"
	companionCommandIDLimit = 64
)

// companionCommandHub keeps the newest published command. A newer command
// replaces an older one, so a stream that falls behind sends only the newest
// (the shell would replace the older one anyway). A stream sends only what
// was published after it connected.
type companionCommandHub struct {
	seqCounter atomic.Int64
	mu         sync.Mutex
	seq        uint64
	payload    []byte
	wake       chan struct{}
}

// current returns the newest sequence, its payload, and the channel closed
// by the next publish.
func (h *companionCommandHub) current() (uint64, []byte, <-chan struct{}) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.wake == nil {
		h.wake = make(chan struct{})
	}
	return h.seq, h.payload, h.wake
}

func (h *companionCommandHub) publish(payload []byte) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.seq++
	h.payload = payload
	if h.wake != nil {
		close(h.wake)
	}
	h.wake = make(chan struct{})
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
	if cmd.Seq <= 0 {
		cmd.Seq = d.companionCommands.seqCounter.Add(1)
	}
	payload, err := json.Marshal(cmd)
	if err != nil {
		return false
	}
	d.companionCommands.publish(payload)
	return true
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
	for _, id := range []*string{&cmd.Scenario, &cmd.Expression, &cmd.Gesture, &cmd.Prop, &cmd.FX} {
		if len(*id) > companionCommandIDLimit {
			*id = ""
		}
	}
	if runes := []rune(cmd.Quip); len(runes) > CompanionQuipMaxRunes {
		cmd.Quip = string(runes[:CompanionQuipMaxRunes])
	}
	return cmd, true
}
