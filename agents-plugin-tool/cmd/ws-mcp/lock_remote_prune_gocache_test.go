package main

import (
	"bytes"
	"errors"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gofrs/flock"
	"github.com/kang-sw/devenv/internal/wslockremote"
)

func TestRemoteEnvGoCache(t *testing.T) {
	for _, tc := range []struct {
		name         string
		base         []string
		overlay      map[string]string
		cache, flags string
	}{
		{"unset", nil, nil, "managed", "-trimpath"},
		{"empty", []string{"GOCACHE="}, nil, "managed", "-trimpath"},
		{"mixed empty", []string{"gocache=old"}, map[string]string{"GoCache": ""}, "managed", "-trimpath"},
		{"caller", nil, map[string]string{"GOCACHE": "custom"}, "custom", "-trimpath"},
		{"base", []string{"GOCACHE=custom"}, nil, "custom", "-trimpath"},
		{"off", []string{"GOCACHE=off"}, nil, "off", "-trimpath"},
		{"last wins", []string{"GOCACHE=old", "gocache=off"}, nil, "off", "-trimpath"},
		{"flags", []string{"GOFLAGS=-race"}, nil, "managed", "-race -trimpath"},
		{"quoted", []string{"GOFLAGS='-ldflags=-X main.tag=-trimpath'"}, nil, "managed", "'-ldflags=-X main.tag=-trimpath' -trimpath"},
		{"double quoted", []string{`GOFLAGS="-ldflags=-X main.tag=-trimpath"`}, nil, "managed", `"-ldflags=-X main.tag=-trimpath" -trimpath`},
		{"mid-token single quote", []string{"GOFLAGS=-ldflags='-X main.tag -trimpath foo'"}, nil, "managed", "-ldflags='-X main.tag -trimpath foo' -trimpath"},
		{"mid-token double quote", []string{`GOFLAGS=-ldflags="-X main.tag -trimpath foo"`}, nil, "managed", `-ldflags="-X main.tag -trimpath foo" -trimpath`},
		{"quoted trimpath token", []string{"GOFLAGS='-trimpath'"}, nil, "managed", "'-trimpath'"},
		{"malformed", []string{"GOFLAGS='oops -race"}, nil, "managed", "'oops -race -trimpath"},
		{"present", []string{"GOFLAGS=-trimpath"}, nil, "managed", "-trimpath"},
		{"double dash", []string{"GOFLAGS=--trimpath"}, nil, "managed", "--trimpath"},
		{"true", []string{"GOFLAGS=-trimpath=true"}, nil, "managed", "-trimpath=true"},
		{"false", []string{"GOFLAGS=-trimpath=false"}, nil, "managed", "-trimpath=false"},
		{"double false", []string{"GOFLAGS=--trimpath=false"}, nil, "managed", "--trimpath=false"},
		{"base optout", []string{"WS_LOCK_DISABLE_TRIMPATH=1", "GOFLAGS=-race"}, nil, "managed", "-race"},
		{"caller optout", nil, map[string]string{"ws_lock_disable_trimpath": "1"}, "managed", ""},
		{"override zero", []string{"WS_LOCK_DISABLE_TRIMPATH=1"}, map[string]string{"WS_LOCK_DISABLE_TRIMPATH": "0"}, "managed", "-trimpath"},
		{"override empty", []string{"WS_LOCK_DISABLE_TRIMPATH=1"}, map[string]string{"WS_LOCK_DISABLE_TRIMPATH": ""}, "managed", "-trimpath"},
		{"mixed flags", []string{"GOFLAGS=-old"}, map[string]string{"goflags": "-race"}, "managed", "-race -trimpath"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			out := remoteEnv(tc.base, tc.overlay, root, "common", "work")
			effective := func(key string) string {
				v := ""
				for _, p := range out {
					k, x, _ := strings.Cut(p, "=")
					if strings.EqualFold(k, key) {
						v = x
					}
				}
				return v
			}
			want := tc.cache
			if want == "managed" {
				want = remoteGoCacheDir(root)
			}
			if effective("GOCACHE") != want || effective("GOFLAGS") != tc.flags {
				t.Fatal(out, want, tc.flags)
			}
			// Injection must eliminate mixed-case duplicates.
			if want == remoteGoCacheDir(root) {
				n := 0
				for _, p := range out {
					k, _, _ := strings.Cut(p, "=")
					if strings.EqualFold(k, "GOCACHE") {
						n++
					}
				}
				if n != 1 {
					t.Fatal(out)
				}
			}
			if effective("WS_SYS_LOCK_COMMON_DIR") != "common" || effective("WS_SYS_LOCK_WORK_DIR") != "work" {
				t.Fatal(out)
			}
			pruneExists(t, remoteGoCacheDir(root), false)
		})
	}
}

func goCacheFile(t *testing.T, o remotePruneOptions, name string, age time.Duration, size int) string {
	t.Helper()
	p := filepath.Join(remoteGoCacheDir(o.Root), filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(p), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, make([]byte, size), 0600); err != nil {
		t.Fatal(err)
	}
	at := o.Now().Add(-age)
	if err := os.Chtimes(p, at, at); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestGoCachePruneBudgetAndProtection(t *testing.T) {
	for _, tc := range []struct {
		name   string
		cap    int64
		age    time.Duration
		remain int
	}{
		{"disabled", -1, 10 * time.Hour, 3}, {"exact cap", 30, 10 * time.Hour, 3},
		{"hysteresis", 25, 10 * time.Hour, 2}, {"fresh", 1, time.Hour, 3}, {"cutoff", 1, 6 * time.Hour, 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			o := pruneFixture(t)
			o.GocacheMaxBytes = tc.cap
			var files []string
			for _, n := range []string{"00/a", "00/b", "01/c"} {
				files = append(files, goCacheFile(t, o, n, tc.age, 10))
			}
			if err := remotePrune(o); err != nil {
				t.Fatal(err)
			}
			for i, p := range files {
				pruneExists(t, p, i >= 3-tc.remain)
			}
		})
	}
	o := pruneFixture(t)
	if err := remotePrune(o); err != nil {
		t.Fatal(err)
	}
	if err := remotePruneGoCache(remotePruneOptions{Root: "invalid", GocacheMaxBytes: -1}, o.Now()); err != nil {
		t.Fatal(err)
	}
	if got := remoteGoCacheTarget(math.MaxInt64); got != 7378697629483820645 {
		t.Fatal(got)
	}
	// Evict strictly oldest mtime first, independent of lexical path order.
	o = pruneFixture(t)
	o.GocacheMaxBytes = 25
	newest := goCacheFile(t, o, "00/a", 7*time.Hour, 10)
	oldest := goCacheFile(t, o, "ff/z", 12*time.Hour, 10)
	middle := goCacheFile(t, o, "55/m", 9*time.Hour, 10)
	if err := remotePrune(o); err != nil {
		t.Fatal(err)
	}
	pruneExists(t, oldest, false)
	pruneExists(t, middle, true)
	pruneExists(t, newest, true)
}

func TestGoCacheMetadataAndRefresh(t *testing.T) {
	o := pruneFixture(t)
	o.GocacheMaxBytes = 1
	a := goCacheFile(t, o, "00/a", 20*time.Hour, 10)
	b := goCacheFile(t, o, "00/b", 10*time.Hour, 10)
	readme := goCacheFile(t, o, "README", 30*time.Hour, 10)
	trim := goCacheFile(t, o, "trim.txt", 30*time.Hour, 10)
	o.RemoveFile = func(p string) error {
		if p == a {
			now := o.Now()
			if err := os.Chtimes(b, now, now); err != nil {
				return err
			}
		}
		return os.Remove(p)
	}
	if err := remotePrune(o); err != nil {
		t.Fatal(err)
	}
	pruneExists(t, a, false)
	for _, p := range []string{b, readme, trim} {
		pruneExists(t, p, true)
	}
}

func TestGoCacheIndependentOfWorkspace(t *testing.T) {
	for _, mode := range []string{"admission", "snapshot", "scan"} {
		t.Run(mode, func(t *testing.T) {
			o := pruneFixture(t)
			o.GocacheMaxBytes = 1
			file := goCacheFile(t, o, "00/a", 10*time.Hour, 10)
			workspace := pruneDir(t, o, "Projects/p/key__lane", 200*time.Hour, 1)
			var want error
			switch mode {
			case "admission":
				gate := flock.New(filepath.Join(o.Root, ".ws-prune-admission.lock"))
				if err := gate.RLock(); err != nil {
					t.Fatal(err)
				}
				defer gate.Close()
			case "snapshot":
				want = errors.New("identity-less snapshot")
				o.Snapshot = func() (map[string]bool, error) { return nil, want }
			case "scan":
				if err := os.Rename(filepath.Join(o.Root, "Projects"), filepath.Join(o.Root, "saved")); err != nil {
					t.Fatal(err)
				}
				workspace = filepath.Join(o.Root, "saved/p/key__lane")
				if err := os.Symlink(t.TempDir(), filepath.Join(o.Root, "Projects")); err != nil {
					t.Fatal(err)
				}
			}
			err := remotePrune(o)
			if mode == "snapshot" && !errors.Is(err, want) {
				t.Fatal(err)
			}
			if mode == "scan" && err == nil {
				t.Fatal("missing scan error")
			}
			if mode == "admission" && err != nil {
				t.Fatal(err)
			}
			pruneExists(t, file, false)
			pruneExists(t, workspace, true)
		})
	}
}

func TestGoCacheConfinementAndLinks(t *testing.T) {
	o := pruneFixture(t)
	o.GocacheMaxBytes = 1
	safe := goCacheFile(t, o, "00/a", 10*time.Hour, 10)
	if err := remotePruneGoCacheConfined(o.Root, safe); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{o.Root, remoteGoCacheDir(o.Root), filepath.Join(o.Root, "Common/a"), filepath.Join(o.Root, "Projects/p/a"), filepath.Join(o.Root, "../outside"), "/storage/.ws-go-build"} {
		if err := remotePruneGoCacheConfined(o.Root, p); err == nil {
			t.Fatal(p)
		}
	}
	external := filepath.Join(t.TempDir(), "keep")
	if err := os.WriteFile(external, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(remoteGoCacheDir(o.Root), "link")
	if err := os.Symlink(external, link); err != nil {
		t.Fatal(err)
	}
	shard := filepath.Join(remoteGoCacheDir(o.Root), "shard")
	if err := os.Symlink(filepath.Dir(external), shard); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{link, filepath.Join(shard, "keep")} {
		if err := remotePruneGoCacheConfined(o.Root, p); err == nil {
			t.Fatal(p)
		}
	}
	common := pruneDir(t, o, "Common/p/cache", 300*time.Hour, 10)
	if err := remotePrune(o); err != nil {
		t.Fatal(err)
	}
	pruneExists(t, external, true)
	pruneExists(t, common, true)
	o = pruneFixture(t)
	if err := os.Symlink(filepath.Dir(external), remoteGoCacheDir(o.Root)); err != nil {
		t.Fatal(err)
	}
	raw := []string{`{"Root":` + strconv.Quote(o.Root) + `,"LockRoot":` + strconv.Quote(o.LockRoot) + `}`}
	if code := lockRemotePruneWith(raw, remotePrune); code != 0 {
		t.Fatal(code)
	}
	pruneExists(t, filepath.Join(o.Root, ".ws-prune-notice"), true)
	pruneExists(t, external, true)
}

func TestGoCachePayloadCompatibility(t *testing.T) {
	for _, cap := range []int64{123, -1} {
		o := pruneFixture(t)
		var diagnostic bytes.Buffer
		s := wslockremote.Control{RemoteRoot: o.Root, PruneGocacheMaxBytes: cap, PruneGocacheProtectHours: 12}
		called := false
		startRemotePruneWith(s, o.LockRoot, &diagnostic, func(cmd *exec.Cmd) error {
			lockRemotePruneWith(cmd.Args[2:], func(got remotePruneOptions) error {
				called = true
				if got.GocacheMaxBytes != cap || got.GocacheProtectHours != 12 {
					t.Fatal(got)
				}
				return nil
			})
			return nil
		})
		if !called || diagnostic.Len() != 0 {
			t.Fatal(called, diagnostic.String())
		}
	}
	o := pruneFixture(t)
	raw := `{"Root":` + strconv.Quote(o.Root) + `,"LockRoot":` + strconv.Quote(o.LockRoot) + `}`
	called := false
	lockRemotePruneWith([]string{raw}, func(got remotePruneOptions) error {
		called = true
		if got.GocacheMaxBytes != 0 || got.GocacheProtectHours != 0 {
			t.Fatal(got)
		}
		// Default cap and protection preserve this small aged cache.
		p := goCacheFile(t, o, "00/a", time.Hour, 1)
		got.Now = o.Now
		got.Settle = o.Settle
		if err := remotePrune(got); err != nil {
			t.Fatal(err)
		}
		pruneExists(t, p, true)
		return nil
	})
	if !called {
		t.Fatal("legacy payload not decoded")
	}
}
