package wsdashboard

import "github.com/kang-sw/devenv/internal/wspricing"

// GET /rail/usage/heatmap returns all harnesses so the grid can switch
// harness locally while its five cards stay scoped to the same model.
// An omitted model selects all models. A missing harness has zero usage.
type heatmapResponse struct {
	HourlyStart int64                     `json:"hourlyStart"`
	BucketMs    int64                     `json:"bucketMs"`
	HourlyCount int                       `json:"hourlyCount"`
	Pricing     wspricing.Metadata        `json:"pricing"`
	Harnesses   map[string]heatmapHarness `json:"harnesses"`
}

type heatmapHarness struct {
	Hourly  []heatmapHour                       `json:"hourly"`
	Rolling map[string]tokenMatrixRollingWindow `json:"rolling"`
}

// Offset uses the history UTC grid. Only this endpoint carries priced
// hours, leaving the history tuple and its six fields unchanged.
type heatmapHour struct {
	Offset int `json:"offset"`
	tokenMatrixTotals
}
