package main

import (
	"encoding/json"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wslock"
	"github.com/kang-sw/devenv/internal/wslockremote"
	"testing"
)

func TestRemoteWorkerQueueEvidenceAndWakeRelay(t *testing.T) {
	r := &remoteRun{queueID: "opaque-root", start: wslockremote.Control{Lane: "default", QueueID: "opaque-root", CapacityKnown: true}, declaredLanes: map[string]wslock.DeclaredLane{"default": {Capacity: 6}}}
	for _, m := range []wslockremote.Control{r.stateControl("running", nil, ""), r.exitControl(0)} {
		if m.QueueID != "opaque-root" || !m.CapacityKnown || m.Lane != "default" {
			t.Fatal(m)
		}
	}
	w := &lockWakes{body: wsdashboard.LockWakeBody{Profile: "builder", Lane: "default"}, changed: make(chan struct{}, 1)}
	w.remote("queued", r.stateControl("queued", nil, ""))
	w.remote("running", wslockremote.Control{State: "running"})
	var got struct {
		QueueID       string                         `json:"queue_id"`
		CapacityKnown bool                           `json:"capacity_known"`
		DeclaredLanes map[string]wslock.DeclaredLane `json:"declared_lanes"`
	}
	if err := json.Unmarshal(w.body.Remote, &got); err != nil {
		t.Fatal(err)
	}
	if got.QueueID != "opaque-root" || !got.CapacityKnown || got.DeclaredLanes["default"].Capacity != 6 {
		t.Fatalf("%s", w.body.Remote)
	}
}
