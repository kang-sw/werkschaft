package wscatalog

import (
	"encoding/json"
	"errors"
	"github.com/kang-sw/devenv/internal/wsstate"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"sync"
)

// Resolver owns immutable snapshots. It scans only at first use, new root
// registration, or explicit invalidation; Snapshot's warm path does no I/O.
type Resolver struct {
	mu         sync.Mutex
	opts       Options
	receipts   *ReceiptStore
	global     *Inventory
	roots      map[string]Inventory
	aliases    map[string]string
	identities map[string]string
}

func New(opts Options) *Resolver {
	return &Resolver{opts: opts, receipts: NewReceiptStore(filepath.Join(opts.ConfigDir, "trust-receipts.json")), roots: map[string]Inventory{}, aliases: map[string]string{}, identities: map[string]string{}}
}

func (r *Resolver) Snapshot(root string) (Inventory, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.snapshotLocked(root)
}

func copyInventory(in Inventory) Inventory {
	in.Entries = append([]Entry{}, in.Entries...)
	in.ImportCandidates = append([]Entry{}, in.ImportCandidates...)
	in.Conflicts = append([]Conflict{}, in.Conflicts...)
	in.Errors = append([]string{}, in.Errors...)
	return in
}

func (r *Resolver) snapshotLocked(root string) (Inventory, error) {
	if r.global == nil {
		global := r.discover("", "")
		r.global = &global
	}
	if root == "" {
		return copyInventory(*r.global), nil
	}
	root, err := filepath.Abs(root)
	if err != nil {
		return Inventory{}, err
	}
	if canonical, ok := r.aliases[root]; ok {
		if inv, ok := r.roots[canonical]; ok {
			return copyInventory(inv), nil
		}
	}
	alias := root
	root, err = catalogRealPath(root)
	if err != nil {
		return Inventory{}, err
	}
	r.aliases[alias] = root
	if inv, ok := r.roots[root]; ok {
		return copyInventory(inv), nil
	}
	identity, err := RepositoryIdentity(root)
	if err != nil {
		return Inventory{}, err
	}
	r.identities[root] = identity
	inv := r.discover(root, identity)
	r.roots[root] = inv
	return copyInventory(inv), nil
}

// Refresh replaces the daemon snapshot and every retained root as one operation.
// Install/register/import consumers call this after their successful mutation.
func (r *Resolver) Refresh() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	global := r.discover("", "")
	next := make(map[string]Inventory, len(r.roots))
	for root := range r.roots {
		next[root] = r.discover(root, r.identities[root])
	}
	r.global = &global
	r.roots = next
	return nil
}

// SetLiveRoots is called by session registration/reconciliation, never per turn.
// It drops snapshots for roots no live session owns and discovers newly added roots.
func (r *Resolver) SetLiveRoots(roots []string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	live := map[string]bool{}
	for _, root := range roots {
		if root == "" {
			continue
		}
		root, err := filepath.Abs(root)
		if err != nil {
			return err
		}
		if _, err = r.snapshotLocked(root); err != nil {
			return err
		}
		live[r.aliases[root]] = true
	}
	for root := range r.roots {
		if !live[root] {
			delete(r.roots, root)
			delete(r.identities, root)
		}
	}
	for alias, root := range r.aliases {
		if !live[root] {
			delete(r.aliases, alias)
		}
	}
	return nil
}

func (r *Resolver) RootCount() int { r.mu.Lock(); defer r.mu.Unlock(); return len(r.roots) }

func receiptKey(e Entry) ReceiptKey {
	return ReceiptKey{Kind: e.Kind, Scope: e.Scope, ID: e.ID, Repository: e.Repository}
}

func (r *Resolver) selected(root string, kind Kind, id string) (Entry, error) {
	inv, err := r.Snapshot(root)
	if err != nil {
		return Entry{}, err
	}
	for _, e := range inv.Entries {
		if e.Kind == kind && e.ID == id {
			return e, nil
		}
	}
	return Entry{}, errors.New("contribution not found")
}

// Status re-reads only Tier C declarations so users approve the current hash,
// even when the inventory predates an external edit.
func (r *Resolver) Status(root string) (Inventory, error) {
	inv, err := r.Snapshot(root)
	if err != nil {
		return inv, err
	}
	for i, e := range inv.Entries {
		if e.Tier == Executable {
			inv.Entries[i], _ = r.resolveEntry(e)
		}
	}
	for i, e := range inv.ImportCandidates {
		if e.Tier == Executable {
			inv.ImportCandidates[i], _ = r.resolveEntry(e)
		}
	}
	return inv, nil
}

// Consent changes require an explicit trusted human request at the dashboard;
// no MCP tool exposes these methods. An expected current hash is mandatory.
func (r *Resolver) Grant(root string, kind Kind, id, expected string, consent bool) error {
	if !consent || expected == "" {
		return errors.New("trust_consent: true and expected_hash are required")
	}
	e, err := r.selected(root, kind, id)
	if err != nil {
		return err
	}
	e, _ = r.resolveEntry(e)
	if e.Refusal != "" {
		return errors.New(e.Refusal)
	}
	if e.Tier != Executable || e.Hash != expected {
		return errors.New("executable declaration hash changed")
	}
	if err = r.receipts.Grant(receiptKey(e), expected); err != nil {
		return err
	}
	return r.Refresh()
}

func (r *Resolver) Revoke(root string, kind Kind, id, expected string, consent bool, all bool) error {
	if !consent || expected == "" {
		return errors.New("trust_consent: true and expected_hash are required")
	}
	e, err := r.selected(root, kind, id)
	if err != nil {
		return err
	}
	e, _ = r.resolveEntry(e)
	if e.Tier != Executable || e.Hash != expected {
		return errors.New("executable declaration hash changed")
	}
	// Revoking a previously allowed declaration remains possible after a new
	// refusal (e.g. a symlink change). It grants no execution authority.
	hash := expected
	if all {
		hash = ""
	}
	if err = r.receipts.Revoke(receiptKey(e), hash); err != nil {
		return err
	}
	return r.Refresh()
}

// PrepareLaunch is the sole executable admission seam for future consumers.
// It revalidates containment, repo refusal, and the receipt against fresh bytes.
func (r *Resolver) PrepareLaunch(root string, kind Kind, id string) (LaunchPlan, error) {
	e, err := r.selected(root, kind, id)
	if err != nil {
		return LaunchPlan{}, err
	}
	e, raw := r.resolveEntry(e)
	if e.Refusal != "" {
		return LaunchPlan{}, errors.New(e.Refusal)
	}
	if e.ImportCandidate || e.Tier != Executable || !e.Consented {
		return LaunchPlan{}, errors.New("explicit executable consent required")
	}
	plan := LaunchPlan{Raw: raw, Hash: e.Hash, Dir: r.opts.NeutralDir, Env: map[string]string{}}
	if kind == MCP {
		m, err := parseMCP(raw, e.sessionRoot, e.Scope == "repo", r.opts.NeutralDir)
		if err != nil {
			return LaunchPlan{}, err
		}
		plan.Declaration = m
		for key, value := range m.Env {
			plan.Env[key] = value
		}
		if root != "" {
			plan.Env[RootEnv] = e.sessionRoot
		}
	}
	return plan, nil
}

func (r *Resolver) resolveEntry(e Entry) (Entry, []byte) {
	e.Hash, e.Refusal, e.Consented = "", "", false
	if e.Tier != Executable {
		return e, nil
	}
	raw, err := readEntry(e)
	if err != nil {
		e.Refusal = err.Error()
		return e, nil
	}
	e.Hash, err = CanonicalHash(raw)
	if err != nil {
		e.Refusal = err.Error()
		return e, nil
	}
	if e.Kind == MCP {
		_, err = parseMCP(raw, e.sessionRoot, e.Scope == "repo", r.opts.NeutralDir)
		if err != nil {
			e.Refusal = err.Error()
			return e, raw
		}
	}
	if e.ImportCandidate {
		e.Refusal = "requires explicit user import"
		return e, raw
	}
	e.Consented, err = r.receipts.Has(receiptKey(e), e.Hash)
	if err == nil && !e.Consented && e.Provenance == "legacy" && r.opts.LegacyConsent != nil {
		e.Consented, err = r.opts.LegacyConsent(e, raw)
	}
	if err != nil {
		e.Refusal = err.Error()
	}
	return e, raw
}

const declarationMax = 1 << 20

func readEntry(e Entry) ([]byte, error) {
	rel, err := filepath.Rel(e.boundary, e.Path)
	if err != nil {
		return nil, err
	}
	safe, err := containedPath(e.boundary, filepath.ToSlash(rel))
	if err != nil {
		return nil, err
	}
	if e.packBoundary != "" {
		packRel, err := filepath.Rel(e.packBoundary, e.Path)
		if err != nil {
			return nil, err
		}
		if _, err = containedPath(e.packBoundary, filepath.ToSlash(packRel)); err != nil {
			return nil, err
		}
	}
	f, err := wsstate.Open(safe)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("declaration must be a regular file")
	}
	raw, err := io.ReadAll(io.LimitReader(f, declarationMax+1))
	if err == nil && len(raw) > declarationMax {
		err = errors.New("declaration exceeds 1 MiB")
	}
	return raw, err
}

func (r *Resolver) discover(root, identity string) Inventory {
	inv := Inventory{Entries: []Entry{}, ImportCandidates: []Entry{}, Conflicts: []Conflict{}, Errors: []string{}}
	var all []Entry
	if root != "" {
		all = append(all, r.scanRoot(root, filepath.Join(root, ".werkschaft"), "repo", root, identity, &inv)...)
	}
	if r.opts.Home != "" {
		all = append(all, r.scanRoot(r.opts.Home, filepath.Join(r.opts.Home, ".werkschaft"), "user", root, identity, &inv)...)
	}
	sources := []Source{}
	if r.opts.ConfigDir != "" {
		sources = append(sources, Source{Provenance: "legacy", Root: r.opts.ConfigDir, Dirs: map[Kind]string{Extensions: filepath.Join(r.opts.ConfigDir, "extensions"), Avatars: filepath.Join(r.opts.ConfigDir, "companions"), Shaders: filepath.Join(r.opts.ConfigDir, "scenery-packs")}})
	}
	sources = append(sources, r.opts.Legacy...)
	if r.opts.LegacySources != nil {
		more, err := r.opts.LegacySources()
		if err != nil {
			inv.Errors = append(inv.Errors, err.Error())
		} else {
			sources = append(sources, more...)
		}
	}
	if root != "" {
		for _, name := range []string{".ws-workflow", ".claude", ".agents"} {
			sources = append(sources, Source{Provenance: "legacy", Root: root, Dirs: map[Kind]string{Skills: filepath.Join(root, name, "skills"), Agents: filepath.Join(root, name, "agents"), MCP: filepath.Join(root, name, "mcp")}})
		}
	}
	if r.opts.Home != "" {
		for _, name := range []string{".ws-workflow", ".claude", ".agents"} {
			sources = append(sources, Source{Provenance: "legacy", Root: r.opts.Home, Dirs: map[Kind]string{Skills: filepath.Join(r.opts.Home, name, "skills"), Agents: filepath.Join(r.opts.Home, name, "agents")}})
		}
	}
	sources = append(sources, r.opts.Bundled...)
	for _, source := range sources {
		if source.Provenance != "legacy" && source.Provenance != "bundled" {
			inv.Errors = append(inv.Errors, "invalid source provenance")
			continue
		}
		for _, kind := range kinds {
			for _, p := range source.Paths[kind] {
				boundary := source.Root
				if boundary == "" {
					boundary = filepath.Dir(p)
				}
				e, err := r.entry(boundary, p, kind, source.Provenance, root, identity, "")
				if err != nil {
					inv.Errors = append(inv.Errors, err.Error())
					continue
				}
				if kind == Extensions {
					raw, err := readEntry(e)
					if err != nil {
						inv.Errors = append(inv.Errors, err.Error())
						continue
					}
					var m struct {
						ID string `json:"id"`
					}
					if json.Unmarshal(raw, &m) != nil || !isValidEntryID(m.ID) {
						inv.Errors = append(inv.Errors, "invalid local extension id")
						continue
					}
					e.ID = m.ID
					e, _ = r.resolveEntry(e)
				}
				all = append(all, e)
			}
			dir := source.Dirs[kind]
			if dir == "" {
				continue
			}
			if source.FS != nil {
				all = append(all, scanEmbedded(source, kind, dir, &inv)...)
			} else {
				all = append(all, r.scanDir(source.Root, dir, kind, source.Provenance, root, identity, "", &inv)...)
			}
		}
	}
	// Stable sort gives deterministic same-layer conflict resolution.
	sort.SliceStable(all, func(i, j int) bool { return rank(all[i].Provenance) < rank(all[j].Provenance) })
	winners := map[string]Entry{}
	paths := map[string]bool{}
	for _, e := range all {
		if e.ImportCandidate {
			inv.ImportCandidates = append(inv.ImportCandidates, e)
			continue
		}
		unique := string(e.Kind) + "\x00" + e.Path
		if paths[unique] {
			continue
		}
		paths[unique] = true
		key := string(e.Kind) + "\x00" + e.ID
		if winner, ok := winners[key]; ok {
			inv.Conflicts = append(inv.Conflicts, Conflict{e.Kind, e.ID, winner, e})
			continue
		}
		winners[key] = e
		inv.Entries = append(inv.Entries, e)
	}
	return inv
}

func rank(p string) int {
	switch p {
	case "repo":
		return 0
	case "user":
		return 1
	case "legacy":
		return 2
	default:
		return 3
	}
}

func (r *Resolver) scanRoot(boundary, dir, provenance, root, identity string, inv *Inventory) []Entry {
	rel, err := filepath.Rel(boundary, dir)
	if err != nil {
		inv.Errors = append(inv.Errors, err.Error())
		return nil
	}
	if _, err = wsstate.Lstat(dir); os.IsNotExist(err) {
		return nil
	}
	safe, err := containedPath(boundary, filepath.ToSlash(rel))
	if err != nil {
		inv.Errors = append(inv.Errors, err.Error())
		return nil
	}
	boundary, err = catalogRealPath(boundary)
	if err != nil {
		inv.Errors = append(inv.Errors, err.Error())
		return nil
	}
	var all []Entry
	manifestPath := filepath.Join(safe, "ws-package.json")
	if _, err := wsstate.Lstat(manifestPath); err == nil {
		data, err := readEntry(Entry{Path: manifestPath, boundary: boundary})
		if err != nil {
			inv.Errors = append(inv.Errors, err.Error())
			return nil
		}
		manifest, err := ParseManifest(data, safe)
		if err != nil {
			inv.Errors = append(inv.Errors, err.Error())
			return nil
		}
		for _, kind := range kinds {
			for _, contribution := range manifest.Contributions[kind] {
				entry, err := r.entry(boundary, filepath.Join(safe, filepath.FromSlash(contribution)), kind, provenance, root, identity, manifest.ID)
				if err != nil {
					inv.Errors = append(inv.Errors, err.Error())
					continue
				}
				all = append(all, entry)
			}
		}
	}
	for _, kind := range kinds {
		all = append(all, r.scanDir(boundary, filepath.Join(safe, string(kind)), kind, provenance, root, identity, "", inv)...)
	}
	valid := all[:0]
	for _, e := range all {
		packRel, err := filepath.Rel(safe, e.Path)
		if err != nil {
			inv.Errors = append(inv.Errors, err.Error())
			continue
		}
		if _, err = containedPath(safe, filepath.ToSlash(packRel)); err != nil {
			inv.Errors = append(inv.Errors, err.Error())
			continue
		}
		e.packBoundary = safe
		e, _ = r.resolveEntry(e)
		valid = append(valid, e)
	}
	return valid
}

func (r *Resolver) scanDir(boundary, dir string, kind Kind, provenance, root, identity, bundle string, inv *Inventory) []Entry {
	if _, err := wsstate.Lstat(dir); os.IsNotExist(err) {
		return nil
	}
	rel, err := filepath.Rel(boundary, dir)
	if err != nil {
		inv.Errors = append(inv.Errors, err.Error())
		return nil
	}
	safe, err := containedPath(boundary, filepath.ToSlash(rel))
	if err != nil {
		inv.Errors = append(inv.Errors, err.Error())
		return nil
	}
	boundary, err = catalogRealPath(boundary)
	if err != nil {
		inv.Errors = append(inv.Errors, err.Error())
		return nil
	}
	dirs, err := wsstate.ReadDir(safe)
	if err != nil {
		inv.Errors = append(inv.Errors, err.Error())
		return nil
	}
	var entries []Entry
	for _, d := range dirs {
		if strings.HasPrefix(d.Name(), ".") {
			continue
		}
		p := filepath.Join(safe, d.Name())
		// Only matching conventional shapes are candidates, not stray README files.
		switch kind {
		case Agents:
			if !strings.HasSuffix(d.Name(), ".md") {
				continue
			}
		case MCP:
			if !strings.HasSuffix(d.Name(), ".json") {
				continue
			}
		default:
			if !d.IsDir() && d.Type()&os.ModeSymlink == 0 {
				continue
			}
			marker := map[Kind]string{Skills: "SKILL.md", Extensions: "ws-extension.json", Avatars: "pack.json", Shaders: "shader-pack.json"}[kind]
			if _, err := wsstate.Stat(filepath.Join(p, marker)); os.IsNotExist(err) {
				continue
			}
		}
		e, err := r.entry(boundary, p, kind, provenance, root, identity, bundle)
		if err != nil {
			inv.Errors = append(inv.Errors, err.Error())
			continue
		}
		entries = append(entries, e)
	}
	return entries
}

func (r *Resolver) entry(boundary, p string, kind Kind, provenance, root, identity, bundle string) (Entry, error) {
	rel, err := filepath.Rel(boundary, p)
	if err != nil {
		return Entry{}, err
	}
	safe, err := containedPath(boundary, filepath.ToSlash(rel))
	if err != nil {
		return Entry{}, err
	}
	if err := validateContributionShape(kind, boundary, filepath.ToSlash(rel), safe); err != nil {
		return Entry{}, err
	}
	id := filepath.Base(p)
	if kind == Agents {
		id = strings.TrimSuffix(id, ".md")
	}
	if kind == MCP {
		id = strings.TrimSuffix(id, ".json")
	}
	if id == "" || strings.ContainsAny(id, "/\\\x00") {
		return Entry{}, errors.New("invalid contribution id")
	}
	if kind == Skills {
		if _, err = containedPath(boundary, filepath.ToSlash(filepath.Join(rel, "SKILL.md"))); err != nil {
			return Entry{}, err
		}
	}
	if kind == Extensions {
		safe = filepath.Join(safe, "ws-extension.json")
	}
	if kind == Extensions || kind == Avatars || kind == Shaders {
		marker := map[Kind]string{Extensions: "ws-extension.json", Avatars: "pack.json", Shaders: "shader-pack.json"}[kind]
		checked := filepath.Join(p, marker)
		checkRel, _ := filepath.Rel(boundary, checked)
		if _, err = containedPath(boundary, filepath.ToSlash(checkRel)); err != nil {
			return Entry{}, err
		}
	}
	scope, repo := provenance, ""
	if provenance == "legacy" && root != "" && within(root, safe) {
		scope = "repo"
	}
	if scope == "repo" {
		repo = identity
	}
	e := Entry{Kind: kind, ID: id, Tier: kind.Tier(), Provenance: provenance, Scope: scope, Repository: repo, Path: p, Bundle: bundle, boundary: boundary, sessionRoot: root, ImportCandidate: scope == "repo" && !kind.SessionBound()}
	if kind == Extensions {
		e.Path = filepath.Join(p, "ws-extension.json")
	}
	if provenance != "repo" && provenance != "user" {
		e, _ = r.resolveEntry(e)
	}
	return e, nil
}

func scanEmbedded(source Source, kind Kind, dir string, inv *Inventory) []Entry {
	dirs, err := fs.ReadDir(source.FS, dir)
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			inv.Errors = append(inv.Errors, err.Error())
		}
		return nil
	}
	var entries []Entry
	for _, d := range dirs {
		name := d.Name()
		if strings.HasPrefix(name, ".") {
			continue
		}
		p := path.Join(dir, name)
		id := name
		switch kind {
		case Skills:
			p = path.Join(p, "SKILL.md")
		case Agents:
			if d.IsDir() {
				p = path.Join(p, name+".md")
			} else if strings.HasSuffix(name, ".md") {
				id = strings.TrimSuffix(name, ".md")
			} else {
				continue
			}
		default:
			continue // Bundled executables require a filesystem launch adapter.
		}
		if _, err := fs.Stat(source.FS, p); err != nil {
			continue
		}
		entries = append(entries, Entry{Kind: kind, ID: id, Tier: kind.Tier(), Provenance: "bundled", Scope: "bundled", Path: "bundled:" + p})
	}
	return entries
}

// RepositoryIdentity uses the common git directory without spawning Git. A
// non-git root is keyed by its normalized checkout path.
func RepositoryIdentity(root string) (string, error) {
	root, err := filepath.Abs(root)
	if err != nil {
		return "", err
	}
	root, err = catalogRealPath(root)
	if err != nil {
		return "", err
	}
	for dir := root; ; dir = filepath.Dir(dir) {
		dot := filepath.Join(dir, ".git")
		info, e := wsstate.Stat(dot)
		if e == nil {
			gitDir := dot
			if !info.IsDir() {
				raw, e := wsstate.ReadFile(dot)
				if e != nil {
					return "", e
				}
				if !strings.HasPrefix(string(raw), "gitdir: ") {
					return "", errors.New("invalid git directory pointer")
				}
				gitDir = strings.TrimSpace(strings.TrimPrefix(string(raw), "gitdir: "))
				if !filepath.IsAbs(gitDir) {
					gitDir = filepath.Join(dir, gitDir)
				}
			}
			raw, e := wsstate.ReadFile(filepath.Join(gitDir, "commondir"))
			if e == nil {
				common := strings.TrimSpace(string(raw))
				if !filepath.IsAbs(common) {
					common = filepath.Join(gitDir, common)
				}
				gitDir = common
			} else if !os.IsNotExist(e) {
				return "", e
			}
			gitDir, e = catalogRealPath(gitDir)
			if e != nil {
				return "", e
			}
			return filepath.Clean(gitDir), nil
		}
		if !os.IsNotExist(e) {
			return "", e
		}
		if filepath.Dir(dir) == dir {
			break
		}
	}
	return root, nil
}
