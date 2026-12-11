package wsdashboard

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsi18n"
)

func TestBoardJSONClientTranslationSubset(t *testing.T) {
	pattern := regexp.MustCompile(`["'](wb\.csr\.[a-z0-9_.-]+)["']`)
	required := map[string]bool{"wb.csr.conflict_settled": true, "wb.csr.conflict_deleted": true, "wb.csr.conflict_dismiss": true}
	// This directory is introduced by the client leaf. Scan recursively once it
	// exists, without requiring the server leaf to create empty frontend modules.
	root := filepath.Join("..", "..", "frontend", "src", "board-json")
	if _, err := os.Stat(root); err == nil {
		if err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if entry.IsDir() || !strings.HasSuffix(path, ".ts") {
				return nil
			}
			raw, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			for _, match := range pattern.FindAllStringSubmatch(string(raw), -1) {
				required[match[1]] = true
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	} else if !os.IsNotExist(err) {
		t.Fatal(err)
	}
	files, err := filepath.Glob(filepath.Join("assets", "dashboard-board-json*.js"))
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range files {
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		for _, match := range pattern.FindAllStringSubmatch(string(raw), -1) {
			required[match[1]] = true
		}
	}
	for _, lang := range []string{"en", "ko"} {
		table := wsi18n.ClientTable(lang)
		exported := string(wsi18n.ScriptExceptKeeping(lang, []string{"js.settings."}, companionShellSettingsKeepPrefixes))
		for key := range required {
			value, ok := table[key]
			if !ok || value == "" {
				t.Errorf("%s client subset missing %s", lang, key)
			}
			if !strings.Contains(exported, `"`+key+`":`) {
				t.Errorf("%s frame subset does not export %s", lang, key)
			}
		}
	}
}
