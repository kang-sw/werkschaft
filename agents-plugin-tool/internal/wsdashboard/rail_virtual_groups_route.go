package wsdashboard

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
)

// railVirtualGroupsRoute is the virtual groups write route (POST): one op on
// the separate virtual_groups.sqlite store. Like /rail/layout it is same-origin
// and carries view metadata only, with no execution authority. The body is
// {op, id?, name?, rid?, group?, before?, after?, confirm?}:
//
//   - create {name}: add a named group at the end.
//   - rename {id, name}: rename an existing group.
//   - delete {id, confirm?}: delete an empty group, or a non-empty group only
//     with confirm:true (returning its assigned roots home).
//   - reorder {id, before?|after?}: reorder a group among groups.
//   - assign {rid, group}: assign/move a live admitted top-level root.
//   - move {rid, group, before?|after?}: move/reorder within a group.
//   - unassign {rid}: return a root home.
//
// The answer is JSON {applied, reason?, gen}: 200 applied:true when the op
// applied (even if unchanged); 409 with a stable refusal reason (unknown,
// ended, child, unadmitted, group, name, duplicate, confirm, self); 400
// "invalid" for a malformed body/op; 503 "retry" before the index has loaded
// for an unresolved session; 500 "store" when the database failed or has a
// newer schema. gen is the persisted virtual-groups generation after the op.
// A change wakes the rail streams through railListRepoKey.
const railVirtualGroupsRoute = "/rail/virtual-groups"

// railVirtualGroupsBodyLimit bounds the route's body; group names and IDs are
// tiny compared with the layout import body.
const railVirtualGroupsBodyLimit = 16 << 10

type railVirtualGroupsReply struct {
	Applied bool   `json:"applied"`
	Reason  string `json:"reason,omitempty"`
	Gen     uint64 `json:"gen"`
}

func railVirtualGroupsStatus(reason string) int {
	switch reason {
	case "", vgNotApplied:
		return http.StatusOK
	case vgInvalid:
		return http.StatusBadRequest
	case vgRetry:
		return http.StatusServiceUnavailable
	case vgStore:
		return http.StatusInternalServerError
	}
	return http.StatusConflict
}

func (d *Daemon) handleRailVirtualGroups(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !sameOrigin(r) {
		http.Error(w, "cross-origin request refused", http.StatusForbidden)
		return
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, railVirtualGroupsBodyLimit))
	if err != nil {
		http.Error(w, "request body too large", http.StatusRequestEntityTooLarge)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	var req railVirtualGroupsRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, railVirtualGroupsReply{Reason: vgInvalid})
		return
	}
	if d.virtualGroups == nil {
		writeJSON(w, http.StatusInternalServerError, railVirtualGroupsReply{Reason: vgStore})
		return
	}
	loaded := d.index == nil || d.index.Loaded()
	facts := railVirtualFactsOf(d.railOrderedView(d.pages()), d.workspaces != nil)
	answer, err := d.virtualGroups.apply(req, facts, loaded, d.railVirtualGroupMemberRetained)
	if (answer.Reason == vgUnknown || answer.Reason == vgEnded || answer.Reason == vgChild) && d.index != nil && ValidReplyID(req.RID) {
		// Lifecycle actions (reopen/unhide) can land inside Index.drain's
		// cooldown; reread the involved row synchronously before failing 409.
		d.index.reread(req.RID)
		loaded = d.index.Loaded()
		facts = railVirtualFactsOf(d.railOrderedView(d.pages()), d.workspaces != nil)
		answer, err = d.virtualGroups.apply(req, facts, loaded, d.railVirtualGroupMemberRetained)
	}
	if err != nil {
		fmt.Fprintf(d.log, "dashboard: rail virtual groups %s: %v\n", req.Op, err)
	}
	if answer.Changed && err == nil {
		if d.broker != nil {
			d.broker.wake(railListRepoKey)
		}
	}
	reply := railVirtualGroupsReply{Applied: answer.Reason == "" && err == nil, Reason: answer.Reason, Gen: answer.Gen}
	if err != nil && reply.Reason == "" {
		reply.Reason = vgStore
	}
	writeJSON(w, railVirtualGroupsStatus(reply.Reason), reply)
}
