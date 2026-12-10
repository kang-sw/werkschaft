package mcp

// A board explorer is the read-only leaf child whiteboard.explore spawns
// from the whiteboard-explore playbook. Its key directory carries a marker
// naming the spawning top-level lead's key, written by the explore handler's
// playbook Bind right after the child key is minted and before the key is
// handed out. The marker admits exactly whiteboardExplorerTools against that
// lead's board (whiteboardToolAccess): whiteboard.query as a non-touching
// snapshot read (no seen marks, no knob writes, no idle-lease renewal) and
// whiteboard.read_referenced. A system-prompt marker alone grants nothing.
//
// Like the sub-lead marker (session_sublead.go), the file sits outside
// recordParts, so key.json rewrites never drop it, and an older daemon never
// opens it.
const boardExplorerMarkerName = "board-explorer.json"

const (
	whiteboardExploreTool        = "whiteboard.explore"
	whiteboardReadReferencedTool = "whiteboard.read_referenced"
	// whiteboardExplorePlaybook is the explorer's playbook stem and tier role.
	whiteboardExplorePlaybook = "whiteboard-explore"
)

// boardExplorerMarker is the marker file's shape.
type boardExplorerMarker struct {
	// BoardKey is the spawning top-level lead's ws session key.
	BoardKey string `json:"board_key"`
}

// isBoardExplorerTool reports the tools a marked board explorer may call
// against its lead's board; every other caller is refused them.
func isBoardExplorerTool(name string) bool {
	return name == "whiteboard.query" || name == whiteboardReadReferencedTool
}
