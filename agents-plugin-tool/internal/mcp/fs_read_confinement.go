package mcp

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/kang-sw/devenv/internal/execjob"
	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsfs"
	"github.com/kang-sw/devenv/internal/wsmailbox"
)

var errFSReadConfinement = errors.New("fs_read_confinement: read could not be admitted; see the confinement diagnostic")

// fsReadReach is an invocation-local snapshot. Grants are already canonical:
// resolving them again could turn a retargeted grant into additional reach.
type fsReadReach struct {
	root, key               string
	roots                   []string
	mode                    string
	diagnostics             *fsReadDiagnostics
	requested, requestedRaw string
	guard                   *fsCacheGuard
	handlePath              func(*os.File) (string, bool)
}

// admitFSRead binds policy to the authenticated conversation, never arguments.
// Off and exempt calls keep the legacy root and cache-identity resolution.
func (s *Server) admitFSRead(raw string, diagnostics *fsReadDiagnostics) (*fsReadReach, error) {
	if s.conversation == "" || s.isRigStudioConnection() {
		return nil, nil
	}
	var rec wsagent.Record
	var found bool
	if s.recordReader != nil {
		rec, found = s.recordReader.RecordByReplyID(s.conversation)
		found = found && rec.ReplyID == s.conversation && rec.ClosedAt == "" && rec.HandedOffAt == ""
	}
	key := ""
	if found {
		key = rec.WSKey
	}
	recordKeyOK := key == "" || wsmailbox.ReplyID(key) == s.conversation
	if key == "" || !recordKeyOK {
		_, key = s.transcriptCaller()
	}
	identityOK := found && recordKeyOK && key != "" && wsmailbox.ReplyID(key) == s.conversation
	if identityOK && rec.Lead && rec.Parent == nil {
		return nil, nil
	}
	root := s.root
	if found && rec.Root != "" {
		root = rec.Root
	}
	var authority wsfs.Authority
	silentReadOnly := false
	if s.fileWrites != nil {
		if s.fileWrites.Root != "" {
			root = s.fileWrites.Root
		}
		authority = s.fileWrites.AuthorityForCall()
	} else if s.routerExplore && wsagent.IsRouterExploreKey(key) {
		// Silent workers deliberately have no write binding. This live check
		// independently proves their token, root and read-only launch authority.
		if entry, live := s.routerExploreSession(); live {
			root, authority, silentReadOnly = entry.root, wsfs.AuthorityReadOnly, true
		}
	}
	if identityOK && authority == wsfs.AuthorityFull {
		return nil, nil
	}
	policyKey := key
	if wsagent.IsRouterExploreKey(key) {
		var err error
		policyKey, err = s.fsReadRouterPolicyKey(key, rec)
		if err != nil {
			diagnostics.add("", root, raw, "identity_error")
			return nil, errFSReadConfinement
		}
	}
	mode, err := s.resolveFSReadConfinement(policyKey, root)
	refuse := func(reason string) (*fsReadReach, error) {
		diagnostics.add(mode, root, raw, reason)
		return nil, errFSReadConfinement
	}
	if err != nil {
		return refuse("config_error")
	}
	if mode == "off" {
		return nil, nil
	}
	if !identityOK {
		return refuse("identity_error")
	}
	if s.fileWrites == nil && !silentReadOnly || (authority != wsfs.AuthorityReadOnly && authority != wsfs.AuthorityWorkdirWrite) {
		return refuse("invalid_authority")
	}
	if !filepath.IsAbs(root) || s.fileWrites != nil && !filepath.IsAbs(s.fileWrites.Root) {
		return refuse("identity_error")
	}
	// The binding's root and grant roots were canonicalized by their owners.
	// Keep those authorities fixed, even if their pathnames are replaced.
	roots := []string{filepath.Clean(root)}
	for _, grant := range slices.Clone(s.fileWrites.CurrentGrants().ReadRoots) {
		if filepath.IsAbs(grant) {
			roots = append(roots, filepath.Clean(grant))
		}
	}
	return &fsReadReach{root: root, key: key, roots: roots, mode: mode,
		diagnostics: diagnostics, requestedRaw: raw, handlePath: s.fsReadHandlePath}, nil
}

// Synthetic silent-worker keys deliberately have no session-store record.
// Only configuration follows the live owner; cache and attachment identity
// stays the worker's own key. Re-prove this relation at every admission.
func (s *Server) fsReadRouterPolicyKey(key string, child wsagent.Record) (string, error) {
	if !s.routerExplore || s.recordReader == nil || key != s.connectionSessionKey() {
		return "", errFSReadConfinement
	}
	if _, live := s.routerExploreSession(); !live {
		return "", errFSReadConfinement
	}
	// RouterExploreRoot proves the private worker's actual parent, including
	// a board worker whose RouterBoardOwner result is a board key, not a lead.
	if child.ReplyID != s.conversation || child.WSKey != key || child.Parent == nil || child.Parent.Kind != wsagent.ParentLead {
		return "", errFSReadConfinement
	}
	owner := child.Parent.ReplyID
	rec, found := s.recordReader.RecordByReplyID(owner)
	if !found || rec.ReplyID != owner || !rec.Lead || rec.Parent != nil || rec.ClosedAt != "" ||
		rec.HandedOffAt != "" || rec.WSKey == "" || wsmailbox.ReplyID(rec.WSKey) != owner {
		return "", errFSReadConfinement
	}
	return rec.WSKey, nil
}

// Unlike the ordinary best-effort config adapter, this reader carries a failed
// session-key read out through admission rather than treating it as no override.
type fsReadConfigSession struct {
	store *sessionStore
	err   error
}

func (a *fsReadConfigSession) GetOverride(key, item string) (string, bool) {
	if a.store == nil {
		a.err = errFSReadConfinement
		return "", false
	}
	d, err := a.store.dirs()
	if err != nil {
		a.err = err
		return "", false
	}
	a.store.mu.Lock()
	defer a.store.mu.Unlock()
	seen := map[string]bool{}
	for key != "" && !seen[key] {
		seen[key] = true
		record, err := a.store.loadRecordWithBoard(d, key, partKey, nil, nil)
		if err != nil {
			a.err = err
			return "", false
		}
		if value, ok := record.Overrides[item]; ok {
			return value, true
		}
		parent := record.Parent
		if parent == "" {
			err := a.store.withSessionDB(d, func(db *sessionDB) error {
				data, err := db.readMarker(key, "policy_parent")
				parent = strings.TrimSpace(string(data))
				return err
			})
			if err != nil {
				a.err = err
				return "", false
			}
		}
		key = parent
	}
	if key != "" {
		a.err = errFSReadConfinement
	}
	return "", false
}

func (s *Server) resolveFSReadConfinement(key, root string) (string, error) {
	opts := s.configOptions()
	opts.RepoRoot = root
	adapter := &fsReadConfigSession{store: s.sessions}
	// Fresh on every admission, like prepare.mode; no connection memo can keep
	// a former mode or another caller's worktree settings alive.
	resolver := wsconfig.NewResolver(opts, builtinConfigDefaults(), adapter, nil)
	resolved, err := resolver.Get(key, wsconfig.ItemFSReadConfinement)
	if err != nil || adapter.err != nil {
		return "", errFSReadConfinement
	}
	switch resolved.Value {
	case "off", "warn", "enforce":
		return resolved.Value, nil
	default:
		return "", errFSReadConfinement
	}
}

func fsReadWithin(root, path string) bool {
	r, p := fsGuardSegments(root), fsGuardSegments(path)
	if len(r) > 1 && r[len(r)-1] == "" {
		r = r[:len(r)-1] // volume roots retain a separator after Clean
	}
	if len(r) > len(p) {
		return false
	}
	for i := range r {
		if runtime.GOOS == "windows" {
			if !strings.EqualFold(r[i], p[i]) {
				return false
			}
		} else if r[i] != p[i] {
			return false
		}
	}
	return true
}

// admittedRoot finds the narrowest admitted subtree for internal discovery.
// It does no I/O, and never makes an exact-file artifact enumerable.
func (r *fsReadReach) admittedRoot(path string) string {
	best := ""
	for _, root := range r.roots {
		if fsReadWithin(root, path) && len(root) > len(best) {
			best = root
		}
	}
	return best
}

func (r *fsReadReach) contains(path string) bool {
	return r.admittedRoot(path) != "" || (r.guard != nil && r.guard.execVerdict(path) == execjob.CacheArtifact)
}

func (r *fsReadReach) report(path, reason string, walk bool) error {
	if !walk && path == r.requested {
		path = r.requestedRaw
	}
	if walk {
		r.diagnostics.addWalk(r.mode, r.root, path, reason)
	} else {
		r.diagnostics.add(r.mode, r.root, path, reason)
	}
	if r.mode == "enforce" {
		return errFSReadConfinement
	}
	return nil
}

func (r *fsReadReach) check(path, real string, verified, walk bool) error {
	if !verified || !r.contains(path) || !r.contains(real) {
		return r.report(path, "outside_reach", walk)
	}
	return nil
}

// fsReadPhysicalPath preserves link/.. semantics and resolves the existing
// prefix of missing paths. filepath.Clean before this walk would erase an
// escape before it can be judged. A fixed hop bound also covers dangling links.
func fsReadPhysicalPath(path string) (string, bool) {
	if !filepath.IsAbs(path) {
		return "", false
	}
	volume := filepath.VolumeName(path)
	dest := volume + string(filepath.Separator)
	components := func(p string) []string {
		return strings.FieldsFunc(p, func(r rune) bool { return r == '/' || r == filepath.Separator })
	}
	rest := components(path[len(volume):])
	hops := 0
	for len(rest) > 0 {
		part := rest[0]
		rest = rest[1:]
		switch part {
		case ".":
			continue
		case "..":
			dest = filepath.Dir(dest)
			continue
		}
		next := filepath.Join(dest, part)
		info, err := os.Lstat(next)
		if err != nil {
			if os.IsNotExist(err) {
				return filepath.Join(append([]string{next}, rest...)...), true
			}
			return "", false
		}
		if info.Mode()&os.ModeSymlink == 0 {
			dest = next
			continue
		}
		hops++
		if hops > 40 {
			return "", false
		}
		target, err := os.Readlink(next)
		if err != nil {
			return "", false
		}
		if filepath.IsAbs(target) {
			volume = filepath.VolumeName(target)
			dest = volume + string(filepath.Separator)
			target = target[len(volume):]
		} else if filepath.VolumeName(target) != "" || strings.HasPrefix(target, `\`) {
			return "", false
		}
		rest = append(components(target), rest...)
	}
	return dest, true
}
