package wsdashboard

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"strings"
	"unicode/utf8"
)

// Bounded limits for the opt-in layered (Mode D replay) studio.capture
// contract. Simulation time is capped at 30s so a replay is at most 600
// fixed 50ms ticks; the recorded timeline is capped at 256 events / 64 KiB
// serialized JSON and the injected input at 64 events.
const (
	companionStudioLayeredMaxSec         = 30.0
	companionStudioLayeredInputMaxEvents = 64
	companionStudioLayeredMaxEvents      = 256
	companionStudioLayeredEventsMaxBytes = 64 << 10
	companionStudioLayeredErrorMaxBytes  = 1024
	companionStudioLayeredStringMaxRunes = 256
	companionStudioLayeredInputKindMax   = 64
)

// CompanionStudioLayeredInputEvent is one injected replay event. Payload, when
// present, is a JSON object preserved verbatim into the SSE command.
type CompanionStudioLayeredInputEvent struct {
	AtSec   float64        `json:"at_sec"`
	Kind    string         `json:"kind"`
	Payload map[string]any `json:"payload,omitempty"`
}

// CompanionStudioLayeredEvent is one recorded replay timeline entry. Fields
// are the flat union of the layer/fade/mark/spawn variants; inapplicable
// fields stay empty so the wire form carries only the variant's keys.
type CompanionStudioLayeredEvent struct {
	TSec    float64        `json:"t_sec"`
	Type    string         `json:"type"`
	Lane    string         `json:"lane,omitempty"`
	Clip    string         `json:"clip,omitempty"`
	Action  string         `json:"action,omitempty"`
	Seq     *int64         `json:"seq,omitempty"`
	Phase   string         `json:"phase,omitempty"`
	Weight  *float64       `json:"weight,omitempty"`
	Mark    string         `json:"mark,omitempty"`
	Payload map[string]any `json:"payload,omitempty"`
	ID      string         `json:"id,omitempty"`
	Kind    string         `json:"kind,omitempty"`
	AssetID string         `json:"asset_id,omitempty"`
	Anchor  string         `json:"anchor,omitempty"`
	TTLMs   *int64         `json:"ttl_ms,omitempty"`
}

// companionStudioLayeredHorizon is the simulation horizon for a validated
// layered request: the explicit layered_duration_sec, else max(times_sec)
// (times_sec is non-decreasing once validated, so its last entry is the max).
func companionStudioLayeredHorizon(opts CompanionStudioCaptureOptions) float64 {
	if opts.LayeredDurationSec != nil {
		return *opts.LayeredDurationSec
	}
	if len(opts.TimesSec) == 0 {
		return 0
	}
	return opts.TimesSec[len(opts.TimesSec)-1]
}

func companionStudioLayeredStringBounded(s string) bool {
	return utf8.RuneCountInString(s) <= companionStudioLayeredStringMaxRunes
}

// validateCompanionStudioLayeredTimeline checks the recorded events against
// the bounded timeline contract: at most 256 entries, finite non-decreasing
// timestamps within [0, horizon], and the per-variant required fields.
func validateCompanionStudioLayeredTimeline(events []CompanionStudioLayeredEvent, horizon float64) error {
	if len(events) > companionStudioLayeredMaxEvents {
		return fmt.Errorf("layered_events must have at most %d entries", companionStudioLayeredMaxEvents)
	}
	prev := 0.0
	for i, ev := range events {
		fail := func(msg string) error {
			return fmt.Errorf("layered_events[%d]: %s", i, msg)
		}
		if math.IsNaN(ev.TSec) || math.IsInf(ev.TSec, 0) || ev.TSec < 0 || ev.TSec > horizon {
			return fail(fmt.Sprintf("t_sec must be finite and in 0..%v", horizon))
		}
		if i > 0 && ev.TSec < prev {
			return fail("t_sec must be non-decreasing")
		}
		prev = ev.TSec
		for _, s := range []string{ev.Lane, ev.Clip, ev.Action, ev.Phase, ev.Mark, ev.ID, ev.Kind, ev.AssetID, ev.Anchor} {
			if !companionStudioLayeredStringBounded(s) {
				return fail("string field too long")
			}
		}
		if ev.Seq != nil && *ev.Seq < 0 {
			return fail("seq must be >= 0")
		}
		if ev.TTLMs != nil && *ev.TTLMs < 0 {
			return fail("ttl_ms must be >= 0")
		}
		// Fields outside the variant must stay empty.
		stray := func(allowed ...string) bool {
			present := map[string]bool{
				"lane": ev.Lane != "", "clip": ev.Clip != "", "action": ev.Action != "",
				"seq": ev.Seq != nil, "phase": ev.Phase != "", "weight": ev.Weight != nil,
				"mark": ev.Mark != "", "payload": ev.Payload != nil, "id": ev.ID != "",
				"kind": ev.Kind != "", "asset_id": ev.AssetID != "", "anchor": ev.Anchor != "",
				"ttl_ms": ev.TTLMs != nil,
			}
			for name, on := range present {
				if !on {
					continue
				}
				ok := false
				for _, a := range allowed {
					if a == name {
						ok = true
						break
					}
				}
				if !ok {
					return true
				}
			}
			return false
		}
		switch ev.Type {
		case "layer":
			if ev.Lane == "" || ev.Clip == "" {
				return fail("layer requires lane and clip")
			}
			if ev.Action != "enter" && ev.Action != "exit" && ev.Action != "change" {
				return fail("layer action must be enter, exit or change")
			}
			if stray("lane", "clip", "action", "seq") {
				return fail("layer event has fields outside its variant")
			}
		case "fade":
			if ev.Lane == "" || ev.Clip == "" {
				return fail("fade requires lane and clip")
			}
			if ev.Phase != "in" && ev.Phase != "out" && ev.Phase != "crossfade" {
				return fail("fade phase must be in, out or crossfade")
			}
			if ev.Weight == nil || math.IsNaN(*ev.Weight) || math.IsInf(*ev.Weight, 0) || *ev.Weight < 0 || *ev.Weight > 1 {
				return fail("fade requires weight in 0..1")
			}
			if stray("lane", "clip", "phase", "weight") {
				return fail("fade event has fields outside its variant")
			}
		case "mark":
			if ev.Clip == "" || ev.Mark == "" {
				return fail("mark requires clip and mark")
			}
			if stray("lane", "clip", "mark", "payload") {
				return fail("mark event has fields outside its variant")
			}
		case "spawn":
			if ev.ID == "" {
				return fail("spawn requires id")
			}
			if ev.Action != "spawn" && ev.Action != "despawn" {
				return fail("spawn action must be spawn or despawn")
			}
			if ev.Seq == nil {
				return fail("spawn requires seq")
			}
			if stray("id", "action", "kind", "asset_id", "anchor", "seq", "ttl_ms") {
				return fail("spawn event has fields outside its variant")
			}
		default:
			return fail("unknown type")
		}
	}
	return nil
}

// parseCompanionStudioLayeredEvents decodes the multipart layered_events part
// (a JSON array) and validates it against the bounded timeline contract.
func parseCompanionStudioLayeredEvents(raw string, horizon float64) ([]CompanionStudioLayeredEvent, error) {
	trimmed := strings.TrimSpace(raw)
	if !strings.HasPrefix(trimmed, "[") {
		return nil, fmt.Errorf("layered_events must be a JSON array")
	}
	dec := json.NewDecoder(bytes.NewReader([]byte(trimmed)))
	dec.DisallowUnknownFields()
	var events []CompanionStudioLayeredEvent
	if err := dec.Decode(&events); err != nil {
		return nil, fmt.Errorf("invalid layered_events: %w", err)
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return nil, fmt.Errorf("invalid layered_events: trailing data")
	}
	if err := validateCompanionStudioLayeredTimeline(events, horizon); err != nil {
		return nil, err
	}
	return events, nil
}

// copyCompanionStudioLayeredEvents deep-copies timeline events, including
// nested mark payloads and pointer fields, so stored metadata snapshots can
// never alias (or be mutated through) a result handed to a caller.
func copyCompanionStudioLayeredEvents(in []CompanionStudioLayeredEvent) []CompanionStudioLayeredEvent {
	if in == nil {
		return nil
	}
	out := make([]CompanionStudioLayeredEvent, len(in))
	for i, ev := range in {
		cp := ev
		if ev.Seq != nil {
			v := *ev.Seq
			cp.Seq = &v
		}
		if ev.Weight != nil {
			v := *ev.Weight
			cp.Weight = &v
		}
		if ev.TTLMs != nil {
			v := *ev.TTLMs
			cp.TTLMs = &v
		}
		if ev.Payload != nil {
			if m, ok := companionStudioCopyJSONValue(ev.Payload).(map[string]any); ok {
				cp.Payload = m
			}
		}
		out[i] = cp
	}
	return out
}

func companionStudioCopyJSONValue(v any) any {
	switch value := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(value))
		for k, item := range value {
			out[k] = companionStudioCopyJSONValue(item)
		}
		return out
	case []any:
		out := make([]any, len(value))
		for i, item := range value {
			out[i] = companionStudioCopyJSONValue(item)
		}
		return out
	default:
		return v
	}
}
