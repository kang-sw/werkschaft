package wslockremote

import "testing"

func TestSyncExplicitEnvironmentDoesNotUseHostFallback(t *testing.T) {
	fallback := func(string) string { t.Fatal("explicit environment consulted host"); return "" }
	if got := envLookup([]string{}, fallback, "SystemRoot"); got != "" {
		t.Fatalf("got %q", got)
	}
	if got := envLookup([]string{"SystemRoot="}, fallback, "SystemRoot"); got != "" {
		t.Fatalf("got %q", got)
	}
	if got := envLookup([]string{"SystemRoot=caller"}, fallback, "SystemRoot"); got != "caller" {
		t.Fatalf("got %q", got)
	}
}
