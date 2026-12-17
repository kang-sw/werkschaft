package main

import (
	"errors"
	"os"
	"testing"
)

func TestRemoteGuardSnapshotBoundary(t *testing.T) {
	for _, tc := range []struct {
		name      string
		pre, post []uint32
		entries   []guardProcess
		want      string
		err       error
	}{
		{"existing", []uint32{1}, nil, []guardProcess{{PID: 1, Name: "app"}}, "", nil},
		{"new", nil, []uint32{2}, []guardProcess{{PID: 2, Name: "app"}}, "", nil},
		{"short child", []uint32{1}, []uint32{1}, []guardProcess{{PID: 2, ParentPID: 1, Name: "app"}}, "", nil},
		{"external beside own", []uint32{1}, []uint32{1}, []guardProcess{{PID: 1, Name: "app"}, {PID: 3, ParentPID: 4, Name: "app"}}, "app", nil},
		{"departed parent", []uint32{1}, nil, []guardProcess{{PID: 2, ParentPID: 1, Name: "app"}}, "app", nil},
		{"new parent", nil, []uint32{1}, []guardProcess{{PID: 2, ParentPID: 1, Name: "app"}}, "app", nil},
		{"closed", nil, nil, nil, "", os.ErrClosed},
		{"unexpected", nil, nil, nil, "", errors.New("query failed")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			deps := remoteGuardDeps{
				SelfPIDs: func() ([]uint32, error) {
					calls++
					if calls == 1 {
						return tc.pre, tc.err
					}
					return tc.post, nil
				},
				Snapshot: func() ([]guardProcess, error) { return tc.entries, nil },
			}
			got, _, err := checkRemoteGuard("", []string{"app"}, nil, "", deps)
			if got != tc.want {
				t.Fatalf("matched=%q want=%q", got, tc.want)
			}
			if tc.err != nil && !errors.Is(tc.err, os.ErrClosed) {
				if !errors.Is(err, tc.err) {
					t.Fatal(err)
				}
			} else if err != nil {
				t.Fatal(err)
			}
		})
	}
}
