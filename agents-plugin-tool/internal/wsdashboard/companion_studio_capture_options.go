package wsdashboard

import (
	"fmt"
	"math"
)

type CompanionStudioCaptureOptions struct {
	HideProps bool
	Frames    *int
	StartSec  *float64
	EndSec    *float64
	TimesSec  []float64
	View      string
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
	cap := 12
	if view == "quad" {
		cap = 4
	}
	if view == "front_side" {
		cap = 6
	}
	if opts.Frames != nil && opts.TimesSec != nil {
		return fail("frames and times_sec are mutually exclusive")
	}
	if (opts.StartSec != nil || opts.EndSec != nil) && opts.Frames == nil {
		return fail("start_sec/end_sec require frames")
	}
	if opts.Frames != nil && (*opts.Frames < 2 || *opts.Frames > cap) {
		return fail(fmt.Sprintf("frames must be 2..%d for view %s", cap, view))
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
		if len(opts.TimesSec) < 2 || len(opts.TimesSec) > cap {
			return fail(fmt.Sprintf("times_sec must have 2..%d entries", cap))
		}
		for _, n := range opts.TimesSec {
			if !companionStudioCaptureTimeValid(n) {
				return fail("times_sec entries must be finite and in 0..600")
			}
		}
	}
	return view, multi, nil
}
