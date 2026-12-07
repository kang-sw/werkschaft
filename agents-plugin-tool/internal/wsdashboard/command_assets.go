package wsdashboard

import (
	"errors"
	"io/fs"
)

// Classic hosts execute the same typed owner before any transport is bound.
func optionalGeneratedCommandScripts(read func(string) ([]byte, error)) (string, error) {
	var script string
	for _, name := range []string{"command-shortcut-classic.mjs", "mini-frame-bridge-classic.mjs", "command-modal-classic.mjs"} {
		raw, err := readWithWordNav(read)(name)
		if err != nil {
			return "", err
		}
		script += string(raw) + "\n;\n"
	}
	return script, nil
}

func commandShortcutScript() ([]byte, error) {
	raw, err := generatedAsset("command-shortcut-classic.mjs")
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	return raw, err
}
