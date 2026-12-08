package wsremote

import (
	"encoding/json"
	"fmt"
	"testing"
	"time"
)

func TestDiffMeshDirectoriesTelemetry(t *testing.T) {
	base := SessionDirectoryEntry{SessionReplyID: "lead", SessionLabel: "Lead", TurnState: "idle", BindingMode: RemoteBound}
	cases := []struct {
		name        string
		change      func(*SessionDirectoryEntry)
		significant bool
	}{
		{"subagent count", func(e *SessionDirectoryEntry) { e.SubagentCount = 3 }, false},
		{"background count", func(e *SessionDirectoryEntry) { e.BackgroundTaskCount = 4 }, false},
		{"busy", func(e *SessionDirectoryEntry) { e.TurnState = "busy" }, false},
		{"empty turn", func(e *SessionDirectoryEntry) { e.TurnState = "" }, false},
		{"updated at", func(e *SessionDirectoryEntry) { e.UpdatedAt = time.Unix(1, 0) }, false},
		{"stopped", func(e *SessionDirectoryEntry) { e.TurnState = "stopped" }, true},
		{"label", func(e *SessionDirectoryEntry) { e.SessionLabel = "Renamed" }, true},
		{"binding", func(e *SessionDirectoryEntry) { e.BindingMode = Unbound }, true},
		{"status", func(e *SessionDirectoryEntry) { e.Status = "stopped" }, true},
		{"branch", func(e *SessionDirectoryEntry) { e.BranchName = "feature" }, true},
		{"directory", func(e *SessionDirectoryEntry) { e.DirName = "work" }, true},
		{"delivery", func(e *SessionDirectoryEntry) { e.DeliveryMode = SessionClass("other") }, true},
		{"wakeable", func(e *SessionDirectoryEntry) { e.RemoteWakeable = true }, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			next := base
			tc.change(&next)
			up, rm := diffMeshDirectories([]SessionDirectoryEntry{base}, []SessionDirectoryEntry{next})
			if (len(up) == 1) != tc.significant || len(rm) != 0 {
				t.Fatalf("unexpected mesh diff: up=%+v remove=%v", up, rm)
			}
			if tc.significant && up[0] != next {
				t.Fatal("diff stripped current fields")
			}
			if sameMeshDirectoryEntry(base, next) != sameMeshDirectoryEntry(next, base) {
				t.Fatal("comparison is not symmetric")
			}
			pwa, _ := DiffSessionDirectories([]SessionDirectoryEntry{base}, []SessionDirectoryEntry{next})
			if tc.name != "updated at" && len(pwa) != 1 {
				t.Fatal("PWA comparison lost a semantic field")
			}
		})
	}
	up, rm := diffMeshDirectories([]SessionDirectoryEntry{base}, nil)
	if len(up) != 0 || len(rm) != 1 || rm[0] != "lead" {
		t.Fatalf("removal lost: %v %v", up, rm)
	}
	up, rm = diffMeshDirectories(nil, []SessionDirectoryEntry{base})
	if len(up) != 1 || up[0] != base || len(rm) != 0 {
		t.Fatalf("addition lost: %v %v", up, rm)
	}
}

func setMeshTelemetry(f *meshEngineFixture, subagents, background int, turn string) {
	f.directory.mu.Lock()
	for i := range f.directory.entries {
		if f.directory.entries[i].SessionReplyID == "session" {
			f.directory.entries[i].SubagentCount = subagents
			f.directory.entries[i].BackgroundTaskCount = background
		}
	}
	f.directory.mu.Unlock()
	f.bridge.NotifySessionState("session", turn, true)
}

func openDirectoryMeshFrame(t *testing.T, from, to *meshEngineFixture, frame meshFrame) MeshPayload {
	t.Helper()
	src, dst := from.store.HostIdentity(), to.store.HostIdentity()
	account := from.store.accountState().AccountID
	key, err := DeriveMeshKey(src.PrivateKey, dst.PublicKey, account, src.HostID, dst.HostID)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := OpenMesh(key, account, src.HostID, dst.HostID, frame.EnvelopeID, frame.Ciphertext)
	if err != nil {
		t.Fatal(err)
	}
	var payload MeshPayload
	if err = json.Unmarshal(raw, &payload); err != nil {
		t.Fatal(err)
	}
	return payload
}

func TestMeshDirectoryTelemetrySuppressedAndPendingRefreshed(t *testing.T) {
	a, b := newMeshEnginePair(t)
	got := captureMeshRefreshFrames(t, b, func(e *MeshEngine) error {
		for i, turn := range []string{"busy", "idle", "busy"} {
			setMeshTelemetry(b, i+1, i+2, turn)
			if err := e.refresh(); err != nil {
				return err
			}
			if e.dirDebounce.active {
				return fmt.Errorf("telemetry armed mesh debounce")
			}
			b.advance(defaultMeshDirectoryDebounceMax)
			if err := e.refresh(); err != nil {
				return err
			}
		}
		return nil
	})
	if len(got) != 0 {
		t.Fatalf("telemetry emitted frames: %+v", got)
	}

	got = captureMeshRefreshFrames(t, b, func(e *MeshEngine) error {
		b.directory.label("session", "Latest lead")
		b.bridge.NotifyDirectoryChanged()
		if err := e.refresh(); err != nil {
			return err
		}
		deadline := e.dirDebounce.fireAt
		b.advance(10 * time.Second)
		setMeshTelemetry(b, 7, 9, "idle")
		if err := e.refresh(); err != nil {
			return err
		}
		if !e.dirDebounce.fireAt.Equal(deadline) {
			return fmt.Errorf("telemetry postponed pending label")
		}
		b.advance(5 * time.Second)
		return e.refresh()
	})
	if len(got) != 1 {
		t.Fatalf("expected one label delta, got %+v", got)
	}
	payload := openDirectoryMeshFrame(t, b, a, got[0])
	if payload.Kind != "directory_delta" || len(payload.Upsert) != 1 {
		t.Fatalf("unexpected payload: %+v", payload)
	}
	entry := payload.Upsert[0]
	if entry.SessionLabel != "Latest lead" || entry.SubagentCount != 7 || entry.BackgroundTaskCount != 9 || entry.TurnState != "idle" {
		t.Fatalf("pending delta carried stale telemetry: %+v", entry)
	}

	// A newcomer snapshot includes current telemetry even when the only change is activity.
	got = captureMeshRefreshFrames(t, b, func(e *MeshEngine) error {
		setMeshTelemetry(b, 11, 13, "busy")
		delete(e.peers, a.store.HostIdentity().HostID)
		return e.refresh()
	})
	if len(got) != 2 {
		t.Fatalf("expected capabilities and snapshot: %+v", got)
	}
	snapshot := openDirectoryMeshFrame(t, b, a, got[1])
	var current SessionDirectoryEntry
	for _, entry := range snapshot.Entries {
		if entry.SessionReplyID == "session" {
			current = entry
		}
	}
	if snapshot.Kind != "directory_snapshot" || current.SubagentCount != 11 || current.BackgroundTaskCount != 13 || current.TurnState != "busy" {
		t.Fatalf("snapshot lost current telemetry: %+v", snapshot)
	}

	for _, transition := range []string{"stopped", "binding"} {
		got = captureMeshRefreshFrames(t, b, func(e *MeshEngine) error {
			if transition == "stopped" {
				b.bridge.NotifyTurnState("session", "stopped")
			} else if _, err := b.bridge.SetSessionBinding("session", Unbound); err != nil {
				return err
			}
			return e.refresh()
		})
		if len(got) != 1 {
			t.Fatalf("%s did not emit immediately: %+v", transition, got)
		}
	}
}

func TestMeshDebounceOptionsIndependentOfPWA(t *testing.T) {
	opts := BridgeOptions{}
	normalizeDirectoryDebounceOptions(&opts)
	if opts.DirectoryDebounceDelay != 3*time.Second || opts.DirectoryDebounceMax != 5*time.Second ||
		opts.MeshDirectoryDebounceDelay != 15*time.Second || opts.MeshDirectoryDebounceMax != 30*time.Second {
		t.Fatalf("unexpected defaults: %+v", opts)
	}
	opts.MeshDirectoryDebounceDelay, opts.MeshDirectoryDebounceMax = time.Minute, time.Second
	normalizeDirectoryDebounceOptions(&opts)
	if opts.MeshDirectoryDebounceMax != time.Minute || opts.DirectoryDebounceMax != 5*time.Second {
		t.Fatal("mesh normalization changed PWA window or failed to raise max")
	}
}

func TestPWATurnTelemetryKeepsThreeSecondWindow(t *testing.T) {
	f, device, key := setupBridgeDebounceFixture(t)
	for _, turn := range []string{"busy", "idle"} {
		f.bridge.NotifyTurnState("session", turn)
		f.syncDirectory()
		f.advance(2900 * time.Millisecond)
		f.syncDirectory()
		if got := openBridgeSentEnvelopes(f, device, key); len(got) != 0 {
			t.Fatalf("PWA emitted before 3s: %+v", got)
		}
		f.advance(100 * time.Millisecond)
		f.syncDirectory()
		got := openBridgeSentEnvelopes(f, device, key)
		found := false
		for _, payload := range got {
			if payload["type"] == "turn_status" && payload["session_reply_id"] == "session" && payload["status"] == "turn_"+turn {
				found = true
			}
		}
		if !found {
			t.Fatalf("missing PWA %s turn_status at 3s: %+v", turn, got)
		}
	}
}
