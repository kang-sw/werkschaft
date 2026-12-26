package wsdashboard

import (
	"errors"
	"io/fs"

	"github.com/kang-sw/devenv/internal/wsdevassets"
)

const commandShortcutModule = "command-shortcut-classic.mjs"

// generatedCommandScriptFiles lists the classic command modules in load order.
var generatedCommandScriptFiles = []string{commandShortcutModule, "mini-frame-bridge-classic.mjs", "command-modal-classic.mjs"}

// Classic hosts execute the same typed owner before any transport is bound.
// The modules come from the page build's captured snapshot.
func optionalGeneratedCommandScripts(snap *wsdevassets.Snapshot, read func(string) ([]byte, error)) (string, error) {
	var script string
	for _, name := range generatedCommandScriptFiles {
		raw, err := readWithWordNavFor(snap, read)(name)
		if err != nil {
			return "", err
		}
		script += string(raw) + "\n;\n"
	}
	return script, nil
}

func commandShortcutScript() ([]byte, error) {
	raw, err := generatedAsset(commandShortcutModule)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	return raw, err
}
