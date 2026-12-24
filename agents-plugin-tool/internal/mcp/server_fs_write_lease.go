package mcp

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsgit"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wsstate"
)

// leasedWriteRoot checks one durable lease, only on a workdir-write outside
// classification. A lexical checkout containing a link out may be returned;
// the caller must refuse it when !pathUnder(root, target).
func (s *Server) leasedWriteRoot(bindingRoot, lexical, target string) string {
	key := s.connectionSessionKey()
	if key == "" || s.conversation == "" || s.conversation != wsmailbox.ReplyID(key) ||
		!filepath.IsAbs(bindingRoot) || !filepath.IsAbs(lexical) || !filepath.IsAbs(target) {
		return ""
	}
	entry, found := s.lookupSession(key)
	if !found || (entry.scope != roleLead && entry.scope != roleDelegate) || !pathsEqual(entry.root, bindingRoot) {
		return ""
	}

	// The binding is trusted. Candidate metadata below is not: no-spawn Git
	// discovery uses unrestricted reads, unsuitable for an outside write target.
	common := wsgit.WorktreeCommonDirNoSpawn(bindingRoot)
	if common == "" {
		return ""
	}
	common, err := wsstate.EvalSymlinks(common)
	if err != nil || !filepath.IsAbs(common) || !pathsEqual(filepath.Base(common), ".git") {
		return ""
	}
	mainRoot := filepath.Dir(common)
	adminBase := filepath.Join(common, "worktrees")
	realAdminBase, err := wsstate.EvalSymlinks(adminBase)
	if err != nil || !pathsEqual(realAdminBase, adminBase) {
		return ""
	}

	resolver := s.sessionResolver(key, builtinConfigDefaults())
	pool, err := resolver.Get(key, wsconfig.ItemWorktreePool)
	if err != nil {
		return ""
	}
	var candidate, lexicalCandidate string
	for _, configured := range ownedPoolRoots(pool.Value, mainRoot) {
		// Configured pool aliases may resolve to their real directory; individual
		// checkout aliases must never borrow the destination checkout's lease.
		if pathUnder(filepath.Join(configured, ".trash"), lexical) {
			return ""
		}
		root, err := wsstate.EvalSymlinks(configured)
		if err != nil {
			continue
		}
		if pathUnder(filepath.Join(root, ".trash"), target) || pathUnder(filepath.Join(root, ".trash"), lexical) {
			return ""
		}
		if candidate == "" {
			candidate = leasedWriteCandidate(root, target)
		}
		if lexicalCandidate == "" {
			lexicalCandidate = leasedWriteCandidate(root, lexical)
			if lexicalCandidate == "" {
				if written := leasedWriteCandidate(configured, lexical); written != "" {
					lexicalCandidate = filepath.Join(root, filepath.Base(written))
				}
			}
		}
	}
	if lexicalCandidate != "" && !pathUnder(lexicalCandidate, target) {
		// Verify only this checkout, even if the link lands in another leased
		// checkout. Returning it allows the caller to deny the escape unprompted.
		candidate = lexicalCandidate
	}
	if candidate == "" {
		return ""
	}
	realCandidate, err := wsstate.EvalSymlinks(candidate)
	if err != nil || !pathsEqual(realCandidate, candidate) {
		return ""
	}

	wsstate.CountFileIO("open")
	checkout, err := openStudioImageRoot(candidate)
	if err != nil {
		return ""
	}
	defer checkout.Close()
	gitfile, ok := leasedWriteRead(checkout, ".git", false)
	if !ok {
		return ""
	}
	pointer, ok := strings.CutPrefix(strings.TrimSpace(string(gitfile)), "gitdir:")
	if !ok {
		return ""
	}
	admin := leasedWritePointer(candidate, []byte(pointer))
	if admin == "" || !pathsEqual(filepath.Dir(admin), adminBase) {
		return ""
	}
	realAdmin, err := wsstate.EvalSymlinks(admin)
	if err != nil || !pathsEqual(realAdmin, admin) {
		return ""
	}

	wsstate.CountFileIO("open")
	metadata, err := openStudioImageRoot(common)
	if err != nil {
		return ""
	}
	defer metadata.Close()
	adminRel := filepath.Join("worktrees", filepath.Base(admin))
	backlink, ok := leasedWriteRead(metadata, filepath.Join(adminRel, "gitdir"), false)
	if !ok || !pathsEqual(leasedWritePointer(admin, backlink), filepath.Join(candidate, ".git")) {
		return ""
	}
	commondir, ok := leasedWriteRead(metadata, filepath.Join(adminRel, "commondir"), false)
	if !ok || !pathsEqual(leasedWritePointer(admin, commondir), common) {
		return ""
	}
	data, ok := leasedWriteRead(metadata, filepath.Join(adminRel, worktreeLeaseFileName), true)
	if !ok {
		return ""
	}
	var lease worktreeLease
	if json.Unmarshal(data, &lease) != nil || lease.SchemaVersion != worktreeLeaseSchemaVersion ||
		strings.TrimSpace(lease.WorkerKey) == "" || lease.ParentKey != key {
		return ""
	}
	return candidate
}

// leasedWriteCandidate derives only the immediate checkout, never enumerating
// the pool or accepting the pool itself or its removal staging directory.
func leasedWriteCandidate(pool, target string) string {
	if !pathUnder(pool, target) || pathsEqual(pool, target) {
		return ""
	}
	relative, err := filepath.Rel(pool, target)
	if err != nil {
		return ""
	}
	stem := strings.SplitN(relative, string(filepath.Separator), 2)[0]
	if !filepath.IsLocal(stem) || pathsEqual(stem, ".trash") || strings.ContainsAny(stem, ":\\") {
		return ""
	}
	return filepath.Join(pool, stem)
}

// leasedWritePointer matches Git's relative/absolute gitfile and admin-pointer
// resolution. Containment and canonical identity are checked by the caller.
func leasedWritePointer(base string, data []byte) string {
	value := filepath.FromSlash(strings.TrimSpace(string(data)))
	if value == "" {
		return ""
	}
	if !filepath.IsAbs(value) {
		value = filepath.Join(base, value)
	}
	return filepath.Clean(value)
}

// leasedWriteRead pins each component with a no-follow confined open. Unlike
// os.Open after Lstat, it cannot block if a regular file is swapped for a FIFO.
// Identity checks also reject replacement or mutation while reading.
func leasedWriteRead(root *os.File, relative string, lease bool) ([]byte, bool) {
	const maxBytes = 64 << 10
	path := filepath.Join(root.Name(), relative)
	before, err := wsstate.Lstat(path)
	if err != nil || !before.Mode().IsRegular() || before.Size() < 0 || before.Size() > maxBytes {
		return nil, false
	}
	if lease {
		// Separate site lets focused tests count lease opens independently.
		wsstate.CountFileIO("open")
	} else {
		wsstate.CountFileIO("open")
	}
	file, err := openConfinedStudioFile(root, relative)
	if err != nil {
		return nil, false
	}
	defer file.Close()
	opened, err := file.Stat()
	if err != nil || !opened.Mode().IsRegular() || !os.SameFile(before, opened) ||
		opened.Size() != before.Size() || !opened.ModTime().Equal(before.ModTime()) {
		return nil, false
	}
	data, err := io.ReadAll(io.LimitReader(file, maxBytes+1))
	if err != nil || len(data) > maxBytes || int64(len(data)) != opened.Size() {
		return nil, false
	}
	after, err := file.Stat()
	if err != nil || !os.SameFile(opened, after) || after.Size() != opened.Size() ||
		!after.ModTime().Equal(opened.ModTime()) {
		return nil, false
	}
	current, err := wsstate.Lstat(path)
	if err != nil || !current.Mode().IsRegular() || !os.SameFile(after, current) ||
		current.Size() != after.Size() || !current.ModTime().Equal(after.ModTime()) {
		return nil, false
	}
	return data, true
}
