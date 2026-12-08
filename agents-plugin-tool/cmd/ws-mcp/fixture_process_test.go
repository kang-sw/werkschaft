package main

import (
	"errors"
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsproctree"
)

var errProcessIdentityUnsupported = errors.New("process identity unsupported")

// Compare the kernel creation stamps used by each supported OS. The test
// process predates every fixture it launches; an older process is never ours.
func fixtureBornAfter(stamp, start string) bool {
	a, b := strings.Split(stamp, ":"), strings.Split(start, ":")
	if len(a) != len(b) || stamp == "" {
		return false
	}
	for i := range a {
		x, e := strconv.ParseUint(a[i], 10, 64)
		y, f := strconv.ParseUint(b[i], 10, 64)
		if e != nil || f != nil {
			return false
		}
		if x != y {
			return x > y
		}
	}
	return true
}

func captureFixtureProcess(pid int, markers []string, start string, identity func(int) (string, error), image func(int) (string, error)) string {
	before, err := identity(pid)
	if err != nil || !fixtureBornAfter(before, start) {
		return ""
	}
	// A nil marker set is used only for independently discovered descendants:
	// retained ancestry plus creation >= the authenticated root is the proof.
	if markers != nil {
		path, err := image(pid)
		if err != nil {
			return ""
		}
		owned := false
		for _, marker := range markers {
			if marker != "" && path == marker {
				owned = true
			}
		}
		if !owned {
			return ""
		}
	}
	after, err := identity(pid)
	if err != nil || before != after {
		return ""
	}
	return before
}

// Bracket fresh ancestry with child and authenticated-root identity reads.
// The discovery snapshot only nominates candidates: a reused PID first seen as
// a stable replacement must still prove ancestry inside this identity window.
func captureFixtureDescendant(pid, root int, rootStamp string, identity func(int) (string, error), snapshot func([]int) ([]wsproctree.Proc, error)) string {
	before, err := identity(pid)
	if err != nil || !fixtureBornAfter(before, rootStamp) {
		return ""
	}
	rootBefore, err := identity(root)
	if err != nil || rootBefore != rootStamp {
		return ""
	}
	tree, err := snapshot([]int{root})
	if err != nil {
		return ""
	}
	found := false
	for _, proc := range wsproctree.Descendants(tree, root) {
		if proc.PID == pid {
			found = true
			break
		}
	}
	rootAfter, rootErr := identity(root)
	after, childErr := identity(pid)
	if !found || rootErr != nil || childErr != nil || rootAfter != rootStamp || before != after {
		return ""
	}
	return before
}

// Authenticated roots supply an executable command marker. Discovered
// descendants independently prove creation at or after that root, and retain
// a stable kernel identity. Ancestry alone never grants termination authority.
func fixtureProcessTargets(t *testing.T, root int, stamp string) map[int]string {
	t.Helper()
	out := map[int]string{}
	start, err := dashboardProcessIdentity(os.Getpid())
	if err != nil || stamp == "" {
		return out
	}
	marker, err := dashboardProcessImage(root)
	if err != nil {
		return out
	}
	self, _ := os.Executable()
	markers := []string{marker, self}
	if got := captureFixtureProcess(root, markers, start, dashboardProcessIdentity, dashboardProcessImage); got != stamp {
		return out
	}
	out[root] = stamp
	children, err := wsproctree.Snapshot([]int{root})
	if err != nil {
		t.Logf("fixture process snapshot: %v", err)
		return out
	}
	for _, child := range children {
		if child.PID == root {
			continue
		}
		got := captureFixtureDescendant(child.PID, root, stamp, dashboardProcessIdentity, wsproctree.Snapshot)
		if got != "" {
			out[child.PID] = got
		} else {
			t.Logf("refusing unproven fixture descendant %d", child.PID)
		}
	}
	return out
}

// Keep the final identity read adjacent to the individual signal. POSIX has no
// portable atomic compare-identity-and-kill operation: PID reuse between that
// final read and kill remains an unavoidable syscall-sized TOCTOU bound.
func signalVerifiedFixture(pid int, stamp string, signal os.Signal, identity func(int) (string, error), send func(int, os.Signal) error) error {
	current, err := identity(pid)
	if err != nil {
		return err
	}
	if stamp == "" || current != stamp {
		return errors.New("fixture identity changed; signal refused")
	}
	return send(pid, signal)
}

func TestFixtureProcessValidation(t *testing.T) {
	for _, mode := range []string{"reused_at_capture", "unowned_descendant", "older_descendant", "reused_before_term", "reused_before_kill"} {
		t.Run(mode, func(t *testing.T) {
			current := "20"
			if mode == "older_descendant" {
				current = "5"
			}
			calls := 0
			identity := func(int) (string, error) {
				calls++
				if mode == "reused_at_capture" && calls == 2 {
					current = "30"
				}
				return current, nil
			}
			image := func(int) (string, error) {
				if mode == "unowned_descendant" {
					return "/unrelated", nil
				}
				return "/fixture", nil
			}
			stamp := captureFixtureProcess(42, []string{"/fixture"}, "10", identity, image)
			sent := 0
			send := func(int, os.Signal) error { sent++; return nil }
			if stamp != "" {
				if mode == "reused_before_term" {
					current = "30"
				}
				_ = signalVerifiedFixture(42, stamp, os.Interrupt, identity, send)
				if mode == "reused_before_kill" {
					current = "30"
				}
				_ = signalVerifiedFixture(42, stamp, os.Kill, identity, send)
			}
			want := 0
			if mode == "reused_before_kill" {
				want = 1
			}
			if sent != want {
				t.Fatalf("signals=%d want=%d", sent, want)
			}
		})
	}
}

func TestFixtureDescendantFreshAncestry(t *testing.T) {
	for _, mode := range []string{"replacement_before_first_identity", "replacement_during_snapshot", "root_replaced", "valid"} {
		t.Run(mode, func(t *testing.T) {
			child, root := "20", "10"
			identity := func(pid int) (string, error) {
				if pid == 1 {
					return root, nil
				}
				return child, nil
			}
			snapshot := func([]int) ([]wsproctree.Proc, error) {
				tree := []wsproctree.Proc{{PID: 1}, {PID: 2, PPID: 1}}
				switch mode {
				case "replacement_before_first_identity":
					// Initial discovery named PID 2; its stable replacement is no child.
					tree = []wsproctree.Proc{{PID: 1}, {PID: 2, PPID: 99}}
				case "replacement_during_snapshot":
					child = "30"
				case "root_replaced":
					root = "11"
				}
				return tree, nil
			}
			stamp := captureFixtureDescendant(2, 1, "10", identity, snapshot)
			sent := 0
			if stamp != "" {
				_ = signalVerifiedFixture(2, stamp, os.Kill, identity, func(int, os.Signal) error { sent++; return nil })
			}
			want := 0
			if mode == "valid" {
				want = 1
			}
			if sent != want {
				t.Fatalf("signals=%d want=%d", sent, want)
			}
		})
	}
}
