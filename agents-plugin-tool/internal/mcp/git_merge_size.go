package mcp

import (
	"context"
	"fmt"
	"path"
	"strconv"
	"strings"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsgit"
)

// git.merge's source-file size warning knobs: built-in keys outside any
// manifest namespace, validated like the worktree nudge knobs. The limits are
// byte counts (owner decision (1720)=a: 40 KiB soft, 80 KiB hard); the
// *_lines keys are their deprecated predecessors, still declared so older
// config.tune calls and stored values stay valid, but never read.
var (
	gitMergeSizeSoftBytesKey = declaredConfigKey{
		Key:          wsconfig.ItemGitMergeSizeSoftBytes,
		Type:         declaredTypeInteger,
		Minimum:      int64Ptr(0),
		Description:  "Soft byte limit for git.merge's advisory size warning: a merged impl/* or goal/* branch that pushes a source file from under this many bytes to at least this many gets a warning in the merge result. 0 disables the soft rule.",
		DefaultScope: wsconfig.ScopeProject,
		Default:      "40960",
		DefaultValue: int64(defaultMergeSizeSoftBytes),
	}
	gitMergeSizeHardBytesKey = declaredConfigKey{
		Key:          wsconfig.ItemGitMergeSizeHardBytes,
		Type:         declaredTypeInteger,
		Minimum:      int64Ptr(0),
		Description:  "Hard byte limit for git.merge's advisory size warning: a merged impl/* or goal/* branch that edited a source file which is at least this many bytes after the merge gets a warning in the merge result. 0 disables the hard rule.",
		DefaultScope: wsconfig.ScopeProject,
		Default:      "81920",
		DefaultValue: int64(defaultMergeSizeHardBytes),
	}
	gitMergeSizeSoftLinesKey = declaredConfigKey{
		Key:          wsconfig.ItemGitMergeSizeSoftLines,
		Type:         declaredTypeInteger,
		Minimum:      int64Ptr(0),
		Description:  "Deprecated and ignored: git.merge's size warning is byte-based now (git.merge_size_soft_bytes). Kept so older configs and config.tune calls stay valid; older ws versions still read it as their soft line limit.",
		DefaultScope: wsconfig.ScopeProject,
		Default:      "1000",
		DefaultValue: int64(1000),
	}
	gitMergeSizeHardLinesKey = declaredConfigKey{
		Key:          wsconfig.ItemGitMergeSizeHardLines,
		Type:         declaredTypeInteger,
		Minimum:      int64Ptr(0),
		Description:  "Deprecated and ignored: git.merge's size warning is byte-based now (git.merge_size_hard_bytes). Kept so older configs and config.tune calls stay valid; older ws versions still read it as their hard line limit.",
		DefaultScope: wsconfig.ScopeProject,
		Default:      "2000",
		DefaultValue: int64(2000),
	}
	gitMergeSizeExtensionsKey = declaredConfigKey{
		Key:          wsconfig.ItemGitMergeSizeExtensions,
		Type:         declaredTypeString,
		Description:  "Space-separated file extensions, without dots, that git.merge's advisory size warning checks; an empty value disables the check.",
		DefaultScope: wsconfig.ScopeProject,
		Default:      defaultMergeSizeExtensions,
		DefaultValue: defaultMergeSizeExtensions,
	}
)

const (
	defaultMergeSizeSoftBytes  = 40 * 1024
	defaultMergeSizeHardBytes  = 80 * 1024
	defaultMergeSizeExtensions = "go js mjs cjs ts tsx jsx py rs java kt c cc cpp h hpp cs swift rb php css scss html vue svelte sh"
)

// gitMergeSizeKeys lists the size knobs for every built-in registration site.
var gitMergeSizeKeys = []declaredConfigKey{gitMergeSizeSoftBytesKey, gitMergeSizeHardBytesKey, gitMergeSizeExtensionsKey, gitMergeSizeSoftLinesKey, gitMergeSizeHardLinesKey}

// mergeSizeGuard is the resolved size-warning configuration, in bytes. The
// zero value disables every rule.
type mergeSizeGuard struct {
	Soft, Hard int64
	Extensions map[string]struct{}
}

type mergeSizeThreshold uint8

const (
	mergeSizeNoThreshold mergeSizeThreshold = iota
	mergeSizeHardThreshold
	mergeSizeSoftThreshold
	mergeSizeLineThreshold
)

// mergeSizeThresholdFor evaluates a resolved rule once for both generated-file
// detection and diagnostic emission. Keeping the boundary comparisons here
// prevents those two passes from drifting apart.
func mergeSizeThresholdFor(rule sizeRule, guard mergeSizeGuard, size, before, lines, linesBefore int64, haveLines bool) mergeSizeThreshold {
	switch rule.kind {
	case ruleDefault:
		if guard.Hard > 0 && size >= guard.Hard {
			return mergeSizeHardThreshold
		}
		if guard.Soft > 0 && before < guard.Soft && size >= guard.Soft {
			return mergeSizeSoftThreshold
		}
	case ruleBytes:
		if before < rule.limit && size >= rule.limit {
			return mergeSizeSoftThreshold
		}
	case ruleLines:
		if haveLines && linesBefore <= rule.limit && lines > rule.limit {
			return mergeSizeLineThreshold
		}
	}
	return mergeSizeNoThreshold
}

func newMergeSizeGuard(soft, hard int64, extensions string) mergeSizeGuard {
	g := mergeSizeGuard{Soft: soft, Hard: hard, Extensions: map[string]struct{}{}}
	for _, ext := range strings.Fields(extensions) {
		if ext = strings.ToLower(strings.TrimLeft(ext, ".")); ext != "" {
			g.Extensions[ext] = struct{}{}
		}
	}
	return g
}

func defaultMergeSizeGuard() mergeSizeGuard {
	return newMergeSizeGuard(defaultMergeSizeSoftBytes, defaultMergeSizeHardBytes, defaultMergeSizeExtensions)
}

// resolveMergeSizeGuard reads the size knobs through the layered config; a
// value that does not parse (hand-edited config) falls back to its default.
// The deprecated *_lines keys are not consulted.
func resolveMergeSizeGuard(resolver *wsconfig.Resolver, sessionKey string) mergeSizeGuard {
	readInt := func(k declaredConfigKey) int64 {
		def := k.DefaultValue.(int64)
		rv, err := resolver.Get(sessionKey, k.Key)
		if err != nil {
			return def
		}
		n, err := strconv.ParseInt(strings.TrimSpace(rv.Value), 10, 64)
		if err != nil || n < *k.Minimum {
			return def
		}
		return n
	}
	extensions := defaultMergeSizeExtensions
	if rv, err := resolver.Get(sessionKey, gitMergeSizeExtensionsKey.Key); err == nil {
		extensions = rv.Value
	}
	return newMergeSizeGuard(readInt(gitMergeSizeSoftBytesKey), readInt(gitMergeSizeHardBytesKey), extensions)
}

func (g mergeSizeGuard) covers(file string) bool {
	ext := strings.TrimPrefix(path.Ext(file), ".")
	if ext == "" {
		return false
	}
	_, ok := g.Extensions[strings.ToLower(ext)]
	return ok
}

// mergeSizeWarnings computes the advisory size diagnostics for a landed merge
// commit whose second parent is sourceOID and whose pre-merge target was
// targetOID. Files are those the source edited since the merge base; sizes
// are blob sizes read from git objects, never the working tree. It never
// fails the merge: a Git failure returns one advisory diagnostic saying the
// check could not run, and a file whose size cannot be read is skipped.
func mergeSizeWarnings(ctx context.Context, root string, runner wsgit.Runner, guard mergeSizeGuard, targetOID, sourceOID, mergeCommit string) []implMergeDiagnostic {
	if (guard.Soft <= 0 && guard.Hard <= 0) || len(guard.Extensions) == 0 {
		return nil
	}
	run := func(dir string, args ...string) (string, error) {
		out, err := runner.RunGit(ctx, dir, args...)
		return string(out), err
	}
	failed := func(step string, err error) []implMergeDiagnostic {
		return []implMergeDiagnostic{{
			Code:           "size_check_failed",
			Classification: "advisory",
			Reason:         fmt.Sprintf("Merge landed, but the source-file size check could not run (%s): %v", step, err),
			Resolution:     "No action is needed to complete this merge; size warnings for it are unavailable.",
		}}
	}
	top, err := run(root, "rev-parse", "--show-toplevel")
	if err != nil {
		return failed("rev-parse --show-toplevel", err)
	}
	top = strings.TrimSpace(top)
	base, err := run(top, "merge-base", targetOID, sourceOID)
	if err != nil {
		return failed("merge-base", err)
	}
	base = strings.TrimSpace(base)
	diff, err := run(top, "diff", "--name-status", "-z", "--find-renames", "--diff-filter=AMR", base, sourceOID)
	if err != nil {
		return failed("diff", err)
	}
	edited, order := mergeSizeEditedFiles(diff, guard)
	if len(order) == 0 {
		return nil
	}

	attrs, err := mergeSizeAttributes(run, top, mergeCommit, order)
	if err != nil {
		return failed("check-attr", err)
	}
	rules := map[string]sizeRule{}
	var checked, lineFiles []string
	for _, file := range order {
		rule := resolveSizeRule(attrs[file])
		if rule.kind == ruleSkip {
			continue
		}
		rules[file] = rule
		checked = append(checked, file)
		if rule.kind == ruleLines {
			lineFiles = append(lineFiles, file)
		}
	}
	if len(checked) == 0 {
		return nil
	}
	merged, err := mergeSizeBlobSizes(run, top, mergeCommit, checked)
	if err != nil {
		return failed("ls-tree merged tree", err)
	}
	baseSizes, err := mergeSizeBlobSizes(run, top, base, basePathsOf(edited, checked))
	if err != nil {
		return failed("ls-tree merge base", err)
	}
	var mergedLines, baseLines map[string]int64
	if len(lineFiles) > 0 {
		// A legacy line limit (ws-size-guard=<N>) still counts lines, for those
		// paths only.
		if mergedLines, err = mergeSizeLineCounts(run, top, mergeCommit, lineFiles); err != nil {
			return failed("grep merged tree", err)
		}
		if baseLines, err = mergeSizeLineCounts(run, top, base, basePathsOf(edited, lineFiles)); err != nil {
			return failed("grep merge base", err)
		}
	}
	var generated map[string]bool
	var generatedCandidates []string
	for _, file := range checked {
		size, ok := merged[file]
		if !ok {
			continue
		}
		var before int64
		if old := edited[file]; old != "" {
			before = baseSizes[old]
		}
		rule := rules[file]
		lines, haveLines := mergedLines[file]
		var linesBefore int64
		if old := edited[file]; old != "" {
			linesBefore = baseLines[old]
		}
		warns := mergeSizeThresholdFor(rule, guard, size, before, lines, linesBefore, haveLines) != mergeSizeNoThreshold
		// An explicit numeric byte override is the repository owner's choice;
		// it remains authoritative even when the blob has a generated banner.
		if warns && !(rule.kind == ruleBytes && rule.attr == sizeGuardBytesAttr) {
			generatedCandidates = append(generatedCandidates, file)
		}
	}
	if len(generatedCandidates) > 0 {
		var err error
		generated, err = mergeSizeGeneratedFiles(run, top, mergeCommit, generatedCandidates)
		if err != nil {
			return failed("generated-banner check", err)
		}
	}

	var out []implMergeDiagnostic
	for _, file := range checked {
		size, ok := merged[file]
		if !ok {
			// Absent from the merged tree or not a regular blob: nothing to warn.
			continue
		}
		var before int64
		if old := edited[file]; old != "" {
			before = baseSizes[old]
		}
		rule := rules[file]
		if generated[file] {
			continue
		}
		lines, haveLines := mergedLines[file]
		var linesBefore int64
		if old := edited[file]; old != "" {
			linesBefore = baseLines[old]
		}
		switch mergeSizeThresholdFor(rule, guard, size, before, lines, linesBefore, haveLines) {
		case mergeSizeHardThreshold:
			out = append(out, mergeSizeDiagnostic("size_hard_limit", file, size,
				fmt.Sprintf("Edited %s at %s, at or over the %s hard limit; splitting it is recommended.", file, formatSizeBytes(size), formatSizeLimit(guard.Hard))))
		case mergeSizeSoftThreshold:
			if rule.kind == ruleDefault {
				out = append(out, mergeSizeDiagnostic("size_soft_limit", file, size,
					fmt.Sprintf("This change pushed %s past the %s soft limit (now %s); splitting it is recommended.", file, formatSizeLimit(guard.Soft), formatSizeBytes(size))))
			} else {
				out = append(out, mergeSizeDiagnostic("size_soft_limit", file, size,
					fmt.Sprintf("This change pushed %s past its %s limit of %s (now %s); splitting it is recommended.", file, rule.attr, formatSizeLimit(rule.limit), formatSizeBytes(size))))
			}
		case mergeSizeLineThreshold:
			out = append(out, mergeSizeDiagnostic("size_soft_limit", file, size,
				fmt.Sprintf("This change pushed %s past %d lines, its legacy ws-size-guard line limit (now %d lines, %s); splitting it is recommended.", file, rule.limit, lines, formatSizeBytes(size))))
		}
	}
	return out
}

// mergeSizeEditedFiles parses `diff --name-status -z` output into the covered
// files the branch added, modified, or renamed with a content change:
// newPath -> path at the merge base ("" when the branch added the file), plus
// the paths in diff order.
func mergeSizeEditedFiles(diff string, guard mergeSizeGuard) (map[string]string, []string) {
	edited := map[string]string{}
	var order []string
	fields := strings.Split(diff, "\x00")
	for i := 0; i < len(fields); {
		status := fields[i]
		// The runner merges stderr into the output, so a stray Git warning
		// can sit between records; skip any field that is not a status.
		if !validNameStatus(status) {
			i++
			continue
		}
		if status[0] == 'R' {
			if i+2 >= len(fields) {
				break
			}
			oldPath, newPath := fields[i+1], fields[i+2]
			i += 3
			// R100 is a move with no content change: not an edit, so neither
			// rule applies (the soft rule could not fire on equal sizes).
			if status != "R100" && guard.covers(newPath) {
				edited[newPath] = oldPath
				order = append(order, newPath)
			}
			continue
		}
		if i+1 >= len(fields) {
			break
		}
		file := fields[i+1]
		i += 2
		if !guard.covers(file) {
			continue
		}
		if status[0] == 'A' {
			edited[file] = ""
		} else {
			edited[file] = file
		}
		order = append(order, file)
	}
	return edited, order
}

// basePathsOf maps files to their merge-base paths, dropping added files.
func basePathsOf(edited map[string]string, files []string) []string {
	var out []string
	for _, file := range files {
		if old := edited[file]; old != "" {
			out = append(out, old)
		}
	}
	return out
}

func validNameStatus(status string) bool {
	if status != "A" && status != "M" && !strings.HasPrefix(status, "R") {
		return false
	}
	for _, r := range status[1:] {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

func mergeSizeDiagnostic(code, file string, size int64, reason string) implMergeDiagnostic {
	pattern := gitattributesPattern(file)
	return implMergeDiagnostic{
		Code:           code,
		Classification: "advisory",
		Reason:         reason,
		Resolution: fmt.Sprintf("For authored source files, ask the user to choose: "+
			"(1) refactor/split now (if refactoring this project is permitted), "+
			"(2) ignore this warning for now (make no .gitattributes change), "+
			"(3) raise this path's limit in .gitattributes (`%s ws-size-guard-bytes=%dK`, warn again only past that size), or "+
			"(4) silence warnings for this path in .gitattributes (`%s -ws-size-guard-bytes`). "+
			"If this is an auto-generated artifact or frozen test snapshot that was not auto-detected, "+
			"exempt it automatically via .gitattributes (`%s linguist-generated=true` or `%s -ws-size-guard-bytes`) without repeatedly asking the user.",
			pattern, mergeSizeMarginKiB(size), pattern, pattern, pattern),
	}
}

// mergeSizeMarginKiB is the suggested per-path limit for a declined split, in
// KiB: the current size plus 20%, rounded up to a whole KiB.
func mergeSizeMarginKiB(size int64) int64 {
	limit := size + (size+4)/5
	return (limit + 1023) / 1024
}
