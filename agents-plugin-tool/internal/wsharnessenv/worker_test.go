package wsharnessenv

import (
	"regexp"
	"slices"
	"strings"
	"testing"
)

func TestWorkerExecIdentityDetection(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		env  []string
		want bool
	}{
		"none":          {[]string{"PATH=/bin"}, false},
		"blank":         {[]string{WorkerToken + "= ", WorkerSessionKey + "=", WorkerMarker + "="}, false},
		"endpoint only": {[]string{WorkerEndpoint + "=http://127.0.0.1:1"}, false},
		"token":         {[]string{WorkerToken + "=synthetic"}, true},
		"session key":   {[]string{WorkerSessionKey + "=synthetic"}, true},
		"marker":        {[]string{WorkerMarker + "=1"}, true},
		"scrubbed":      {WorkerExec(nil), true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if got := IsWorker(tc.env); got != tc.want {
				t.Fatalf("IsWorker = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestWorkerExecScrubsCredentials(t *testing.T) {
	t.Parallel()
	in := []string{
		"PATH=/bin", WorkerToken + "=" + strings.Repeat("ab", 32), WorkerEndpoint + "=http://127.0.0.1:1",
		WorkerSessionKey + "=synthetic", "GOTMPDIR=/job/tmp", WorkerMarker + "=stale",
	}
	before := slices.Clone(in)
	got := WorkerExec(in)
	want := []string{
		"PATH=/bin", WorkerSessionKey + "=synthetic", "GOTMPDIR=/job/tmp",
		WorkerToken + "=" + WorkerTokenSentinel, WorkerEndpoint + "=", WorkerMarker + "=1",
	}
	if !slices.Equal(got, want) {
		t.Fatalf("WorkerExec = %q, want %q", got, want)
	}
	if !slices.Equal(in, before) {
		t.Fatal("WorkerExec changed its input")
	}
	if again := WorkerExec(got); !slices.Equal(again, want) {
		t.Fatalf("second WorkerExec = %q, want %q", again, want)
	}
	// An issued token is 64 hex digits, so no daemon can resolve the sentinel.
	if regexp.MustCompile(`^[0-9a-fA-F]{64}$`).MatchString(WorkerTokenSentinel) || strings.TrimSpace(WorkerTokenSentinel) == "" {
		t.Fatal("the sentinel must be non-blank and unlike an issued token")
	}
}
