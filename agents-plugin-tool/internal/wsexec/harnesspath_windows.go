//go:build windows

package wsexec

import (
	"errors"
	"os"
	"strings"

	"golang.org/x/sys/windows/registry"
)

func nativeRegistryPathReader() func() ([]string, error) {
	return readWindowsRegistryPathRaw
}

// readWindowsRegistryPath reads live Windows user and machine Path entries
// directly via the Win32 Registry API with zero subprocesses. HKCU entries
// precede HKLM entries, REG_EXPAND_SZ values are expanded against the process
// environment, and unexpanded/relative entries are omitted.
func readWindowsRegistryPath() ([]string, error) {
	raw, err := readWindowsRegistryPathRaw()
	if err != nil {
		return nil, err
	}
	env := os.Environ()
	expanded := make([]string, 0, len(raw))
	for _, token := range raw {
		if !strings.Contains(token, "%") {
			expanded = append(expanded, token)
			continue
		}
		if val, expErr := registry.ExpandString(token); expErr == nil && !strings.Contains(val, "%") {
			expanded = append(expanded, val)
			continue
		}
		if val, ok := expandWindowsEnv(token, func(name string) (string, bool) {
			return lookupEnvInSlice("windows", env, name)
		}); ok {
			expanded = append(expanded, val)
		}
	}
	return normalizeRegistryEntries("windows", expanded), nil
}

// readWindowsRegistryPathRaw reads live Windows user and machine Path tokens
// with zero subprocesses while preserving %VAR% placeholders so downstream
// callers can expand them against effective caller environments before falling
// back to the process environment.
func readWindowsRegistryPathRaw() ([]string, error) {
	type regSource struct {
		root registry.Key
		sub  string
	}
	sources := []regSource{
		{root: registry.CURRENT_USER, sub: `Environment`},
		{root: registry.LOCAL_MACHINE, sub: `SYSTEM\CurrentControlSet\Control\Session Manager\Environment`},
	}

	var tokens []string
	var firstErr error
	for _, src := range sources {
		val, err := readRegistryPathKeyRaw(src.root, src.sub)
		if err != nil {
			if errors.Is(err, registry.ErrNotExist) {
				continue
			}
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		tokens = append(tokens, splitPathListForOS("windows", val)...)
	}
	if len(tokens) == 0 && firstErr != nil {
		return nil, firstErr
	}
	return tokens, nil
}

func readRegistryPathKeyRaw(root registry.Key, subkey string) (string, error) {
	k, err := registry.OpenKey(root, subkey, registry.QUERY_VALUE)
	if err != nil {
		return "", err
	}
	defer k.Close()

	val, _, err := k.GetStringValue("Path")
	if err != nil {
		return "", err
	}
	return val, nil
}
