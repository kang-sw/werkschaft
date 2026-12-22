package wsstate

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// A plain folder is a directory Git explicitly reports as no repository,
// or, when Git is unavailable altogether (the initial rev-parse reports
// exec.ErrNotFound), a directory the bounded filesystem classifier in
// plain_nogit.go clears of repository evidence at and above it. It
// resolves to a main-checkout-shaped identity keyed by its own canonical path
// (ProjectKey == WorktreeKey == shortHash(canonicalPath(folder))), which is
// byte-identical to the key `git init` in that folder later yields, so a
// promotion inherits every cache directory by identity and moves nothing.
//
// Only Git's explicit non-repository diagnostic qualifies. Every other failure
// (unsafe ownership, an invalid gitfile, a bare repository, permissions, a
// missing folder) stays the fail-loud error it was, and so does a folder whose
// own .git entry Git skipped as invalid.

// notRepositoryPrefix starts Git's C-locale diagnostic for a discovery that
// found no repository in the folder or any parent, including the variant that
// stopped at a filesystem boundary ("or any parent up to mount point").
const notRepositoryPrefix = "fatal: not a git repository (or any"

// plainIdentityTTL bounds how long a remembered plain answer is trusted
// before Git is asked again, so a repository created in an ancestor folder
// is noticed within it. A .git entry created in the folder itself is seen on
// the next hit, through the same stat a Git entry pays.
const plainIdentityTTL = 30 * time.Second

// IsNotRepositoryOutput reports whether out, the output of a git discovery
// command run under LC_ALL=C that exited 128, is Git's explicit
// non-repository diagnostic.
func IsNotRepositoryOutput(out string) bool {
	return strings.HasPrefix(strings.TrimSpace(out), notRepositoryPrefix)
}

// plainIdentityEntry is one remembered plain answer for an absolute folder.
type plainIdentityEntry struct {
	root     string
	probedAt time.Time
}

// plainIdentities remembers plain answers next to gitIdentities, under the same
// key (absolute folder plus GIT_* environment). See plainIdentityTTL for its
// two invalidations.
var plainIdentities sync.Map // gitIdentityKey -> plainIdentityEntry

// plainNow is the clock plainIdentities ages entries by; tests replace it.
var plainNow = time.Now

// notPlainError marks a probe whose failure is not Git's explicit
// non-repository result, wrapping why.
type notPlainError struct{ err error }

func (e notPlainError) Error() string { return e.err.Error() }
func (e notPlainError) Unwrap() error { return e.err }

// PlainRoot resolves path as a plain folder: its canonical path (absolute,
// symlinks evaluated, cleaned) when Git explicitly reports it as no
// repository, else an error (Git's own failure when it ran and failed for
// another reason, or a description of why the folder does not qualify). A
// path inside a Git worktree is an error too: callers try Git first. env is
// the environment git runs under (nil: this process's).
func PlainRoot(env []string, path string) (string, error) {
	if strings.TrimSpace(path) == "" {
		return "", errors.New("empty path")
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	abs = filepath.Clean(abs)
	key := gitIdentityKey(env, abs)
	dotGitPath := filepath.Join(abs, ".git")
	_, dotGitErr := Stat(dotGitPath)
	if root, ok := cachedPlain(key, plainCacheDotGitAbsent(dotGitErr, dotGitPath)); ok {
		return root, nil
	}
	return probePlain(env, key, path)
}

// plainCacheDotGitAbsent reports whether a folder's .git entry is truly
// absent, given the caller's Stat of it. Stat follows symlinks, so its
// ErrNotExist also covers a dangling .git symlink; that case (a plain
// candidate only) is settled with one Lstat, which sees the link itself.
// Any other Stat outcome leaves the entry present for cache purposes.
func plainCacheDotGitAbsent(statErr error, dotGitPath string) bool {
	if !errors.Is(statErr, os.ErrNotExist) {
		return false
	}
	_, err := Lstat(dotGitPath)
	return errors.Is(err, os.ErrNotExist)
}

// cachedPlain answers from plainIdentities while the entry is fresh and the
// folder still has no .git entry (noDotGit, the caller's stat); a stale or
// promoted entry is dropped.
func cachedPlain(key string, noDotGit bool) (string, bool) {
	cached, ok := plainIdentities.Load(key)
	if !ok {
		return "", false
	}
	entry := cached.(plainIdentityEntry)
	if noDotGit && plainNow().Sub(entry.probedAt) < plainIdentityTTL {
		return entry.root, true
	}
	plainIdentities.Delete(key)
	return "", false
}

// probePlain asks Git, under the C locale, whether path is in a repository,
// and confirms and remembers a plain answer under key (when key is not empty).
func probePlain(env []string, key, path string) (string, error) {
	root, err := canonicalPath(path)
	if err != nil {
		return "", err
	}
	if err := ensurePlainDirectory(root); err != nil {
		return "", err
	}
	_, exit, runErr := gitWithExit(env, root, "rev-parse", "--show-toplevel")
	if runErr == nil {
		return "", notPlainError{fmt.Errorf("%s is inside a Git worktree", root)}
	}
	if errors.Is(runErr, exec.ErrNotFound) {
		return confirmPlainRootWithoutGit(env, key, root)
	}
	if !isExplicitNotGitRepository(exit) {
		return "", notPlainError{runErr}
	}
	return confirmPlainRoot(key, root)
}

func ensurePlainDirectory(root string) error {
	info, err := os.Stat(root)
	if err != nil {
		return notPlainError{err}
	}
	if !info.IsDir() {
		return notPlainError{fmt.Errorf("%s is not a directory", root)}
	}
	return nil
}

// confirmPlainRoot finishes plain-folder verification after git rev-parse
// --show-toplevel already confirmed an explicit non-repository exit under
// LC_ALL=C, refusing folders with an unrecognized .git entry and recording
// valid plain roots under key.
func confirmPlainRoot(key, root string) (string, error) {
	if err := ensurePlainDirectory(root); err != nil {
		return "", err
	}
	// Git skips a .git entry it cannot use and keeps searching upward, so a
	// corrupt repository in the folder itself also reads as no repository.
	// That is doubt, not a plain folder.
	if _, err := Lstat(filepath.Join(root, ".git")); !errors.Is(err, os.ErrNotExist) {
		if err == nil {
			return "", notPlainError{fmt.Errorf("%s has a .git entry Git does not recognize as a repository", root)}
		}
		return "", notPlainError{fmt.Errorf("stat %s: %w", filepath.Join(root, ".git"), err)}
	}
	if key != "" {
		plainIdentities.Store(key, plainIdentityEntry{root: root, probedAt: plainNow()})
	}
	return root, nil
}

// IsPlainFolder reports whether path resolves as a plain folder, through the
// same cached resolution Manager.Resolve uses (one stat on a warm hit, no Git
// run). Any resolution error, a Git worktree included, reports false. env is
// the environment git runs under (nil: this process's).
func IsPlainFolder(env []string, path string) bool {
	_, _, plain, err := gitIdentity(env, path)
	return err == nil && plain
}

// ForgetPlainRoot drops every remembered plain answer for the folder path
// names, so the next resolution asks Git again (the hook a `git init` in that
// folder calls; the .git stat on every hit would notice it too).
func ForgetPlainRoot(path string) {
	root, err := canonicalPath(path)
	if err != nil {
		return
	}
	forgetGitIdentityRoot(root)
	plainIdentities.Range(func(key, value any) bool {
		if value.(plainIdentityEntry).root == root {
			plainIdentities.Delete(key)
		}
		return true
	})
}

// cLocaleEnv is env (nil: this process's) with LC_ALL=C appended, so Git's
// diagnostics are told apart whatever the user's language.
func cLocaleEnv(env []string) []string {
	if env == nil {
		env = os.Environ()
	}
	out := make([]string, 0, len(env)+1)
	out = append(out, env...)
	return append(out, "LC_ALL=C")
}
