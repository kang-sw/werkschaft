package wsdashboard

import (
	"fmt"
	"math"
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
	return view, multi, nil
}
