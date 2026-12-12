package wslock

import (
	"context"
	"errors"
	"fmt"
)

// errUnstableSnapshot reports that process-table churn exhausted a scanner's
// retry window before it reached a stable emptiness proof.
var errUnstableSnapshot = errors.New("wslock: process table churn prevented stable emptiness proof")

// ProofChurnError classifies a failed emptiness proof as proof-only churn.
// A Unix domain scanner returns it from Fence, or from a lease's empty check,
// only when its final retry window ended unstable and all of these held: the
// supervisor leader probed Dead; no scan pass in that window observed a
// target-session member, the target process group or a tracked member;
// snapshot churn exhausting the retry budget was the only failure cause; and
// the caller's context had not expired. Every other failure keeps its own
// error and stays ambiguous.
//
// It is not an emptiness proof. A caller that preserves a payload result on it
// must keep the lock record for dead-holder reaping and must not acknowledge
// cleanup. Inspect it with errors.As; it unwraps to the generic
// unstable-snapshot error.
type ProofChurnError struct {
	// Attempts is the number of snapshot attempts in the final window.
	Attempts int
}

func (e *ProofChurnError) Error() string {
	return fmt.Sprintf("%v (supervisor dead; no domain member observed in %d attempts)", errUnstableSnapshot, e.Attempts)
}

func (e *ProofChurnError) Unwrap() error { return errUnstableSnapshot }

// contextEmptier is implemented by domains whose empty check honors the
// caller's context and reuses an earlier successful proof. A session domain
// that was once proven empty after its leader died stays empty: membership is
// closed under fork and no outside process can join the session.
type contextEmptier interface {
	emptyContext(context.Context) (bool, error)
}

// domainEmpty runs d's empty check bounded by ctx when d supports it, and
// falls back to the context-free Domain.Empty otherwise.
func domainEmpty(ctx context.Context, d Domain) (bool, error) {
	if c, ok := d.(contextEmptier); ok {
		return c.emptyContext(ctx)
	}
	return d.Empty()
}
