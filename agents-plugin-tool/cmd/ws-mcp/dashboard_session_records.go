package main

import "github.com/kang-sw/devenv/internal/mcp"

// One registry spans caller cache roots while each server retains its own
// environment, board owner and do-state bindings.
func newDaemonSessionRecords(boards *mcp.WhiteboardStores) (*mcp.SessionRecordCaches, *mcp.DashboardSessionSource) {
	records := mcp.NewSessionRecordCaches()
	src := mcp.NewDashboardSessionSource(boards)
	src.ShareSessionRecords(records)
	return records, src
}
