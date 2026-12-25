package wsdashboard

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsdevassets"
)

// ConfigKeyDevSourceSwapEnabled opts a release build into the runtime live
// source swap. It is global-only, and the gate reads it on every call.
const ConfigKeyDevSourceSwapEnabled = "dashboard.dev_source_swap_enabled"

const devSwapRefusal = "release build: set " + ConfigKeyDevSourceSwapEnabled + " to enable"

func swapAllowed(version string, cfg *ConfigBackend) (bool, string) {
	if devBuildKind(version) == "dev" {
		return true, ""
	}
	if cfg != nil {
		if raw, ok := wsconfig.GlobalOverride(cfg.Options, ConfigKeyDevSourceSwapEnabled); ok && raw == "true" {
			return true, ""
		}
	}
	return false, devSwapRefusal
}

func normalizeDevSource(path string) (string, error) {
	if !filepath.IsAbs(path) {
		return "", fmt.Errorf("source path must be absolute")
	}
	hasAssets := func(candidate string) bool {
		for _, sub := range wsdevassets.AssetDirs {
			info, err := os.Stat(filepath.Join(candidate, sub))
			if err != nil || !info.IsDir() {
				return false
			}
		}
		return true
	}
	if hasAssets(path) {
		return filepath.EvalSymlinks(path)
	}
	children, err := os.ReadDir(path)
	if err == nil {
		match := ""
		for _, child := range children {
			candidate := filepath.Join(path, child.Name())
			if !child.IsDir() || !hasAssets(candidate) {
				continue
			}
			if match != "" {
				return "", fmt.Errorf("source path has ambiguous matching asset directories")
			}
			match = candidate
		}
		if match != "" {
			return filepath.EvalSymlinks(match)
		}
	}
	return "", fmt.Errorf("source path must contain the asset directories")
}

// Both inputs are resolved real paths. Compare lexical identities so Windows
// casing cannot turn an admitted source into a different root.
func devSourceWithin(root, target string) bool {
	rel, err := filepath.Rel(admissionPathKey(root), admissionPathKey(target))
	return err == nil && (rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)))
}

func (d *Daemon) devSourceRoots() []string {
	workspaces, worktrees, _ := d.settingsTargets()
	roots := make([]string, 0, len(workspaces)+len(worktrees))
	seen := make(map[string]bool)
	appendRoot := func(path string) {
		key := admissionPathKey(path)
		if !seen[key] {
			seen[key] = true
			roots = append(roots, path)
		}
	}
	appendSource := func(path string) {
		appendRoot(path)
		// Reuse the rail's completed pool configuration; never run Git here.
		pools, _ := d.rail.cachedRepoPools(path)
		for _, pool := range worktreePoolRoots(pools, path) {
			appendRoot(pool)
		}
	}
	for _, path := range workspaces {
		appendSource(path)
	}
	for _, tree := range worktrees {
		appendSource(tree.path)
	}
	return roots
}

func admittedDevSource(target string, roots []string) bool {
	for _, root := range roots {
		real, err := filepath.EvalSymlinks(root)
		if err == nil && devSourceWithin(real, target) {
			return true
		}
	}
	return false
}

func (d *Daemon) handleDevLiveSourceSwap(w http.ResponseWriter, r *http.Request) {
	if !localViewer(r) {
		http.NotFound(w, r)
		return
	}
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !sameOrigin(r) {
		http.Error(w, "cross-origin request refused", http.StatusForbidden)
		return
	}
	allowed, refusal := d.devSwapGate()
	if !allowed {
		http.Error(w, refusal, http.StatusForbidden)
		return
	}
	var body struct {
		Path string `json:"path"`
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&body); err != nil {
		http.Error(w, "invalid source path body", http.StatusBadRequest)
		return
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		http.Error(w, "invalid source path body", http.StatusBadRequest)
		return
	}
	target, err := normalizeDevSource(body.Path)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	roots := d.devSourceRoots()
	if !admittedDevSource(target, roots) {
		http.Error(w, "source path outside registered workspaces and worktrees", http.StatusForbidden)
		return
	}
	root, err := wsdevassets.Open(target)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	// Open resolves again: confine the root it actually opened too, in case
	// a directory was replaced after the first admission check.
	if !admittedDevSource(root.Dir(), roots) {
		http.Error(w, "source path outside registered workspaces and worktrees", http.StatusForbidden)
		return
	}
	// The explicit swap is the named exemption from the request-path disk
	// rule: probe the candidate for a Git operation or conflict markers once,
	// outside the publication locks, and refuse a dirty root so the active
	// source (live or embedded) stays untouched.
	pre := wsdevassets.Probe(root)
	if !pre.Clean() {
		reason := pre.HoldReason()
		fmt.Fprintf(d.log, "dashboard: refused live assets swap path=%q: live source held: %s\n", root.Dir(), reason)
		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, http.StatusConflict, map[string]any{
			"error": "live source held: " + reason, "held": true, "hold_reason": reason,
		})
		return
	}
	status, running := d.swapDevAssetsProbed(pre)
	if !running {
		http.Error(w, "dashboard is stopping", http.StatusServiceUnavailable)
		return
	}
	fmt.Fprintf(d.log, "dashboard: swapped live assets path=%q generation=%d\n", root.Dir(), status.Snapshot.Gen)
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, d.devLiveSourceStatus(status, allowed, refusal))
}
