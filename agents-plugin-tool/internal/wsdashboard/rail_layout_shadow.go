package wsdashboard

import (
	"bytes"
	"context"
	"encoding/json"
	"path/filepath"
	"slices"
	"sort"

	"github.com/kang-sw/devenv/internal/wsmeta"
)

// Wire the provider after opening the meta layout, then call restoreFromShadow
// before accepting edits. File-only stores deliberately never acquire a provider.
func (s *railLayoutStore) setArchivedProvider(fn func(context.Context, []string) (map[string]railInput, error)) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.meta != nil {
		s.archived = fn
	}
}

// catalogArchivedProvider returns archived membership by key, with the durable
// registration evidence as its value (zero when attribution is unavailable).
func catalogArchivedProvider(meta *wsmeta.Store) func(context.Context, []string) (map[string]railInput, error) {
	if meta == nil {
		return nil
	}
	return func(ctx context.Context, ids []string) (map[string]railInput, error) {
		rows, err := meta.CatalogGet(ctx, ids)
		if err != nil {
			return nil, err
		}
		out := map[string]railInput{}
		for id, row := range rows {
			if row.Location == wsmeta.ArchiveArchived {
				out[id] = railInput{} // Membership is known even when old metadata lacks attribution.
				var session Session
				if json.Unmarshal(row.RowJSON, &session) == nil && session.Project != "" {
					workspace := ""
					// Use durable registration evidence; never probe archived worktrees on disk.
					if common := session.GitCommonDir; common != "" && filepath.Base(common) == ".git" {
						workspace = filepath.Dir(common)
					}
					out[id] = railInput{Session: session, Repo: workspace}
				}
			}
		}
		return out, nil
	}
}

// archivedGroups uses the hot rail's grouping rules and displayed path spellings, without cold disk probes.
func (f railFacts) archivedGroups(evidence map[string]railInput) map[string]string {
	var stored []storedWorkspace
	repos := map[string]railRepo{}
	for _, ws := range f.wsList {
		paths, repo := f.worktrees[ws]
		stored = append(stored, storedWorkspace{Path: ws, Repo: repo})
		if repo {
			r := railRepo{Read: true}
			for _, path := range paths {
				r.Entries = append(r.Entries, railWorktreeEntry{Path: path})
			}
			repos[ws] = r
		}
	}
	var inputs []railInput
	for id, in := range evidence {
		if in.Session.Project == "" {
			continue
		}
		in.Session.ReplyID = id
		inputs = append(inputs, in)
	}
	out := map[string]string{}
	for ws, members := range groupRailMembership(inputs, repos, stored).byWS {
		if !f.ws[ws] {
			continue
		}
		for _, m := range members {
			out[m.in.Session.ReplyID] = ws + "\x00" + m.path
		}
	}
	return out
}

func railLayoutIDs(docs ...*railLayoutDoc) map[string]bool {
	out := map[string]bool{}
	for _, doc := range docs {
		for _, w := range doc.Workspaces {
			if w == nil {
				continue
			}
			for _, ids := range [][]string{w.Order, w.Stars} {
				for _, id := range ids {
					out[id] = true
				}
			}
			for parent, kids := range w.Children {
				out[parent] = true
				for _, id := range kids {
					out[id] = true
				}
			}
		}
	}
	delete(out, "")
	return out
}

func (s *railLayoutStore) archivedFor(ctx context.Context, docs ...*railLayoutDoc) (map[string]bool, map[string]railInput, error) {
	if s.archived == nil {
		return nil, nil, nil
	}
	var ids []string
	for id := range railLayoutIDs(docs...) {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	if len(ids) == 0 {
		return nil, nil, nil
	}
	groups, err := s.archived(ctx, ids)
	members := map[string]bool{}
	for id := range groups {
		members[id] = true
	}
	return members, groups, err
}

type railShadowScope struct {
	WorkspaceOrderIndex int      `json:"workspace_order_index"`
	WorktreeOrder       []string `json:"worktree_order"`
}

func layoutShadowRows(doc *railLayoutDoc, ids map[string]bool) []wsmeta.LayoutShadowRow {
	var rows []wsmeta.LayoutShadowRow
	for scope, w := range doc.Workspaces {
		raw, _ := json.Marshal(railShadowScope{slices.Index(doc.WorkspaceOrder, scope), w.WorktreeOrder})
		members := map[string]wsmeta.LayoutShadowRow{}
		stars := map[string]bool{}
		for _, id := range w.Stars {
			stars[id] = true
		}
		for id := range railLayoutIDs(&railLayoutDoc{Workspaces: map[string]*railLayoutWS{scope: w}}) {
			if ids[id] {
				members[id] = wsmeta.LayoutShadowRow{Scope: scope, ReplyID: id, Starred: stars[id], Ordinal: -1, ScopeJSON: raw}
			}
		}
		place := func(parent string, list []string) {
			for i, id := range list {
				r, ok := members[id]
				if !ok {
					continue
				}
				r.Parent, r.InOrder, r.Ordinal = parent, true, i
				r.PrevID, r.NextID = "", ""
				if i > 0 {
					r.PrevID = list[i-1]
				}
				if i+1 < len(list) {
					r.NextID = list[i+1]
				}
				members[id] = r
			}
		}
		place("", w.Order)
		// Child placement wins over a duplicate top-level entry. Reverse
		// sorted keys make the first parent deterministic for malformed input.
		parents := make([]string, 0, len(w.Children))
		for parent := range w.Children {
			parents = append(parents, parent)
		}
		sort.Sort(sort.Reverse(sort.StringSlice(parents)))
		for _, parent := range parents {
			place(parent, w.Children[parent])
		}
		for _, r := range members {
			rows = append(rows, r)
		}
	}
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].Scope != rows[j].Scope {
			return rows[i].Scope < rows[j].Scope
		}
		return rows[i].ReplyID < rows[j].ReplyID
	})
	return rows
}

func (s *railLayoutStore) shadowRowsFor(ids []string) []wsmeta.LayoutShadowRow {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.meta == nil {
		return nil
	}
	set := map[string]bool{}
	for _, id := range ids {
		set[id] = true
	}
	return layoutShadowRows(s.doc, set)
}

func shadowKey(r wsmeta.LayoutShadowRow) wsmeta.ShadowKey {
	return wsmeta.ShadowKey{Scope: r.Scope, ReplyID: r.ReplyID}
}

func sameLayoutShadow(a, b wsmeta.LayoutShadowRow) bool {
	return a.Starred == b.Starred && a.Parent == b.Parent && a.PrevID == b.PrevID && a.NextID == b.NextID &&
		a.Ordinal == b.Ordinal && a.InOrder == b.InOrder && bytes.Equal(a.ScopeJSON, b.ScopeJSON)
}

func railPatchChanged(p wsmeta.RailLayoutPatch) bool {
	return p.OrderChanged || p.ExtraChanged || len(p.PutWorkspaces) > 0 || len(p.DeleteWorkspaces) > 0
}

func (s *railLayoutStore) writeShadowPatchLocked(before, after *railLayoutDoc, archived map[string]bool) (bool, error) {
	if len(archived) == 0 {
		return s.writePatchLocked(before, after)
	}
	patch, err := diffRailLayoutPatch(before, after)
	if err != nil {
		return false, err
	}
	old := map[wsmeta.ShadowKey]wsmeta.LayoutShadowRow{}
	for _, r := range layoutShadowRows(before, archived) {
		old[shadowKey(r)] = r
	}
	var put []wsmeta.LayoutShadowRow
	var del []wsmeta.ShadowKey
	for _, r := range layoutShadowRows(after, archived) {
		k := shadowKey(r)
		prev, ok := old[k]
		if !ok || !sameLayoutShadow(prev, r) {
			put = append(put, r)
		}
		delete(old, k)
	}
	for k := range old {
		del = append(del, k)
	}
	if !railPatchChanged(patch) && len(put) == 0 && len(del) == 0 {
		return false, nil
	}
	err = s.meta.UpdateRailLayoutWithShadow(context.Background(), patch, put, del)
	return err == nil, err
}

func restoreShadowRows(doc *railLayoutDoc, rows []wsmeta.LayoutShadowRow) {
	// Restore scopes in saved order, then rows by ordinal, so missing
	// neighbors do not get inserted in reverse. Existing entries never move.
	scopes := map[string]railShadowScope{}
	for _, r := range rows {
		if _, ok := scopes[r.Scope]; !ok {
			scope := railShadowScope{WorkspaceOrderIndex: -1}
			_ = json.Unmarshal(r.ScopeJSON, &scope)
			scopes[r.Scope] = scope
		}
	}
	slices.SortStableFunc(rows, func(a, b wsmeta.LayoutShadowRow) int {
		ai, bi := scopes[a.Scope].WorkspaceOrderIndex, scopes[b.Scope].WorkspaceOrderIndex
		if ai < bi {
			return -1
		}
		if ai > bi {
			return 1
		}
		if a.Scope < b.Scope {
			return -1
		}
		if a.Scope > b.Scope {
			return 1
		}
		if a.Parent < b.Parent {
			return -1
		}
		if a.Parent > b.Parent {
			return 1
		}
		return a.Ordinal - b.Ordinal
	})
	for _, r := range rows {
		scope := scopes[r.Scope]
		w := doc.Workspaces[r.Scope]
		if w == nil {
			w = &railLayoutWS{WorktreeOrder: slices.Clone(scope.WorktreeOrder)}
			doc.Workspaces[r.Scope] = w
		}
		// Old pruning can drop workspace_order while retaining the workspace
		// itself (for example, its worktree_order still has entries).
		if scope.WorkspaceOrderIndex >= 0 && !slices.Contains(doc.WorkspaceOrder, r.Scope) {
			doc.WorkspaceOrder = slices.Insert(doc.WorkspaceOrder, min(scope.WorkspaceOrderIndex, len(doc.WorkspaceOrder)), r.Scope)
		}
		if r.InOrder {
			// Any live placement wins over a stale shadow placement.
			present := slices.Contains(w.Order, r.ReplyID)
			for _, kids := range w.Children {
				present = present || slices.Contains(kids, r.ReplyID)
			}
			if !present {
				list := w.Order
				if r.Parent != "" {
					list = w.Children[r.Parent]
				}
				at := len(list)
				switch {
				case r.PrevID != "" && slices.Contains(list, r.PrevID):
					at = slices.Index(list, r.PrevID) + 1
				case r.NextID != "" && slices.Contains(list, r.NextID):
					at = slices.Index(list, r.NextID)
				case r.Ordinal >= 0:
					at = min(r.Ordinal, len(list))
				}
				list = slices.Insert(list, at, r.ReplyID)
				if r.Parent == "" {
					w.Order = list
				} else {
					if w.Children == nil {
						w.Children = map[string][]string{}
					}
					w.Children[r.Parent] = list
				}
			}
		}
		if r.Starred && !slices.Contains(w.Stars, r.ReplyID) {
			w.Stars = append(w.Stars, r.ReplyID)
		}
	}
}

func (s *railLayoutStore) restoreFromShadow(ctx context.Context) error {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.meta == nil || s.archived == nil {
		return nil
	}
	if s.importErr != nil {
		return s.importErr
	}
	rows, err := s.meta.ShadowRows(ctx)
	if err != nil || len(rows) == 0 {
		return err
	}
	var ids []string
	for _, r := range rows {
		ids = append(ids, r.ReplyID)
	}
	archived, err := s.archived(ctx, uniqueIDs(ids))
	if err != nil {
		return err
	}
	var keep []wsmeta.LayoutShadowRow
	var del []wsmeta.ShadowKey
	for _, r := range rows {
		if _, ok := archived[r.ReplyID]; ok {
			keep = append(keep, r)
		} else {
			del = append(del, shadowKey(r))
		}
	}
	next := s.doc.clone()
	restoreShadowRows(next, keep)
	patch, err := diffRailLayoutPatch(s.doc, next)
	if err != nil {
		return err
	}
	changed := railPatchChanged(patch)
	if !changed && len(del) == 0 {
		return nil
	}
	if err := s.meta.UpdateRailLayoutWithShadow(ctx, patch, nil, del); err != nil {
		return err
	}
	if changed {
		s.doc = next
		s.gen++
	}
	return nil
}

func (s *railLayoutStore) commitPromotion(ctx context.Context, id string, commit func(*wsmeta.RailLayoutPatch) error) error {
	if s == nil {
		return commit(nil)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.meta == nil {
		return commit(nil)
	}
	if s.importErr != nil {
		return s.importErr
	}
	rows, err := s.meta.ShadowRowsFor(ctx, id)
	if err != nil {
		return err
	}
	next := s.doc.clone()
	restoreShadowRows(next, rows)
	patch, err := diffRailLayoutPatch(s.doc, next)
	if err != nil {
		return err
	}
	changed := railPatchChanged(patch)
	var p *wsmeta.RailLayoutPatch
	if changed {
		p = &patch
	}
	if err := commit(p); err != nil {
		return err
	}
	if changed {
		s.doc = next
		s.gen++
	}
	return nil
}
