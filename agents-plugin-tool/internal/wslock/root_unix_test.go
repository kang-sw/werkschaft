//go:build darwin || linux

package wslock

import (
	"errors"
	"os/user"
	"path/filepath"
	"testing"
)

func TestAnchoredPathsFailClosed(t *testing.T) {
	saved := currentUser
	t.Cleanup(func() { currentUser = saved })
	t.Setenv("HOME", t.TempDir())
	t.Setenv("USERPROFILE", t.TempDir())
	lookupErr := errors.New("passwd unavailable")
	for _, tc := range []struct {
		name string
		user *user.User
		err  error
	}{
		{"lookup", nil, lookupErr}, {"empty", &user.User{}, nil}, {"nil", nil, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			currentUser = func() (*user.User, error) { return tc.user, tc.err }
			for _, resolve := range []func() (string, error){Root, ProfilePath} {
				path, err := resolve()
				if path != "" || err == nil {
					t.Fatalf("environment fallback: %q %v", path, err)
				}
				if tc.err != nil && !errors.Is(err, tc.err) {
					t.Fatalf("lost lookup error: %v", err)
				}
			}
			if l, err := New("", Options{}); err == nil {
				_ = l.Close()
				t.Fatal("New used HOME fallback")
			}
		})
	}
	anchored := t.TempDir()
	currentUser = func() (*user.User, error) { return &user.User{HomeDir: anchored}, nil }
	root, err := Root()
	if err != nil || root != filepath.Join(anchored, ".ws", "locks") {
		t.Fatal(root, err)
	}
	profile, err := ProfilePath()
	if err != nil || profile != filepath.Join(anchored, ".werkschaft", "sys_lock_profile.json") {
		t.Fatal(profile, err)
	}
}
