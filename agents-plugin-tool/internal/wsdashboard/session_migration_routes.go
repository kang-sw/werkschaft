package wsdashboard

import (
	"context"
	"errors"
	"net/http"
	"path/filepath"
	"time"

	"github.com/kang-sw/devenv/internal/wsi18n"
)

const (
	sessionMigrationRoute        = "/rail/sessions/migrate"
	sessionMigrationPreviewRoute = sessionMigrationRoute + "/preview"
	sessionMigrationTimeout      = 2 * time.Minute
)

type migrationWorktree struct {
	Path    string `json:"path"`
	Branch  string `json:"branch"`
	Primary bool   `json:"primary"`
	Current bool   `json:"current,omitempty"`
}

type migrationTarget struct {
	Workspace string `json:"workspace"`
	Name      string `json:"name"`
	Repo      bool   `json:"repo"`
	// Use [] for a repository with no admitted worktrees. Plain folders omit the list.
	Worktrees *[]migrationWorktree `json:"worktrees,omitempty"`
	Current   bool                 `json:"current,omitempty"`
	Default   string               `json:"default"`
	Disabled  string               `json:"disabled"`
}

// Use the rail's partition and ordering, including its cached worktree lists.
// The current root stays visible so the picker can explain why it is disabled.
func migrationTargets(view RailView, sourceRoot string) []migrationTarget {
	targets := make([]migrationTarget, 0, len(view.Workspaces))
	for _, ws := range view.Workspaces {
		target := migrationTarget{Workspace: ws.Path, Name: ws.Name, Repo: ws.Repo}
		if ws.Repo {
			admitted := ws.AdmittedWorktrees()
			trees := make([]migrationWorktree, 0, len(admitted))
			for _, wt := range admitted {
				current := samePath(wt.Path, sourceRoot)
				trees = append(trees, migrationWorktree{Path: wt.Path, Branch: wt.Branch, Primary: wt.Root, Current: current})
				if !current && (target.Default == "" || wt.Root) {
					target.Default = wt.Path
				}
			}
			target.Worktrees = &trees
		} else {
			target.Current = samePath(ws.Path, sourceRoot)
			if !target.Current {
				target.Default = ws.Path
			}
		}
		if target.Default == "" {
			target.Disabled = "no_target"
		}
		targets = append(targets, target)
	}
	return targets
}

func admitsMigrationTarget(targets []migrationTarget, root string) bool {
	for _, target := range targets {
		if !target.Repo {
			if target.Workspace == root {
				return true
			}
			continue
		}
		if target.Worktrees == nil {
			continue
		}
		for _, wt := range *target.Worktrees {
			if wt.Path == root {
				return true
			}
		}
	}
	return false
}

type migrationBody struct {
	ReplyID    string               `json:"reply_id"`
	Mode       SessionMigrationMode `json:"mode"`
	TargetRoot string               `json:"target_root"`
}

func (d *Daemon) readMigrationBody(w http.ResponseWriter, r *http.Request, body *migrationBody) bool {
	if d.sessionMigration == nil {
		http.NotFound(w, r)
		return false
	}
	// Move permanently retires the source. Require the same local browser
	// and Origin for preview and execution, even with a valid LAN token.
	if !worktreeDeleteBody(w, r, body) {
		return false
	}
	if !ValidReplyID(body.ReplyID) {
		lang, _ := requestLang(r)
		http.Error(w, wsi18n.T(lang, "rail.mig.invalid_id"), http.StatusBadRequest)
		return false
	}
	return true
}

func (d *Daemon) handleSessionMigrationPreview(w http.ResponseWriter, r *http.Request) {
	var body migrationBody
	if !d.readMigrationBody(w, r, &body) {
		return
	}
	lang, _ := requestLang(r)
	ctx, cancel := context.WithTimeout(r.Context(), sessionMigrationTimeout)
	defer cancel()
	ready, err := d.sessionMigration.SessionMigrationReadiness(ctx, body.ReplyID)
	if err != nil {
		writeMigrationError(w, lang, err)
		return
	}
	migrationReadinessJob(d.sessionMigrationViews(), body.ReplyID, &ready)
	targets := migrationTargets(d.railView(d.pagesIn(lang)), ready.SourceRoot)
	writeJSON(w, http.StatusOK, struct {
		SessionMigrationReadiness
		Targets      []migrationTarget `json:"targets"`
		CurrentClone bool              `json:"current_clone"`
	}{ready, targets, currentRootAdmitted(targets, ready.SourceRoot)})
}

func (d *Daemon) handleSessionMigration(w http.ResponseWriter, r *http.Request) {
	var body migrationBody
	if !d.readMigrationBody(w, r, &body) {
		return
	}
	lang, _ := requestLang(r)
	if body.Mode != MigrationMove && body.Mode != MigrationClone {
		http.Error(w, wsi18n.T(lang, "rail.mig.invalid_mode"), http.StatusBadRequest)
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), sessionMigrationTimeout)
	defer cancel()
	// A hosted registration's Project is the immutable session root. Avoid
	// repeating readiness's lease scan before the runner checks it under
	// reservation. Fall back to the bridge if the index has yet to catch up.
	var sourceRoot string
	if d.index != nil {
		if s, ok := d.index.PeekSession(body.ReplyID); ok && s.Hosted {
			sourceRoot = s.Project
		}
	}
	root := filepath.Clean(body.TargetRoot)
	targets := migrationTargets(d.railView(d.pagesIn(lang)), sourceRoot)
	admitted := filepath.IsAbs(root) && admitsMigrationTarget(targets, root)
	if body.Mode == MigrationMove && sourceRoot != "" && samePath(root, sourceRoot) {
		admitted = false
	}
	if admitted && sourceRoot == "" {
		ready, err := d.sessionMigration.SessionMigrationReadiness(ctx, body.ReplyID)
		if err != nil {
			writeMigrationError(w, lang, err)
			return
		}
		sourceRoot = ready.SourceRoot
		if body.Mode == MigrationMove && samePath(root, sourceRoot) {
			admitted = false
		} else {
			admitted = admitsMigrationTarget(migrationTargets(d.railView(d.pagesIn(lang)), sourceRoot), root)
		}
	}
	if !admitted {
		http.Error(w, wsi18n.T(lang, "rail.mig.unknown_target"), http.StatusBadRequest)
		return
	}
	req := SessionMigrationRequest{SourceReplyID: body.ReplyID, Mode: body.Mode, TargetRoot: root}
	var result SessionMigrationResult
	var err error
	if jobs := d.sessionMigrationJobs(); jobs != nil {
		result, err = jobs.AdmitSessionMigration(ctx, req)
	} else {
		result, err = d.sessionMigration.ExecuteSessionMigration(ctx, req)
	}
	if err != nil {
		writeMigrationError(w, lang, err)
		return
	}

	// The runner publishes the individual session changes. Wake the shared
	// rail after admission/settlement and advance the rail stamp generation.
	d.migrationGen.Add(1)
	d.broker.wake(railListRepoKey)
	writeJSON(w, http.StatusOK, struct {
		ReplyID       string               `json:"reply_id"`
		Mode          SessionMigrationMode `json:"mode"`
		Root          string               `json:"root"`
		SourceRetired bool                 `json:"source_retired"`
		URL           string               `json:"url"`
		JobID         string               `json:"job_id,omitempty"`
		Status        string               `json:"status,omitempty"`
	}{result.ReplyID, result.Mode, result.Root, result.SourceRetired, "/s/" + result.ReplyID, result.JobID, result.Status})
}

func writeMigrationError(w http.ResponseWriter, lang string, err error) {
	var refused *SessionMigrationRefusal
	var requestErr interface {
		error
		HTTPStatus() int
	}
	switch {
	case errors.As(err, &refused):
		code := refused.Ineligible
		blockers := refused.Blockers
		if blockers == nil {
			blockers = []SessionMigrationBlocker{}
		}
		if code == "" && len(blockers) > 0 {
			code = blockers[0].Kind
		}
		writeJSON(w, http.StatusConflict, struct {
			Error      string                    `json:"error"`
			Ineligible string                    `json:"ineligible"`
			Blockers   []SessionMigrationBlocker `json:"blockers"`
		}{migrationReason(lang, code), refused.Ineligible, blockers})
	case errors.As(err, &requestErr):
		http.Error(w, requestErr.Error(), requestErr.HTTPStatus())
	default:
		http.Error(w, wsi18n.T(lang, "rail.mig.failed"), http.StatusInternalServerError)
	}
}

// The rail uses the same js.rail.mig.<code> keys for live preflight.
func migrationReason(lang, code string) string {
	switch code {
	case MigrationUnknown:
		return wsi18n.T(lang, "js.rail.mig.unknown")
	case MigrationNotHosted:
		return wsi18n.T(lang, "js.rail.mig.not_hosted")
	case MigrationChild:
		return wsi18n.T(lang, "js.rail.mig.child")
	case MigrationCompanion:
		return wsi18n.T(lang, "js.rail.mig.companion")
	case MigrationClosed:
		return wsi18n.T(lang, "js.rail.mig.closed")
	case MigrationRetired:
		return wsi18n.T(lang, "js.rail.mig.retired")
	case BlockTurn:
		return wsi18n.T(lang, "js.rail.mig.turn")
	case BlockCompacting:
		return wsi18n.T(lang, "js.rail.mig.compacting")
	case BlockHolding:
		return wsi18n.T(lang, "js.rail.mig.holding")
	case BlockTransition:
		return wsi18n.T(lang, "js.rail.mig.transition")
	case BlockApprovals:
		return wsi18n.T(lang, "js.rail.mig.approvals")
	case BlockMail:
		return wsi18n.T(lang, "js.rail.mig.mail")
	case BlockMailCapacity:
		return wsi18n.T(lang, "js.rail.mig.mail_capacity")
	case BlockChildren:
		return wsi18n.T(lang, "js.rail.mig.children")
	case BlockExec:
		return wsi18n.T(lang, "js.rail.mig.exec")
	case BlockExecUnbound:
		return wsi18n.T(lang, "js.rail.mig.exec_unbound")
	case BlockWorktree:
		return wsi18n.T(lang, "js.rail.mig.worktree")
	case "no_target":
		return wsi18n.T(lang, "js.rail.mig.no_target")
	default:
		return wsi18n.T(lang, "rail.mig.failed")
	}
}
