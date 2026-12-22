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
// find, so their presence (with a value) fails the classifier closed.
var ambiguousGitRedirectionNames = []string{"GIT_DIR", "GIT_WORK_TREE", "GIT_COMMON_DIR"}

// confirmPlainRootWithoutGit is the plain-folder confirmation for when Git
// itself is unavailable (the initial rev-parse reported exec.ErrNotFound).
// Git cannot prove there is no repository at or above root, so root and
// every ancestor up to the filesystem root are inspected for repository
// evidence: any .git entry (directory, gitfile, symlink, dangling or
// otherwise, via Lstat), bare-repository layout, or linked-worktree gitdir
// metadata. An ambiguous GIT_DIR/GIT_WORK_TREE/GIT_COMMON_DIR redirection,
// or any stat error other than non-existence, is uncertainty and also
// rejects. Only an exhaustive clean walk records the plain identity.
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
// redirection variable env sets to a non-empty value, or "".
func ambiguousGitRedirection(env []string) string {
	if env == nil {
		env = os.Environ()
	}
	for _, kv := range env {
		name, value, _ := strings.Cut(kv, "=")
		if strings.TrimSpace(value) == "" {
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

// rejectRepositoryEvidence fails when dir itself carries repository
// evidence: a .git entry of any kind, a bare/gitdir layout (a HEAD file
// beside objects/ and refs/ directories), or linked-worktree gitdir
// metadata (a HEAD file beside a commondir file). A lone HEAD, objects,
// refs, or config file is ordinary folder content, not evidence.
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
	if objects != nil && objects.IsDir() && refs != nil && refs.IsDir() {
		return notPlainError{fmt.Errorf("%s has a bare-repository layout (HEAD with objects/ and refs/), so it is not a plain folder without Git", dir)}
	}
	commondir, err := gitDirEntry(filepath.Join(dir, "commondir"))
	if err != nil {
		return err
	}
	if commondir != nil && isFileOrSymlink(commondir) {
		return notPlainError{fmt.Errorf("%s has linked-worktree gitdir metadata (HEAD with commondir), so it is not a plain folder without Git", dir)}
	}
	// A HEAD file beside one of objects/ or refs/ plus a config declaring
	// core.bare is a (possibly damaged) bare layout, not ordinary content.
	if (objects != nil && objects.IsDir()) || (refs != nil && refs.IsDir()) {
		bare, err := configDeclaresBare(filepath.Join(dir, "config"))
		if err != nil {
			return err
		}
		if bare {
			return notPlainError{fmt.Errorf("%s has a bare-repository layout (HEAD and core.bare config), so it is not a plain folder without Git", dir)}
		}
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

// configDeclaresBare reports whether the git config at path sets core.bare
// true. An absent config is no declaration; a read failure is uncertainty.
func configDeclaresBare(path string) (bool, error) {
	data, err := ReadFileOnce(path)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, notPlainError{fmt.Errorf("read %s: %w", path, err)}
	}
	section := ""
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "[") {
			if end := strings.Index(line, "]"); end > 0 {
				section = strings.ToLower(strings.TrimSpace(line[1:end]))
			}
			continue
		}
		if section != "core" {
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		if !ok || !strings.EqualFold(strings.TrimSpace(key), "bare") {
			continue
		}
		switch strings.ToLower(strings.TrimSpace(value)) {
		case "true", "yes", "on", "1":
			return true, nil
		}
	}
	return false, nil
}
