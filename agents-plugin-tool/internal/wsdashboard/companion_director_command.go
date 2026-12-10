package wsdashboard

import (
	"encoding/json"
	"regexp"
	"slices"
	"strings"
)

// companionFence matches a reply wrapped in one Markdown code fence.
var companionFence = regexp.MustCompile("(?s)^```(?:json)?\\s*\\n(.*)\\n```$")

type companionDirectorOutcome uint8

const (
	companionDirectorDiscarded companionDirectorOutcome = iota
	companionDirectorCommand
	companionDirectorNoop
)

// parseCompanionDirectorReply validates one fenced or bare JSON reply.
// Empty actions are a deliberate noop; invalid named actions are discarded.
func parseCompanionDirectorReply(reply string, allowed map[string][]string, cat *companionDirectorCatalog) (CompanionCommand, companionDirectorOutcome) {
	reply = strings.TrimSpace(reply)
	if len(reply) > companionReplyLimit {
		return CompanionCommand{}, companionDirectorDiscarded
	}
	if m := companionFence.FindStringSubmatch(reply); m != nil {
		reply = strings.TrimSpace(m[1])
	}
	var in struct {
		Clip           string          `json:"clip"`
		Section        string          `json:"section"`
		Overlay        string          `json:"overlay"`
		Gaze           string          `json:"gaze"`
		Pop            json.RawMessage `json:"pop"`
		Noop           bool            `json:"noop"`
		SessionID      *string         `json:"sessionId"`
		Scenario       string          `json:"scenario"`
		Expression     string          `json:"expression"`
		Gesture        string          `json:"gesture"`
		Prop           string          `json:"prop"`
		FX             string          `json:"fx"`
		Quip           string          `json:"quip"`
		Breakout       string          `json:"breakout"`
		BreakoutTarget string          `json:"breakout_target"`
		TTLms          *int            `json:"ttl_ms"`
	}
	dec := json.NewDecoder(strings.NewReader(reply))
	dec.DisallowUnknownFields()
	if !strings.HasPrefix(reply, "{") || dec.Decode(&in) != nil {
		return CompanionCommand{}, companionDirectorDiscarded
	}
	if strings.TrimSpace(reply[dec.InputOffset():]) != "" {
		return CompanionCommand{}, companionDirectorDiscarded // trailing data, closing delimiters included
	}
	if in.Noop || (in.Clip == "" && in.Section == "" && in.Overlay == "" && in.Gaze == "" &&
		in.Scenario == "" && in.Expression == "" && in.Gesture == "" && in.Prop == "" &&
		in.FX == "" && in.Quip == "" && in.Breakout == "" && !companionDirectorPopPresent(in.Pop)) {
		return CompanionCommand{}, companionDirectorNoop
	}
	pick := func(field, id string) string {
		if id != "" && slices.Contains(allowed[field], id) {
			return id
		}
		return ""
	}
	quip := strings.Join(strings.Fields(in.Quip), " ")
	if runes := []rune(quip); len(runes) > CompanionQuipMaxRunes {
		quip = string(runes[:CompanionQuipMaxRunes])
	}
	breakout := strings.ToLower(strings.TrimSpace(in.Breakout))
	if breakout != "bleed" && breakout != "roam" {
		breakout = ""
	}
	breakoutTarget := strings.TrimSpace(in.BreakoutTarget)
	if breakout == "" || len(breakoutTarget) > companionCommandIDLimit {
		breakoutTarget = ""
	}
	cmd := CompanionCommand{
		Scenario:       pick("scenario", in.Scenario),
		Expression:     pick("expression", in.Expression),
		Gesture:        pick("gesture", in.Gesture),
		Prop:           pick("prop", in.Prop),
		FX:             pick("fx", in.FX),
		Quip:           quip,
		Breakout:       breakout,
		BreakoutTarget: breakoutTarget,
		TTLms:          companionDefaultTTL,
	}
	body, hasClip := cat.clip(in.Clip)
	if hasClip {
		cmd.Clip = in.Clip
		cmd.Scenario = ""
		if !strings.HasPrefix(cmd.Gesture, "phone_") {
			cmd.Gesture = ""
		}
		for _, section := range body.Sections {
			if section.Name == in.Section {
				cmd.Section = in.Section
				break
			}
		}
	}
	if overlay, ok := cat.clip(in.Overlay); ok && overlay.Mask != "full" {
		cmd.Overlay = in.Overlay
		if !hasClip {
			body = overlay
		}
	}
	if slices.Contains(companionDirectorGazes, in.Gaze) {
		cmd.Gaze = in.Gaze
	}
	if pop := companionDirectorPop(in.Pop); pop != nil && cat.popAllowed(pop.ID) {
		if !slices.Contains(companionPopAnchors, pop.At) {
			pop.At = ""
		}
		cmd.Pop = pop
	}
	if (cmd.Clip != "" || cmd.Overlay != "") && !body.Loop && body.DurationMs > 0 {
		span := body.DurationMs
		if cmd.Section != "" {
			for _, section := range body.Sections {
				if section.Name == cmd.Section {
					span = section.EndMs - section.StartMs
					break
				}
			}
		}
		if span > 0 {
			cmd.TTLms = span
		}
	}
	if in.TTLms != nil {
		cmd.TTLms = *in.TTLms
	}
	cmd.TTLms = min(max(cmd.TTLms, CompanionCommandMinTTL), CompanionCommandMaxTTL)
	if cmd.Clip == "" && cmd.Overlay == "" && cmd.Gaze == "" && cmd.Pop == nil && cmd.Scenario == "" && cmd.Expression == "" && cmd.Gesture == "" && cmd.Prop == "" && cmd.FX == "" && cmd.Quip == "" && cmd.Breakout == "" {
		return CompanionCommand{}, companionDirectorDiscarded
	}
	return cmd, companionDirectorCommand
}

// companionDirectorPop accepts either shorthand or a lenient object.
func companionDirectorPop(raw json.RawMessage) *CompanionPop {
	var id string
	if json.Unmarshal(raw, &id) == nil {
		if id == "" {
			return nil
		}
		return &CompanionPop{ID: id}
	}
	var object struct {
		ID json.RawMessage `json:"id"`
		At json.RawMessage `json:"at"`
	}
	if json.Unmarshal(raw, &object) != nil || json.Unmarshal(object.ID, &id) != nil || id == "" {
		return nil
	}
	pop := &CompanionPop{ID: id}
	// An invalid anchor falls back to the preset without dropping a valid ID.
	_ = json.Unmarshal(object.At, &pop.At)
	return pop
}

// Empty strings/null are absent; any other pop value is an attempted action.
func companionDirectorPopPresent(raw json.RawMessage) bool {
	if len(raw) == 0 || string(raw) == "null" || string(raw) == "\"\"" {
		return false
	}
	return true
}
