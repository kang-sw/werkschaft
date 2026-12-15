package wslockremote

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/google/uuid"
)

func TestControlStartOwnerCompatibility(t *testing.T) {
	sender, receiver := pair(t, ConnOptions{})
	for _, owner := range []string{"", "team A/α"} {
		start := Control{Type: ControlStart, Domain: uuid.NewString(), Owner: owner}
		raw, err := json.Marshal(start)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(raw), `"owner":`) != (owner != "") {
			t.Fatalf("unexpected owner field for %q in %s", owner, raw)
		}
		// An older reader knows only the original start fields.
		var legacy struct {
			Type   string `json:"type"`
			Domain string `json:"domain"`
		}
		if err := json.Unmarshal(raw, &legacy); err != nil || legacy.Type != ControlStart || legacy.Domain != start.Domain {
			t.Fatalf("legacy decode of %s = %+v, err=%v", raw, legacy, err)
		}
		// Exercise the worker's actual decoder with a future field, including
		// the start shape from a controller that omits owner entirely.
		raw = append(raw[:len(raw)-1], `,"future_option":true}`...)
		if err := sender.send(frame{FrameControl, 0, raw}); err != nil {
			t.Fatal(err)
		}
		got := result(t, "start with future option", receiver.Controls())
		if got.Type != ControlStart || got.Domain != start.Domain || got.Owner != owner {
			t.Fatalf("decoded start=%+v from %s", got, raw)
		}
	}
}

func TestValidateStartOwner(t *testing.T) {
	start := Control{Type: ControlStart, Lane: "build", Domain: uuid.NewString(),
		Project: "sample", WorktreeKey: "wt", RemoteRoot: t.TempDir(), Argv: []string{"tool"}}
	for _, owner := range []string{"", "team A/α"} {
		start.Owner = owner
		if err := ValidateStart(&start); err != nil || start.Owner != owner {
			t.Fatalf("owner %q became %q, err=%v", owner, start.Owner, err)
		}
	}
	start.Owner = "team\x00A"
	if err := ValidateStart(&start); err == nil || !strings.Contains(err.Error(), "owner") || !strings.Contains(err.Error(), "NUL") {
		t.Fatalf("expected owner NUL rejection, got %v", err)
	}
}
