package wsstate

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// missingGitError marks the initial git rev-parse discovery failing with
// exec.ErrNotFound. It is produced only there (gitIdentityAt's first probe),
// never from later probes after Git has affirmatively answered, so only it
// may invoke the bounded filesystem classifier below.
type missingGitError struct{ err error }

func (e *missingGitError) Error() string { return e.err.Error() }
func (e *missingGitError) Unwrap() error { return e.err }

// ambiguousGitRedirectionNames are environment redirections that make Git
// discover a repository other than the one the filesystem walk below would
// find, so any assignment fails the classifier closed.
var ambiguousGitRedirectionNames = []string{"GIT_DIR", "GIT_WORK_TREE", "GIT_COMMON_DIR"}

// confirmPlainRootWithoutGit confirms plain only for the initial
// exec.ErrNotFound case: root and every ancestor must show no repository
// evidence; redirection or uncertainty also rejects. Only a clean walk
// records the plain identity.
func confirmPlainRootWithoutGit(env []string, key, root string) (string, error) {
	if name := ambiguousGitRedirection(env); name != "" {
		return "", notPlainError{fmt.Errorf("%s redirects Git discovery for %s, which cannot be classified without Git", name, root)}
	}
	if err := ensurePlainDirectory(root); err != nil {
		return "", err
	}
	for dir := root; ; {
		if err := rejectRepositoryEvidence(dir); err != nil {
			return "", err
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	if key != "" {
		plainIdentities.Store(key, plainIdentityEntry{root: root, probedAt: plainNow()})
	}
	return root, nil
}

// ambiguousGitRedirection returns the canonical name of the first
// redirection variable env assigns, even empty or whitespace (Git reads
// values literally), or "".
func ambiguousGitRedirection(env []string) string {
	if env == nil {
		env = os.Environ()
	}
	for _, kv := range env {
		name, _, found := strings.Cut(kv, "=")
		if !found {
			continue
		}
		for _, want := range ambiguousGitRedirectionNames {
			if strings.EqualFold(name, want) {
				return want
			}
		}
	}
	return ""
}

// rejectRepositoryEvidence rejects dir on Lstat evidence alone: any .git
// entry; a HEAD file/symlink beside a directory/symlink objects or refs
// (bare layout) or a file/symlink commondir/gitdir (linked worktree).
// Lone such names are ordinary content.
func rejectRepositoryEvidence(dir string) error {
	dotGit := filepath.Join(dir, ".git")
	if _, err := Lstat(dotGit); err == nil {
		return notPlainError{fmt.Errorf("%s has a .git entry, so %s is not a plain folder without Git", dir, dir)}
	} else if !errors.Is(err, os.ErrNotExist) {
		return notPlainError{fmt.Errorf("lstat %s: %w", dotGit, err)}
	}

	head, err := gitDirEntry(filepath.Join(dir, "HEAD"))
	if err != nil {
		return err
	}
	if head == nil || !isFileOrSymlink(head) {
		return nil
	}
	objects, err := gitDirEntry(filepath.Join(dir, "objects"))
	if err != nil {
		return err
	}
	refs, err := gitDirEntry(filepath.Join(dir, "refs"))
	if err != nil {
		return err
	}
	if isDirOrSymlink(objects) || isDirOrSymlink(refs) {
		return notPlainError{fmt.Errorf("%s has a bare-repository layout (HEAD with objects/ or refs/), so it is not a plain folder without Git", dir)}
	}
	commondir, err := gitDirEntry(filepath.Join(dir, "commondir"))
	if err != nil {
		return err
	}
	gitdir, err := gitDirEntry(filepath.Join(dir, "gitdir"))
	if err != nil {
		return err
	}
	if (commondir != nil && isFileOrSymlink(commondir)) || (gitdir != nil && isFileOrSymlink(gitdir)) {
		return notPlainError{fmt.Errorf("%s has linked-worktree gitdir metadata (HEAD with commondir/gitdir), so it is not a plain folder without Git", dir)}
	}
	return nil
}

// gitDirEntry lstats path: (nil, nil) when absent, an uncertainty failure
// on any other error.
func gitDirEntry(path string) (os.FileInfo, error) {
	info, err := Lstat(path)
	if err == nil {
		return info, nil
	}
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	return nil, notPlainError{fmt.Errorf("lstat %s: %w", path, err)}
}

func isFileOrSymlink(info os.FileInfo) bool {
	return info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0
}

// isDirOrSymlink reports whether info is a directory or a symlink,
// from Lstat metadata alone.
func isDirOrSymlink(info os.FileInfo) bool {
	return info != nil && (info.IsDir() || info.Mode()&os.ModeSymlink != 0)
}
