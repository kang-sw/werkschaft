package wsi18n

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDaemonReloadToastKeyParity(t *testing.T) {
	paths, err := filepath.Glob("tables/*.json")
	if err != nil {
		t.Fatal(err)
	}
	source, err := os.ReadFile("../wsdashboard/assets/dashboard-stream-reload.js")
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range paths {
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		var table map[string]string
		if err := json.Unmarshal(b, &table); err != nil {
			t.Fatal(err)
		}
		for _, key := range []string{"js.toast.daemon_reloaded", "js.toast.daemon_reloaded_version", "js.web.reload"} {
			if table[key] == "" {
				t.Errorf("%s missing %s", path, key)
			}
			if !strings.Contains(string(source), key) {
				t.Errorf("unused %s", key)
			}
		}
	}
}
