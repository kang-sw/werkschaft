package wsdashboard

import (
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
)

// registerDirForOwner bypasses only git-ignore for verified owners. The
// restricted registerDir entry point retains its existing narrower contract.
// Outside mounts must be explicitly absolute directories: neither a relative
// escape nor an in-root symlink can select the outside policy.
func (g *webRegistry) registerDirForOwner(root, p string, owner bool, registration ...webRegistrationContext) (*webEntry, string, error) {
	refuse := &webRefusal{"a web card opens a file or folder under the session root, or an outside folder for the local owner"}
	if !validEntrySyntax(root) || !validEntrySyntax(p) {
		return nil, "", refuse
	}
	if owner {
		p = homePath(p)
	}
	root = filepath.Clean(root)
	rel, inRoot := relativeInside(root, p)
	full := filepath.Join(root, rel)
	if !inRoot {
		var ok bool
		if !owner {
			return nil, "", refuse
		}
		if full, ok = outsidePath(p); !ok || sameLocalSpelling(full, root) {
			return nil, "", refuse
		}
	}
	deny := newDenySet()
	full, real, ok := deny.localPath(root, full)
	if !ok {
		return nil, "", refuse
	}
	info, err := os.Stat(real)
	if err != nil || (!info.IsDir() && !info.Mode().IsRegular()) || (!inRoot && !info.IsDir()) {
		return nil, "", refuse
	}
	realRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return nil, "", refuse
	}
	// Classify by both spellings. An in-root path resolving outside is
	// refused, never upgraded into an owner outside-directory mount.
	if inRoot {
		resolvedRel, err := filepath.Rel(realRoot, real)
		if err != nil || !insideRel(resolvedRel) {
			return nil, "", refuse
		}
	} else if sameLocalSpelling(real, realRoot) {
		return nil, "", refuse
	}
	dir, inner := full, "/"
	if !info.IsDir() {
		dir, inner = filepath.Dir(full), "/"+url.PathEscape(filepath.Base(full))
	}
	realDir, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return nil, "", refuse
	}
	base, file, policyRoot := realDir, "", root
	key := "outside:" + realDir
	if inRoot {
		base, err = filepath.Rel(realRoot, realDir)
		if err != nil || (base != "." && !insideRel(base)) {
			return nil, "", refuse
		}
		// Nested session roots retain distinct bases and registrations.
		key = "dir:" + realRoot + "\x00" + realDir
		if base == "." {
			if info.IsDir() {
				return nil, "", refuse
			}
			base, file = "", filepath.Base(full)
			key = "file:" + realRoot + "\x00" + filepath.Join(realDir, file)
		}
	} else {
		// Check every lexical/resolved segment outside the session. A hidden
		// session ancestor does not affect an in-root mount's dot policy.
		policyRoot = filepath.VolumeName(full) + string(filepath.Separator)
		if webStaticMountDenied(deny, dir, realDir) {
			return nil, "", refuse
		}
	}
	if owner {
		// A restricted caller must never reuse an entry with wider per-file
		// permissions, even when the initial file is not itself ignored.
		key = "owner:" + key
	}
	candidate := webEntry{dir: realDir, file: file, base: filepath.ToSlash(base), root: policyRoot, mount: dir, ownerOnly: owner, outside: !inRoot}
	checkRel, err := filepath.Rel(policyRoot, full)
	if err != nil || dotDenied(policyRoot, checkRel) || (!owner && webCardDenied(root, rel)) {
		return nil, "", &webRefusal{"a web card does not open a dot-named or restricted git-ignored path"}
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.closed {
		return nil, "", errWebClosed
	}
	if g.byKey[key] == nil && len(g.byID) >= webRegistryCap {
		return nil, "", errWebRegistryCap
	}
	e, created := g.entry(key, func(e *webEntry) {
		e.dir, e.file, e.base = candidate.dir, candidate.file, candidate.base
		e.root, e.mount = candidate.root, candidate.mount
		e.ownerOnly, e.outside = candidate.ownerOnly, candidate.outside
	})
	if err := g.finishRegistration(e, created, registration); err != nil {
		return nil, "", err
	}
	return e, inner, nil
}

// webStaticMountDenied also refuses ancestors of credentials, including
// missing credential tails and filesystem aliases. Reuse the full request's
// deny set; the owner file viewer's empty set is never appropriate here.
func webStaticMountDenied(deny *denySet, full, real string) bool {
	if _, ok := outsidePath(full); !ok {
		return true
	}
	if _, ok := outsidePath(real); !ok || deny.denied(full) || deny.denied(real) {
		return true
	}
	info, err := os.Stat(real)
	if err != nil || !info.IsDir() || filepath.Dir(full) == full || filepath.Dir(real) == real {
		return true
	}
	for _, home := range deny.homeDirs() {
		if sameLocalSpelling(full, home) || sameLocalSpelling(real, home) {
			return true
		}
		if homeInfo, err := os.Stat(home); err == nil && os.SameFile(info, homeInfo) {
			return true
		}
	}
	// Protect both string spellings even when a sensitive subtree does not
	// exist. Identity checks cover APFS firmlinks and drive aliases as well.
	mounts := credentialPathMatches{newDeniedPathMatch(full), newDeniedPathMatch(real)}
	seen := map[string]bool{}
	for _, base := range deny.bases {
		if mounts.contains(credentialComparisonPath(base)) {
			return true
		}
		if networkPath(base) || deviceElement(base) {
			continue
		}
		for prefix := base; ; prefix = filepath.Dir(prefix) {
			resolved, err := filepath.EvalSymlinks(prefix)
			if err == nil {
				if networkPath(resolved) || deviceElement(resolved) {
					break
				}
				if mounts.contains(credentialComparisonPath(resolved)) {
					return true
				}
				for dir := resolved; !seen[dir]; dir = filepath.Dir(dir) {
					seen[dir] = true
					if ancestor, err := os.Stat(dir); err == nil && os.SameFile(info, ancestor) {
						return true
					}
					if filepath.Dir(dir) == dir {
						break
					}
				}
				break
			}
			if filepath.Dir(prefix) == prefix {
				break
			}
		}
	}
	return false
}

// staticMountAllowed rechecks the lexical scope and dynamic credential roots
// per request. Replacing the registered scope with a symlink cannot redirect
// the listener, even when its replacement would otherwise be readable.
func (e *webEntry) staticMountAllowed(deny *denySet) bool {
	_, real, ok := deny.localPath(e.root, e.mount)
	return ok && real == e.dir && (!e.outside || !webStaticMountDenied(deny, e.mount, real))
}

func (e *webEntry) staticPathDenied(rel string) bool {
	full := filepath.Join(e.mount, rel)
	rootRel, err := filepath.Rel(e.root, full)
	return err != nil || dotDenied(e.root, rootRel) || (!e.ownerOnly && webCardDenied(e.dir, rel))
}

// originHost is immutable entry policy, never a raw request hostname. An
// empty viewerHost selects just the isolated hostname, if any.
func (e *webEntry) originHost(viewerHost string) string {
	if e.outside {
		return e.id + ".localhost"
	}
	return viewerHost
}

func (l *webListener) allowedHost(host string) bool {
	if l.e.outside {
		return host == net.JoinHostPort(l.e.originHost(""), strconv.Itoa(l.port))
	}
	return loopbackHost(host)
}

// registrationOrigin snapshots the mutable port under the registry lock.
func (g *webRegistry) registrationOrigin(e *webEntry, viewerHost string) (string, string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	host := e.originHost(viewerHost)
	return host, "http://" + net.JoinHostPort(host, strconv.Itoa(e.port))
}

func (g *webRegistry) ownerOnlyTarget(id string) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	e := g.byID[id]
	return e != nil && e.ownerOnly
}
