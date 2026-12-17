package wsagent

const degenerationMarker = "[degeneration_aborted: output truncated]"

// A trip belongs to one stream segment. Only the diagnostic sent to a
// parent may include sample. Never serialize it as an event or turn error.
type degenerationTrip struct {
	signal string
	bytes  int
	sample string
}
