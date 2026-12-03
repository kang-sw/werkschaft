package mcp

func noteTools() []map[string]any {
	return generatedToolDefsByNames("note.write", "note.erase", "note.mute", "note.unmute", "note.query")
}
