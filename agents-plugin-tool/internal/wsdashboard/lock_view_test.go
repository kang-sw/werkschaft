package wsdashboard

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/kang-sw/devenv/internal/wslock"
	"github.com/kang-sw/devenv/internal/wslockhistory"
	"github.com/kang-sw/devenv/internal/wslockview"
)

func slotKeys(slots []lockSlotView) []string {
	keys := make([]string, len(slots))
	for i, s := range slots {
		keys[i] = s.Key
	}
	return keys
}

func hostSlotsByID(hosts []lockHostView, id string) []lockSlotView {
	for _, h := range hosts {
		if h.ID == id {
			return h.Slots
		}
	}
	return nil
}

func TestLockViewIdleIncludesDefaultAndConfiguredEffectiveCapacities(t *testing.T) {
	d, p, _, root := lockHistoryFixture(t)
	profilePath := filepath.Join(root, "sys_lock_profile.json")
	cur := time.Unix(1_700_000_000, 0)
	d.localLockLanes.now = func() time.Time { return cur }
	d.localLockLanes.profilePath = func() (string, error) { return profilePath, nil }

	// Absent profile still exposes idle "default" with capacity 1.
	s, err := p.State()
	v := d.locksView(s, err)
	if got := slotKeys(currentLockSlots(hostSlotsByID(v.Hosts, "local"))); !reflect.DeepEqual(got, []string{"default"}) {
		t.Fatalf("absent idle local slots = %v, want [default]", got)
	}

	// Configured lanes (with normalized case and effective max_concurrent) appear even when idle.
	if err := os.WriteFile(profilePath, []byte(`{"lanes":{"HEAVY":{"max_concurrent":2},"parallel":{"max_concurrent":3}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	cur = cur.Add(localLockProfileTTL)
	v = d.locksView(s, err)
	want := []string{"default", "heavy#0", "heavy#1", "parallel#0", "parallel#1", "parallel#2"}
	if got := slotKeys(hostSlotsByID(v.Hosts, "local")); !reflect.DeepEqual(got, want) {
		t.Fatalf("configured idle local slots = %v, want %v", got, want)
	}
	if cap0 := hostSlotsByID(v.Hosts, "local")[1].Capacity; cap0 != 2 {
		t.Fatalf("heavy capacity = %d, want 2", cap0)
	}
}

func TestLockViewRetainsRemovedLocalHistoryOnlyLanes(t *testing.T) {
	d, p, h, root := lockHistoryFixture(t)
	profilePath := filepath.Join(root, "sys_lock_profile.json")
	if err := os.WriteFile(profilePath, []byte(`{"lanes":{"HEAVY":{"max_concurrent":1},"parallel":{"max_concurrent":3}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	cur := time.Unix(1_700_000_000, 0)
	d.localLockLanes.now = func() time.Time { return cur }
	d.localLockLanes.profilePath = func() (string, error) { return profilePath, nil }

	nowMS := time.Now().UnixMilli()
	slot2 := 2
	for _, e := range []wslockhistory.Entry{
		{AttemptID: uuid.NewString(), HostID: "local", Lane: "default", Outcome: wslock.OutcomePass, FinishedAt: nowMS},
		{AttemptID: uuid.NewString(), HostID: "local", Lane: "heavy", Outcome: wslock.OutcomePass, FinishedAt: nowMS},
		{AttemptID: uuid.NewString(), HostID: "local", Lane: "parallel", Capacity: 3, SlotIndex: &slot2, Slots: []int{2}, Outcome: wslock.OutcomePass, FinishedAt: nowMS},
		{AttemptID: uuid.NewString(), HostID: "local", Lane: "removed", Outcome: wslock.OutcomePass, FinishedAt: nowMS},
		{AttemptID: uuid.NewString(), HostID: "", Lane: "gone", Outcome: wslock.OutcomePass, FinishedAt: nowMS},
		{AttemptID: uuid.NewString(), HostID: "builder", Lane: "remote-only", Outcome: wslock.OutcomePass, FinishedAt: nowMS},
	} {
		if _, _, err := h.Record(e); err != nil {
			t.Fatal(err)
		}
	}

	s, err := p.State()
	v := d.locksView(s, err)
	wantLocal := []string{"default", "gone", "heavy", "parallel#0", "parallel#1", "parallel#2", "removed"}
	if got := slotKeys(hostSlotsByID(v.Hosts, "local")); !reflect.DeepEqual(got, wantLocal) {
		t.Fatalf("local slots = %v, want %v", got, wantLocal)
	}
	if got := slotKeys(hostSlotsByID(v.Hosts, "builder")); !reflect.DeepEqual(got, []string{"remote-only"}) {
		t.Fatalf("remote slots = %v, want [remote-only]", got)
	}
	if len(v.History) != 6 {
		t.Fatalf("history len = %d, want 6 (records must stay intact)", len(v.History))
	}

	// Removing configured lanes retires their retained rows after the TTL.
	if err := os.WriteFile(profilePath, []byte(`{"lanes":{}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	cur = cur.Add(localLockProfileTTL)
	w := lockRequest(d, http.MethodGet, "/api/locks", "", "127.0.0.1:12", "")
	if w.Code != http.StatusOK {
		t.Fatalf("GET /api/locks = %d %s", w.Code, w.Body.String())
	}
	var gotView locksView
	if err := json.Unmarshal(w.Body.Bytes(), &gotView); err != nil {
		t.Fatal(err)
	}
	if got := slotKeys(currentLockSlots(hostSlotsByID(gotView.Hosts, "local"))); !reflect.DeepEqual(got, []string{"default"}) {
		t.Fatalf("after removal local slots = %v, want [default]", got)
	}
	if got := slotKeys(hostSlotsByID(gotView.Hosts, "builder")); !reflect.DeepEqual(got, []string{"remote-only"}) {
		t.Fatalf("after removal remote slots = %v, want [remote-only]", got)
	}
}

func TestLockViewPreservesUnconfiguredActiveAndQueuedLocalLanes(t *testing.T) {
	d, _, h, _ := lockHistoryFixture(t)
	nowMS := time.Now().UnixMilli()
	slot1 := 1
	for _, e := range []wslockhistory.Entry{
		{AttemptID: uuid.NewString(), HostID: "local", Lane: "adhoc-run", Capacity: 2, SlotIndex: &slot1, Slots: []int{1}, Outcome: wslock.OutcomePass, FinishedAt: nowMS},
		{AttemptID: uuid.NewString(), HostID: "local", Lane: "stale-removed", Outcome: wslock.OutcomePass, FinishedAt: nowMS},
	} {
		if _, _, err := h.Record(e); err != nil {
			t.Fatal(err)
		}
	}

	state := wslockview.State{
		Lanes: []wslockview.Lane{
			{
				Name:     "adhoc-run",
				Capacity: 1,
				Holders: []wslockview.Attempt{
					{Domain: "run-1", Lane: "adhoc-run", Attempt: wslock.Attempt{ID: "run-1", Phase: "held", Liveness: wslock.Alive}},
				},
			},
			{
				Name:     "adhoc-wait",
				Capacity: 1,
				Waiters: []wslockview.Attempt{
					{Domain: "wait-1", Lane: "adhoc-wait", Attempt: wslock.Attempt{ID: "wait-1", Phase: "waiting", Liveness: wslock.Alive, Position: 1}},
				},
			},
		},
	}

	v := d.locksView(state, nil)
	want := []string{"adhoc-run#0", "adhoc-run#1", "adhoc-wait", "default", "stale-removed"}
	if got := slotKeys(hostSlotsByID(v.Hosts, "local")); !reflect.DeepEqual(got, want) {
		t.Fatalf("local slots = %v, want %v", got, want)
	}
	if len(v.Active) != 1 || v.Active[0].Lane != "adhoc-run" || len(v.Queued) != 1 || v.Queued[0].Lane != "adhoc-wait" {
		t.Fatalf("active=%+v queued=%+v", v.Active, v.Queued)
	}
}

func TestLockViewLocalProfileFallbackOnMissingOrMalformedFile(t *testing.T) {
	for _, tc := range []struct {
		name string
		prep func(t *testing.T, d *Daemon, path string)
	}{
		{
			name: "missing",
			prep: func(_ *testing.T, _ *Daemon, _ string) {},
		},
		{
			name: "malformed",
			prep: func(t *testing.T, _ *Daemon, path string) {
				t.Helper()
				if err := os.WriteFile(path, []byte(`{"lanes":`), 0o600); err != nil {
					t.Fatal(err)
				}
			},
		},
		{
			name: "path_error",
			prep: func(_ *testing.T, d *Daemon, _ string) {
				d.localLockLanes.profilePath = func() (string, error) {
					return "", errors.New("no home")
				}
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d, p, h, root := lockHistoryFixture(t)
			profilePath := filepath.Join(root, "sys_lock_profile.json")
			d.localLockLanes.profilePath = func() (string, error) { return profilePath, nil }
			tc.prep(t, d, profilePath)

			nowMS := time.Now().UnixMilli()
			for _, lane := range []string{"default", "heavy"} {
				if _, _, err := h.Record(wslockhistory.Entry{AttemptID: uuid.NewString(), HostID: "local", Lane: lane, Outcome: wslock.OutcomePass, FinishedAt: nowMS}); err != nil {
					t.Fatal(err)
				}
			}
			s, err := p.State()
			v := d.locksView(s, err)
			if got := slotKeys(currentLockSlots(hostSlotsByID(v.Hosts, "local"))); !reflect.DeepEqual(got, []string{"default"}) {
				t.Fatalf("local slots = %v, want [default]", got)
			}
		})
	}
}

func TestLockViewLocalProfileCacheTTLIgnoresDaemonHome(t *testing.T) {
	d, p, h, root := lockHistoryFixture(t)
	profilePath := filepath.Join(root, "sys_lock_profile.json")
	if err := os.WriteFile(profilePath, []byte(`{"lanes":{"heavy":{"max_concurrent":1}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	// Production uses wslock.ProfilePath() (OS-anchored home), never d.home.
	otherHome := t.TempDir()
	d.home = otherHome
	if err := os.MkdirAll(filepath.Join(otherHome, ".werkschaft"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(otherHome, ".werkschaft", "sys_lock_profile.json"), []byte(`{"lanes":{"from-d-home":{"max_concurrent":1}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	d.localLockLanes.profilePath = func() (string, error) { return profilePath, nil }

	var mu sync.Mutex
	cur := time.Unix(1_700_000_000, 0)
	d.localLockLanes.now = func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		return cur
	}
	var loads atomic.Int32
	d.localLockLanes.loadProfile = func(path string) (wslock.Profile, string) {
		loads.Add(1)
		return wslock.LoadProfile(path)
	}

	nowMS := time.Now().UnixMilli()
	for _, lane := range []string{"default", "heavy", "burst", "from-d-home"} {
		if _, _, err := h.Record(wslockhistory.Entry{AttemptID: uuid.NewString(), HostID: "local", Lane: lane, Outcome: wslock.OutcomePass, FinishedAt: nowMS}); err != nil {
			t.Fatal(err)
		}
	}

	s, err := p.State()
	v := d.locksView(s, err)
	if loads.Load() != 1 {
		t.Fatalf("loads = %d, want 1", loads.Load())
	}
	if got := slotKeys(currentLockSlots(hostSlotsByID(v.Hosts, "local"))); !reflect.DeepEqual(got, []string{"default", "heavy"}) {
		t.Fatalf("initial local slots = %v, want [default heavy]", got)
	}

	// Update on disk before TTL expires: cached set must remain without extra file reads.
	if err := os.WriteFile(profilePath, []byte(`{"lanes":{"heavy":{"max_concurrent":1},"burst":{"max_concurrent":1}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	cur = cur.Add(localLockProfileTTL - time.Millisecond)
	mu.Unlock()

	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			got := d.locksView(s, err)
			if slots := slotKeys(currentLockSlots(hostSlotsByID(got.Hosts, "local"))); !reflect.DeepEqual(slots, []string{"default", "heavy"}) {
				t.Errorf("cached local slots = %v, want [default heavy]", slots)
			}
		}()
	}
	wg.Wait()
	if loads.Load() != 1 {
		t.Fatalf("loads within TTL = %d, want 1", loads.Load())
	}

	// Once TTL elapses, the next view refreshes once and picks up the new lane.
	mu.Lock()
	cur = cur.Add(time.Millisecond)
	mu.Unlock()
	v = d.locksView(s, err)
	if loads.Load() != 2 {
		t.Fatalf("loads after TTL = %d, want 2", loads.Load())
	}
	if got := slotKeys(currentLockSlots(hostSlotsByID(v.Hosts, "local"))); !reflect.DeepEqual(got, []string{"burst", "default", "heavy"}) {
		t.Fatalf("refreshed local slots = %v, want [burst default heavy]", got)
	}
}

func TestLockViewElasticProjection(t *testing.T) {
	d, _, _, root := lockHistoryFixture(t)
	path := filepath.Join(root, "sys_lock_profile.json")
	if err := os.WriteFile(path, []byte(`{"lanes":{"default":{"max_concurrent":2,"elastic":{"max_slots":6}}}}`), 0600); err != nil {
		t.Fatal(err)
	}
	d.localLockLanes.profilePath = func() (string, error) { return path, nil }
	s := wslockview.State{Lanes: []wslockview.Lane{{Name: "default", Capacity: 6, Holders: []wslockview.Attempt{{Attempt: wslock.Attempt{Tier: "elastic", Capacity: 6, Slot: 5, Slots: []int{5}}, Domain: uuid.NewString(), Lane: "default"}}}},
		Remote: []wslockview.RemoteProfile{{Profile: "builder", Attempts: []wslockview.RemoteAttempt{{Domain: uuid.NewString(), Lane: "default", State: "running", Capacity: 6, BaseCapacity: 2, Tier: "elastic", Slot: 5, Slots: []int{5}}}}}}
	v := d.locksView(s, nil)
	for _, host := range []string{"local", "builder"} {
		slots := hostSlotsByID(v.Hosts, host)
		if len(slots) != 6 {
			t.Fatalf("%s slots=%v", host, slots)
		}
		for _, slot := range slots {
			if slot.BaseCapacity != 2 {
				t.Fatalf("%s slot=%+v", host, slot)
			}
		}
	}
	if len(v.Active) != 2 {
		t.Fatal(v.Active)
	}
	for _, a := range v.Active {
		if a.Tier != "elastic" || a.SlotIndex == nil || *a.SlotIndex != 5 {
			t.Fatal(a)
		}
	}
	d.localLockLanes.valid = false
	if err := os.WriteFile(path, []byte(`{"lanes":{"default":{"max_concurrent":2}}}`), 0600); err != nil {
		t.Fatal(err)
	}
	v = d.locksView(wslockview.State{}, nil)
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "base_capacity") || strings.Contains(string(raw), "tier") {
		t.Fatal(string(raw))
	}
	for _, slot := range hostSlotsByID(v.Hosts, "local") {
		if slot.BaseCapacity != 0 {
			t.Fatal(slot)
		}
	}
}

func TestLockViewElasticRemoteWake(t *testing.T) {
	d, p, _, _ := lockHistoryFixture(t)
	id := uuid.NewString()
	if err := p.Wake(wslockview.WakeMeta{Domain: id, Lane: "default", Profile: "builder", Event: "held",
		Remote: json.RawMessage(`{"state":"running","capacity":6,"base_capacity":2,"tier":"elastic","slot":5,"slots":[5],"lanes":{"default":{"Capacity":6}}}`)}); err != nil {
		t.Fatal(err)
	}
	s, err := p.State()
	v := d.locksView(s, err)
	slots := hostSlotsByID(v.Hosts, "builder")
	if len(slots) != 6 {
		t.Fatal(slots)
	}
	for _, slot := range slots {
		if slot.BaseCapacity != 2 {
			t.Fatal(slot)
		}
	}
	if len(v.Active) != 1 || v.Active[0].Tier != "elastic" {
		t.Fatal(v.Active)
	}
}

func currentLockSlots(slots []lockSlotView) []lockSlotView {
	out := []lockSlotView{}
	for _, slot := range slots {
		if !slot.Retired {
			out = append(out, slot)
		}
	}
	return out
}

func TestLockViewRetiredLocalSlotsAndRecordedPlacement(t *testing.T) {
	for _, tc := range []struct {
		name, lane, profile string
		baseline            int
	}{
		{"removed", "gone", `{"lanes":{}}`, 0},
		{"shrunk", "build", `{"lanes":{"build":{"max_concurrent":2}}}`, 2},
		{"elastic", "build", `{"lanes":{"build":{"max_concurrent":2,"elastic":{"max_slots":4}}}}`, 4},
		{"normalized", "BUILD", `{"lanes":{"build":{"max_concurrent":2}}}`, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d, _, h, root := lockHistoryFixture(t)
			path := filepath.Join(root, "sys_lock_profile.json")
			if err := os.WriteFile(path, []byte(tc.profile), 0600); err != nil {
				t.Fatal(err)
			}
			idx := 3
			id := uuid.NewString()
			if _, _, err := h.Record(wslockhistory.Entry{AttemptID: id, Lane: tc.lane, Capacity: 4, SlotIndex: &idx, Slots: []int{idx}, Outcome: "pass"}); err != nil {
				t.Fatal(err)
			}
			state := wslockview.State{Revision: 12}
			if tc.name == "shrunk" {
				state.Lanes = []wslockview.Lane{{Name: tc.lane, Capacity: 1, Holders: []wslockview.Attempt{metricsAttempt("live", tc.lane, 0, nil)}}}
			}
			v := d.locksView(state, nil)
			count := 0
			for _, row := range hostSlotsByID(v.Hosts, "local") {
				if row.Lane != tc.lane {
					continue
				}
				rowIdx := 0
				if row.SlotIndex != nil {
					rowIdx = *row.SlotIndex
				}
				if row.Retired != (rowIdx >= tc.baseline) || row.Capacity != 4 {
					t.Fatalf("baseline %d: %+v", tc.baseline, row)
				}
				count++
			}
			if count != 4 || len(v.History) != 1 || v.History[0].Slot != tc.lane+"#3" || *v.History[0].SlotIndex != 3 {
				t.Fatalf("recorded slot moved: %+v %+v", v.Hosts, v.History)
			}
			if tc.name == "shrunk" {
				_, metrics := activeLockSlotLayout(state, d.cachedLocalLockLanes(), d.lockHistoryLaneCapacities())
				if len(metrics) != 1 || metrics[0].Slot != "build#0" || metrics[0].Capacity != 4 ||
					v.Active[0].Slot != metrics[0].Slot || v.Active[0].Capacity != metrics[0].Capacity {
					t.Fatal("history retirement changed active metric keys", metrics, v.Active)
				}
			}
			if tc.name == "elastic" {
				for _, row := range hostSlotsByID(v.Hosts, "local") {
					if row.Lane == "build" && (row.BaseCapacity != 2 || row.Retired) {
						t.Fatal(row)
					}
				}
			}
		})
	}
}

func TestLockViewRetiredRemoteHostsAndConservativeLaneBaseline(t *testing.T) {
	for _, tc := range []struct {
		name              string
		known, configured bool
		state             string
		retired           bool
	}{
		{"deleted", true, false, "", true},
		{"queued", true, false, "queued", false},
		{"running", true, false, "running", false},
		{"unknown_profiles", false, false, "", false},
		{"configured", true, true, "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d, _, h, _ := lockHistoryFixture(t)
			if tc.known {
				names := []string{}
				if tc.configured {
					names = append(names, "builder")
				}
				d.SetLockProfiles(names)
			}
			idx := 3
			if _, _, err := h.Record(wslockhistory.Entry{AttemptID: uuid.NewString(), HostID: "builder", Lane: "build", Capacity: 4, SlotIndex: &idx, Outcome: "pass"}); err != nil {
				t.Fatal(err)
			}
			s := wslockview.State{}
			if tc.state != "" {
				s.Remote = []wslockview.RemoteProfile{{Profile: "builder", Lanes: json.RawMessage(`{"build":{"capacity":1}}`),
					Attempts: []wslockview.RemoteAttempt{{Domain: uuid.NewString(), Lane: "build", State: tc.state, Capacity: 1}}}}
			}
			v := d.locksView(s, nil)
			var found bool
			for _, host := range v.Hosts {
				if host.ID != "builder" {
					continue
				}
				found = true
				if host.Retired != tc.retired || len(host.Slots) != 4 {
					t.Fatal(host)
				}
				for _, slot := range host.Slots {
					if slot.Retired != tc.retired {
						t.Fatal(slot)
					}
				}
			}
			if !found || v.Hosts[0].Retired || v.History[0].Slot != "build#3" {
				t.Fatal(v)
			}
		})
	}
}

func TestLockLayoutCurrentCapacityExcludesHistory(t *testing.T) {
	s := wslockview.State{Lanes: []wslockview.Lane{
		{Name: "running", Capacity: 1, Holders: []wslockview.Attempt{
			metricsAttempt("one", "running", 0, nil), metricsAttempt("two", "running", 0, nil),
			metricsAttempt("three", "running", 0, nil)}},
		{Name: "indexed", Capacity: 1, Holders: []wslockview.Attempt{metricsAttempt("index", "indexed", 4, []int{4})}},
		{Name: "waiting", Capacity: 1, Waiters: []wslockview.Attempt{{Lane: "waiting", Attempt: wslock.Attempt{Capacity: 3}}}},
	}}
	layout, active := activeLockSlotLayout(s, map[string]int{"configured": 2},
		map[string]map[string]int{"local": {"running": 7, "indexed": 7, "waiting": 7, "configured": 7, "removed": 7}})
	for lane, want := range map[string]int{"running": 3, "indexed": 5, "waiting": 3, "configured": 2, "removed": 0} {
		if layout.localBaseline(lane) != want || layout.capacities["local"][lane] != 7 {
			t.Fatal(lane, want, layout)
		}
	}
	if len(active) != 4 {
		t.Fatal(active)
	}
}

func TestLockHistoryExclusiveKeepsRecordedSlotIndex(t *testing.T) {
	d, _, h, _ := lockHistoryFixture(t)
	idx := 3
	if _, _, err := h.Record(wslockhistory.Entry{AttemptID: uuid.NewString(), Lane: "removed", Capacity: 4, SlotIndex: &idx, Exclusive: true, Outcome: "pass"}); err != nil {
		t.Fatal(err)
	}
	v := d.locksView(wslockview.State{}, nil)
	if len(v.History) != 1 || v.History[0].Slot != "removed#3" || *v.History[0].SlotIndex != 3 {
		t.Fatal(v.History)
	}
	for _, row := range hostSlotsByID(v.Hosts, "local") {
		if row.Lane == "removed" && !row.Retired {
			t.Fatal(row)
		}
	}
}
