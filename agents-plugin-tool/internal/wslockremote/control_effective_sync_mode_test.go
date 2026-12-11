package wslockremote

import (
	"bytes"
	"encoding/json"
	"testing"
)

func TestControlEffectiveSyncModeRoundTripAndOmitEmpty(t *testing.T) {
	a, b := pair(t, ConnOptions{})
	for _, mode := range []string{"", "ephemeral", "future-mode"} {
		t.Run(mode, func(t *testing.T) {
			message := Control{Type: ControlState, State: "syncing", WorkDir: "/remote/private", EffectiveSyncMode: mode}
			raw, err := json.Marshal(message)
			if err != nil {
				t.Fatal(err)
			}
			if present := bytes.Contains(raw, []byte(`"effective_sync_mode"`)); present != (mode != "") {
				t.Fatalf("omitempty: %s", raw)
			}
			if err := a.SendControl(message); err != nil {
				t.Fatal(err)
			}
			got := result(t, "effective sync mode", b.Controls())
			if got.EffectiveSyncMode != mode || got.WorkDir != message.WorkDir {
				t.Fatalf("round trip=%+v", got)
			}
		})
	}
}
