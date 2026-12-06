//go:build windows

package wsexec

import (
	"errors"
	"os"
	"strings"

	"golang.org/x/sys/windows/registry"
)

func nativeRegistryPathReader() func() ([]string, error) {
	return readWindowsRegistryPath
}

// readWindowsRegistryPath reads live Windows user and machine Path entries
// directly via the Win32 Registry API with zero subprocesses. HKCU entries
// precede HKLM entries, REG_EXPAND_SZ values are expanded in-process, and
// missing keys/values are tolerated independently.
func readWindowsRegistryPath() ([]string, error) {
	type regSource struct {
		root registry.Key
		sub  string
	}
	sources := []regSource{
		{root: registry.CURRENT_USER, sub: `Environment`},
		{root: registry.LOCAL_MACHINE, sub: `SYSTEM\CurrentControlSet\Control\Session Manager\Environment`},
	}

	var raw []string
	var firstErr error
	for _, src := range sources {
		val, err := readRegistryPathKey(src.root, src.sub)
		if err != nil {
			if errors.Is(err, registry.ErrNotExist) {
				continue
			}
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		if val != "" {
			raw = append(raw, val)
		}
	}
	entries := normalizeRegistryEntries("windows", raw)
	if len(entries) == 0 && firstErr != nil {
		return nil, firstErr
	}
	return entries, nil
}

func readRegistryPathKey(root registry.Key, subkey string) (string, error) {
	k, err := registry.OpenKey(root, subkey, registry.QUERY_VALUE)
	if err != nil {
		return "", err
	}
	defer k.Close()

	val, valType, err := k.GetStringValue("Path")
	if err != nil {
		return "", err
	}
	if valType == registry.EXPAND_SZ || strings.Contains(val, "%") {
		if expanded, expErr := registry.ExpandString(val); expErr == nil {
			val = expanded
		} else {
			env := os.Environ()
			if fallback, ok := expandWindowsEnv(val, func(name string) (string, bool) {
				return lookupEnvInSlice("windows", env, name)
			}); ok {
				val = fallback
			}
		}
	}
	return val, nil
}
