package werk

import (
	"context"
	"errors"
	"fmt"
	"testing"
)

func TestIsTurnError(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		err  error
		want bool
	}{
		{"http", &HTTPError{Status: 401}, true},
		{"wrapped_http", fmt.Errorf("turn: %w", &HTTPError{Status: 503}), true},
		{"failed", &FailedError{Code: "server_error"}, true},
		{"transient", &TransientError{Err: errors.New("token route unreachable")}, true},
		{"stream_cut", fmt.Errorf("read: %w", ErrStreamCut), true},
		{"plan_probe", planProbeError{errors.New("probe")}, true},
		{"plan_limit_http", &HTTPError{Status: 429, Code: openAIPlanLimitCode}, true},
		{"plan_limit_failed", &FailedError{Code: openAIPlanLimitCode}, true},
		{"nil", nil, false},
		{"foreign", errors.New("spawn failed"), false},
		{"context", context.DeadlineExceeded, false},
		{"no_credential", ErrNoCredential, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := IsTurnError(tc.err); got != tc.want {
				t.Fatalf("IsTurnError(%v) = %t, want %t", tc.err, got, tc.want)
			}
		})
	}
}
