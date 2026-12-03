package wsdashboard

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestStartupObservability(t *testing.T) {
	var b syncBuffer
	dir := t.TempDir()
	exe := filepath.Join(dir, "fixture-executable")
	if err := os.WriteFile(exe, []byte("fixture executable"), 0600); err != nil {
		t.Fatal(err)
	}
	d, err := StartDaemon(DaemonOptions{Dir: dir, Home: t.TempDir(), Executable: exe, Sessions: emptySessionSource{}, Log: &b})
	if err != nil {
		t.Fatal(err)
	}
	d.Close()
	for _, phase := range []string{"recordRunningExecutable", "initial_index_refresh", "wsmeta.Open", "wsmeta.Cutover", "wsmeta.Load", "openAudit", "openConvIndex", "openExtensions", "writeEndpoint", "StartDaemon_total"} {
		found := false
		for _, line := range strings.Split(b.String(), "\n") {
			if strings.Contains(line, "phase="+phase+" ") {
				found = true
				for _, field := range []string{"ms=", "file_io_total=", "file_io_stat=", "file_io_atomic_replace="} {
					if !strings.Contains(line, field) {
						t.Fatalf("missing %s: %s", field, line)
					}
				}
			}
		}
		if !found {
			t.Fatalf("missing phase %s: %s", phase, b.String())
		}
	}
}
