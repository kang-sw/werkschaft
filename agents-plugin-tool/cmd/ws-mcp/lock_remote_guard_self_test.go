package main

import (
	"errors"
	"os"
	"strings"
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

func TestRemoteGuardGlobSnapshotOrderAndExclusion(t *testing.T) {
	t.Run("order across eligible candidates", func(t *testing.T) {
		for _, tc := range []struct {
			name            string
			literals, globs []string
			entries         []guardProcess
			want            string
		}{
			{"glob configured order dominates", nil, []string{"zeta*", "alpha*"}, []guardProcess{{PID: 3, Name: "alpha.exe"}, {PID: 4, Name: "zeta.exe"}}, "zeta*"},
			{"glob configured order reversed candidates", nil, []string{"zeta*", "alpha*"}, []guardProcess{{PID: 4, Name: "zeta.exe"}, {PID: 3, Name: "alpha.exe"}}, "zeta*"},
			{"literal first across candidates", []string{"alpha.exe"}, []string{"zeta*"}, []guardProcess{{PID: 4, Name: "zeta.exe"}, {PID: 3, Name: "alpha.exe"}}, "alpha.exe"},
			{"literal configured order", []string{"zeta.exe", "alpha.exe"}, nil, []guardProcess{{PID: 3, Name: "alpha.exe"}, {PID: 4, Name: "zeta.exe"}}, "zeta.exe"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				deps := remoteGuardDeps{
					SelfPIDs: func() ([]uint32, error) { return nil, nil },
					Snapshot: func() ([]guardProcess, error) { return tc.entries, nil },
				}
				got, _, err := checkRemoteGuard("", tc.literals, tc.globs, "", deps)
				if err != nil || got != tc.want {
					t.Fatalf("matched=%q want=%q err=%v", got, tc.want, err)
				}
			})
		}
	})
	t.Run("self and parent exclusion", func(t *testing.T) {
		for _, tc := range []struct {
			name    string
			entries []guardProcess
			want    string
		}{
			{"self excluded external matched", []guardProcess{{PID: 10, Name: "app-self.exe"}, {PID: 11, Name: "APP-EXT.EXE"}}, "app-*"},
			{"self only", []guardProcess{{PID: 10, Name: "app-self.exe"}}, ""},
			{"stable parent excluded", []guardProcess{{PID: 12, ParentPID: 10, Name: "app-child.exe"}}, ""},
		} {
			t.Run(tc.name, func(t *testing.T) {
				deps := remoteGuardDeps{
					SelfPIDs: func() ([]uint32, error) { return []uint32{10}, nil },
					Snapshot: func() ([]guardProcess, error) { return tc.entries, nil },
				}
				got, _, err := checkRemoteGuard("", nil, []string{"app-*"}, "", deps)
				if err != nil || got != tc.want {
					t.Fatalf("matched=%q want=%q err=%v", got, tc.want, err)
				}
			})
		}
	})
}

func TestRemoteGuardGlobSnapshotMatchErrors(t *testing.T) {
	t.Run("candidate scan error", func(t *testing.T) {
		globs := []string{"app-*"}
		deps := remoteGuardDeps{
			SelfPIDs: func() ([]uint32, error) { return nil, nil },
			Snapshot: func() ([]guardProcess, error) {
				globs[0] = "["
				return []guardProcess{{PID: 2, Name: "APP-7.EXE"}}, nil
			},
		}
		_, _, err := checkRemoteGuard("", nil, globs, "", deps)
		globs[0] = "app-*"
		if err == nil || !strings.Contains(err.Error(), "guard process glob") {
			t.Fatal(err)
		}
	})
	t.Run("eligible rematch error", func(t *testing.T) {
		globs := []string{"app-*"}
		calls := 0
		deps := remoteGuardDeps{
			SelfPIDs: func() ([]uint32, error) {
				calls++
				if calls == 2 {
					globs[0] = "["
				}
				return nil, nil
			},
			Snapshot: func() ([]guardProcess, error) {
				return []guardProcess{{PID: 2, Name: "APP-7.EXE"}}, nil
			},
		}
		_, _, err := checkRemoteGuard("", nil, globs, "", deps)
		globs[0] = "app-*"
		if err == nil || !strings.Contains(err.Error(), "guard process glob") {
			t.Fatal(err)
		}
	})
	t.Run("snapshot error", func(t *testing.T) {
		sentinel := errors.New("injected snapshot failure")
		deps := remoteGuardDeps{
			SelfPIDs: func() ([]uint32, error) { return nil, nil },
			Snapshot: func() ([]guardProcess, error) { return nil, sentinel },
		}
		_, _, err := checkRemoteGuard("", nil, []string{"app-*"}, "", deps)
		if !errors.Is(err, sentinel) {
			t.Fatal(err)
		}
	})
}
