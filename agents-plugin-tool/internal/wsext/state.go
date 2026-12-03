package wsext

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sync"

	"github.com/google/uuid"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsstate"
)

const (
	// StateFileName is stored directly under <config-home>/extensions-state.json.
	// Older binaries never enumerate or sweep <config-home>, so this file is T0
	// additive and preserved across downgrades.
	StateFileName      = "extensions-state.json"
	stateSchemaVersion = 1
)

// StatePath resolves <config-home>/extensions-state.json using the same
// config-home chain as wsconfig.GlobalPath.
func StatePath(opts wsconfig.Options) (string, error) {
	globalPath, err := wsconfig.GlobalPath(opts)
	if err != nil {
		return "", err
	}
	return filepath.Join(filepath.Dir(globalPath), StateFileName), nil
}

// PluginState is the persisted non-secret per-plugin configuration and identity
// stored in <config-home>/extensions-state.json.
type PluginState struct {
	InstanceID string         `json:"instance_id"`
	Enabled    bool           `json:"enabled"`
	RunMode    string         `json:"run_mode,omitempty"`
	Config     map[string]any `json:"config,omitempty"`
}

// EffectiveRunMode resolves the active run_mode for a plugin: state override
// wins, then the manifest's declared run_mode, defaulting to "background".
func (p PluginState) EffectiveRunMode(manifestRunMode string) string {
	if p.RunMode == RunModeBackground || p.RunMode == RunModeOnDemand {
		return p.RunMode
	}
	if manifestRunMode == RunModeBackground || manifestRunMode == RunModeOnDemand {
		return manifestRunMode
	}
	return RunModeBackground
}

func (p PluginState) clone() PluginState {
	out := PluginState{
		InstanceID: p.InstanceID,
		Enabled:    p.Enabled,
		RunMode:    p.RunMode,
		Config:     cloneAnyMap(p.Config),
	}
	return out
}

type stateDoc struct {
	version int
	extra   map[string]json.RawMessage
	plugins map[string]json.RawMessage
}

func (d stateDoc) clone() stateDoc {
	out := stateDoc{
		version: d.version,
		extra:   make(map[string]json.RawMessage, len(d.extra)),
		plugins: make(map[string]json.RawMessage, len(d.plugins)),
	}
	for k, v := range d.extra {
		out.extra[k] = v
	}
	for k, v := range d.plugins {
		out.plugins[k] = v
	}
	return out
}

func decodeStateDoc(raw []byte) (stateDoc, error) {
	doc := stateDoc{
		version: stateSchemaVersion,
		extra:   map[string]json.RawMessage{},
		plugins: map[string]json.RawMessage{},
	}
	if len(bytes.TrimSpace(raw)) == 0 {
		return doc, nil
	}
	var top map[string]json.RawMessage
	if err := json.Unmarshal(raw, &top); err != nil || top == nil {
		return stateDoc{}, errors.New("invalid extensions-state.json")
	}
	for name, val := range top {
		switch name {
		case "schema_version":
			if err := json.Unmarshal(val, &doc.version); err != nil {
				return stateDoc{}, errors.New("invalid extensions-state.json schema_version")
			}
		case "plugins":
			var plugins map[string]json.RawMessage
			if err := json.Unmarshal(val, &plugins); err != nil {
				return stateDoc{}, errors.New("invalid extensions-state.json plugins")
			}
			for id, entry := range plugins {
				doc.plugins[id] = entry
			}
		default:
			doc.extra[name] = val
		}
	}
	return doc, nil
}

func (d stateDoc) encode() ([]byte, error) {
	top := make(map[string]any, len(d.extra)+2)
	for k, v := range d.extra {
		top[k] = v
	}
	top["schema_version"] = d.version
	top["plugins"] = d.plugins
	raw, err := json.MarshalIndent(top, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(raw, '\n'), nil
}

func decodePluginState(raw json.RawMessage) PluginState {
	var ps PluginState
	if len(raw) == 0 {
		ps.Config = map[string]any{}
		return ps
	}
	_ = json.Unmarshal(raw, &ps)
	if ps.Config == nil {
		ps.Config = map[string]any{}
	}
	return ps
}

func mergePluginStateRaw(old json.RawMessage, ps PluginState) (json.RawMessage, error) {
	fields := map[string]json.RawMessage{}
	if len(old) > 0 {
		_ = json.Unmarshal(old, &fields)
		if fields == nil {
			fields = map[string]json.RawMessage{}
		}
	}
	encID, err := json.Marshal(ps.InstanceID)
	if err != nil {
		return nil, err
	}
	fields["instance_id"] = encID
	encEnabled, err := json.Marshal(ps.Enabled)
	if err != nil {
		return nil, err
	}
	fields["enabled"] = encEnabled
	if ps.RunMode == "" {
		delete(fields, "run_mode")
	} else {
		encMode, err := json.Marshal(ps.RunMode)
		if err != nil {
			return nil, err
		}
		fields["run_mode"] = encMode
	}
	if len(ps.Config) == 0 {
		delete(fields, "config")
	} else {
		encCfg, err := json.Marshal(ps.Config)
		if err != nil {
			return nil, err
		}
		fields["config"] = encCfg
	}
	return json.Marshal(fields)
}

// StateStore manages <config-home>/extensions-state.json with memory-first
// reads, atomic replacement, raw-preserving unknown-member retention, and
// write refusal for schema_version > 1.
type StateStore struct {
	path    string
	newUUID func() string

	mu     sync.Mutex
	loaded bool
	doc    stateDoc
	states map[string]PluginState
}

// NewStateStore opens a StateStore backed by path (loaded lazily on first use).
func NewStateStore(path string) *StateStore {
	return &StateStore{
		path:    path,
		newUUID: uuid.NewString,
		states:  map[string]PluginState{},
	}
}

// OpenStateStore resolves <config-home>/extensions-state.json for opts.
func OpenStateStore(opts wsconfig.Options) (*StateStore, error) {
	path, err := StatePath(opts)
	if err != nil {
		return nil, err
	}
	return NewStateStore(path), nil
}

// RemovePluginState drops pluginID from <config-home>/extensions-state.json if
// the file exists, without creating the file when absent. Used by uninstall
// paths that may not hold a long-lived StateStore.
func RemovePluginState(opts wsconfig.Options, pluginID string) error {
	path, err := StatePath(opts)
	if err != nil {
		return err
	}
	if _, err := os.Stat(path); errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	store := NewStateStore(path)
	_, err = store.Delete(pluginID)
	return err
}

// Path returns the backing file path.
func (s *StateStore) Path() string { return s.path }

func (s *StateStore) loadLocked(force bool) error {
	if s.loaded && !force {
		return nil
	}
	raw, err := wsstate.ReadFile(s.path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			s.doc = stateDoc{
				version: stateSchemaVersion,
				extra:   map[string]json.RawMessage{},
				plugins: map[string]json.RawMessage{},
			}
			s.states = map[string]PluginState{}
			s.loaded = true
			return nil
		}
		return fmt.Errorf("read extensions-state.json: %w", err)
	}
	doc, err := decodeStateDoc(raw)
	if err != nil {
		return err
	}
	states := make(map[string]PluginState, len(doc.plugins))
	for id, entry := range doc.plugins {
		states[id] = decodePluginState(entry)
	}
	s.doc = doc
	s.states = states
	s.loaded = true
	return nil
}

func (s *StateStore) prepareWriteLocked() error {
	// Reload before every write (matching wscred.Store) so an uninstall or
	// sibling store write on disk is never overwritten from a stale doc.
	if err := s.loadLocked(true); err != nil {
		return err
	}
	if s.doc.version > stateSchemaVersion {
		return fmt.Errorf("%w (schema %d); update ws to modify extension state", ErrNewerSchema, s.doc.version)
	}
	return nil
}

func (s *StateStore) writeLocked(next stateDoc) error {
	next.version = stateSchemaVersion
	data, err := next.encode()
	if err != nil {
		return err
	}
	dir := filepath.Dir(s.path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create extensions-state directory: %w", err)
	}
	tmp, err := os.CreateTemp(dir, ".extensions-state-*.tmp")
	if err != nil {
		return fmt.Errorf("stage extensions-state.json: %w", err)
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("write extensions-state.json: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close staged extensions-state.json: %w", err)
	}
	if err := wsstate.AtomicReplaceFile(tmpPath, s.path); err != nil {
		return fmt.Errorf("replace extensions-state.json: %w", err)
	}
	cleanup = false
	states := make(map[string]PluginState, len(next.plugins))
	for id, entry := range next.plugins {
		states[id] = decodePluginState(entry)
	}
	s.doc = next
	s.states = states
	s.loaded = true
	return nil
}

func (s *StateStore) mintUUID() string {
	if s.newUUID != nil {
		return s.newUUID()
	}
	return uuid.NewString()
}

// Get returns the persisted state for pluginID from memory.
func (s *StateStore) Get(pluginID string) (PluginState, bool, error) {
	if err := ValidatePluginID(pluginID); err != nil {
		return PluginState{}, false, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.loadLocked(false); err != nil {
		return PluginState{}, false, err
	}
	ps, ok := s.states[pluginID]
	if !ok {
		return PluginState{}, false, nil
	}
	return ps.clone(), true, nil
}

// List returns a snapshot of all persisted plugin states from memory.
func (s *StateStore) List() (map[string]PluginState, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.loadLocked(false); err != nil {
		return nil, err
	}
	out := make(map[string]PluginState, len(s.states))
	for id, ps := range s.states {
		out[id] = ps.clone()
	}
	return out, nil
}

// EnsurePlugin returns the existing PluginState for pluginID (preserving its
// instance_id across restarts and extension updates) or mints a new UUID
// instance_id and persists it once when absent.
func (s *StateStore) EnsurePlugin(pluginID string, defaultEnabled bool) (PluginState, bool, error) {
	if err := ValidatePluginID(pluginID); err != nil {
		return PluginState{}, false, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.loadLocked(false); err != nil {
		return PluginState{}, false, err
	}
	if cur, ok := s.states[pluginID]; ok && cur.InstanceID != "" {
		return cur.clone(), false, nil
	}
	if err := s.prepareWriteLocked(); err != nil {
		return PluginState{}, false, err
	}
	cur := s.states[pluginID]
	if cur.InstanceID == "" {
		cur.InstanceID = s.mintUUID()
		if _, exists := s.states[pluginID]; !exists {
			cur.Enabled = defaultEnabled
		}
	}
	if cur.Config == nil {
		cur.Config = map[string]any{}
	}
	next := s.doc.clone()
	merged, err := mergePluginStateRaw(next.plugins[pluginID], cur)
	if err != nil {
		return PluginState{}, false, err
	}
	next.plugins[pluginID] = merged
	if err := s.writeLocked(next); err != nil {
		return PluginState{}, false, err
	}
	return s.states[pluginID].clone(), true, nil
}

// SetEnabled sets the enabled flag for pluginID, minting instance_id if absent.
func (s *StateStore) SetEnabled(pluginID string, enabled bool) (PluginState, bool, error) {
	if err := ValidatePluginID(pluginID); err != nil {
		return PluginState{}, false, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.prepareWriteLocked(); err != nil {
		return PluginState{}, false, err
	}
	cur, exists := s.states[pluginID]
	if exists && cur.InstanceID != "" && cur.Enabled == enabled {
		return cur.clone(), false, nil
	}
	if cur.InstanceID == "" {
		cur.InstanceID = s.mintUUID()
	}
	cur.Enabled = enabled
	next := s.doc.clone()
	merged, err := mergePluginStateRaw(next.plugins[pluginID], cur)
	if err != nil {
		return PluginState{}, false, err
	}
	next.plugins[pluginID] = merged
	if err := s.writeLocked(next); err != nil {
		return PluginState{}, false, err
	}
	return s.states[pluginID].clone(), true, nil
}

// SetRunMode updates the per-plugin run_mode override ("", "background", or
// "on-demand"), minting instance_id if absent.
func (s *StateStore) SetRunMode(pluginID, runMode string) (PluginState, bool, error) {
	if err := ValidatePluginID(pluginID); err != nil {
		return PluginState{}, false, err
	}
	if runMode != "" && runMode != RunModeBackground && runMode != RunModeOnDemand {
		return PluginState{}, false, fmt.Errorf("unsupported run_mode %q", runMode)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.prepareWriteLocked(); err != nil {
		return PluginState{}, false, err
	}
	cur, exists := s.states[pluginID]
	if exists && cur.InstanceID != "" && cur.RunMode == runMode {
		return cur.clone(), false, nil
	}
	if cur.InstanceID == "" {
		cur.InstanceID = s.mintUUID()
	}
	cur.RunMode = runMode
	next := s.doc.clone()
	merged, err := mergePluginStateRaw(next.plugins[pluginID], cur)
	if err != nil {
		return PluginState{}, false, err
	}
	next.plugins[pluginID] = merged
	if err := s.writeLocked(next); err != nil {
		return PluginState{}, false, err
	}
	return s.states[pluginID].clone(), true, nil
}

// SetConfig replaces the non-secret config map for pluginID, minting
// instance_id if absent. Callers must strip secret / multiline_secret fields
// before calling SetConfig; secrets belong exclusively in wscred.
func (s *StateStore) SetConfig(pluginID string, config map[string]any) (PluginState, bool, error) {
	if err := ValidatePluginID(pluginID); err != nil {
		return PluginState{}, false, err
	}
	if config == nil {
		config = map[string]any{}
	}
	newJSON, err := json.Marshal(config)
	if err != nil {
		return PluginState{}, false, fmt.Errorf("encode plugin config: %w", err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.prepareWriteLocked(); err != nil {
		return PluginState{}, false, err
	}
	cur, exists := s.states[pluginID]
	if exists && cur.InstanceID != "" {
		curMap := cur.Config
		if curMap == nil {
			curMap = map[string]any{}
		}
		if curJSON, err := json.Marshal(curMap); err == nil && bytes.Equal(curJSON, newJSON) {
			return cur.clone(), false, nil
		}
	}
	if cur.InstanceID == "" {
		cur.InstanceID = s.mintUUID()
	}
	cur.Config = cloneAnyMap(config)
	next := s.doc.clone()
	merged, err := mergePluginStateRaw(next.plugins[pluginID], cur)
	if err != nil {
		return PluginState{}, false, err
	}
	next.plugins[pluginID] = merged
	if err := s.writeLocked(next); err != nil {
		return PluginState{}, false, err
	}
	return s.states[pluginID].clone(), true, nil
}

// Delete removes pluginID's entry from extensions-state.json (called on
// extension uninstall) while preserving all other plugins and unknown members.
func (s *StateStore) Delete(pluginID string) (bool, error) {
	if err := ValidatePluginID(pluginID); err != nil {
		return false, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.prepareWriteLocked(); err != nil {
		return false, err
	}
	if _, ok := s.doc.plugins[pluginID]; !ok {
		return false, nil
	}
	next := s.doc.clone()
	delete(next.plugins, pluginID)
	if err := s.writeLocked(next); err != nil {
		return false, err
	}
	return true, nil
}

func cloneAnyMap(in map[string]any) map[string]any {
	if len(in) == 0 {
		return map[string]any{}
	}
	raw, err := json.Marshal(in)
	if err != nil {
		out := make(map[string]any, len(in))
		for k, v := range in {
			out[k] = v
		}
		return out
	}
	var out map[string]any
	if json.Unmarshal(raw, &out) != nil || out == nil {
		return map[string]any{}
	}
	return out
}
