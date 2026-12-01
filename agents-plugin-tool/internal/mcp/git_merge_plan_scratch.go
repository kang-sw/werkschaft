package mcp

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

func (g mergePlanGit) scratch(target string, tips map[string]struct{}) (mergePlanGit, func() error, error) {
	dir, err := os.MkdirTemp("", "ws-merge-plan-")
	if err != nil {
		return g, nil, err
	}
	cleanup := func() error { return os.RemoveAll(dir) }
	scratch := g
	objects := filepath.Join(dir, "objects")
	scratch.env = append(append([]string(nil), g.env...),
		"GIT_DIR="+dir, "GIT_WORK_TREE="+g.root, "GIT_OBJECT_DIRECTORY="+objects,
		"GIT_INDEX_FILE="+filepath.Join(dir, "index"), "GIT_ATTR_NOSYSTEM=1",
		"GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_COUNT=0", "GIT_CONFIG_PARAMETERS=")
	if err := g.snapshotMetadata(dir, target, tips); err != nil {
		return g, nil, errors.Join(err, cleanup())
	}
	if err := g.copyObjects(scratch, sortedPlanPaths(tips)); err != nil {
		return g, nil, errors.Join(err, cleanup())
	}
	return scratch, cleanup, nil
}

func (g mergePlanGit) snapshotMetadata(dir, target string, tips map[string]struct{}) error {
	// Using an independent Git directory binds effective configuration,
	// non-tree attributes, and the index for both validation and execution.
	for _, name := range []string{"objects", "refs", "info"} {
		if err := os.Mkdir(filepath.Join(dir, name), 0700); err != nil {
			return err
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "HEAD"), []byte(target+"\n"), 0600); err != nil {
		return err
	}

	config, err := g.run("config", "--null", "--list", "--includes")
	if err != nil {
		return err
	}
	if err := g.snapshotAttributeFiles(dir); err != nil {
		return err
	}
	if err := writePlanConfig(dir, config); err != nil {
		return err
	}

	names := []string{"info/attributes", "info/grafts", "shallow"}
	args := []string{"rev-parse", "--path-format=absolute"}
	for _, name := range names {
		args = append(args, "--git-path", name)
	}
	out, err := g.run(args...)
	if err != nil {
		return err
	}
	paths := strings.Split(strings.TrimSuffix(string(out), "\n"), "\n")
	if len(paths) != len(names) {
		return fmt.Errorf("Git did not resolve the repository metadata paths")
	}
	for i, name := range names {
		data, err := g.readOptionalFile(paths[i])
		if err != nil {
			return err
		}
		if len(data) > 0 {
			if err := os.WriteFile(filepath.Join(dir, name), data, 0600); err != nil {
				return err
			}
		}
	}
	return g.snapshotReplaceRefs(dir, tips)
}

func (g mergePlanGit) snapshotAttributeFiles(dir string) error {
	var attrs bytes.Buffer
	for _, name := range []string{"GIT_ATTR_SYSTEM", "GIT_ATTR_GLOBAL"} {
		out, code, err := g.command(nil, "var", name)
		if code == 1 && len(out) == 0 {
			continue
		}
		if err != nil {
			return fmt.Errorf("Git cannot resolve effective attribute files: %w", err)
		}
		data, err := g.readOptionalFile(strings.TrimSuffix(string(out), "\n"))
		if err != nil {
			return err
		}
		if len(data) > 0 {
			// Git parses system and global attributes in this order, with
			// root scope and a fresh line/BOM boundary in each source.
			attrs.Write(bytes.TrimPrefix(data, []byte{0xef, 0xbb, 0xbf}))
			attrs.WriteByte('\n')
		}
	}
	return os.WriteFile(filepath.Join(dir, "global-attributes"), attrs.Bytes(), 0600)
}

func (g mergePlanGit) readOptionalFile(path string) ([]byte, error) {
	if !filepath.IsAbs(path) {
		path = filepath.Join(g.root, path)
	}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	return data, err
}

var gitPlanConfigEscaper = strings.NewReplacer("\\", "\\\\", "\"", "\\\"", "\n", "\\n", "\t", "\\t", "\b", "\\b")

func writePlanConfig(dir string, raw []byte) error {
	var config strings.Builder
	for _, record := range nulPlanFields(raw) {
		key, value, hasValue := strings.Cut(record, "\n")
		section, rest, ok := strings.Cut(key, ".")
		if !ok {
			return fmt.Errorf("invalid Git configuration key %q", key)
		}
		switch section {
		case "include", "includeif":
			// --includes already resolved these against the real checkout.
			continue
		}
		switch key {
		case "core.attributesfile", "core.fsmonitor", "core.splitindex", "core.worktree", "core.bare", "extensions.worktreeconfig", "extensions.refstorage":
			continue
		}
		if i := strings.LastIndexByte(rest, '.'); i >= 0 {
			fmt.Fprintf(&config, "[%s \"%s\"]\n", section, gitPlanConfigEscaper.Replace(rest[:i]))
			rest = rest[i+1:]
		} else {
			fmt.Fprintf(&config, "[%s]\n", section)
		}
		config.WriteString(rest)
		if hasValue {
			fmt.Fprintf(&config, " = \"%s\"", gitPlanConfigEscaper.Replace(value))
		}
		config.WriteByte('\n')
	}
	fmt.Fprintf(&config, "[core]\nattributesfile = \"%s\"\n", gitPlanConfigEscaper.Replace(filepath.Join(dir, "global-attributes")))
	return os.WriteFile(filepath.Join(dir, "config"), []byte(config.String()), 0600)
}

func (g mergePlanGit) snapshotReplaceRefs(dir string, tips map[string]struct{}) error {
	out, err := g.run("for-each-ref", "--format=%(objectname) %(refname)", "refs/replace")
	if err != nil {
		return err
	}
	if len(out) == 0 {
		return nil
	}
	for _, line := range strings.Split(strings.TrimSuffix(string(out), "\n"), "\n") {
		oid, ref, ok := strings.Cut(line, " ")
		replaced, match := strings.CutPrefix(ref, "refs/replace/")
		if !ok || !match || !validPlanOID(replaced) || !validPlanOID(oid) {
			return fmt.Errorf("invalid Git replacement ref %q", ref)
		}
		// Replacement objects may sit outside the requested histories.
		// Feed their commits to pack-objects through the same pinned input.
		tips[oid] = struct{}{}
	}
	return os.WriteFile(filepath.Join(dir, "packed-refs"), out, 0600)
}
