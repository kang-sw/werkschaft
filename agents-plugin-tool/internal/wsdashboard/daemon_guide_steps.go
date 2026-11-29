package wsdashboard

import (
	"strings"
	"unicode/utf8"
)

// Guide hybrid tutorial script: optional, additive fields of ws/daemon.highlight.
// A show request may carry per-step reflex text (after_click_message,
// off_target_message, next_prep_message), button labels (next_label,
// finish_label), an interaction mode, and a static steps[] script the client
// advances at 0ms with no model round-trip. A request without any of them is
// the original single-step highlight and sends the bridge exactly the params
// it always did.
const (
	daemonHighlightLabelMaxRunes = 40
	daemonHighlightMaxSteps      = 12
	daemonHighlightInteractNext  = "next"
	daemonHighlightInteractClick = "click"
)

var daemonHighlightInteractions = map[string]bool{daemonHighlightInteractNext: true, daemonHighlightInteractClick: true}

// DaemonHighlightStep is one static step of a steps[] script. The target is
// either Target or one flat Ref/Selector/Text shorthand; Message (or its alias
// Label) is the step's guide comment.
type DaemonHighlightStep struct {
	Target            *DaemonHighlightTarget `json:"target,omitempty"`
	Ref               string                 `json:"ref,omitempty"`
	Selector          string                 `json:"selector,omitempty"`
	Text              string                 `json:"text,omitempty"`
	Message           string                 `json:"message,omitempty"`
	Label             string                 `json:"label,omitempty"`
	Style             string                 `json:"style,omitempty"`
	Interaction       string                 `json:"interaction,omitempty"`
	NextLabel         string                 `json:"next_label,omitempty"`
	AfterClickMessage string                 `json:"after_click_message,omitempty"`
	OffTargetMessage  string                 `json:"off_target_message,omitempty"`
	NextPrepMessage   string                 `json:"next_prep_message,omitempty"`
	FinishLabel       string                 `json:"finish_label,omitempty"`
	IsFinal           bool                   `json:"is_final,omitempty"`
}

// guideStepFields are the per-step options shared by the top-level request
// (single step, or the defaults of a script) and each steps[] entry.
type guideStepFields struct {
	Interaction, NextLabel, AfterClick, OffTarget, NextPrep, FinishLabel string
	IsFinal                                                              bool
}

func (r DaemonHighlightRequest) stepFields() guideStepFields {
	return guideStepFields{r.Interaction, r.NextLabel, r.AfterClickMessage, r.OffTargetMessage, r.NextPrepMessage, r.FinishLabel, r.IsFinal}
}

// hasGuideExtras reports whether the request uses any field added by the
// hybrid guide script (clear and clear_all refuse them).
func (r DaemonHighlightRequest) hasGuideExtras() bool {
	return len(r.Steps) > 0 || r.stepFields() != (guideStepFields{})
}

func guideMessage(d *Daemon, name, s string) (string, error) {
	if utf8.RuneCountInString(s) > daemonHighlightCommentMaxRunes {
		return "", guideInvalid("%s exceeds %d characters", name, daemonHighlightCommentMaxRunes)
	}
	return d.redactDaemonSecrets(strings.TrimSpace(stripGuideControls(s, true))), nil
}

func guideLabel(d *Daemon, name, s string) (string, error) {
	if utf8.RuneCountInString(s) > daemonHighlightLabelMaxRunes {
		return "", guideInvalid("%s exceeds %d characters", name, daemonHighlightLabelMaxRunes)
	}
	return d.redactDaemonSecrets(strings.TrimSpace(stripGuideControls(s, false))), nil
}

// put validates one optional step field and stores it in out when non-empty.
func (f guideStepFields) put(d *Daemon, out map[string]any) error {
	inter := strings.ToLower(strings.TrimSpace(f.Interaction))
	if inter != "" {
		if !daemonHighlightInteractions[inter] {
			return guideInvalid("invalid interaction %q (allowed: next, click)", f.Interaction)
		}
		out["interaction"] = inter
	}
	for _, m := range []struct{ key, val string }{{"after_click_message", f.AfterClick}, {"off_target_message", f.OffTarget}, {"next_prep_message", f.NextPrep}} {
		v, err := guideMessage(d, m.key, m.val)
		if err != nil {
			return err
		}
		if v != "" {
			out[m.key] = v
		}
	}
	for _, l := range []struct{ key, val string }{{"next_label", f.NextLabel}, {"finish_label", f.FinishLabel}} {
		v, err := guideLabel(d, l.key, l.val)
		if err != nil {
			return err
		}
		if v != "" {
			out[l.key] = v
		}
	}
	if f.IsFinal {
		out["is_final"] = true
	}
	return nil
}

// highlightSteps validates a steps[] script and returns the bridge steps plus
// the pinned tab. Top-level step fields are defaults for steps that omit them;
// finish_label and is_final may only close the script (its last step).
func (d *Daemon) highlightSteps(tabID, defStyle string, req DaemonHighlightRequest) ([]map[string]any, string, error) {
	if req.Target != nil || req.Comment != "" {
		return nil, "", guideInvalid("steps replaces target and comment; give each step its own target and message")
	}
	if len(req.Steps) > daemonHighlightMaxSteps {
		return nil, "", guideInvalid("steps holds at most %d entries", daemonHighlightMaxSteps)
	}
	def := req.stepFields()
	out := make([]map[string]any, 0, len(req.Steps))
	for i, st := range req.Steps {
		last := i == len(req.Steps)-1
		t := st.Target
		if flat := (DaemonHighlightTarget{Ref: st.Ref, Selector: st.Selector, Text: st.Text}); flat != (DaemonHighlightTarget{}) {
			if t != nil {
				return nil, "", guideInvalid("steps[%d] takes target or one of ref, selector, text, not both", i)
			}
			t = &flat
		}
		target, _, pinned, err := d.highlightTarget(tabID, t)
		if err != nil {
			return nil, "", err
		}
		tabID = pinned
		style := strings.ToLower(strings.TrimSpace(st.Style))
		if style == "" {
			style = defStyle
		}
		if !daemonHighlightStyles[style] {
			return nil, "", guideInvalid("steps[%d] has invalid style %q (allowed: spotlight, pulse, ring)", i, st.Style)
		}
		f := guideStepFields{st.Interaction, st.NextLabel, st.AfterClickMessage, st.OffTargetMessage, st.NextPrepMessage, st.FinishLabel, st.IsFinal}
		if (f.FinishLabel != "" || f.IsFinal) && !last {
			return nil, "", guideInvalid("steps[%d]: finish_label and is_final belong on the last step", i)
		}
		for _, p := range []struct {
			dst *string
			src string
		}{
			{&f.Interaction, def.Interaction}, {&f.NextLabel, def.NextLabel}, {&f.AfterClick, def.AfterClick},
			{&f.OffTarget, def.OffTarget}, {&f.NextPrep, def.NextPrep},
		} {
			if *p.dst == "" {
				*p.dst = p.src
			}
		}
		if last {
			if f.FinishLabel == "" {
				f.FinishLabel = def.FinishLabel
			}
			f.IsFinal = f.IsFinal || def.IsFinal
		}
		step := map[string]any{"target": target, "style": style}
		msg := st.Message
		if msg == "" {
			msg = st.Label
		}
		if m, err := guideMessage(d, "steps message", msg); err != nil {
			return nil, "", err
		} else if m != "" {
			step["message"] = m
		}
		if err := f.put(d, step); err != nil {
			return nil, "", err
		}
		out = append(out, step)
	}
	return out, tabID, nil
}
