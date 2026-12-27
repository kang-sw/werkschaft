package wscodeindex

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// The time-limit tests replace the text tier's timer (textLimits.after) and
// expire it from inside Include or OpenDirty, so a search stops at a chosen
// file and nothing waits or depends on elapsed time.

// manualLimit is a time limit that passes only when expire is called.
type manualLimit struct {
	expire           func()
	armed            time.Duration
	started, stopped int
}

func (l *manualLimit) limits() textLimits {
	lim := defaultTextLimits
	lim.after = func(d time.Duration, expire func()) func() bool {
		l.started++
		l.armed, l.expire = d, expire
		return func() bool { l.stopped++; return true }
	}
	return lim
}

func deadlineRepo(t *testing.T) *gitRepo {
	t.Helper()
	return newGitRepo(t, map[string]string{
		"a.txt": "hit 1\nmiss\nhit 3\n", "b.txt": "hit b\n", "c.txt": "hit c\n",
	})
}

// assertTimeLimit requires the partial-result error of an expired limit,
// which must not look like the caller's own context ending.
func assertTimeLimit(t *testing.T, what string, err error) {
	t.Helper()
	if !errors.Is(err, ErrTextIncomplete) || !errors.Is(err, ErrTextTimeLimit) {
		t.Fatalf("%s: err = %v, want ErrTextIncomplete and ErrTextTimeLimit", what, err)
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("%s: the local limit looks like the caller's context: %v", what, err)
	}
}

func TestTextDeadlineKeepsPartialRows(t *testing.T) {
	repo := deadlineRepo(t)
	for _, tc := range []struct {
		name          string
		offset, limit int
		atOpen        bool // expire while b.txt is opened, else at its Include
		want          []string
		opened        []string
	}{
		{"at include", 0, 10, false, []string{"a.txt:1:hit 1", "a.txt:3:hit 3"}, []string{"a.txt", "b.txt"}},
		{"at open", 0, 10, true, []string{"a.txt:1:hit 1", "a.txt:3:hit 3"}, []string{"a.txt", "b.txt"}},
		{"page inside the partial rows", 1, 1, false, []string{"a.txt:3:hit 3"}, []string{"a.txt", "b.txt"}},
		{"before the requested offset", 7, 10, false, nil, []string{"a.txt", "b.txt"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			clock, opener := &manualLimit{}, &countingOpener{}
			opts := textOpts(repo)
			opts.OpenDirty = func(p string) (*os.File, error) {
				if tc.atOpen && filepath.Base(p) == "b.txt" {
					clock.expire()
				}
				return opener.open(p)
			}
			q := Query{Pattern: "hit", Offset: tc.offset, Limit: tc.limit, Include: func(p string) bool {
				if !tc.atOpen && p == "b.txt" {
					clock.expire()
				}
				return true
			}}
			rows, n, err := searchText(context.Background(), opts, q, true, clock.limits())
			assertTimeLimit(t, tc.name, err)
			assertStrings(t, "rows", textHits(rows), tc.want...)
			if n != 2 {
				t.Fatalf("count = %d, want the 2 matches found before the limit", n)
			}
			// The file being opened is not matched, and no later one is read.
			assertStrings(t, "opened", opener.take(repo.root), tc.opened...)
			if clock.armed != TextTimeLimit || clock.started != 1 || clock.stopped != 1 {
				t.Fatalf("timer armed for %v, started %d, stopped %d", clock.armed, clock.started, clock.stopped)
			}
		})
	}
}

// The limit covers git's listing: one that has passed before git starts
// answers with nothing found rather than a git failure.
func TestTextDeadlineBeforeListing(t *testing.T) {
	repo := deadlineRepo(t)
	log := &scopeIncludeLog{}
	lim := defaultTextLimits
	lim.after = func(_ time.Duration, expire func()) func() bool {
		expire()
		return func() bool { return false }
	}
	rows, n, err := searchText(context.Background(), textOpts(repo), Query{Pattern: "hit", Limit: 10, Include: log.include}, true, lim)
	assertTimeLimit(t, "expired at start", err)
	if len(rows) != 0 || n != 0 || len(log.paths()) != 0 {
		t.Fatalf("rows=%v n=%d included=%v", textHits(rows), n, log.paths())
	}
}

func TestTextDeadlineUnexpired(t *testing.T) {
	repo := deadlineRepo(t)
	clock := &manualLimit{}
	rows, n, err := searchText(context.Background(), textOpts(repo), Query{Pattern: "hit", Limit: 10}, true, clock.limits())
	if err != nil || n != 4 || len(rows) != 4 {
		t.Fatalf("rows=%v n=%d err=%v", textHits(rows), n, err)
	}
	if clock.started != 1 || clock.stopped != 1 {
		t.Fatalf("timer started %d, stopped %d", clock.started, clock.stopped)
	}
	if TextTimeLimit < 2*time.Second || TextTimeLimit > 3*time.Second || defaultTextLimits.wall != TextTimeLimit {
		t.Fatalf("TextTimeLimit %v (default %v) is outside 2-3s", TextTimeLimit, defaultTextLimits.wall)
	}
}

// The caller's own cancellation or deadline is an error without rows, even
// when the time limit has passed first.
func TestTextDeadlineCallerContextWins(t *testing.T) {
	repo := deadlineRepo(t)
	for _, tc := range []struct {
		name        string
		cause       error
		expireFirst bool
	}{
		{"canceled", context.Canceled, false},
		{"canceled after the limit", context.Canceled, true},
		{"deadline after the limit", context.DeadlineExceeded, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancelCause(context.Background())
			defer cancel(nil)
			clock := &manualLimit{}
			q := Query{Pattern: "hit", Limit: 10, Include: func(p string) bool {
				if p == "b.txt" {
					if tc.expireFirst {
						clock.expire()
					}
					cancel(tc.cause)
				}
				return true
			}}
			rows, n, err := searchText(ctx, textOpts(repo), q, true, clock.limits())
			if !errors.Is(err, tc.cause) || errors.Is(err, ErrTextIncomplete) || errors.Is(err, ErrTextTimeLimit) {
				t.Fatalf("err = %v, want only %v", err, tc.cause)
			}
			if rows != nil || n != 0 {
				t.Fatalf("rows=%v n=%d after the caller ended", textHits(rows), n)
			}
			if clock.stopped != 1 {
				t.Fatalf("timer stopped %d times", clock.stopped)
			}
		})
	}
}

// Usage classification shares the byte bounds but not the time limit.
func TestTextDeadlineIgnoredByUsage(t *testing.T) {
	h := newUsageHarness(t, "go")
	repo := newGitRepo(t, usageCallFiles(2, "TgCall()"))
	clock := &manualLimit{}
	res, err := h.m.searchUsage(context.Background(), h.usageOpts(repo),
		Query{Pattern: "TgCall", Kinds: []string{KindPossibleCall}, Limit: 10}, true, clock.limits())
	if err != nil || res.Confirmed != 2 || res.Incomplete || clock.started != 0 {
		t.Fatalf("confirmed %d incomplete %v err %v, timer started %d", res.Confirmed, res.Incomplete, err, clock.started)
	}
}
