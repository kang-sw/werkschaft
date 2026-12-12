package wsdashboard

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"

	"github.com/kang-sw/devenv/internal/execjob"
)

// The delta budget bounds ordinary transfers, not retained history. Overflow
// rereads an uncapped inline reset; no cursor ever advances past omitted rows.
const execHUDDeltaBytes = 256 << 10
const execHUDReadAttempts = 3

var errExecHUDScopeChanged = errors.New("exec HUD scope changed during read")

// execChangesScope reads only live authority and in-memory presentation. Hash
// the ordered projection itself: an edge-only revision misses label/path edits
// and a global presentation counter would invalidate unrelated roots.
func execChangesScope(svc ExecJobsService, replyID string, tree bool) (execjob.HUDScope, map[string]ExecTreeNode, error) {
	scope := execjob.HUDScope{Root: replyID, AgentTree: tree}
	if !tree {
		gen, err := svc.Open(replyID)
		scope.OpenGen = gen
		return scope, nil, err
	}
	treeSvc := svc.(ExecTreeService)
	generation := svc.(ExecTreeGeneration)
	if err := treeSvc.OpenTree(replyID); err != nil {
		return scope, nil, err
	}
	gen, err := generation.OpenTreeGeneration(replyID)
	if err != nil {
		return scope, nil, err
	}
	nodes := treeSvc.Subtree(replyID)
	if len(nodes) == 0 {
		nodes = []ExecTreeNode{{ID: replyID, Label: replyID}}
	}
	// Explicit length-delimited JSON covers ID, label, depth and every path
	// component without separator ambiguities, preserving the service's order.
	raw, err := json.Marshal(nodes)
	if err != nil {
		return scope, nil, err
	}
	scope.Presentation = sha256.Sum256(raw)
	scope.OpenGen = gen
	scope.Owners = make(map[string]bool, len(nodes))
	byID := make(map[string]ExecTreeNode, len(nodes))
	for _, node := range nodes {
		if node.ID != "" {
			scope.Owners[node.ID] = true
			byID[node.ID] = node
		}
	}
	current, err := generation.OpenTreeGeneration(replyID)
	if err != nil {
		return scope, nil, err
	}
	if current != gen {
		return scope, nil, errExecHUDScopeChanged
	}
	return scope, byID, nil
}

// execChanges is entered only after the legacy route's complete local/origin,
// hosted-session and live Open/OpenTree guard. Even a matching cursor repeats
// live authority and checks the bound service and scope after JSON encoding.
func (d *Daemon) execChanges(w http.ResponseWriter, r *http.Request, bound *ExecJobsService, replyID string, tree, canControl bool) {
	w.Header().Set("Cache-Control", "no-store")
	svc := *bound
	changes, ok := svc.(ExecChangesService)
	if !ok {
		http.NotFound(w, r)
		return
	}
	if tree {
		if _, ok := svc.(ExecTreeGeneration); !ok {
			http.NotFound(w, r)
			return
		}
	}
	cursor := ""
	if query, err := url.ParseQuery(r.URL.RawQuery); err == nil {
		if values := query["cursor"]; len(values) == 1 {
			cursor = values[0]
		}
	}
	for attempt := 0; attempt < execHUDReadAttempts; attempt++ {
		if d.execHUD.Load() != bound {
			break
		}
		if session, ok := d.index.Session(replyID); !ok || !session.Hosted {
			http.NotFound(w, r)
			return
		}
		scope, nodes, err := execChangesScope(svc, replyID, tree)
		if errors.Is(err, errExecHUDScopeChanged) {
			continue
		}
		if err != nil {
			http.NotFound(w, r)
			return
		}
		delta, err := changes.HUDChanges(scope, cursor)
		if err != nil {
			continue
		}
		view := execChangesViewOf(delta, nodes, tree, canControl)
		data, err := json.Marshal(view)
		if err != nil {
			http.Error(w, "exec HUD encoding failed", http.StatusInternalServerError)
			return
		}
		if !delta.Reset && len(data) > execHUDDeltaBytes {
			delta, err = changes.HUDChanges(scope, "")
			if err != nil {
				continue
			}
			view = execChangesViewOf(delta, nodes, tree, canControl)
			data, err = json.Marshal(view)
			if err != nil {
				http.Error(w, "exec HUD encoding failed", http.StatusInternalServerError)
				return
			}
		}
		current, _, err := execChangesScope(svc, replyID, tree)
		if errors.Is(err, errExecHUDScopeChanged) {
			continue
		}
		if err != nil {
			http.NotFound(w, r)
			return
		}
		if d.execHUD.Load() != bound || current.OpenGen != scope.OpenGen || current.Presentation != scope.Presentation {
			continue
		}
		if session, ok := d.index.Session(replyID); !ok || !session.Hosted {
			http.NotFound(w, r)
			return
		}
		// Unrelated-scope churn may produce no rows with a newer cursor.
		// Send that cursor in a 200 so the client does not become stale.
		if !delta.Reset && delta.Cursor == cursor && cursor != "" && len(view.Upserts) == 0 && len(view.Removed) == 0 {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(data)
		return
	}
	http.Error(w, "exec HUD changed during read; retry", http.StatusServiceUnavailable)
}

func execChangesViewOf(delta execjob.HUDDelta, nodes map[string]ExecTreeNode, tree, canControl bool) execChangesView {
	view := execChangesView{
		Cursor: delta.Cursor, Reset: delta.Reset,
		Upserts: make([]execJobView, 0, len(delta.Upserts)),
		Removed: append([]string{}, delta.Removed...), CanControl: canControl,
		SelfRunning: delta.SelfRunning, DescendantRunning: delta.DescendantRunning,
		TotalRunning: delta.SelfRunning + delta.DescendantRunning, TotalFinished: delta.TotalFinished,
	}
	for _, summary := range delta.Upserts {
		if tree {
			view.Upserts = append(view.Upserts, execTreeJobViewOf(summary, nodes))
		} else {
			view.Upserts = append(view.Upserts, execJobViewOf(summary))
		}
	}
	return view
}
