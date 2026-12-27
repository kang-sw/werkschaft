package wsagent

import "github.com/kang-sw/devenv/internal/wsinbox"

// BoardRouter shares the whiteboard.execute reservation with page admission.
// The runner pins the Lead until settlement. No store or runner lock crosses
// the model turn.
type BoardRouter interface {
	ReserveBoardRoute(BoardRouteRequest) (BoardRouteExecution, error)
	// BoundBoardSidecar revalidates an ordinary executor marker for transcript access.
	BoundBoardSidecar(boardKey, childKey string) bool
}

// BoardRouteRequest carries the original stamped input. Input.ID() is both
// the request ID and the floor for board provenance. Only pre-routed decisions
// supply Checkpoint, which saves verified partial commits for crash recovery.
// A direct request is read-only unless it explicitly asks for housekeeping.
type BoardRouteRequest struct {
	BoardKey   string
	Input      wsinbox.Record
	ReadOnly   bool
	Checkpoint func(report string) error
}

// BoardRouteExecution owns one reservation. Bind installs a private marker
// for one executor before the worker starts.
// Finish seals apply and returns the verified report and whether the execution
// completed cleanly (status completed or noop, with no failed or partial
// intents) before Release permits a new writer. Release is required even if
// admission or launch fails.
type BoardRouteExecution interface {
	Bind(childKey string) error
	Prompt() string
	Finish(TurnResult) (report string, clean bool)
	Release()
}
