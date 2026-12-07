package wsremote

import (
	"testing"
	"time"
)

func TestRoomControlChainedReplay(t *testing.T) {
	for _, action := range []string{"reset_hops", "resume"} {
		for _, ingress := range []string{"device", "mesh"} {
			t.Run(action+"/"+ingress, func(t *testing.T) {
				f := newRoomStoreFixture(t)
				m := testRoomManifest("room:replay-control", 1, "slot-a", RoomFanoutDaemon)
				if err := f.s.UpsertRoomManifest("slot-a", m); err != nil {
					t.Fatal(err)
				}
				a := RoomControl{ConvID: m.ConvID, ControlID: "control-a", Action: action, Manifest: m}
				apply := func(c RoomControl) {
					t.Helper()
					var err error
					if ingress == "device" {
						err = f.s.ApplyRoomControl("slot-a", c)
					} else {
						err = f.s.AdmitRoomControl("host_beta", c)
					}
					if err != nil {
						t.Fatal(err)
					}
				}
				// Resume must first win LWW on the device path.
				a.Manifest.ManifestRev = 2
				apply(a)
				b := RoomControl{ConvID: m.ConvID, ControlID: "control-b", Action: "reset_hops", Manifest: a.Manifest}
				apply(b)
				for _, reopen := range []bool{false, true} {
					if reopen {
						f.reopen(t)
					}
					f.s.mu.Lock()
					st := f.s.rooms.manifests[m.ConvID]
					st.HopCount = 7
					if err := f.s.roomWrite(&st, nil, nil, nil); err != nil {
						t.Fatal(err)
					}
					f.s.mu.Unlock()
					openTestRoomBreaker(f.s, m.ConvID)
					before := roomOpenBreakers(f.s, m.ConvID)
					// Exercise both ingress paths for the same processed ID.
					apply(a)
					if err := f.s.ApplyRoomControl("slot-a", a); err != nil {
						t.Fatal(err)
					}
					if err := f.s.AdmitRoomControl("host_beta", a); err != nil {
						t.Fatal(err)
					}
					got := f.s.rooms.manifests[m.ConvID]
					if got.HopCount != 7 || got.ResetEventID != b.ControlID || roomOpenBreakers(f.s, m.ConvID) != before {
						t.Fatalf("reopen=%v replay changed guard: %+v", reopen, got)
					}
				}
			})
		}
	}
}

func TestRoomControlRetentionSurvivesCap(t *testing.T) {
	f := newRoomStoreFixture(t)
	f.s.mu.Lock()
	defer f.s.mu.Unlock()
	for i := 0; i <= roomEventCap; i++ {
		id := time.Unix(int64(i), 0).String()
		f.s.rooms.events[id] = roomEventRow{OriginEventID: id, CreatedAt: f.now}
	}
	f.s.rooms.events["control"] = roomEventRow{OriginEventID: "control", Role: "control", CreatedAt: f.now.Add(-6 * 24 * time.Hour)}
	for _, id := range f.s.roomEventRetentionCandidates() {
		if id == "control" {
			t.Fatal("control evicted inside replay window")
		}
	}
	f.now = f.now.Add(2 * 24 * time.Hour)
	found := false
	for _, id := range f.s.roomEventRetentionCandidates() {
		if id == "control" {
			found = true
		}
	}
	if !found {
		t.Fatal("expired control retained")
	}
}
