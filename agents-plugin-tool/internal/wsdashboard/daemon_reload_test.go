package wsdashboard

import (
	"encoding/json"
	"testing"
)

func TestDaemonReloadAssetsEvent(t *testing.T) {
	d := &Daemon{bootID: "fixed-boot", endpoint: Endpoint{Version: "1.2.3"}}
	payload, err := json.Marshal(d.assetsEvent("assets"))
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]string
	if err := json.Unmarshal(payload, &got); err != nil {
		t.Fatal(err)
	}
	if got["bootId"] != "fixed-boot" || got["version"] != "1.2.3" || got["id"] != "assets" {
		t.Fatalf("%s", payload)
	}
	empty, _ := json.Marshal(assetsEvent{ID: "old"})
	if string(empty) != `{"id":"old"}` {
		t.Fatalf("%s", empty)
	}
	a, b := newDaemonBootID(), newDaemonBootID()
	if len(a) != 32 || a == b {
		t.Fatalf("boot identities: %q %q", a, b)
	}
}
