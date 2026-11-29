package wsdashboard

import (
	"bytes"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsstate"
)

func TestGitMetadataLinkedPointersRefsIndexAndWorktrees(t *testing.T) {
	base := t.TempDir()
	main := filepath.Join(base, "main")
	common := filepath.Join(main, ".git")
	linked := filepath.Join(base, "linked")
	admin := filepath.Join(common, "worktrees", "linked")
	var revision int
	write := func(path, text string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		revision++
		at := time.Unix(1700000000+int64(revision), 0)
		if err := os.Chtimes(path, at, at); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(common, "HEAD"), "ref: refs/heads/main\n")
	write(filepath.Join(common, "refs", "heads", "main"), "one\n")
	write(filepath.Join(admin, "commondir"), "../..\n")
	write(filepath.Join(admin, "HEAD"), "ref: refs/heads/topic\n")
	write(filepath.Join(admin, "index"), "index\n")
	write(filepath.Join(linked, ".git"), "gitdir: ../main/.git/worktrees/linked\n")
	stamp := func() string {
		t.Helper()
		got, err := gitMetadataStamp(linked)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	previous := stamp()
	for range 10 {
		if stamp() != previous {
			t.Fatal("unchanged metadata is nondeterministic")
		}
	}
	for _, path := range []string{
		filepath.Join(admin, "HEAD"), filepath.Join(admin, "index"), filepath.Join(common, "config"),
		filepath.Join(common, "refs", "heads", "nested", "topic"), filepath.Join(common, "refs", "remotes", "origin", "main"),
		filepath.Join(common, "packed-refs"), filepath.Join(common, "worktrees", "other", "HEAD"),
		filepath.Join(common, "worktrees", "other", "locked"),
	} {
		write(path, "updated\n")
		current := stamp()
		if current == previous {
			t.Fatalf("metadata change missed: %s", path)
		}
		previous = current
	}
	replacement := filepath.Join(admin, "HEAD-replacement")
	write(replacement, "detached replacement\n")
	if err := wsstate.AtomicReplaceFile(replacement, filepath.Join(admin, "HEAD")); err != nil {
		t.Fatal(err)
	}
	if current := stamp(); current == previous {
		t.Fatal("atomic HEAD replacement missed")
	} else {
		previous = current
	}
	if err := os.Remove(filepath.Join(common, "refs", "heads", "nested", "topic")); err != nil {
		t.Fatal(err)
	}
	if current := stamp(); current == previous {
		t.Fatal("loose ref deletion missed")
	} else {
		previous = current
	}
	write(filepath.Join(linked, "tracked"), "in-place worktree content")
	write(filepath.Join(linked, "untracked"), "untracked content")
	if stamp() != previous {
		t.Fatal("metadata probe traversed worktree contents")
	}
	// Replacing a pointer or its relative common-directory target changes
	// the hint even when the names of the worktree files stay unchanged.
	other := filepath.Join(base, "other", ".git")
	write(filepath.Join(other, "HEAD"), "detached\n")
	write(filepath.Join(admin, "commondir"), other+"\n")
	if stamp() == previous {
		t.Fatal("commondir relocation missed")
	}
	previous = stamp()
	write(filepath.Join(linked, ".git"), "gitdir: "+other+"\n")
	if stamp() == previous {
		t.Fatal("git pointer relocation missed")
	}
	if err := os.RemoveAll(other); err != nil {
		t.Fatal(err)
	}
	if _, err := gitMetadataStamp(linked); err == nil {
		t.Fatal("missing admin directory cached as success")
	}
	write(filepath.Join(other, "HEAD"), "recovered\n")
	previous = stamp()
	if err := os.Remove(filepath.Join(other, "HEAD")); err != nil {
		t.Fatal(err)
	}
	if stamp() == previous {
		t.Fatal("metadata deletion missed")
	}
}

type gitMetadataInfo struct {
	fs.FileInfo
	size    int64
	modTime time.Time
}

func (i gitMetadataInfo) Size() int64        { return i.size }
func (i gitMetadataInfo) ModTime() time.Time { return i.modTime }

func TestGitMetadataIgnoresDirectorySizeAndTime(t *testing.T) {
	info, err := os.Stat(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	stamp := func(size int64, at time.Time) string {
		var b bytes.Buffer
		writeGitMetadata(&b, "refs", gitMetadataInfo{FileInfo: info, size: size, modTime: at})
		return b.String()
	}
	before := time.Unix(1700000000, 0)
	after := before.Add(time.Second)
	// Directory enumeration can expose irrelevant size/timestamp drift;
	// neither changes the children that the probe fingerprints separately.
	if stamp(0, before) != stamp(0x123456789, before) {
		t.Fatal("undefined directory size changed the metadata hint")
	}
	if stamp(0, before) != stamp(0, after) {
		t.Fatal("directory timestamp changed the metadata hint")
	}
	file := filepath.Join(t.TempDir(), "HEAD")
	if err := os.WriteFile(file, []byte("ref: refs/heads/main"), 0o600); err != nil {
		t.Fatal(err)
	}
	info, err = os.Stat(file)
	if err != nil {
		t.Fatal(err)
	}
	if stamp(1, before) == stamp(2, before) {
		t.Fatal("regular file size no longer changes the hint")
	}
	if stamp(1, before) == stamp(1, after) {
		t.Fatal("regular file timestamp no longer changes the hint")
	}
}

func TestGitMetadataDirectoryTimesAndEntries(t *testing.T) {
	root := t.TempDir()
	admin := filepath.Join(root, ".git")
	refs := filepath.Join(admin, "refs")
	heads := filepath.Join(refs, "heads")
	if err := os.MkdirAll(heads, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(admin, "HEAD"), []byte("ref: refs/heads/main\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	stamp := func() string {
		t.Helper()
		got, err := gitMetadataStamp(root)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	previous := stamp()
	for _, dir := range []string{admin, refs, heads} {
		at := time.Unix(1700000000, 0)
		if err := os.Chtimes(dir, at, at); err != nil {
			t.Fatal(err)
		}
		if stamp() != previous {
			t.Fatalf("directory timestamp changed the hint: %s", filepath.Base(dir))
		}
	}
	empty := filepath.Join(heads, "empty")
	if err := os.Mkdir(empty, 0o755); err != nil {
		t.Fatal(err)
	}
	if stamp() == previous {
		t.Fatal("directory creation missed")
	}
	if err := os.Remove(empty); err != nil {
		t.Fatal(err)
	}
	if stamp() != previous {
		t.Fatal("directory deletion did not restore the original hint")
	}
}

func TestGitReadGateSafetyExplicitFailureAndClock(t *testing.T) {
	now := time.Unix(1700000000, 0)
	var gate gitReadGate
	if !gate.needed("a", now, false) {
		t.Fatal("startup suppressed")
	}
	gate.complete("a", now, true)
	if gate.needed("a", now.Add(3*time.Minute), false) {
		t.Fatal("unchanged metadata ran commands")
	}
	if gate.delay(now.Add(3*time.Minute), gitReadInterval) != 2*time.Minute {
		t.Fatal("timer exceeded safety deadline")
	}
	if !gate.needed("a", now.Add(5*time.Minute), false) || !gate.needed("a", now, true) || !gate.needed("b", now, false) || !gate.needed("", now, false) || !gate.needed("a", now.Add(-time.Second), false) {
		t.Fatal("forced/change/error/clock recovery suppressed")
	}
	gate.complete("a", now, false)
	if !gate.needed("a", now, false) {
		t.Fatal("failed read cached")
	}
}

func makeLinkedWorktreeFixture(t *testing.T) (mainDir, linkedDir, commonDir string) {
	t.Helper()
	base := t.TempDir()
	mainDir = filepath.Join(base, "main")
	commonDir = filepath.Join(mainDir, ".git")
	linkedDir = filepath.Join(base, "linked")
	admin := filepath.Join(commonDir, "worktrees", "linked")
	for _, p := range []struct{ path, body string }{
		{filepath.Join(commonDir, "HEAD"), "ref: refs/heads/main\n"},
		{filepath.Join(commonDir, "index"), "main-index\n"},
		{filepath.Join(commonDir, "refs", "heads", "main"), "commit1\n"},
		{filepath.Join(admin, "commondir"), "../..\n"},
		{filepath.Join(admin, "HEAD"), "ref: refs/heads/topic\n"},
		{filepath.Join(admin, "index"), "linked-index\n"},
		{filepath.Join(linkedDir, ".git"), "gitdir: ../main/.git/worktrees/linked\n"},
	} {
		if err := os.MkdirAll(filepath.Dir(p.path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p.path, []byte(p.body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return mainDir, linkedDir, commonDir
}

func TestGitStampCacheSharesCommonWalkAcrossLinkedWorktreesAndRail(t *testing.T) {
	mainDir, linkedDir, commonDir := makeLinkedWorktreeFixture(t)
	now := time.Unix(1700000000, 0)
	var walks int
	var failNext bool
	cache := newGitStampCache()
	cache.now = func() time.Time { return now }
	cache.readCommon = func(common string) (string, error) {
		walks++
		if failNext {
			return "", os.ErrPermission
		}
		return commonGitMetadataStamp(common)
	}

	// Simulate gitWatcher on linkedDir and railLister on mainDir sharing cache.
	fg := newFakeGit()
	fg.still = true
	g, _ := newTestWatcher(t, fg)
	g.probe = cache.probe
	g.probeFresh = cache.probeFresh

	stop := make(chan struct{})
	t.Cleanup(func() { close(stop) })
	l := newRailLister(func(string, []Registration) (RepoWorktrees, error) {
		return RepoWorktrees{}, nil
	}, nil, stop)
	l.probe = cache.probe
	l.probeFresh = cache.probeFresh

	mainStamp1, err := l.probe(mainDir)
	if err != nil {
		t.Fatal(err)
	}
	linkedStamp1, err := g.probe(linkedDir)
	if err != nil {
		t.Fatal(err)
	}
	if walks != 1 {
		t.Fatalf("common walks across main+linked = %d, want 1", walks)
	}

	// Main-worktree HEAD / index edits must have 0ms staleness without re-walking common.
	if err := os.WriteFile(filepath.Join(commonDir, "HEAD"), []byte("ref: refs/heads/other\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	mainStamp2, err := l.probe(mainDir)
	if err != nil {
		t.Fatal(err)
	}
	if mainStamp2 == mainStamp1 {
		t.Fatal("main HEAD change was hidden by common cache")
	}
	if walks != 1 {
		t.Fatalf("main HEAD change re-walked common: walks=%d, want 1", walks)
	}

	// Linked-worktree index edit must also have 0ms staleness without re-walking common.
	if err := os.WriteFile(filepath.Join(commonDir, "worktrees", "linked", "index"), []byte("linked-index-2\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	linkedStamp2, err := g.probe(linkedDir)
	if err != nil {
		t.Fatal(err)
	}
	if linkedStamp2 == linkedStamp1 {
		t.Fatal("linked index change was hidden by common cache")
	}
	if walks != 1 {
		t.Fatalf("linked index change re-walked common: walks=%d, want 1", walks)
	}

	// Env override guard must stay ahead of cache even when cache is warm.
	t.Setenv("GIT_DIR", commonDir)
	if _, err := cache.probe(mainDir); err == nil {
		t.Fatal("GIT_DIR override did not fail open ahead of cache")
	}
	t.Setenv("GIT_DIR", "")

	// Advancing past TTL expires the common entry; errors are never cached.
	now = now.Add(gitStampCacheTTL)
	failNext = true
	if _, err := cache.probe(mainDir); err == nil {
		t.Fatal("expected injected common error")
	}
	if walks != 2 {
		t.Fatalf("walks after TTL expiry = %d, want 2", walks)
	}
	failNext = false
	if _, err := cache.probe(linkedDir); err != nil {
		t.Fatalf("failed probe was cached: %v", err)
	}
	if walks != 3 {
		t.Fatalf("walks after failed probe retry = %d, want 3", walks)
	}
}

func TestGitStampCacheForcedProbeBypassesAndUpdatesGeneration(t *testing.T) {
	mainDir, linkedDir, _ := makeLinkedWorktreeFixture(t)
	now := time.Unix(1700000000, 0)
	startedGen0 := make(chan struct{})
	releaseGen0 := make(chan struct{})
	joinedGen0 := make(chan struct{})
	cache := newGitStampCache()
	cache.now = func() time.Time { return now }
	cache.onWait = func() { close(joinedGen0) }

	var callCount int
	var mu sync.Mutex
	cache.readCommon = func(common string) (string, error) {
		mu.Lock()
		callCount++
		n := callCount
		mu.Unlock()
		if n == 1 {
			close(startedGen0)
			<-releaseGen0
			return "stale-common-gen0", nil
		}
		return "fresh-common-gen1", nil
	}

	// Launch gen-0 non-forced probe and a second singleflight joiner.
	errCh := make(chan error, 2)
	stampCh := make(chan string, 2)
	go func() {
		s, err := cache.probe(mainDir)
		stampCh <- s
		errCh <- err
	}()
	<-startedGen0
	go func() {
		s, err := cache.probe(linkedDir)
		stampCh <- s
		errCh <- err
	}()
	<-joinedGen0

	// Forced probe bypasses the in-flight gen-0 call and advances generation.
	freshStamp, err := cache.probeFresh(mainDir)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(freshStamp, ":fresh-common-gen1") {
		t.Fatalf("probeFresh returned %q, want suffix :fresh-common-gen1", freshStamp)
	}

	// Release gen-0 in-flight; it must not overwrite the gen-1 cache entry.
	close(releaseGen0)
	for range 2 {
		if err := <-errCh; err != nil {
			t.Fatal(err)
		}
		<-stampCh
	}
	cachedStamp, err := cache.probe(linkedDir)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(cachedStamp, ":fresh-common-gen1") {
		t.Fatalf("stale gen-0 flight overwrote cache: got %q", cachedStamp)
	}
}

func TestGitStampCachePanicUnblocksWaiterAndPrunesExpired(t *testing.T) {
	mainDir, linkedDir, commonDir := makeLinkedWorktreeFixture(t)
	now := time.Unix(1700000000, 0)
	started := make(chan struct{})
	joined := make(chan struct{})
	release := make(chan struct{})

	cache := newGitStampCache()
	cache.now = func() time.Time { return now }
	cache.onWait = func() { close(joined) }
	cache.readCommon = func(string) (string, error) {
		close(started)
		<-release
		panic("injected walk panic")
	}

	panicErr := make(chan any, 1)
	go func() {
		defer func() { panicErr <- recover() }()
		_, _ = cache.probe(mainDir)
	}()
	<-started

	waiterErr := make(chan error, 1)
	go func() {
		_, err := cache.probe(linkedDir)
		waiterErr <- err
	}()
	<-joined
	close(release)

	if p := <-panicErr; p == nil {
		t.Fatal("expected panic to propagate to caller")
	}
	if err := <-waiterErr; err == nil {
		t.Fatal("waiter received nil error on panicked singleflight")
	}

	// Verify expired entries are pruned when a new entry is inserted.
	cache.onWait = nil
	cache.readCommon = commonGitMetadataStamp
	if _, err := cache.getCommon(commonDir, false); err != nil {
		t.Fatal(err)
	}
	otherCommon := t.TempDir()
	now = now.Add(gitStampCacheTTL)
	if _, err := cache.getCommon(otherCommon, false); err != nil {
		t.Fatal(err)
	}
	cache.mu.Lock()
	remaining := len(cache.entries)
	cache.mu.Unlock()
	if remaining != 1 {
		t.Fatalf("expired entry was not pruned on insert: entries=%d, want 1", remaining)
	}
}
