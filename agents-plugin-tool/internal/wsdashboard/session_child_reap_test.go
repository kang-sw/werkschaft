package wsdashboard

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// Use a fresh daemon for tests that exercise a single reap pass at a time.
func reapDetachedChildren(ctx context.Context, dir string, remove func(string) error) error {
	d := &Daemon{dir: dir}
	d.childGC.remove = remove
	return d.reapDetachedChildren(ctx, time.Now())
}

func childReapFixture(t *testing.T, dir string) string {
	t.Helper()
	dest, err := prepareChildDetach(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(dest, 0700); err != nil {
		t.Fatal(err)
	}
	return dest
}

func TestSessionGCChildReapBounded(t *testing.T) {
	dir := t.TempDir()
	dest := childReapFixture(t, dir)
	for i := 0; i < childReapBudget*3; i++ {
		if err := os.WriteFile(filepath.Join(dest, fmt.Sprint(i)), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	calls := 0
	if err := reapDetachedChildren(context.Background(), dir, func(p string) error { calls++; return os.Remove(p) }); err != nil {
		t.Fatal(err)
	}
	if calls > childReapBudget {
		t.Fatalf("unbounded deletes: %d", calls)
	}
	if _, err := os.Stat(dest); err != nil {
		t.Fatalf("large tree removed in one pass: %v", err)
	}
	for i := 0; i < 10; i++ {
		if err := reapDetachedChildren(context.Background(), dir, nil); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := os.Stat(filepath.Dir(dest)); !os.IsNotExist(err) {
		t.Fatalf("not reaped: %v", err)
	}
}

func TestSessionGCChildReapDeepWide(t *testing.T) {
	dir := t.TempDir()
	dest := childReapFixture(t, dir)
	path := dest
	for depth := 0; depth < 12; depth++ {
		path = filepath.Join(path, "nested")
		if err := os.Mkdir(path, 0700); err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < childReapBudget*2; i++ {
		if err := os.WriteFile(filepath.Join(path, fmt.Sprint(i)), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	for pass := 0; pass < 8; pass++ {
		if err := reapDetachedChildren(context.Background(), dir, nil); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := os.Stat(filepath.Dir(dest)); !os.IsNotExist(err) {
		t.Fatalf("deep tree stalled: %v", err)
	}
}

func TestSessionGCChildReapRetryCancelReplacement(t *testing.T) {
	dir := t.TempDir()
	dest := childReapFixture(t, dir)
	locked := filepath.Join(dest, "locked")
	other := filepath.Join(dest, "other")
	for _, p := range []string{locked, other} {
		if err := os.WriteFile(p, nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	denied := errors.New("locked")
	err := reapDetachedChildren(context.Background(), dir, func(p string) error {
		if p == locked {
			return denied
		}
		return os.Remove(p)
	})
	if !errors.Is(err, denied) {
		t.Fatalf("lost failure: %v", err)
	}
	if _, err := os.Stat(other); !os.IsNotExist(err) {
		t.Fatalf("sibling stalled: %v", err)
	}
	if err := os.WriteFile(other, nil, 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	calls := 0
	err = reapDetachedChildren(ctx, dir, func(p string) error { calls++; cancel(); return denied })
	if !errors.Is(err, context.Canceled) || calls != 1 {
		t.Fatalf("cancel: %v, calls %d", err, calls)
	}
	// Recreated live session path is outside the detached wrapper.
	live := filepath.Join(dir, "sessions", "same-id")
	if err := os.MkdirAll(live, 0700); err != nil {
		t.Fatal(err)
	}
	if err := reapDetachedChildren(context.Background(), dir, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(live); err != nil {
		t.Fatal(err)
	}
	next, err := prepareChildDetach(dir)
	if err != nil {
		t.Fatal(err)
	}
	if next == dest {
		t.Fatal("destination reused")
	}
	if _, err := os.Lstat(next); !os.IsNotExist(err) {
		t.Fatalf("destination exists: %v", err)
	}
}

func TestSessionGCChildReapUnrelatedAndLinks(t *testing.T) {
	dir := t.TempDir()
	dest := childReapFixture(t, dir)
	root := filepath.Dir(filepath.Dir(dest))
	unrelated := filepath.Join(root, "child-not-owned")
	if err := os.Mkdir(unrelated, 0700); err != nil {
		t.Fatal(err)
	}
	outside := t.TempDir()
	marker := filepath.Join(outside, "keep")
	if err := os.WriteFile(marker, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" {
		for _, link := range []string{filepath.Join(dest, "link"), filepath.Join(root, "child-123")} {
			if err := os.Symlink(outside, link); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := reapDetachedChildren(context.Background(), dir, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(filepath.Dir(dest)); !os.IsNotExist(err) {
		t.Fatalf("linked subtree wrapper not removed: %v", err)
	}
	if runtime.GOOS != "windows" {
		if _, err := os.Lstat(filepath.Join(dest, "link")); !os.IsNotExist(err) {
			t.Fatalf("inner directory link not removed: %v", err)
		}
		if info, err := os.Lstat(filepath.Join(root, "child-123")); err != nil || info.Mode()&os.ModeSymlink == 0 {
			t.Fatalf("linked wrapper not preserved: %v", err)
		}
	}
	for _, p := range []string{unrelated, marker} {
		if _, err := os.Stat(p); err != nil {
			t.Fatal(err)
		}
	}
	if runtime.GOOS != "windows" {
		bad := t.TempDir()
		if err := os.Symlink(outside, filepath.Join(bad, ".session-reap")); err != nil {
			t.Fatal(err)
		}
		if _, err := prepareChildDetach(bad); err == nil {
			t.Fatal("accepted symlink root")
		}
		if err := reapDetachedChildren(context.Background(), bad, nil); err == nil {
			t.Fatal("traversed symlink root")
		}
	}
}

// Exercise stable filesystem order without assuming lexical Readdirnames order.
func TestSessionGCChildReapWrapperCooldown(t *testing.T) {
	dir := t.TempDir()
	for i := 0; i < 2; i++ {
		childReapFixture(t, dir)
	}
	root := filepath.Join(dir, ".session-reap")
	f, err := os.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	names, readErr := f.Readdirnames(2)
	closeErr := f.Close()
	if readErr != nil || closeErr != nil || len(names) != 2 {
		t.Fatalf("read wrappers: %v %v %v", names, readErr, closeErr)
	}
	blocked := filepath.Join(root, names[0])
	healthy := filepath.Join(root, names[1])
	attachments := filepath.Join(blocked, "session", "inbox", "attachments")
	if err := os.MkdirAll(attachments, 0700); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 252; i++ {
		if err := os.WriteFile(filepath.Join(attachments, fmt.Sprint(i)), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	d := &Daemon{dir: dir}
	denied := errors.New("denied")
	calls := 0
	denyBlocked := true
	d.childGC.remove = func(p string) error {
		rel, err := filepath.Rel(blocked, p)
		if err != nil {
			t.Fatal(err)
		}
		if rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && denyBlocked {
			calls++
			return denied
		}
		return os.Remove(p)
	}
	now := time.Unix(1700000000, 0)
	// This unseen prior deadline must survive the full-budget first pass.
	unseen := "child-99999999999999999999"
	d.childGC.reapRetry = map[string]time.Time{unseen: now.Add(12 * time.Hour)}
	if err := d.reapDetachedChildren(context.Background(), now); !errors.Is(err, denied) {
		t.Fatalf("lost denial: %v", err)
	}
	deadline := now.Add(12 * time.Hour)
	if calls != 252 || len(d.childGC.reapRetry) != 2 || !d.childGC.reapRetry[names[0]].Equal(deadline) {
		t.Fatalf("full-budget failure: calls=%d retry=%v", calls, d.childGC.reapRetry)
	}
	if !d.childGC.reapRetry[unseen].Equal(deadline) {
		t.Fatalf("unseen cooldown lost on truncated scan: %v", d.childGC.reapRetry)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := d.reapDetachedChildren(ctx, now.Add(time.Hour)); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled pass: %v", err)
	}
	if len(d.childGC.reapRetry) != 2 || !d.childGC.reapRetry[names[0]].Equal(deadline) || !d.childGC.reapRetry[unseen].Equal(deadline) {
		t.Fatalf("cancelled scan lost cooldowns: %v", d.childGC.reapRetry)
	}
	if err := d.reapDetachedChildren(context.Background(), now.Add(6*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if calls != 252 {
		t.Fatalf("cooling subtree retried: %d removal attempts", calls)
	}
	if _, retained := d.childGC.reapRetry[unseen]; retained {
		t.Fatalf("complete listing retained vanished cooldown: %v", d.childGC.reapRetry)
	}
	if _, err := os.Lstat(healthy); !os.IsNotExist(err) {
		t.Fatalf("healthy sibling stalled: %v", err)
	}
	if _, err := os.Lstat(blocked); err != nil {
		t.Fatalf("cooling wrapper removed: %v", err)
	}
	if !d.childGC.reapRetry[names[0]].Equal(deadline) {
		t.Fatalf("skip extended deadline: %v", d.childGC.reapRetry)
	}
	denyBlocked = false
	// The entry budget permits the files, but leaves directory cleanup for
	// another pass; successful progress must not install another cooldown.
	if err := d.reapDetachedChildren(context.Background(), deadline); err != nil {
		t.Fatal(err)
	}
	if len(d.childGC.reapRetry) != 0 {
		t.Fatalf("partial progress penalized: %v", d.childGC.reapRetry)
	}
	if err := d.reapDetachedChildren(context.Background(), deadline); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(blocked); !os.IsNotExist(err) {
		t.Fatalf("retry did not finish: %v", err)
	}
	// Disappearing wrappers must evict even an unexpired retry row.
	d.childGC.reapRetry[names[0]] = deadline.Add(12 * time.Hour)
	if err := d.reapDetachedChildren(context.Background(), deadline); err != nil {
		t.Fatal(err)
	}
	if len(d.childGC.reapRetry) != 0 {
		t.Fatalf("vanished wrapper retained: %v", d.childGC.reapRetry)
	}
}
