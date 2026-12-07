package wsdashboard

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/kang-sw/devenv/internal/wsi18n"
)

type workspaceDropItem struct {
	Path     string `json:"path"`
	OK       bool   `json:"ok"`
	Result   string `json:"result"`
	Root     string `json:"root"`
	Repo     bool   `json:"repo"`
	Worktree string `json:"worktree"`
	Admitted bool   `json:"admitted"`
	Pooled   bool   `json:"pooled"`
	Refusal  string `json:"refusal"`
	Message  string `json:"message"`
}

type workspaceDropReveal struct {
	Root     string `json:"root"`
	Worktree string `json:"worktree"`
}

type workspaceDropReply struct {
	Items   []workspaceDropItem  `json:"items"`
	Summary string               `json:"summary"`
	Reveal  *workspaceDropReveal `json:"reveal,omitempty"`
}

// These seams let route tests count subprocesses and exercise failed restores.
var workspaceDropCheckIgnore = checkWorkspaceDropIgnore
var workspaceDropAddBatch = (*workspaceStore).addBatch

func checkWorkspaceDropIgnore(ctx context.Context, base, rel string) (bool, error) {
	cmd := badgeGitCommand(ctx, base, "check-ignore", "-q", "--", rel)
	err := cmd.Run()
	if err == nil {
		return true, nil
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == 1 {
		return false, nil
	}
	return false, err
}

func workspaceDropGitDir(dir string) bool {
	dir = filepath.Clean(dir)
	dir = strings.TrimPrefix(dir, filepath.VolumeName(dir))
	for _, part := range strings.FieldsFunc(dir, func(r rune) bool {
		return r < 256 && os.IsPathSeparator(uint8(r))
	}) {
		if part == ".git" || (foldWorkspacePaths && strings.EqualFold(part, ".git")) {
			return true
		}
	}
	return false
}

// A linked worktree's .git points to its admin directory. Reading HEAD here
// avoids a git process for every admitted worktree, including detached ones.
func workspaceDropBranch(worktree string) string {
	raw, err := os.ReadFile(filepath.Join(worktree, ".git"))
	if err != nil {
		return ""
	}
	line, _, _ := strings.Cut(string(raw), "\n")
	admin, ok := strings.CutPrefix(strings.TrimSpace(line), "gitdir:")
	if !ok {
		return ""
	}
	admin = strings.TrimSpace(admin)
	if admin == "" {
		return ""
	}
	if !filepath.IsAbs(admin) {
		admin = filepath.Join(worktree, admin)
	}
	head, err := os.ReadFile(filepath.Join(admin, "HEAD"))
	if err != nil {
		return ""
	}
	if branch, ok := strings.CutPrefix(strings.TrimSpace(string(head)), "ref: refs/heads/"); ok {
		return branch
	}
	return ""
}

func (d *Daemon) handleWorkspaceDrop(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Paths []string `json:"paths"`
	}
	if !readWorkspaceBody(w, r, workspaceAdmissionBodyLimit, &req) {
		return
	}
	if len(req.Paths) == 0 || len(req.Paths) > 100 {
		http.Error(w, "select between 1 and 100 folders", http.StatusBadRequest)
		return
	}
	lang, _ := requestLang(r)
	reply := workspaceDropReply{Items: []workspaceDropItem{}}
	type acceptedDrop struct {
		index int
		dir   string
		loc   workspaceLocation
	}
	var accepted []acceptedDrop
	var roots, clearPaths []string
	seen := map[string]bool{}
	poolRoots := map[string][]string{}
	for _, raw := range req.Paths {
		// Cleaning an empty input would turn it into ".", losing its refusal.
		key := admissionPathKey(filepath.Clean(raw))
		if strings.TrimSpace(strings.Trim(strings.TrimSpace(raw), `"'`)) == "" {
			key = ""
		}
		if seen[key] {
			continue
		}
		seen[key] = true
		item := workspaceDropItem{Path: raw}
		dir, ref := readWorkspaceFolder(raw, d.pathHost)
		if ref != "" {
			item.Refusal, item.Message = string(ref), pathRefusalText(lang, ref, dir)
		} else if workspaceDropGitDir(dir) {
			item.Refusal, item.Message = "gitdir", wsi18n.T(lang, "rail.ws.drop.gitdir")
		} else {
			loc := locateWorkspace(dir)
			ignored := false
			if loc.Repo && !samePath(dir, loc.Root) && !samePath(dir, loc.Worktree) {
				base := loc.Worktree
				if base == "" {
					base = loc.Root
				}
				if rel, err := filepath.Rel(base, dir); err == nil {
					ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
					var err error
					ignored, err = workspaceDropCheckIgnore(ctx, base, filepath.ToSlash(rel)+"/")
					cancel()
					if err != nil {
						fmt.Fprintf(d.log, "dashboard: drop check-ignore: %v\n", err)
						ignored = false
					}
				}
			}
			if ignored {
				item.Refusal, item.Message = "ignored", wsi18n.T(lang, "rail.ws.drop.ignored")
			} else {
				item.OK, item.Root, item.Repo, item.Worktree = true, loc.Root, loc.Repo, loc.Worktree
				if loc.Worktree != "" {
					k := admissionPathKey(loc.Root)
					pools, found := poolRoots[k]
					if !found {
						cached, hit := d.rail.cachedRepoPools(loc.Root)
						if !hit && d.index != nil {
							for _, s := range d.index.Sessions() {
								if !s.Unlisted && samePath(railRepoRoot(s.Registration), loc.Root) {
									var err error
									cached, err = d.repoPools(loc.Root)
									if err != nil {
										fmt.Fprintf(d.log, "dashboard: drop pool lookup: %v\n", err)
									}
									break
								}
							}
						}
						pools = worktreePoolRoots(cached, loc.Root)
						poolRoots[k] = pools
					}
					item.Pooled = worktreePooledCanonical(pools, loc.Worktree)
				}
				accepted = append(accepted, acceptedDrop{len(reply.Items), dir, loc})
				roots = append(roots, loc.Root)
				clearPaths = append(clearPaths, dir, loc.Root)
			}
		}
		reply.Items = append(reply.Items, item)
	}
	if len(accepted) > 0 {
		adds, err := workspaceDropAddBatch(d.workspaces, roots, func(_ []workspaceAdd) error {
			if d.wsAdmission == nil {
				return nil
			}
			_, err := d.wsAdmission.apply(nil, clearPaths)
			return err
		})
		if err != nil {
			fmt.Fprintf(d.log, "dashboard: drop workspaces: %v\n", err)
			uncertain := errors.Is(err, errWorkspaceRestore)
			if uncertain {
				d.broker.wake(railListRepoKey)
			}
			writeJSON(w, http.StatusInternalServerError, struct {
				Error     string `json:"error"`
				Uncertain bool   `json:"uncertain,omitempty"`
			}{wsi18n.T(lang, "rail.ws.storefailed"), uncertain})
			return
		}
		admissions := map[string]error{}
		touched := map[string]string{}
		for i, a := range accepted {
			item := &reply.Items[a.index]
			item.Result = string(adds[i].Result)
			item.Message = workspaceAddText(lang, workspaceAdd{Result: adds[i].Result, Path: a.dir, Root: a.loc.Root, Repo: a.loc.Repo, Worktree: a.loc.Worktree})
			if item.Pooled {
				item.Message = wsi18n.T(lang, "rail.ws.drop.pooled")
			} else if a.loc.Worktree != "" {
				key := admissionKey(admissionPathKey(a.loc.Root), admissionPathKey(a.loc.Worktree))
				err, done := admissions[key]
				if !done {
					err = d.recordUserWorktree(a.loc.Root, a.loc.Worktree, workspaceDropBranch(a.loc.Worktree))
					admissions[key] = err
				}
				item.Admitted = err == nil
				if err != nil {
					item.Message = wsi18n.T(lang, "rail.ws.drop.admissionfailed")
				} else {
					item.Message = wsi18n.T(lang, "rail.ws.drop.admitted")
				}
			}
			if a.loc.Repo {
				touched[admissionPathKey(a.loc.Root)] = a.loc.Root
			}
			reply.Reveal = &workspaceDropReveal{Root: a.loc.Root}
			if item.Admitted {
				reply.Reveal.Worktree = a.loc.Worktree
			}
		}
		for _, root := range touched {
			d.rail.reread(root)
		}
		d.broker.wake(railListRepoKey)
	}
	added, known, refused := 0, 0, 0
	for _, item := range reply.Items {
		switch {
		case !item.OK:
			refused++
		case item.Result == string(workspaceKnown):
			known++
		default:
			added++
		}
	}
	// Count labels avoid plural grammar differences across the supported locales.
	reply.Summary = wsi18n.T(lang, "rail.ws.drop.summary", added, known, refused)
	writeJSON(w, http.StatusOK, reply)
}
