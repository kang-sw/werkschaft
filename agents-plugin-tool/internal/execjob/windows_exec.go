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
		h.mu.Lock()
		j := h.jobs[id]
		if j != nil {
			j.scriptPath = h.scriptPath(id)
			if j.row.Terminal() {
				h.removeScriptLocked(j)
			}
		}
		h.mu.Unlock()
		if j == nil {
			_ = os.Remove(h.scriptPath(id))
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

// removeScriptLocked is called only once the payload is known to have ended
// or its holder has confirmed termination. A failed unlink keeps ownership so
// retirement can retry, and retention cannot discard the cleanup reference.
// Ordinary jobs have no spill and perform no file operations here.
func (h *Hosted) removeScriptLocked(j *hostedJob) {
	if j.scriptPath == "" {
		return
	}
	if err := os.Remove(j.scriptPath); err != nil && !errors.Is(err, os.ErrNotExist) {
		h.logf("remove command script for job %s: %v; retaining cleanup ownership", j.row.ID, err)
		return
	}
	j.scriptPath = ""
}
