package wsconfig

import (
	"fmt"
	"os"
	"path/filepath"
)

const (
	// EnvConfigHome names the global config directory override a caller
	// process carries.
	EnvConfigHome        = "WS_CONFIG_HOME"
	defaultConfigDirName = ".ws"
)

// GlobalPath resolves the cross-project global config file path.
// Resolution order: opts.ConfigHome → $WS_CONFIG_HOME → ~/.ws/config.json.
func GlobalPath(opts Options) (string, error) {
	var path string
	if opts.ConfigHome != "" {
		path = filepath.Join(opts.ConfigHome, "config.json")
	} else if env := os.Getenv(EnvConfigHome); env != "" {
		path = filepath.Join(env, "config.json")
	} else {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", fmt.Errorf("resolve home dir for global config: %w", err)
		}
		path = filepath.Join(home, defaultConfigDirName, "config.json")
	}
	recordNotifyCacheRoot(path, opts)
	return path, nil
}

// GlobalOverride is the raw value key holds in the global config file's
// overrides, and whether it is set: the file's own text, through no
// manifest and no resolution. A missing file is an unset key.
func GlobalOverride(opts Options, key string) (string, bool) {
	overrides, err := GlobalOverrides(opts)
	if err != nil {
		return "", false
	}
	value, ok := overrides[key]
	return value, ok
}

// GlobalOverrides returns read-only scalar overrides from one immutable snapshot.
func GlobalOverrides(opts Options) (map[string]string, error) {
	cfg, err := loadGlobalConfig(opts)
	return cfg.Overrides, err
}

// loadGlobalConfig reads the global config file. A missing file returns an
// empty Config (equivalent to "no global overrides"), mirroring the project
// Load pattern.
func loadGlobalConfig(opts Options) (Config, error) {
	path, err := GlobalPath(opts)
	if err != nil {
		return Config{}, err
	}
	snap, err := configSnapshot(path)
	if err != nil {
		return Config{}, fmt.Errorf("read global ws config %s: %w", path, err)
	}
	snap.globalOnce.Do(func() { snap.global = reconcileGlobal(cloneConfig(snap.cfg)) })
	return snap.global, nil
}
