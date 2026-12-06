package wsdashboard

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsstate"
)

const sceneryDevRegistryName = "scenery-packs-dev.json"
const sceneryDevMaxFolders = 8

type sceneryDevFolder struct {
	Path  string `json:"path"`
	ID    string `json:"id,omitempty"`
	Error string `json:"error,omitempty"`
}
type sceneryDevList struct {
	Folders []sceneryDevFolder `json:"folders"`
}

// Type 5: external config editors may read this file. Only explicit folder
// mutations replace it; polls and reloads never write recovery metadata.
type sceneryDevRegistry struct {
	path    string
	top     map[string]json.RawMessage
	folders []map[string]json.RawMessage
	err     error
}

func (s *SceneryPackStore) devFolders(opts wsconfig.Options, force bool) []string {
	if s.devSource != nil {
		return s.devSource()
	}
	config, err := wsconfig.GlobalPath(opts)
	if err != nil {
		s.devRegistry = &sceneryDevRegistry{err: errors.New("cannot resolve shader pack folder registry")}
		return nil
	}
	registryPath := filepath.Join(filepath.Dir(config), sceneryDevRegistryName)
	if force || s.devRegistry == nil || s.devRegistry.path != registryPath {
		s.devRegistry = s.readDevRegistry(registryPath)
	}
	if s.devRegistry.err != nil {
		return nil
	}
	folders := make([]string, 0, len(s.devRegistry.folders))
	for _, entry := range s.devRegistry.folders {
		var folder string
		_ = json.Unmarshal(entry["path"], &folder)
		folders = append(folders, folder)
	}
	return folders
}

func (s *SceneryPackStore) readDevRegistry(path string) *sceneryDevRegistry {
	reg := &sceneryDevRegistry{path: path, top: map[string]json.RawMessage{}}
	s.count("registry_read")
	raw, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return reg
	}
	if err != nil {
		reg.err = errors.New("cannot read shader pack folder registry")
		return reg
	}
	if json.Unmarshal(raw, &reg.top) != nil || reg.top == nil {
		reg.err = errors.New("invalid shader pack folder registry")
		return reg
	}
	var version int
	if json.Unmarshal(reg.top["schema_version"], &version) != nil || version < 1 {
		reg.err = errors.New("invalid shader pack folder registry schema")
		return reg
	}
	if version > 1 {
		reg.err = companionRefuse(http.StatusConflict, "shader pack folder registry uses a newer schema")
		return reg
	}
	if json.Unmarshal(reg.top["folders"], &reg.folders) != nil || len(reg.folders) > sceneryDevMaxFolders {
		reg.err = errors.New("invalid shader pack folder registry folders")
		return reg
	}
	seen := map[string]bool{}
	for _, entry := range reg.folders {
		var folder string
		if json.Unmarshal(entry["path"], &folder) != nil || !filepath.IsAbs(folder) || filepath.Clean(folder) != folder || seen[folder] {
			reg.err = errors.New("invalid shader pack folder registry path")
			return reg
		}
		seen[folder] = true
	}
	return reg
}

func (s *SceneryPackStore) count(op string) {
	if s.trace != nil {
		s.trace(op)
	}
}

func (s *SceneryPackStore) writeDevRegistry(reg *sceneryDevRegistry, folders []map[string]json.RawMessage) error {
	top := make(map[string]json.RawMessage, len(reg.top)+2)
	for key, value := range reg.top {
		top[key] = value
	}
	top["schema_version"] = json.RawMessage("1")
	if folders == nil {
		folders = []map[string]json.RawMessage{}
	}
	top["folders"], _ = json.Marshal(folders)
	raw, err := json.MarshalIndent(top, "", "  ")
	if err != nil {
		return err
	}
	s.count("registry_mkdir")
	if err = os.MkdirAll(filepath.Dir(reg.path), 0700); err != nil {
		return err
	}
	s.count("registry_create")
	file, err := os.CreateTemp(filepath.Dir(reg.path), ".scenery-packs-dev-*.tmp")
	if err != nil {
		return err
	}
	defer func() { s.count("registry_remove"); _ = os.Remove(file.Name()) }()
	s.count("registry_write")
	if _, err = file.Write(append(raw, '\n')); err != nil {
		_ = file.Close()
		return err
	}
	s.count("registry_close")
	if err = file.Close(); err != nil {
		return err
	}
	s.count("registry_replace")
	if err = wsstate.AtomicReplaceFile(file.Name(), reg.path); err != nil {
		return err
	}
	s.devRegistry = &sceneryDevRegistry{path: reg.path, top: top, folders: folders}
	return nil
}

func normalizeSceneryDevFolder(raw string, opts wsconfig.Options) (string, error) {
	paths, err := extensionPaths(opts)
	if err != nil {
		return "", errors.New("cannot resolve shader pack folder directories")
	}
	return normalizeLocalDataDir(raw, []string{paths.home, paths.extensions, paths.staging, filepath.Join(paths.home, "scenery-packs")}, "shader pack folder", "managed shader pack directories")
}

func (s *SceneryPackStore) changeDevFolder(opts wsconfig.Options, raw string, remove bool) (*scenerySnapshot, error) {
	s.snapshot(opts)
	s.scanMu.Lock()
	defer s.scanMu.Unlock()
	folders := s.devFolders(opts, false)
	reg := s.devRegistry
	if reg == nil {
		return nil, errors.New("shader pack folder registry is unavailable")
	}
	if reg.err != nil {
		return nil, reg.err
	}
	// A deleted source folder can still be unregistered by its stored path.
	folder := filepath.Clean(strings.Trim(raw, " "))
	var err error
	if !remove || !sceneryOneOf(folder, folders...) {
		folder, err = normalizeSceneryDevFolder(raw, opts)
		if err != nil {
			return nil, fmt.Errorf("shader pack folder: %w", err)
		}
	}
	index := -1
	for i, path := range folders {
		if path == folder {
			index = i
			break
		}
	}
	if remove && index < 0 {
		return nil, companionRefuse(404, "shader pack folder is not registered")
	}
	if !remove && index >= 0 {
		return s.active.Load(), nil
	}
	next := append([]map[string]json.RawMessage(nil), reg.folders...)
	if remove {
		next = append(next[:index], next[index+1:]...)
	} else {
		if len(folders) >= sceneryDevMaxFolders {
			return nil, companionRefuse(409, "shader pack folder limit is 8")
		}
		result := s.scanDev(folder)
		if result.pack == nil {
			message := "shader pack folder does not contain a valid pack"
			if len(result.errors) > 0 {
				message += ": " + result.errors[0].Message
			}
			return nil, companionRefuse(400, message)
		}
		for _, previous := range s.active.Load().dev {
			if previous.pack != nil && previous.pack.entry.ID == result.pack.entry.ID {
				return nil, companionRefuse(409, "an earlier shader pack folder serves this id")
			}
		}
		path, _ := json.Marshal(folder)
		next = append(next, map[string]json.RawMessage{"path": path})
	}
	if err = s.writeDevRegistry(reg, next); err != nil {
		return nil, fmt.Errorf("cannot write shader pack folder registry: %w", err)
	}
	return s.load(opts), nil
}

func (s *SceneryPackStore) devList(opts wsconfig.Options) (sceneryDevList, error) {
	s.snapshot(opts)
	s.scanMu.Lock()
	defer s.scanMu.Unlock()
	snapshot := s.active.Load()
	if s.devRegistry != nil && s.devRegistry.err != nil {
		return sceneryDevList{}, s.devRegistry.err
	}
	list := sceneryDevList{Folders: []sceneryDevFolder{}}
	for _, result := range snapshot.dev {
		folder := sceneryDevFolder{Path: result.folder}
		if result.pack != nil {
			folder.ID = result.pack.entry.ID
		}
		for _, issue := range snapshot.catalog.Errors {
			if issue.Layer == "dev" && issue.Path == result.folder {
				folder.Error = issue.Message
				break
			}
		}
		list.Folders = append(list.Folders, folder)
	}
	return list, nil
}

func (d *Daemon) handleSceneryPackDev(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "private, no-store")
	opts := d.companionOptions()
	switch r.Method {
	case http.MethodGet:
	case http.MethodPost, http.MethodDelete:
		local, own := TrustedWrite(r)
		if !local {
			sceneryWriteError(w, 404, "shader pack folder route not found")
			return
		}
		if !own {
			sceneryWriteError(w, 403, "same-origin request required")
			return
		}
		var body struct {
			Path string `json:"path"`
		}
		decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192))
		if decoder.Decode(&body) != nil || decoder.Decode(new(any)) != io.EOF || body.Path == "" {
			sceneryWriteError(w, 400, "shader pack folder path is required")
			return
		}
		if _, err := d.sceneryPacks.changeDevFolder(opts, body.Path, r.Method == http.MethodDelete); err != nil {
			sceneryDevError(w, err)
			return
		}
	default:
		w.Header().Set("Allow", "GET, POST, DELETE")
		sceneryWriteError(w, 405, "method not allowed")
		return
	}
	list, err := d.sceneryPacks.devList(opts)
	if err != nil {
		sceneryDevError(w, err)
		return
	}
	writeJSON(w, 200, list)
}

func sceneryDevError(w http.ResponseWriter, err error) {
	status := http.StatusBadRequest
	var refusal *companionInstallError
	if errors.As(err, &refusal) {
		status = refusal.status
	}
	sceneryWriteError(w, status, err.Error())
}
