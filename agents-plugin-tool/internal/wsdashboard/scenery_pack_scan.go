package wsdashboard

import (
	"errors"
	"io"
	"io/fs"
	"path"
	"path/filepath"
	"sort"

	"github.com/kang-sw/devenv/internal/wsconfig"
)

// Packs are Type 5 author-owned blobs. Only first use and explicit reload
// scan Installed; Official is loaded from the embedded memory filesystem once.
func (s *SceneryPackStore) scanOfficial() []sceneryPackResult {
	official := s.officialFS
	if official == nil {
		official, _ = fs.Sub(sceneryOfficialFS, "assets/scenery-packs/official")
	}
	entries, err := fs.ReadDir(official, ".")
	if err != nil {
		return []sceneryPackResult{sceneryResult("official", "", "", "", "io", "cannot list official shader packs")}
	}
	var results []sceneryPackResult
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		id := entry.Name()
		names, err := fs.ReadDir(official, id)
		if err != nil {
			results = append(results, sceneryResult("official", "", id, "", "io", "cannot list shader pack files"))
			continue
		}
		results = append(results, sceneryReadFiles(names, "official", "", "", func(name string, limit int) ([]byte, error) {
			file, err := official.Open(path.Join(id, name))
			if err != nil {
				return nil, err
			}
			defer file.Close()
			return io.ReadAll(io.LimitReader(file, int64(limit)+1))
		}))
	}
	return results
}

func (s *SceneryPackStore) scanInstalled(opts wsconfig.Options) []sceneryPackResult {
	configPath, err := wsconfig.GlobalPath(opts)
	if err != nil {
		return []sceneryPackResult{sceneryResult("installed", "", "", "", "io", "cannot resolve the shader pack directory")}
	}
	open := s.countedOpen()
	root, err := open(nil, filepath.Join(filepath.Dir(configPath), "scenery-packs"), true)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return []sceneryPackResult{sceneryResult("installed", "", "", "", "io", "cannot open the shader pack directory")}
	}
	defer root.Close()
	if !companionDirectory(root) {
		return []sceneryPackResult{sceneryResult("installed", "", "", "", "irregular", "shader pack directory must be a plain directory")}
	}
	entries, err := root.ReadDir(-1)
	if err != nil {
		return []sceneryPackResult{sceneryResult("installed", "", "", "", "io", "cannot list the shader pack directory")}
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
	var results []sceneryPackResult
	visited := 0
	for _, entry := range entries {
		id := entry.Name()
		if code := sceneryEntryCode(entry, true); code != "" {
			results = append(results, sceneryResult("installed", "", id, "", code, "shader packs must be plain directories"))
			continue
		}
		if !entry.IsDir() {
			continue
		}
		visited++
		if visited > sceneryPackMaxInstalled {
			results = append(results, sceneryResult("installed", "", id, "", "pack_count", "installed shader pack limit exceeded"))
			continue
		}
		if !sceneryPackIDPattern.MatchString(id) || sceneryOneOf(id, "auto", "off", "default") {
			results = append(results, sceneryResult("installed", "", id, "", "id", "invalid shader pack directory id"))
			continue
		}
		results = append(results, sceneryLoadDirectory(open, root, id, "installed", "", id))
	}
	return results
}

func (s *SceneryPackStore) scanDev(folder string) sceneryPackResult {
	if !filepath.IsAbs(folder) || filepath.Clean(folder) != folder {
		return sceneryResult("dev", folder, "", "", "io", "shader pack folder must be an absolute normalized path")
	}
	observed := map[string]companionStudioFile{}
	open := s.countedOpen()
	result := sceneryLoadDirectory(func(parent companionPackFile, name string, directory bool) (companionPackFile, error) {
		file, err := open(parent, name, directory)
		if err != nil || directory {
			return file, err
		}
		return &sceneryObservedFile{companionPackFile: file, name: name, observed: observed, now: s.nowDev}, nil
	}, nil, folder, "dev", folder, "")
	result.observed = observed
	return result
}

func sceneryLoadDirectory(open companionPackOpen, parent companionPackFile, name, layer, folder, id string) sceneryPackResult {
	dir, err := open(parent, name, true)
	if err != nil {
		return sceneryResult(layer, folder, id, "", "io", "cannot open shader pack folder")
	}
	defer dir.Close()
	if !companionDirectory(dir) {
		return sceneryResult(layer, folder, id, "", "irregular", "shader pack folder must be a plain directory")
	}
	entries, err := dir.ReadDir(sceneryPackMaxFiles + 1)
	if err != nil && !errors.Is(err, io.EOF) {
		return sceneryResult(layer, folder, id, "", "io", "cannot list shader pack files")
	}
	return sceneryReadFiles(entries, layer, folder, id, func(name string, limit int) ([]byte, error) {
		return readCompanionLocalFile(open, dir, name, limit)
	})
}

// sceneryReadFiles bounds allocation before invoking the shared schema
// validator, which remains the authority for manifest and pack semantics.
func sceneryReadFiles(entries []fs.DirEntry, layer, folder, id string, read func(string, int) ([]byte, error)) sceneryPackResult {
	fail := func(file, code, message string) sceneryPackResult {
		return sceneryResult(layer, folder, id, file, code, message)
	}
	if len(entries) > sceneryPackMaxFiles {
		return fail("", "file_count", "shader pack contains more than 64 files")
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
	var files []sceneryPackFile
	used := 0
	for _, entry := range entries {
		name := entry.Name()
		if !sceneryFilePattern.MatchString(name) || len(name) > sceneryPackMaxFileName {
			return fail(name, "file_name", "invalid flat shader pack file name")
		}
		if code := sceneryEntryCode(entry, false); code != "" {
			return fail(name, code, "shader pack files must be plain files")
		}
		limit := sceneryFileByteCap(name)
		if limit == 0 {
			return fail(name, "file_type", "unsupported shader pack file type")
		}
		remaining := sceneryPackSizeCap - used
		data, err := read(name, min(limit, remaining))
		if errors.Is(err, errCompanionFileLimit) || len(data) > min(limit, remaining) {
			if remaining < limit {
				return fail(name, "pack_size", "shader pack exceeds 4 MiB")
			}
			return fail(name, "file_size", "shader pack file exceeds its byte cap")
		}
		if err != nil {
			return fail(name, "io", "cannot read shader pack file (only plain files are allowed)")
		}
		used += len(data)
		files = append(files, sceneryPackFile{Name: name, Size: int64(len(data)), Data: data})
	}
	return sceneryValidated(files, layer, folder, id)
}

func sceneryFileByteCap(name string) int {
	if name == sceneryPackManifestName {
		return sceneryPackManifestCap
	}
	switch path.Ext(name) {
	case ".glsl":
		return sceneryPackGlslCap
	case ".json":
		return sceneryPackJSONCap
	case ".png", ".webp":
		return sceneryPackImageCap
	}
	return 0
}

func sceneryEntryCode(entry fs.DirEntry, directory bool) string {
	mode := entry.Type()
	if mode&fs.ModeSymlink != 0 {
		return "symlink"
	}
	if mode&^(fs.ModeDir) != 0 || !directory && entry.IsDir() {
		return "irregular"
	}
	return ""
}

// This wrapper observes the actual open/stat/read/list/close calls made by
// the reused pinned-open helpers. Fd and Name still identify the pinned handle.
func (s *SceneryPackStore) countedOpen() companionPackOpen {
	open := s.open
	if open == nil {
		open = openCompanionPackEntry
	}
	return func(parent companionPackFile, name string, directory bool) (companionPackFile, error) {
		if s.trace != nil {
			s.trace("open")
		}
		file, err := open(parent, name, directory)
		if err != nil {
			return nil, err
		}
		return &sceneryCountedFile{companionPackFile: file, trace: s.trace}, nil
	}
}

type sceneryCountedFile struct {
	companionPackFile
	trace func(string)
}

func (f *sceneryCountedFile) count(op string) {
	if f.trace != nil {
		f.trace(op)
	}
}
func (f *sceneryCountedFile) Stat() (fs.FileInfo, error) {
	f.count("stat")
	return f.companionPackFile.Stat()
}
func (f *sceneryCountedFile) Read(data []byte) (int, error) {
	f.count("read")
	return f.companionPackFile.Read(data)
}
func (f *sceneryCountedFile) ReadDir(n int) ([]fs.DirEntry, error) {
	f.count("readdir")
	return f.companionPackFile.ReadDir(n)
}
func (f *sceneryCountedFile) Close() error { f.count("close"); return f.companionPackFile.Close() }
