package wslockview

import (
	"testing"

	"github.com/kang-sw/devenv/internal/wslock"
)

func TestRaceGroupCongestionScoreLocal(t *testing.T) {
	s := State{Lanes: []Lane{
		{Name: "default", Capacity: 4, Holders: make([]Attempt, 2), Waiters: make([]Attempt, 2)},
		{Name: "heavy", Capacity: 2, Holders: make([]Attempt, 2), Waiters: make([]Attempt, 3)},
		{Name: "nocap", Holders: make([]Attempt, 1), Waiters: make([]Attempt, 1)},
	}}
	for _, tc := range []struct {
		lane string
		want float64
	}{
		{"", 1}, // "" normalizes to default: 4/4
		{"default", 1},
		{"HEAVY", 2.5}, // canonical lane names are lower case: 5/2
		{"nocap", 2},   // unknown capacity counts as 1
		{"idle", 0},    // an unobserved lane has no load
	} {
		if got := CongestionScore(s, "", tc.lane); got != tc.want {
			t.Fatalf("local %q score=%v want %v", tc.lane, got, tc.want)
		}
	}
	// A busy local lane loses to a lighter one, matching keep-lower semantics.
	if CongestionScore(s, "", "heavy") <= CongestionScore(s, "", "default") {
		t.Fatal("heavier local lane did not score higher")
	}
}

func TestRaceGroupCongestionScoreRemote(t *testing.T) {
	known, unknown := true, false
	s := State{Remote: []RemoteProfile{
		{
			Profile: "declared", CapacityKnown: true, Connected: true, QueueVerifiedLive: true,
			DeclaredLanes: map[string]wslock.DeclaredLane{"heavy": {Capacity: 4, CapacityKnown: &known}},
			Attempts: []RemoteAttempt{
				{Lane: "heavy", State: "running", Capacity: 2},
				{Lane: "heavy", State: "queued"},
				{Lane: "default", State: "running"}, // another lane never counts
			},
		},
		{
			// The declared table exists but capacity is explicitly unknown:
			// fall back to the attempt-reported capacity.
			Profile: "rejected", CapacityKnown: true,
			DeclaredLanes: map[string]wslock.DeclaredLane{"heavy": {Capacity: 8, CapacityKnown: &unknown}},
			Attempts:      []RemoteAttempt{{Lane: "heavy", State: "syncing", Capacity: 2}, {Lane: "heavy", State: "queued"}},
		},
		{
			// Cold start: no telemetry, no capacity evidence at all.
			Profile:  "cold",
			Attempts: []RemoteAttempt{{Lane: "heavy", State: "queued"}},
		},
	}}
	for _, tc := range []struct {
		profile string
		want    float64
	}{
		{"declared", 0.5}, // 2 live attempts over declared capacity 4
		{"rejected", 1},   // 2 over the attempt-reported capacity 2
		{"cold", 1},       // 1 over unknown capacity treated as 1
		{"absent", 0},     // no remote entry: neutral, still a normal candidate
	} {
		if got := CongestionScore(s, tc.profile, "heavy"); got != tc.want {
			t.Fatalf("remote %q score=%v want %v", tc.profile, got, tc.want)
		}
	}
	if got := CongestionScore(s, "declared", "idle"); got != 0 {
		t.Fatalf("remote idle lane score=%v want 0", got)
	}
}

func TestRaceGroupCongestionScoreProfileIsolation(t *testing.T) {
	// A remote profile's attempts never leak into the local lane score, and a
	// local lane never scores a remote profile.
	s := State{
		Lanes:  []Lane{{Name: "heavy", Capacity: 1}},
		Remote: []RemoteProfile{{Profile: "build", Attempts: []RemoteAttempt{{Lane: "heavy", State: "running"}, {Lane: "heavy", State: "queued"}}}},
	}
	if got := CongestionScore(s, "", "heavy"); got != 0 {
		t.Fatalf("local score=%v want 0", got)
	}
	if got := CongestionScore(s, "build", "heavy"); got != 2 {
		t.Fatalf("remote score=%v want 2", got)
	}
}
