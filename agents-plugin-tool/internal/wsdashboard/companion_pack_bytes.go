package wsdashboard

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"net/http"
	"strings"
)

type companionFileMetadata struct {
	bytes        int
	digest       [sha256.Size]byte
	rasterError  string
	stickerValid bool
}

type companionPackLocation struct {
	store *CompanionPackStore
	root  string
}

var errCompanionByteDrift = errors.New("companion pack bytes changed or cannot be read; use explicit TrustedWrite POST /api/companion/packs/reload and retry")

type companionPackResource struct {
	name string
	data []byte
	size int
}

func companionEmbeddedResource(data []byte) companionPackResource {
	return companionPackResource{data: data, size: len(data)}
}

func (p *companionPack) resource(name string) (companionPackResource, bool) {
	if p.fileMeta != nil {
		m, ok := p.fileMeta[name]
		return companionPackResource{name: name, size: m.bytes}, ok
	}
	if name == companionManifestName {
		return companionEmbeddedResource(p.manifest), true
	}
	data, ok := p.assets[name]
	if !ok {
		data, ok = p.clips[name]
	}
	return companionEmbeddedResource(data), ok
}

func companionEffectiveClipResource(p *companionPack, key string) (companionPackResource, bool) {
	if p == nil {
		return companionPackResource{}, false
	}
	if p.hasClip(companionClipV2File(key)) {
		return p.resource(companionClipV2File(key))
	}
	data, ok := resolveEffectiveClipV2(p, key)
	return companionEmbeddedResource(data), ok
}

func companionScriptResource(p *companionPack) (companionPackResource, bool) {
	if p == nil || p.info.StateMachine == nil {
		return companionPackResource{}, false
	}
	if p.info.StateMachine.Inherited && companionInheritsBase(p) {
		return companionEmbeddedResource(companionBase().script), true
	}
	return p.resource(p.info.StateMachine.Path)
}

// freeze copies the eager model's indexes without retaining any payload alias.
// Manifest JSON and derived catalog fields are small validated metadata.
func (p *companionPack) freeze(location companionPackLocation) *companionPack {
	if p.fileMeta != nil {
		return p
	}
	next := *p
	next.location = location
	next.fileMeta = make(map[string]companionFileMetadata, len(p.assets)+len(p.clips)+1)
	next.assets = make(map[string][]byte, len(p.assets))
	next.clips = make(map[string][]byte, len(p.clips))
	add := func(name string, data []byte) {
		m := companionFileMetadata{bytes: len(data), digest: sha256.Sum256(data)}
		if validCompanionRaster(name) {
			if err := companionCheckRaster(name, data); err != nil {
				m.rasterError = err.Error()
			}
			m.stickerValid = checkCompanionStickerRaster(name, data) == nil
		}
		next.fileMeta[name] = m
	}
	add(companionManifestName, p.manifest)
	for name, data := range p.assets {
		add(name, data)
		next.assets[name] = nil
	}
	for name, data := range p.clips {
		add(name, data)
		next.clips[name] = nil
	}
	next.directorClips = map[string]companionDirectorClip{}
	if p.catalog != nil {
		for _, e := range p.catalog.v2.actions {
			if e.loaded {
				next.directorClips[e.Key] = companionDirectorClipFromEntry(e, p.clips[companionClipV2File(e.Key)])
			}
		}
	}
	return &next
}

func (p *companionPack) fileSize(name string) int {
	if p.fileMeta != nil {
		return p.fileMeta[name].bytes
	}
	if name == companionManifestName {
		return len(p.manifest)
	}
	if data, ok := p.assets[name]; ok {
		return len(data)
	}
	return len(p.clips[name])
}

func (p *companionPack) hasClip(name string) bool {
	_, ok := p.clips[name]
	return ok
}

func (p *companionPack) fileEquals(name string, data []byte) bool {
	if p.fileMeta != nil {
		m, ok := p.fileMeta[name]
		return ok && len(data) == m.bytes && sha256.Sum256(data) == m.digest
	}
	if old, ok := p.assets[name]; ok {
		return bytes.Equal(old, data)
	}
	old, ok := p.clips[name]
	return ok && bytes.Equal(old, data)
}

// Carry unchanged hot files across a write without retaining duplicate backing
// arrays under both revisions. New authored payloads enter the same bounded LRU.
func (p *companionPack) publishReplacement(eager *companionPack) *companionPack {
	next := eager.freeze(p.location)
	c := &p.location.store.resident
	for name, m := range next.fileMeta {
		if old, ok := p.fileMeta[name]; ok && old.digest == m.digest {
			c.mu.Lock()
			if e := c.files[p.byteKey(name)]; e != nil {
				if destination := c.files[next.byteKey(name)]; destination != nil && destination != e {
					c.remove(destination)
				}
				delete(c.files, p.byteKey(name))
				f := e.Value.(*companionResidentFile)
				f.key = next.byteKey(name)
				c.files[f.key] = e
			}
			c.mu.Unlock()
		} else if name != companionManifestName {
			data, err := eager.fileBytes(name, false)
			if err == nil {
				c.put(next.byteKey(name), data)
			}
		}
	}
	return next
}

func (p *companionPack) byteKey(name string) companionByteKey {
	return companionByteKey{id: p.info.ID, rev: p.info.Rev, name: name, digest: p.fileMeta[name].digest}
}

// fileBytes reads only a validated, revision-covered filename. The existing
// open implementation pins every directory and refuses symlinks/reparse points.
// force bypasses residency for exports, which must verify every included file.
func (p *companionPack) fileBytes(name string, force bool) ([]byte, error) {
	if p.fileMeta == nil {
		if name == companionManifestName {
			return p.manifest, nil
		}
		if data, ok := p.assets[name]; ok {
			return data, nil
		}
		if data, ok := p.clips[name]; ok {
			return data, nil
		}
		return nil, errCompanionByteDrift
	}
	m, ok := p.fileMeta[name]
	if !ok {
		return nil, errCompanionByteDrift
	}
	s := p.location.store
	key := p.byteKey(name)
	if !force {
		if data, ok := s.resident.get(key); ok {
			return data, nil
		}
	}
	open := s.open
	if open == nil {
		open = openCompanionPackEntry
	}
	openDir := func(parent companionPackFile, name string) (companionPackFile, error) {
		s.fsop("open")
		f, err := open(parent, name, true)
		if err == nil && !companionDirectory(f) {
			f.Close()
			return nil, errCompanionByteDrift
		}
		return f, err
	}
	root, err := openDir(nil, p.location.root)
	if err != nil {
		return nil, errCompanionByteDrift
	}
	defer root.Close()
	dir, err := openDir(root, p.info.ID)
	if err != nil {
		return nil, errCompanionByteDrift
	}
	defer dir.Close()
	parent, base := dir, name
	if space, tail, nested := strings.Cut(name, "/"); nested {
		parent, err = openDir(dir, space)
		if err != nil {
			return nil, errCompanionByteDrift
		}
		defer parent.Close()
		base = tail
	}
	s.fsop("open")
	s.fsop("read")
	data, err := readCompanionLocalFile(open, parent, base, m.bytes)
	if err != nil || len(data) != m.bytes || sha256.Sum256(data) != m.digest {
		return nil, errCompanionByteDrift
	}
	if force {
		return data, nil
	}
	return s.resident.put(key, data), nil
}

// hydrate returns a private eager scratch model. skip permits Studio's explicit
// observations to replace changed targets without trusting their old disk bytes.
func (p *companionPack) hydrate(force bool, skip func(string) bool) (*companionPack, error) {
	if p.fileMeta == nil {
		return p, nil
	}
	next := *p
	next.fileMeta, next.directorClips = nil, nil
	next.assets, next.clips = map[string][]byte{}, map[string][]byte{}
	for _, pair := range []struct{ src, dst map[string][]byte }{{p.assets, next.assets}, {p.clips, next.clips}} {
		for _, name := range sortedCompanionKeys(pair.src) {
			if skip != nil && skip(name) {
				continue
			}
			data, err := p.fileBytes(name, force)
			if err != nil {
				return nil, err
			}
			pair.dst[name] = data
		}
	}
	if force {
		if _, err := p.fileBytes(companionManifestName, true); err != nil {
			return nil, err
		}
	}
	return &next, nil
}

func companionByteFailure(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set("Cache-Control", "private, no-store")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Del("ETag")
	h.Del("X-Companion-Current-Rev")
	h.Del("Content-Length")
	h.Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(http.StatusConflict)
	if r.Method != http.MethodHead {
		_, _ = fmt.Fprintln(w, errCompanionByteDrift)
	}
}
