//go:build heavy

package main

import (
	"archive/tar"
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"

	"github.com/kang-sw/devenv/internal/pythonresolve"
)

var (
	cutoverBinsOnce sync.Once
	cutoverOldBin   string
	cutoverNewBin   string
	cutoverBinsErr  error
	cutoverBinsSkip string
)

// cutoverTestBins builds the pinned pre-cutover ws-mcp binary (from git archive
// of pinnedPreCutoverCommit, never git worktree add) and the current ws-mcp
// binary once per test binary invocation inside TestMain's disposable HOME so
// runTestMain removes them on exit.
func cutoverTestBins(t *testing.T) (oldBin, newBin string) {
	t.Helper()
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	cutoverBinsOnce.Do(func() {
		repoRoot, err := filepath.Abs(filepath.Join("..", "..", ".."))
		if err != nil {
			cutoverBinsErr = err
			return
		}
		check := exec.Command("git", "-C", repoRoot, "cat-file", "-e", pinnedPreCutoverCommit+"^{commit}")
		if err := check.Run(); err != nil {
			cutoverBinsSkip = fmt.Sprintf("pinned pre-cutover commit %s unavailable in git history: %v", pinnedPreCutoverCommit, err)
			return
		}
		binRoot := filepath.Join(os.Getenv("HOME"), "meta-cutover-bins")
		if err := os.MkdirAll(binRoot, 0o755); err != nil {
			cutoverBinsErr = err
			return
		}
		ext := ""
		if runtime.GOOS == "windows" {
			ext = ".exe"
		}
		newPath := filepath.Join(binRoot, "ws-mcp-new"+ext)
		buildNew := exec.Command("go", "build", "-ldflags", "-X main.version="+postCutoverVersion, "-o", newPath, ".")
		if out, err := buildNew.CombinedOutput(); err != nil {
			cutoverBinsErr = fmt.Errorf("build current ws-mcp: %v\n%s", err, out)
			return
		}

		srcRoot, err := os.MkdirTemp(binRoot, "precutover-src-*")
		if err != nil {
			cutoverBinsErr = err
			return
		}
		defer os.RemoveAll(srcRoot)
		if err := extractGitArchive(repoRoot, pinnedPreCutoverCommit, srcRoot, "agents-plugin-tool", "agents-plugin", "agents-plugin-wsflow"); err != nil {
			cutoverBinsErr = fmt.Errorf("extract %s: %w", pinnedPreCutoverCommit, err)
			return
		}
		oldSource := filepath.Join(srcRoot, "agents-plugin-tool")
		python, prefix, err := pythonresolve.Resolve(runtime.GOOS, os.Getenv, nil, nil)
		if err != nil {
			cutoverBinsErr = fmt.Errorf("find Python for pinned package assets: %w", err)
			return
		}
		generate := exec.Command(python, append(prefix, filepath.Join("scripts", "generate-package-assets.py"))...)
		generate.Dir = oldSource
		if out, err := generate.CombinedOutput(); err != nil {
			cutoverBinsErr = fmt.Errorf("generate pinned %s package assets: %v\n%s", pinnedPreCutoverCommit, err, out)
			return
		}
		oldPath := filepath.Join(binRoot, "ws-mcp-old"+ext)
		buildOld := exec.Command("go", "build", "-ldflags", "-X main.version="+pinnedPreCutoverVersion, "-o", oldPath, "./cmd/ws-mcp")
		buildOld.Dir = oldSource
		if out, err := buildOld.CombinedOutput(); err != nil {
			cutoverBinsErr = fmt.Errorf("build pinned %s ws-mcp: %v\n%s", pinnedPreCutoverCommit, err, out)
			return
		}
		cutoverOldBin = oldPath
		cutoverNewBin = newPath
	})
	if cutoverBinsSkip != "" {
		t.Skip(cutoverBinsSkip)
	}
	if cutoverBinsErr != nil {
		t.Fatal(cutoverBinsErr)
	}
	return cutoverOldBin, cutoverNewBin
}

func extractGitArchive(repoRoot, commit, dest string, paths ...string) error {
	args := append([]string{"-C", repoRoot, "archive", "--format=tar", commit}, paths...)
	cmd := exec.Command("git", args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("git archive %s %v: %v (%s)", commit, paths, err, strings.TrimSpace(stderr.String()))
	}
	tr := tar.NewReader(&stdout)
	cleanDest := filepath.Clean(dest) + string(filepath.Separator)
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		target := filepath.Join(dest, filepath.FromSlash(hdr.Name))
		if !strings.HasPrefix(filepath.Clean(target)+string(filepath.Separator), cleanDest) && filepath.Clean(target) != filepath.Clean(dest) {
			return fmt.Errorf("archive path escapes dest: %s", hdr.Name)
		}
		switch hdr.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(target, 0o755); err != nil {
				return err
			}
		case tar.TypeReg, tar.TypeRegA:
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				return err
			}
			f, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, fs.FileMode(hdr.Mode)&0o777)
			if err != nil {
				return err
			}
			_, cpErr := io.Copy(f, tr)
			closeErr := f.Close()
			if cpErr != nil {
				return cpErr
			}
			if closeErr != nil {
				return closeErr
			}
		case tar.TypeSymlink:
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				return err
			}
			if err := os.Symlink(hdr.Linkname, target); err != nil {
				return err
			}
		}
	}
}
