//go:build linux || darwin

package wslock

import (
	"context"
	"time"
)

// A deadline-only context lets injected clocks exercise admission arithmetic.
type proofDeadlineContext struct {
	context.Context
	end time.Time
}

func (c proofDeadlineContext) Deadline() (time.Time, bool) { return c.end, true }
