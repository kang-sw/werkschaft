package wslockremote

import (
	"encoding/json"
	"testing"
)

// Frozen pre-identity readers intentionally have no new evidence fields.
type legacyTelemetryFrame struct {
	SampledAt int64           `json:"sampled_at"`
	OS        string          `json:"os"`
	Host      TelemetryHost   `json:"host"`
	Lanes     json.RawMessage `json:"lanes"`
}
type legacyTelemetryControl struct {
	Type      string                `json:"type"`
	Version   int                   `json:"version"`
	Features  []string              `json:"features"`
	Telemetry *legacyTelemetryFrame `json:"telemetry"`
}

func TestTelemetryIdentityDirectionalJSON(t *testing.T) {
	if ProtocolVersion != 1 {
		t.Fatalf("additive identity changed protocol: %d", ProtocolVersion)
	}
	known := true
	declarations := map[string]DeclaredLane{"default": {Capacity: 6, BaseCapacity: 2, CapacityKnown: &known}}
	for _, message := range []Control{
		{Type: ControlHello, Version: ProtocolVersion, Features: []string{FeatureTelemetry}, QueueID: "queue", DeclaredLanes: declarations, CapacityKnown: true},
		{Type: ControlTelemetry, Telemetry: &TelemetryFrame{SampledAt: 123, QueueID: "queue", DeclaredLanes: declarations, ProfileFingerprint: "captured"}},
	} {
		t.Run(message.Type, func(t *testing.T) {
			body, err := json.Marshal(message)
			if err != nil {
				t.Fatal(err)
			}
			var old legacyTelemetryControl
			if err := json.Unmarshal(body, &old); err != nil {
				t.Fatal(err)
			}
			if old.Type != message.Type {
				t.Fatalf("old reader lost control: %s", body)
			}
			if message.Type == ControlHello && (old.Version != 1 || !HasFeature(old.Features, FeatureTelemetry)) {
				t.Fatal(old)
			}
			if message.Type == ControlTelemetry && (old.Telemetry == nil || old.Telemetry.SampledAt != 123) {
				t.Fatal(old)
			}
			var current Control
			if err := json.Unmarshal(body, &current); err != nil {
				t.Fatal(err)
			}
			if message.Type == ControlHello && (current.QueueID != "queue" || current.DeclaredLanes["default"].BaseCapacity != 2) {
				t.Fatal(current)
			}
			if message.Type == ControlTelemetry && (current.Telemetry.QueueID != "queue" || current.Telemetry.ProfileFingerprint != "captured" || current.Telemetry.DeclaredLanes["default"].CapacityKnown == nil || !*current.Telemetry.DeclaredLanes["default"].CapacityKnown) {
				t.Fatal(current)
			}
		})
	}
	for _, fixture := range []string{"{\"type\":\"hello\",\"version\":1,\"features\":[\"telemetry\"]}", "{\"type\":\"telemetry\",\"telemetry\":{\"sampled_at\":123,\"host\":{\"cpu_pct\":7}}}"} {
		var current Control
		if err := json.Unmarshal([]byte(fixture), &current); err != nil {
			t.Fatal(err)
		}
		if current.QueueID != "" || current.DeclaredLanes != nil || current.CapacityKnown {
			t.Fatal(current)
		}
		if current.Telemetry != nil && (current.Telemetry.QueueID != "" || current.Telemetry.DeclaredLanes != nil || current.Telemetry.ProfileFingerprint != "" || current.Telemetry.SampledAt != 123) {
			t.Fatal(current)
		}
	}
	var lane DeclaredLane
	if err := json.Unmarshal([]byte("{\"capacity\":6,\"base_capacity\":2}"), &lane); err != nil || lane.CapacityKnown != nil || lane.Capacity != 6 {
		t.Fatalf("legacy declaration=%+v err=%v", lane, err)
	}
}
