package wsdashboard

import (
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"unicode/utf8"
)

// Per-view limits bound contact sheet dimensions. Keep aligned with
// frontend sequence-capture.ts and the studio.capture toolsot contract.
const (
	companionStudioCaptureQuadFrames       = 4
	companionStudioCapturePairFrames       = 6
	companionStudioCaptureSingleViewFrames = 12
)

type CompanionStudioCaptureOptions struct {
	Overlay    string
	TraceSteps *int
	TraceBones string
	HideProps  bool
	Frames     *int
	StartSec   *float64
	EndSec     *float64
	TimesSec   []float64
	View       string
	// Layered opts into the deterministic Mode D replay capture. All layered
	// fields are additive: omitted/false preserves the solo capture paths.
	Layered            bool
	LayeredEvents      []CompanionStudioLayeredInputEvent
	LayeredPreset      string
	LayeredDurationSec *float64
}

func companionStudioCaptureViewValid(view string) bool {
	switch view {
	case "", "quad", "front_side", "current", "front", "side", "top":
		return true
	}
	return false
}
func companionStudioCaptureTimeValid(n float64) bool {
	return !math.IsNaN(n) && !math.IsInf(n, 0) && n >= 0 && n <= 600
}
func ValidateCompanionStudioCaptureOptions(opts CompanionStudioCaptureOptions) (view string, multi bool, err error) {
	multi = opts.Frames != nil || opts.TimesSec != nil
	view = opts.View
	if view == "" {
		if multi {
			view = "front_side"
		} else {
			view = "quad"
		}
	}
	fail := func(message string) (string, bool, error) {
		return view, multi, fmt.Errorf("studio.capture: %s", message)
	}
	if !companionStudioCaptureViewValid(view) {
		return fail("unknown view")
	}
	if opts.Overlay != "" && opts.Overlay != "none" && opts.Overlay != "skeletal_trace" {
		return fail("unknown overlay")
	}
	if opts.TraceSteps != nil {
		if opts.Overlay != "skeletal_trace" {
			return fail("trace_steps requires skeletal_trace overlay")
		}
		if *opts.TraceSteps < 4 || *opts.TraceSteps > 24 {
			return fail("trace_steps must be an integer in 4..24")
		}
	}
	if opts.TraceBones != "" {
		if opts.Overlay != "skeletal_trace" {
			return fail("trace_bones requires skeletal_trace overlay")
		}
		if opts.TraceBones != "key" && opts.TraceBones != "full" {
			return fail("unknown trace_bones")
		}
	}
	frameLimit := companionStudioCaptureSingleViewFrames
	if view == "quad" {
		frameLimit = companionStudioCaptureQuadFrames
	}
	if view == "front_side" {
		frameLimit = companionStudioCapturePairFrames
	}
	if opts.Frames != nil && opts.TimesSec != nil {
		return fail("frames and times_sec are mutually exclusive")
	}
	if (opts.StartSec != nil || opts.EndSec != nil) && opts.Frames == nil {
		return fail("start_sec/end_sec require frames")
	}
	if opts.Frames != nil && (*opts.Frames < 2 || *opts.Frames > frameLimit) {
		return fail(fmt.Sprintf("frames must be 2..%d for view %s", frameLimit, view))
	}
	start := 0.0
	if opts.StartSec != nil {
		start = *opts.StartSec
		if !companionStudioCaptureTimeValid(start) {
			return fail("start_sec must be finite and in 0..600")
		}
	}
	if opts.EndSec != nil && (!companionStudioCaptureTimeValid(*opts.EndSec) || *opts.EndSec <= start) {
		return fail("end_sec must be finite, greater than start_sec, and at most 600")
	}
	if opts.TimesSec != nil {
		if len(opts.TimesSec) < 2 || len(opts.TimesSec) > frameLimit {
			return fail(fmt.Sprintf("times_sec must have 2..%d entries", frameLimit))
		}
		for _, n := range opts.TimesSec {
			if !companionStudioCaptureTimeValid(n) {
				return fail("times_sec entries must be finite and in 0..600")
			}
		}
	}
	if err := validateCompanionStudioLayeredOptions(opts); err != nil {
		return view, multi, err
	}
	return view, multi, nil
}

// validateCompanionStudioLayeredOptions applies the layered-only rules on top
// of the solo validation above. Layered fields require layered:true; layered
// itself is exclusive with the frames/trace inputs and caps times_sec at a
// non-decreasing sequence within the 30s simulation horizon, because the
// replayed SM/mixer/spawn state is forward-only.
func validateCompanionStudioLayeredOptions(opts CompanionStudioCaptureOptions) error {
	fail := func(message string) error { return fmt.Errorf("studio.capture: %s", message) }
	if !opts.Layered {
		if opts.LayeredEvents != nil {
			return fail("layered_events requires layered:true")
		}
		if opts.LayeredPreset != "" {
			return fail("layered_preset requires layered:true")
		}
		if opts.LayeredDurationSec != nil {
			return fail("layered_duration_sec requires layered:true")
		}
		return nil
	}
	if opts.Overlay == "skeletal_trace" || opts.TraceSteps != nil || opts.TraceBones != "" {
		return fail("layered is mutually exclusive with skeletal_trace overlay, trace_steps and trace_bones")
	}
	if opts.Frames != nil || opts.StartSec != nil || opts.EndSec != nil {
		return fail("layered is mutually exclusive with frames, start_sec and end_sec")
	}
	if opts.TimesSec == nil {
		return fail("layered requires times_sec")
	}
	maxTimes := 0.0
	for i, n := range opts.TimesSec {
		if math.IsNaN(n) || math.IsInf(n, 0) || n < 0 || n > companionStudioLayeredMaxSec {
			return fail("layered times_sec entries must be finite and in 0..30")
		}
		if i > 0 && n < opts.TimesSec[i-1] {
			return fail("layered times_sec must be non-decreasing")
		}
		maxTimes = n
	}
	effectiveDuration := maxTimes
	if opts.LayeredDurationSec != nil {
		d := *opts.LayeredDurationSec
		if math.IsNaN(d) || math.IsInf(d, 0) || d < maxTimes || d > companionStudioLayeredMaxSec {
			return fail("layered_duration_sec must be finite, at least max(times_sec) and at most 30")
		}
		effectiveDuration = d
	}
	if opts.LayeredPreset != "" && opts.LayeredPreset != "smoke" {
		return fail("layered_preset must be \"smoke\"")
	}
	if opts.LayeredEvents != nil && opts.LayeredPreset != "" {
		return fail("layered_events and layered_preset are mutually exclusive")
	}
	if len(opts.LayeredEvents) > companionStudioLayeredInputMaxEvents {
		return fail(fmt.Sprintf("layered_events must have at most %d entries", companionStudioLayeredInputMaxEvents))
	}
	for i, ev := range opts.LayeredEvents {
		if math.IsNaN(ev.AtSec) || math.IsInf(ev.AtSec, 0) || ev.AtSec < 0 || ev.AtSec > effectiveDuration {
			return fail(fmt.Sprintf("layered_events[%d].at_sec must be finite and in 0..%v", i, effectiveDuration))
		}
		kind := strings.TrimSpace(ev.Kind)
		if kind == "" || utf8.RuneCountInString(kind) > companionStudioLayeredInputKindMax {
			return fail(fmt.Sprintf("layered_events[%d].kind must be a trimmed non-empty string of at most 64 chars", i))
		}
	}
	if len(opts.LayeredEvents) > 0 {
		encoded, err := json.Marshal(opts.LayeredEvents)
		if err != nil || len(encoded) > companionStudioLayeredEventsMaxBytes {
			return fail("layered_events serialized size must be at most 64KiB")
		}
	}
	return nil
}
