package wsdoc

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"

	"golang.org/x/text/unicode/norm"

	"github.com/kang-sw/devenv/internal/wsrsrc"
)

func ProjectTree(root string) (string, error) {
	return ProjectTreeEnv(root, nil)
}

// ProjectTreeEnv is ProjectTree with git run on env (see gitCommand).
func ProjectTreeEnv(root string, env []string) (string, error) {
	aiDocs := filepath.Join(root, "ai-docs")
	info, err := os.Stat(aiDocs)
	if err != nil {
		return "", fmt.Errorf("ai-docs not found: %w", err)
	}
	if !info.IsDir() {
		return "", fmt.Errorf("ai-docs is not a directory: %s", aiDocs)
	}

	var b strings.Builder
	ignored := gitIgnoreMatcher(env, root)
	renderAIDocs(&b, root, aiDocs, ignored)
	b.WriteString("\n\n")
	if isDir(filepath.Join(aiDocs, "tickets")) {
		if err := renderTickets(&b, root); err != nil {
			return "", err
		}
	}
	return strings.TrimRight(b.String(), "\n") + "\n", nil
}

// ReadInfra returns an infra document body by bare stem, loaded from the rsrc
// tree in the daemon's build-owned package. Path-escaping
// names are rejected so callers cannot read outside the rsrc root.
func ReadInfra(name string) (string, error) {
	return ReadInfraForPackage(name, os.Getenv("WS_MCP_NAMESPACE"))
}

// ReadInfraForPackage selects build-owned infra for a connection's package.
func ReadInfraForPackage(name, namespace string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return "", fmt.Errorf("infra document name is required")
	}
	stem := strings.TrimSuffix(name, ".md")
	if stem == "" || stem == "." || stem == ".." ||
		strings.ContainsAny(stem, `/\`) || strings.Contains(stem, "..") {
		return "", fmt.Errorf("infra document name must be a bare filename or stem")
	}
	if wsrsrc.BootstrapTemplatePath(stem) != "" {
		return wsrsrc.ReadBootstrapTemplate(namespace, stem)
	}
	root, err := wsrsrc.PackageResources(namespace)
	if err != nil {
		return "", fmt.Errorf("resolve rsrc root: %w", err)
	}
	pb, err := wsrsrc.LoadFS(root, stem, "", "", nil)
	if err != nil {
		return "", fmt.Errorf("%w; bootstrap templates: lead-bootstrap-agents-template, lead-bootstrap-workflow", err)
	}
	return pb.Body, nil
}

// Test seams: every git spawn of the project-tree walk and every directory
// listing of sortedEntries go through these.
var (
	projectTreeGitCommand = gitCommand
	// sortedEntriesReadDir intercepts every sortedEntries caller, including
	// scanStatusDir (tickets_cache.go:114).
	sortedEntriesReadDir = os.ReadDir
	// projectTreeGOOS is runtime.GOOS behind a seam so the darwin-only
	// precompose decision is testable on any OS.
	projectTreeGOOS = runtime.GOOS
)

type treeNode struct {
	name     string
	path     string
	isDir    bool
	hidden   bool
	children []*treeNode
}

// renderAIDocs walks ai-docs breadth-first by depth so each depth level costs
// one batched ignore check; ignored directories are never listed. The output
// is rendered depth-first in sortedEntries order.
func renderAIDocs(b *strings.Builder, repoRoot, aiDocs string, ignored func([]string) map[string]bool) {
	b.WriteString("ai-docs/\n")

	var level []*treeNode
	for _, entry := range sortedEntries(aiDocs) {
		name := entry.Name()
		if strings.HasPrefix(name, ".") || name == "tickets" {
			continue
		}
		level = append(level, &treeNode{name: name, path: filepath.Join(aiDocs, name), isDir: entry.IsDir()})
	}
	top := level

	for len(level) > 0 {
		rels := make([]string, 0, len(level))
		relOf := make([]string, len(level))
		for i, n := range level {
			rel, err := filepath.Rel(repoRoot, n.path)
			if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
				continue
			}
			relOf[i] = filepath.ToSlash(rel)
			rels = append(rels, relOf[i])
		}
		var hidden map[string]bool
		if len(rels) > 0 {
			hidden = ignored(rels)
		}

		var next []*treeNode
		for i, n := range level {
			if relOf[i] != "" && hidden[relOf[i]] {
				n.hidden = true
				continue
			}
			if !n.isDir {
				continue
			}
			for _, entry := range sortedEntries(n.path) {
				child := &treeNode{name: entry.Name(), path: filepath.Join(n.path, entry.Name()), isDir: entry.IsDir()}
				n.children = append(n.children, child)
				next = append(next, child)
			}
		}
		level = next
	}

	var render func(nodes []*treeNode, indent int)
	render = func(nodes []*treeNode, indent int) {
		prefix := strings.Repeat("  ", indent)
		for _, n := range nodes {
			if n.hidden {
				continue
			}
			if n.isDir {
				fmt.Fprintf(b, "%s%s/\n", prefix, n.name)
				render(n.children, indent+1)
			} else {
				fmt.Fprintf(b, "%s%s\n", prefix, n.name)
			}
		}
	}
	render(top, 1)
}

// gitIgnoreMatcher returns a batch ignore check over root-relative slash paths.
// One `check-ignore -z --stdin` runs per call (exit 0: parse the ignored set;
// exit 1: nothing ignored). Any other failure falls back to per-path probes
// over that call's candidates only; a failed probe counts as not ignored.
func gitIgnoreMatcher(env []string, repoRoot string) func([]string) map[string]bool {
	if err := projectTreeGitCommand(env, repoRoot, "rev-parse", "--is-inside-work-tree").Run(); err != nil {
		return func([]string) map[string]bool { return nil }
	}
	// precompose is resolved lazily, at most once per matcher.
	var precomposeKnown, precompose bool
	return func(paths []string) map[string]bool {
		if len(paths) == 0 {
			return nil
		}
		if projectTreeGOOS == "darwin" && !precomposeKnown && anyNotNFC(paths) {
			precomposeKnown = true
			out, err := projectTreeGitCommand(env, repoRoot, "config", "--type=bool", "core.precomposeunicode").Output()
			precompose = err == nil && strings.TrimSpace(string(out)) == "true"
		}
		send, origins := paths, map[string][]string(nil)
		if precompose {
			send, origins = precomposeStdinPaths(paths)
		}
		cmd := projectTreeGitCommand(env, repoRoot, "check-ignore", "-z", "--stdin")
		cmd.Stdin = strings.NewReader(strings.Join(send, "\x00") + "\x00")
		var stdout bytes.Buffer
		cmd.Stdout = &stdout
		err := cmd.Run()
		set := map[string]bool{}
		if err == nil {
			for _, p := range strings.Split(stdout.String(), "\x00") {
				if p != "" {
					markIgnored(set, p, origins)
				}
			}
			return set
		}
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) && exitErr.ExitCode() == 1 {
			return set
		}
		for _, rel := range paths {
			if projectTreeGitCommand(env, repoRoot, "check-ignore", "-q", "--", rel).Run() == nil {
				set[rel] = true
			}
		}
		return set
	}
}

func anyNotNFC(paths []string) bool {
	for _, p := range paths {
		if norm.NFC.String(p) != p {
			return true
		}
	}
	return false
}

// precomposeStdinPaths returns the NFC forms to send on stdin plus a map from
// each NFC form back to every original path that produced it. On macOS with
// core.precomposeunicode=true git precomposes argv (so the legacy per-path
// `check-ignore -- <rel>` matched NFC patterns against NFD names) but does
// not precompose --stdin paths, so the batch must do it itself. NFC
// approximates git's iconv UTF-8-MAC precomposition.
func precomposeStdinPaths(paths []string) ([]string, map[string][]string) {
	origins := make(map[string][]string, len(paths))
	send := make([]string, 0, len(paths))
	for _, p := range paths {
		n := norm.NFC.String(p)
		if _, seen := origins[n]; !seen {
			send = append(send, n)
		}
		origins[n] = append(origins[n], p)
	}
	return send, origins
}

// markIgnored records an echoed path under every original rel it stands for.
// A nil origins map (no precompose) means the echo is the original verbatim.
func markIgnored(set map[string]bool, echoed string, origins map[string][]string) {
	if origins == nil {
		set[echoed] = true
		return
	}
	for _, o := range origins[echoed] {
		set[o] = true
	}
}

// renderTickets renders the whole ticket backlog as a single parent-nested
// tree, each node labeled `status/stem` and nested under its `parent:` like a
// filesystem. `related:` edges are not rendered here — they stay reachable
// on-demand via tickets_query. A `.done`/`.dropped` node renders only as a
// dead-parent anchor for a live (idea/todo/ready) descendant; a fully-dead
// subtree (including a placeholder root for a missing parent) is omitted
// entirely. Cycle guard: a malformed `parent:` cycle degrades every node on
// the cycle to a flat root rather than hanging or erroring.
//
// Only the live status directories are scanned. Dead anchors are resolved
// lazily: each `parent:` stem that is not already known is probed by exact
// path in .done then .dropped (live > .done > .dropped), and a hit's own
// parent is probed next, so a multi-hop dead ancestor chain resolves without
// ever listing or reading the archive directories.
func renderTickets(b *strings.Builder, root string) error {
	b.WriteString("tickets:\n")
	tickets, err := scanTickets(root, ticketScanOptions{})
	if err != nil {
		return err
	}

	// byStem: one entry per stem, first occurrence wins. scanTickets sorts by
	// ticketStatusRank, so a duplicate stem across status directories (an
	// abnormal board) keeps its most-open copy defensively, without crashing.
	byStem := map[string]TicketInfo{}
	order := make([]string, 0, len(tickets))
	for _, ticket := range tickets {
		if _, seen := byStem[ticket.Stem]; seen {
			continue
		}
		byStem[ticket.Stem] = ticket
		order = append(order, ticket.Stem)
	}
	if err := resolveArchiveParents(root, byStem, &order); err != nil {
		return err
	}

	forcedRoot := renderTicketsCycleGuard(byStem, order)

	children := map[string][]string{}
	placeholders := map[string]string{} // placeholder key ("?"+stem) -> missing stem
	rootSet := map[string]bool{}
	for _, stem := range order {
		parent := strings.TrimSpace(byStem[stem].Parent)
		switch {
		case forcedRoot[stem] || parent == "":
			rootSet[stem] = true
		default:
			if _, ok := byStem[parent]; ok {
				children[parent] = append(children[parent], stem)
				continue
			}
			key := "?" + parent
			if _, exists := placeholders[key]; !exists {
				placeholders[key] = parent
				rootSet[key] = true
			}
			children[key] = append(children[key], stem)
		}
	}
	roots := make([]string, 0, len(rootSet))
	for key := range rootSet {
		roots = append(roots, key)
	}
	sort.Strings(roots)

	memo := map[string]bool{}
	var shouldRender func(key string) bool
	shouldRender = func(key string) bool {
		if v, ok := memo[key]; ok {
			return v
		}
		memo[key] = false // guard: the tree is acyclic by construction
		result := false
		if _, isPlaceholder := placeholders[key]; !isPlaceholder && isLiveStatus(byStem[key].Status) {
			result = true
		} else {
			for _, child := range children[key] {
				if shouldRender(child) {
					result = true
					break
				}
			}
		}
		memo[key] = result
		return result
	}

	printed := false
	var render func(key string, depth int)
	render = func(key string, depth int) {
		if !shouldRender(key) {
			return
		}
		label := renderTicketsLabel(key, byStem, placeholders)
		fmt.Fprintf(b, "%s%s\n", strings.Repeat("  ", depth), label)
		printed = true
		childs := append([]string(nil), children[key]...)
		sort.Strings(childs)
		for _, child := range childs {
			render(child, depth+1)
		}
	}
	for _, key := range roots {
		render(key, 1)
	}
	if !printed {
		b.WriteString("  (none)\n")
	}
	return nil
}

// resolveArchiveParents walks order (growing it as anchors are found) and
// probes every unknown parent stem once. Each hit joins byStem/order so its
// own parent is resolved in turn (multi-hop); the visited set also ends
// parent cycles through the archive.
func resolveArchiveParents(root string, byStem map[string]TicketInfo, order *[]string) error {
	probed := map[string]bool{}
	for i := 0; i < len(*order); i++ {
		parent := strings.TrimSpace(byStem[(*order)[i]].Parent)
		if parent == "" || probed[parent] {
			continue
		}
		if _, known := byStem[parent]; known {
			continue
		}
		probed[parent] = true
		info, ok, err := probeArchiveTicket(root, parent)
		if err != nil {
			return err
		}
		if ok {
			byStem[parent] = info
			*order = append(*order, parent)
		}
	}
	return nil
}

// probeArchiveTicket looks up one stem as .done then .dropped by exact path.
// A stem that could escape the status directory is unresolved without
// touching the filesystem. Every lstat error leaves the stem unresolved (the
// parent renders as a `?` placeholder) because a hostile or odd name — NUL,
// ENOTDIR, a Windows invalid-name error — must not fail the whole tree; only
// a read error on a confirmed regular file or symlink is returned, as the
// full scan did.
func probeArchiveTicket(root, stem string) (TicketInfo, bool, error) {
	if strings.ContainsAny(stem, `/\`) || stem == "." || stem == ".." {
		return TicketInfo{}, false, nil
	}
	// ticketMapClosedDirs order is the live > .done > .dropped precedence.
	for _, dir := range ticketMapClosedDirs {
		path := filepath.Join(root, "ai-docs", "tickets", dir, stem+ticketFileSuffix)
		stat, err := lstatTicketFile(path)
		if err != nil || stat.IsDir() || (!stat.Mode().IsRegular() && stat.Mode()&fs.ModeSymlink == 0) {
			continue
		}
		raw, err := readTicketFile(path)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return TicketInfo{}, false, err
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return TicketInfo{}, false, err
		}
		return readTicketFromBytes(filepath.ToSlash(rel), dir, string(raw)), true, nil
	}
	return TicketInfo{}, false, nil
}

// renderTicketsCycleGuard runs a three-color (white/gray/black) walk over
// byStem's functional `parent:` graph (at most one outgoing edge per node) and
// returns the set of stems that must render as flat roots because they sit on
// a `parent:` cycle. A gray stem is on the current walk's path; hitting a gray
// stem again means every stem from that position to the end of the path is
// part of the cycle and becomes a forced root. Hitting an unresolved parent or
// an already-black stem ends the walk normally (no forced roots on that path).
func renderTicketsCycleGuard(byStem map[string]TicketInfo, order []string) map[string]bool {
	const (
		white = iota
		gray
		black
	)
	color := map[string]int{}
	forcedRoot := map[string]bool{}

	for _, start := range order {
		if color[start] != white {
			continue
		}
		var path []string
		current := start
		for {
			color[current] = gray
			path = append(path, current)
			parent := strings.TrimSpace(byStem[current].Parent)
			if parent == "" {
				break
			}
			if _, ok := byStem[parent]; !ok {
				break
			}
			switch color[parent] {
			case white:
				current = parent
				continue
			case gray:
				for i, stem := range path {
					if stem == parent {
						for _, cycleStem := range path[i:] {
							forcedRoot[cycleStem] = true
						}
						break
					}
				}
			}
			// black (already resolved by an earlier walk) or gray (cycle,
			// handled above): stop extending this path either way.
			break
		}
		for _, stem := range path {
			color[stem] = black
		}
	}
	return forcedRoot
}

func isLiveStatus(status string) bool {
	return status == "idea" || status == "todo" || status == "ready"
}

func renderTicketsLabel(key string, byStem map[string]TicketInfo, placeholders map[string]string) string {
	if missing, ok := placeholders[key]; ok {
		return "?/" + missing
	}
	ticket := byStem[key]
	return strings.TrimPrefix(ticket.Status, ".") + "/" + ticket.Stem
}

func sortedEntries(root string) []os.DirEntry {
	entries, err := sortedEntriesReadDir(root)
	if err != nil {
		return nil
	}
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].IsDir() != entries[j].IsDir() {
			return entries[i].IsDir()
		}
		return entries[i].Name() < entries[j].Name()
	})
	return entries
}

func isDir(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}
