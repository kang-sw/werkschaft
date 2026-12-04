package wsconfig

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/kang-sw/devenv/internal/wsstate"
)

// ErrNoProjectAnchor reports a project write or path lookup without a clone anchor.
var ErrNoProjectAnchor = errors.New("project scope needs a clone anchor: pass session_key, or select a workspace")

// Path resolves the per-clone, machine-local project file without creating it
// or migrating values. ProjectRoot anchors it independently of the repo layer.
func Path(opts Options) (string, error) {
	root := strings.TrimSpace(opts.ProjectRoot)
	if root == "" {
		root = strings.TrimSpace(opts.RepoRoot)
	}
	if root == "" {
		return "", ErrNoProjectAnchor
	}
	dir, err := wsstate.CloneProjectDir(wsstate.Options{CacheHome: opts.CacheHome, Env: opts.Env}, root)
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "config.json"), nil
}

// LegacyPath names the former machine-wide project file, for migration only.
func LegacyPath(opts Options) (string, error) {
	root, err := wsstate.CacheRoot(wsstate.Options{CacheHome: opts.CacheHome, Env: opts.Env})
	if err != nil {
		return "", err
	}
	return filepath.Join(root, "config.json"), nil
}

func projectConfigFile(opts Options) (string, error) {
	path, err := Path(opts)
	if err != nil {
		return "", err
	}
	if err := ensureProjectMigrated(opts, path); err != nil {
		return "", err
	}
	return path, nil
}

// A clone-file path includes both the cache root and the clone identity. Keep
// successful absence checks too: later legacy edits belong to older binaries,
// never to a clone already resolved by this process. Failed copies remain retryable.
var projectMigrations sync.Map // clone file -> *projectMigration

type projectMigration struct {
	sync.Mutex
	done bool
}

func ensureProjectMigrated(opts Options, path string) error {
	entry, _ := projectMigrations.LoadOrStore(path, new(projectMigration))
	memo := entry.(*projectMigration)
	memo.Lock()
	defer memo.Unlock()
	if memo.done {
		return nil
	}
	legacy, err := LegacyPath(opts)
	if err != nil {
		return err
	}
	migrate := func() error {
		if _, err := wsstate.Stat(path); err == nil {
			return nil
		} else if !os.IsNotExist(err) {
			return err
		}
		raw, err := wsstate.ReadFileOnce(legacy)
		if os.IsNotExist(err) {
			return nil
		}
		if err != nil {
			return err
		}
		// Hold only the clone lock, releasing it before any writer takes Global
		// then Project. The locked existence check lets another process win safely.
		err = rewriteLocked(path, path+".lock", func(_ []byte, exists bool) ([]byte, error) {
			if exists {
				return nil, errConfigUnchanged
			}
			var members map[string]json.RawMessage
			if err := json.Unmarshal(raw, &members); err != nil {
				return nil, err
			}
			if members == nil {
				return nil, errors.New("legacy config must be a JSON object")
			}
			marker, err := json.Marshal(LegacyCopy{Source: legacy, CopiedAt: time.Now().UTC().Format(time.RFC3339)})
			if err != nil {
				return nil, err
			}
			for key := range members {
				if jsonNameIs(key, "legacy_copy") {
					delete(members, key)
				}
			}
			members["legacy_copy"] = marker
			payload, err := json.MarshalIndent(members, "", "  ")
			return append(payload, '\n'), err
		}, nil)
		if errors.Is(err, errConfigUnchanged) {
			return nil
		}
		return err
	}
	if err := migrate(); err != nil {
		return fmt.Errorf("copy legacy project config %s to %s: %w", legacy, path, err)
	}
	memo.done = true
	return nil
}

// projectDisplayPath reports no path for an unanchored display reader.
func projectDisplayPath(opts Options) (string, error) {
	path, err := Path(opts)
	if errors.Is(err, ErrNoProjectAnchor) {
		return "", nil
	}
	return path, err
}

// ProjectLegacyCopy reports the clone file's marker, nil if absent or unanchored.
func ProjectLegacyCopy(opts Options) (*LegacyCopy, error) {
	cfg, err := loadProjectConfig(opts)
	return cfg.LegacyCopy, err
}

// ClearProjectOverrides leaves only the schema version, keeping the file as
// the migration sentinel. Global precedes Project, as with batch project writes.
func ClearProjectOverrides(opts Options) error {
	path, err := projectConfigFile(opts)
	if err != nil {
		return err
	}
	global, err := GlobalPath(opts)
	if err != nil {
		return err
	}
	unlock, err := acquireConfigLock(global + ".lock")
	if err != nil {
		return err
	}
	defer unlock()
	return rewriteLocked(path, path+".lock", func(_ []byte, _ bool) ([]byte, error) {
		return []byte("{\"schema_version\":1}\n"), nil
	}, nil)
}

// KeepProjectLegacyCopy removes only the marker, retaining all other members.
// A marker-free file is a no-op and still prevents a later migration.
func KeepProjectLegacyCopy(opts Options) error {
	path, err := projectConfigFile(opts)
	if err != nil {
		return err
	}
	cfg, err := loadConfigFile(path, "project")
	if err != nil {
		return err
	}
	if cfg.LegacyCopy == nil {
		return nil
	}
	err = rewriteLocked(path, path+".lock", func(raw []byte, exists bool) ([]byte, error) {
		if !exists {
			return nil, errConfigUnchanged
		}
		var members map[string]json.RawMessage
		if err := json.Unmarshal(raw, &members); err != nil {
			return nil, err
		}
		found := false
		for key := range members {
			if jsonNameIs(key, "legacy_copy") {
				delete(members, key)
				found = true
			}
		}
		if !found {
			return nil, errConfigUnchanged
		}
		payload, err := json.MarshalIndent(members, "", "  ")
		return append(payload, '\n'), err
	}, nil)
	if errors.Is(err, errConfigUnchanged) {
		return nil
	}
	return err
}
