package wsdashboard

import (
	"bytes"
	"crypto/sha256"
	"embed"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"path"
	"strings"
	"sync"
	"time"
)

//go:embed assets/companion/clip-std
var companionClipV2StdAssets embed.FS

var companionClipV2Std = sync.OnceValue(func() map[string][]byte {
	const root = "assets/companion/clip-std"
	std := map[string][]byte{}
	err := fs.WalkDir(companionClipV2StdAssets, root, func(name string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		ref := "std:" + strings.TrimSuffix(strings.TrimPrefix(name, root+"/"), companionClipV2Ext)
		if !strings.HasSuffix(name, companionClipV2Ext) || !clipV2StdRef.MatchString(ref) {
			return fmt.Errorf("unexpected bundled clip %s", name)
		}
		data, err := companionClipV2StdAssets.ReadFile(name)
		if err == nil {
			std[ref] = data
		}
		return err
	})
	if err != nil {
		panic(err) // the build owns this embedded tree
	}
	return std
})

const companionClipV2StdRoute = "/api/companion/clips-v2/std/{group}/{name}"

func serveCompanionClipV2Std(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "private, no-cache")
	if !companionReadMethod(w, r) {
		return
	}
	name, ok := strings.CutSuffix(r.PathValue("name"), companionClipV2Ext)
	ref := "std:" + r.PathValue("group") + "/" + name
	if !ok || !clipV2StdRef.MatchString(ref) {
		http.NotFound(w, r)
		return
	}
	data, ok := companionClipV2Std()[ref]
	if !ok {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
	http.ServeContent(w, r, path.Base(r.URL.Path), time.Time{}, bytes.NewReader(data))
}

const (
	clipV2MaxBlendDepth     = 4
	clipV2MaxBlendInstances = 32
)

type companionClipV2Source struct {
	refs     []string
	warnings []string
	file     string // empty for embedded assets
	data     []byte
}

// Walk every instance, even when the referenced file was already read. The
// depth and instance limits bound evaluation work, not just unique files.
func walkCompanionClipV2(root string, resolve func(string) (companionClipV2Source, error)) (map[string]companionClipV2Source, error) {
	resolved := map[string]companionClipV2Source{}
	active := map[string]bool{}
	instances := 0
	var walk func(string, int) error
	walk = func(ref string, depth int) error {
		switch {
		case active[ref]:
			return fmt.Errorf("blend cycle at %s", ref)
		case depth > clipV2MaxBlendDepth:
			return fmt.Errorf("blend depth exceeds %d at %s", clipV2MaxBlendDepth, ref)
		}
		if depth > 0 {
			instances++
			if instances > clipV2MaxBlendInstances {
				return fmt.Errorf("blend closure exceeds %d expanded instances", clipV2MaxBlendInstances)
			}
		}
		source, ok := resolved[ref]
		if !ok {
			var err error
			source, err = resolve(ref)
			if err != nil {
				return fmt.Errorf("%s: %w", ref, err)
			}
			resolved[ref] = source
		}
		active[ref] = true
		for _, child := range source.refs {
			if err := walk(child, depth+1); err != nil {
				return err
			}
		}
		delete(active, ref)
		return nil
	}
	if err := walk(root, 0); err != nil {
		return nil, err
	}
	return resolved, nil
}

func resolveCompanionClipV2(ref string, v2 func(string) bool, std map[string][]byte, read func(string) ([]byte, error)) (companionClipV2Source, error) {
	var source companionClipV2Source
	var err error
	var checked companionClipV2Validation
	switch {
	case strings.HasPrefix(ref, "std:"):
		data, ok := std[ref]
		if !ok {
			return source, errors.New("unknown std clip")
		}
		source.data = data
		checked, err = validateCompanionClipV2(data, "")
	case !validCompanionClipKey(ref):
		return source, errors.New("invalid local clip key")
	case v2(ref):
		source.file = companionClipV2File(ref)
		source.data, err = read(source.file)
		if err == nil {
			checked, err = validateCompanionClipV2(source.data, ref)
		}
	default:
		source.file = companionClipFile(ref, companionClipKindClip)
		source.data, err = read(source.file)
		if err == nil {
			_, err = validateCompanionClip(source.data, ref)
		}
	}
	source.refs, source.warnings = checked.Refs, checked.Warnings
	return source, err
}

func attachCompanionV2Clips(pack *companionPack, budget int, std map[string][]byte, read func(string, int) ([]byte, error)) map[string]error {
	cat := &pack.catalog.v2
	warn := companionClipWarnings{list: pack.info.ClipWarnings}
	cat.deps = map[string][]string{}
	if cat.digests == nil {
		cat.digests = map[string][sha256.Size]byte{}
	}
	budget = min(budget, companionVrmPackCap)
	failed := map[string]error{}

	load := func(entry *companionClipEntry) {
		pending := 0
		sources, err := walkCompanionClipV2(entry.Key, func(ref string) (companionClipV2Source, error) {
			return resolveCompanionPackClipV2(pack, ref, std, func(file string) ([]byte, error) {
				if data, ok := pack.clips[file]; ok {
					return data, nil
				}
				limit := min(companionClipFileCap, budget-pack.size-pending)
				if limit <= 0 {
					return nil, errCompanionFileLimit
				}
				data, err := read(file, limit)
				if err == nil {
					pending += len(data)
					if strings.HasPrefix(file, companionClipsV2DirName+"/") {
						cat.digests[file] = sha256.Sum256(data)
					}
				}
				return data, err
			})
		})
		if err != nil {
			failed[entry.File] = err
			warn.add("%s: %s; clip disabled", entry.File, err)
			return
		}
		if pack.clips == nil {
			pack.clips = map[string][]byte{}
		}
		files := map[string][]byte{}
		for _, ref := range sortedCompanionKeys(sources) {
			source := sources[ref]
			for _, warning := range source.warnings {
				name := source.file
				if name == "" {
					name = ref
				}
				warn.add("%s: %s", name, warning)
			}
			if source.file != "" {
				files[source.file] = source.data
				pack.clips[source.file] = source.data
			}
		}
		pack.size += pending
		cat.deps[entry.File] = sortedCompanionKeys(files)
		entry.loaded = true
		entry.clipLoop = companionClipV2Loop(pack.clips[entry.File])
	}
	for _, key := range companionSentinelKeys {
		if entry, ok := cat.sentinels[key]; ok {
			load(&entry)
			cat.sentinels[key] = entry
		}
	}
	for i := range cat.actions {
		load(&cat.actions[i])
	}
	for _, entry := range pack.catalog.entries() {
		if cat.owns(entry.Key) {
			warn.add("%s: legacy clip key %s is shadowed by clips-v2", entry.File, entry.Key)
		}
	}
	pack.info.ClipWarnings = warn.list
	// Include rejected-file digests (including Studio-observed drafts) so a repair
	// requires a revision that covered the exact rejected bytes.
	revisionFiles := pack.clips
	rejected := map[string][]byte{}
	for file, digest := range cat.digests {
		if pack.clips[file] == nil {
			rejected[file+".rejected-sha256"] = digest[:]
		}
	}
	if len(rejected) > 0 {
		for name, data := range pack.clips {
			rejected[name] = data
		}
		revisionFiles = rejected
	}
	pack.info.Rev = companionPackRevision(pack.manifest, pack.files, pack.assets, revisionFiles)
	prepareCompanionEffective(pack)
	return failed
}

// Scan the v2 directory once per load. Only catalog roots and their reachable
// dependencies are opened, while any .clip2.json file counts as authored.
func loadCompanionLocalV2Clips(open companionPackOpen, dir companionPackFile, pack *companionPack, budget int) {
	v2Dir, v2Err := open(dir, companionClipsV2DirName, true)
	if v2Err == nil {
		defer v2Dir.Close()
		if !companionDirectory(v2Dir) {
			v2Err = errors.New("clips-v2 must be a plain directory")
		}
	}
	cat := &pack.catalog.v2
	if v2Err == nil {
		entries, err := v2Dir.ReadDir(-1)
		if err != nil {
			warn := companionClipWarnings{list: pack.info.ClipWarnings}
			warn.add("clips-v2 directory could not be listed")
			pack.info.ClipWarnings = warn.list
		}
		cat.files = map[string]bool{}
		for _, entry := range entries {
			if !entry.IsDir() && strings.HasSuffix(entry.Name(), companionClipV2Ext) {
				cat.files[entry.Name()] = true
			}
		}
	}
	if len(cat.declared) == 0 && len(cat.files) == 0 {
		return
	}
	var v1Dir companionPackFile
	defer func() {
		if v1Dir != nil {
			_ = v1Dir.Close()
		}
	}()
	openV1 := sync.OnceValues(func() (companionPackFile, error) {
		f, err := open(dir, companionClipsDirName, true)
		if err == nil && !companionDirectory(f) {
			_ = f.Close()
			return nil, errors.New("clips must be a plain directory")
		}
		v1Dir = f
		return f, err
	})
	attachCompanionV2Clips(pack, budget, companionClipV2Std(), func(file string, limit int) ([]byte, error) {
		space, base, _ := strings.Cut(file, "/")
		if space == companionClipsV2DirName {
			if v2Err != nil {
				return nil, errors.New("clips-v2 directory is missing or not a plain directory")
			}
			return readCompanionLocalFile(open, v2Dir, base, limit)
		}
		dir, err := openV1()
		if err != nil {
			return nil, fmt.Errorf("clips directory is missing or not a plain directory: %w", err)
		}
		return readCompanionLocalFile(open, dir, base, limit)
	})
}

func (s *CompanionPackStore) diskHasCompanionV2Clips(target string) (bool, error) {
	s.fsop("open")
	pack, err := openCompanionDirAt(nil, target)
	if err != nil {
		return false, err
	}
	defer pack.Close()
	dir, err := s.openNamedClipsDir(pack, companionClipsV2DirName, false)
	if err != nil || dir == nil {
		return false, err
	}
	defer dir.Close()
	for {
		s.fsop("readdir")
		entries, err := dir.ReadDir(64)
		for _, entry := range entries {
			if !entry.IsDir() && strings.HasSuffix(entry.Name(), companionClipV2Ext) {
				return true, nil
			}
		}
		if errors.Is(err, io.EOF) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
	}
}
