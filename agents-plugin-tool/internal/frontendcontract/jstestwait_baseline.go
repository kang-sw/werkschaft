package frontendcontract

import (
	"bufio"
	"fmt"
	"io"
	"path"
	"sort"
	"strconv"
	"strings"
)

// JSTestwaitBaselineEntry is one frozen legacy exception row in
// testdata/jstestwait-baseline.tsv.
type JSTestwaitBaselineEntry struct {
	Site   JSTestwaitSite
	Owner  string
	Reason string
}

// Allowed migration owners for frozen baseline entries.
var jsTestwaitBaselineOwners = map[string]bool{
	"261214-phase1-migration":       true,
	"legacy-js-playwright-burndown": true,
}

// ReadJSTestwaitBaseline parses and strictly validates a 7-column TSV baseline:
//
//	path\tsymbol\trule\tcall\tindex\towner\treason
//
// Blank lines and lines beginning with '#' are ignored.
func ReadJSTestwaitBaseline(r io.Reader) ([]JSTestwaitBaselineEntry, error) {
	scanner := bufio.NewScanner(r)
	// Allow long reason or symbol columns without hitting bufio's 64K cap.
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)

	var entries []JSTestwaitBaselineEntry
	seen := map[string]bool{}
	lineNum := 0

	for scanner.Scan() {
		lineNum++
		line := strings.TrimSuffix(scanner.Text(), "\r")
		if strings.TrimSpace(line) == "" || strings.HasPrefix(line, "#") {
			continue
		}
		fields := strings.Split(line, "\t")
		if len(fields) != 7 {
			return nil, fmt.Errorf("jstestwait-baseline:%d: want 7 tab-separated columns, got %d", lineNum, len(fields))
		}
		relPath, symbol, rule, call, idxStr, owner, reason := fields[0], fields[1], fields[2], fields[3], fields[4], fields[5], fields[6]

		if !isExactModuleRelativePath(relPath) {
			return nil, fmt.Errorf("jstestwait-baseline:%d: path %q must be an exact module-relative slash path without wildcards", lineNum, relPath)
		}
		if strings.TrimSpace(symbol) == "" || strings.ContainsAny(symbol, "*?") {
			return nil, fmt.Errorf("jstestwait-baseline:%d: invalid symbol %q", lineNum, symbol)
		}
		if !validJSTestwaitRules[rule] {
			return nil, fmt.Errorf("jstestwait-baseline:%d: unknown rule %q", lineNum, rule)
		}
		if strings.TrimSpace(call) == "" || strings.ContainsAny(call, "*?") {
			return nil, fmt.Errorf("jstestwait-baseline:%d: invalid call %q", lineNum, call)
		}
		idx, err := strconv.Atoi(idxStr)
		if err != nil || idx < 1 {
			return nil, fmt.Errorf("jstestwait-baseline:%d: index %q must be an integer >= 1", lineNum, idxStr)
		}
		if !jsTestwaitBaselineOwners[owner] {
			return nil, fmt.Errorf("jstestwait-baseline:%d: unknown owner %q", lineNum, owner)
		}
		if strings.TrimSpace(reason) == "" {
			return nil, fmt.Errorf("jstestwait-baseline:%d: missing baseline reason", lineNum)
		}

		site := JSTestwaitSite{
			Path:   relPath,
			Symbol: symbol,
			Rule:   rule,
			Call:   call,
			Index:  idx,
		}
		key := site.Key()
		if seen[key] {
			return nil, fmt.Errorf("jstestwait-baseline:%d: duplicate baseline key: %s", lineNum, key)
		}
		seen[key] = true

		entries = append(entries, JSTestwaitBaselineEntry{
			Site:   site,
			Owner:  owner,
			Reason: reason,
		})
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	return entries, nil
}

func isExactModuleRelativePath(p string) bool {
	if p == "" || strings.TrimSpace(p) != p {
		return false
	}
	if strings.HasPrefix(p, "/") || strings.Contains(p, "\\") || strings.ContainsAny(p, "*?") {
		return false
	}
	if p == "." || p == ".." || strings.HasPrefix(p, "../") || strings.Contains(p, "/../") || strings.HasSuffix(p, "/..") {
		return false
	}
	return path.Clean(p) == p
}

// CheckJSTestwaitRatchet enforces exact matching between scanned violations and
// the frozen baseline: every scan error, duplicate baseline key, unmatched
// violation, and stale/unused baseline row is returned as a failure message.
func CheckJSTestwaitRatchet(scan JSTestwaitScan, baseline []JSTestwaitBaselineEntry) []string {
	errors := append([]string(nil), scan.Errors...)

	remaining := make(map[string]JSTestwaitBaselineEntry, len(baseline))
	for _, entry := range baseline {
		key := entry.Site.Key()
		if _, dup := remaining[key]; dup {
			errors = append(errors, "duplicate jstestwait baseline entry: "+key)
			continue
		}
		remaining[key] = entry
	}

	for _, site := range scan.Sites {
		if site.Kind != "violation" {
			continue
		}
		key := site.Key()
		if _, ok := remaining[key]; ok {
			delete(remaining, key)
		} else {
			errors = append(errors, site.Diagnostic())
		}
	}

	for key := range remaining {
		errors = append(errors, "stale jstestwait baseline entry (remove it): "+key)
	}

	sort.Strings(errors)
	return errors
}
