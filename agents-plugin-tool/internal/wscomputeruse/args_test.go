package wscomputeruse

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestValidationAndDuration(t *testing.T) {
	bad := [][]string{
		nil, {"local"}, {"remote", "qinfo"}, {"--delay", "local", "winbox", "qinfo"},
		{"local", "--bridge"}, {"local", "--remote-bin", "x"}, {"local", "--expect-version", "x"},
		{"local", "qinfo", "--out", "x"}, {"local", "--inline-captures", "qinfo"}, {"local", "--cancel-on-stdin-eof", "qinfo"},
		{"local", "-f", "-"}, {"local", "--file", "-"}, {"--file", "local", "winbox"},
		{"local", "qinfo", "--timeout", "541s"}, {"local", "qinfo", "--timeout", "NaN"}, {"local", "qinfo", "--timeout", "Inf"},
		{"local", "qinfo", "--timeout", "-1"}, {"local", "qinfo", "--timeout", "1m"},
		{"local", "qinfo", "--timeout"}, {"local", "--help"}, {"--help", "--version"},
		{"local", "--timeout=1s", "qinfo"}, {"local", strings.Repeat("a", 65537)},
		{"local", "a\x00b"}, make([]string, 65),
	}
	for _, args := range bad {
		if _, err := validate(args); err == nil {
			t.Errorf("accepted invalid args %#v", args)
		}
	}
	long := strings.Repeat("x", 65536)
	if _, err := validate([]string{"local", long, long, long, long}); err == nil {
		t.Error("accepted total overflow")
	}
	good := [][]string{
		{"--help"}, {"--help-macos"}, {"--help-windows"}, {"--help-remote"}, {"--version"},
		{"local", "qinfo"}, {"local", "--ping"}, {"local", "--request-perms"},
		{"--delay", "10", "local", "exec[anything]"}, {"--file", "relative.txt", "local"},
		{"local", "qinfo", "--timeout", "540s"}, {"local", "qinfo", "--timeout", "0"},
		{"local", "qinfo", "--timeout", "1.5s"}, {"local", "qinfo", "--timeout", "10.5ms"},
	}
	for _, args := range good {
		if _, err := validate(args); err != nil {
			t.Errorf("rejected %#v: %v", args, err)
		}
	}
	for raw, want := range map[string]time.Duration{"1.5s": 1500 * time.Millisecond, "1.5ms": 2 * time.Millisecond, "20": 20 * time.Millisecond, "0": 0, "1e2": 100 * time.Millisecond} {
		got, err := parseDuration(raw)
		if err != nil || got != want {
			t.Errorf("%s => %s %v; want %s", raw, got, err, want)
		}
	}
}
func TestCodeModeDeadlineClamp(t *testing.T) {
	p, _ := validate([]string{"local", "ok"})
	// Deadlines here test budget arithmetic, never scheduler progress.
	now := time.Now()
	ctx, cancel := context.WithDeadline(context.Background(), now.Add(100*time.Second))
	defer cancel()
	d, notice, err := timeoutAt(ctx, p, true, now)
	if err != nil || d != 85*time.Second || !strings.Contains(notice, "clamped") {
		t.Fatalf("clamp: %s %s %v", d, notice, err)
	}
	d, notice, err = effectiveTimeout(ctx, p, false)
	if err != nil || d != 300*time.Second || notice != "" {
		t.Fatalf("direct: %s %s %v", d, notice, err)
	}
	short, cancelShort := context.WithDeadline(context.Background(), time.Now().Add(19*time.Second))
	defer cancelShort()
	if _, _, err = effectiveTimeout(short, p, true); err == nil {
		t.Fatal("accepted ws/do budget below 5s")
	}
}
func TestRejectedArgsNeverSpawn(t *testing.T) {
	h, bin := newFake(t)
	m := NewManager()
	r := request(t, bin, "ok")
	r.Args = []string{"--delay", "local", "remote", "ok"}
	if _, err := m.Run(context.Background(), r); err == nil {
		t.Fatal("invalid args accepted")
	}
	if len(h.events) != 0 {
		t.Fatal("validation spawned binary")
	}
	r.Args = []string{"local", "ok"}
	r.CodeMode = true
	ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(19*time.Second))
	defer cancel()
	if _, err := m.Run(ctx, r); err == nil {
		t.Fatal("insufficient budget accepted")
	}
	if len(h.events) != 0 {
		t.Fatal("budget rejection spawned binary")
	}
}
