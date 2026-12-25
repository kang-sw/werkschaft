package execjob

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
)

// Windows Git Bash's wrapper truncates its reconstructed command line at
// 8192 characters. Stay well below that bound, using a conservative script-size threshold.
func windowsScriptIndex(argv []string, windows bool) int {
	if !windows || len(argv) < 3 || !strings.EqualFold(filepath.Base(strings.ReplaceAll(argv[0], "\\", "/")), "bash.exe") {
		return -1
	}
	for i := 1; i+1 < len(argv); i++ {
		if argv[i] == "-c" && i+2 == len(argv) && len(argv[i+1]) > 4096 {
			return i
		}
	}
	return -1
}

// Scripts are type-5 blobs read by Bash, outside the worktree. Normal
// launches return without any file operations. The caller owns removal.
func spillWindowsScript(argv []string, windows bool, path string) ([]string, error) {
	i := windowsScriptIndex(argv, windows)
	if i < 0 {
		return argv, nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return nil, err
	}
	if err := os.WriteFile(path, []byte(argv[i+1]), 0600); err != nil {
		_ = os.Remove(path)
		return nil, err
	}
	out := append([]string(nil), argv[:i]...)
	return append(out, "--", filepath.ToSlash(path)), nil
}

func windowsPythonEnv(env []string) []string {
	utf8, encoding := false, false
	for _, entry := range env {
		key, _, _ := strings.Cut(entry, "=")
		utf8 = utf8 || strings.EqualFold(key, "PYTHONUTF8")
		encoding = encoding || strings.EqualFold(key, "PYTHONIOENCODING")
	}
	if !utf8 {
		env = append(env, "PYTHONUTF8=1")
	}
	if !utf8 && !encoding {
		env = append(env, "PYTHONIOENCODING=utf-8")
	}
	return env
}

func (h *Hosted) scriptPath(id string) string {
	return filepath.Join(h.opts.ExitDir, "scripts", id+".sh")
}

func (h *Hosted) sweepScripts() {
	entries, _ := os.ReadDir(filepath.Join(h.opts.ExitDir, "scripts"))
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".sh") {
			continue
		}
		id := strings.TrimSuffix(entry.Name(), ".sh")
		var cleanup *scriptCleanup
		h.mu.Lock()
		j := h.jobs[id]
		if j != nil {
			if !j.scriptCleaning {
				j.scriptPath = h.scriptPath(id)
			}
			if j.row.Terminal() {
				cleanup = h.claimScriptLocked(j)
			}
		}
		h.mu.Unlock()
		h.finishScriptCleanup(cleanup)
		if j == nil {
			_ = h.removeScript(h.scriptPath(id))
		}
	}
}

func mergeLaunchEnv(base []string, env map[string]string, windows bool) []string {
	out := append([]string(nil), base...)
	for k, v := range env {
		if strings.TrimSpace(k) != "" {
			if windows {
				filtered := out[:0]
				for _, entry := range out {
					key, _, _ := strings.Cut(entry, "=")
					if !strings.EqualFold(key, k) {
						filtered = append(filtered, entry)
					}
				}
				out = filtered
			}
			out = append(out, k+"="+v)
		}
	}
	if windows {
		out = windowsPythonEnv(out)
	}
	return out
}

// scriptCleanup owns a job's terminal file artifacts: its script unlink
// (path, empty when none) and any build-tag artifact (dev). The job stays
// pinned until each result is installed under h.mu, so failure always returns
// to a retained owner.
type scriptCleanup struct {
	job  *hostedJob
	dev  devArtifact
	path string
}

// claimScriptLocked transfers ownership without performing file operations.
func (h *Hosted) claimScriptLocked(j *hostedJob) *scriptCleanup {
	if j == nil || j.scriptCleaning || j.scriptPath == "" && !devPendingLocked(j) {
		return nil
	}
	c := &scriptCleanup{job: j, path: j.scriptPath}
	devClaimLocked(j, c)
	j.scriptPath, j.scriptCleaning = "", true
	return c
}

func (h *Hosted) removeScript(path string) error {
	if h.scriptRemove != nil {
		return h.scriptRemove(path)
	}
	return os.Remove(path)
}

// finishScriptCleanup must run after the caller's entire h.mu section.
func (h *Hosted) finishScriptCleanup(c *scriptCleanup) {
	if c == nil {
		return
	}
	var err error
	if c.path != "" {
		err = h.removeScript(c.path)
	}
	failed := err != nil && !errors.Is(err, os.ErrNotExist)
	devErr := h.removeDevArtifact(c)
	h.mu.Lock()
	c.job.scriptCleaning = false
	retained := h.jobs[c.job.row.ID] == c.job
	if failed && retained {
		c.job.scriptPath = c.path
	}
	if retained {
		devHandbackLocked(c, devErr)
	}
	h.mu.Unlock()
	h.devCleanupFailed(c, devErr, retained)
	if failed {
		// Retention excludes claimed jobs. A caller that explicitly removed a job
		// nonetheless must not silently lose its cleanup reference.
		h.logf("remove command script for job %s: %v; retained cleanup owner=%t, path=%s", c.job.row.ID, err, retained, c.path)
	}
}

// retryScripts captures all claims in one memory-only section and unlinks
// after unlocking, before a fresh retention pass can select the jobs.
func (h *Hosted) retryScripts() {
	h.mu.Lock()
	var cleanups []*scriptCleanup
	for _, j := range h.jobs {
		if j.row.Terminal() {
			if c := h.claimScriptLocked(j); c != nil {
				cleanups = append(cleanups, c)
			}
		}
	}
	h.mu.Unlock()
	for _, c := range cleanups {
		h.finishScriptCleanup(c)
	}
}
