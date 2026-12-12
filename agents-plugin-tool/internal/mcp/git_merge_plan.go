package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"
)

const mergePlanLimit = 32

type mergePlanRequest struct {
	target   string
	branches []string
	overlaps bool
	json     bool
}

type mergePlanBranch struct {
	Branch            string   `json:"branch"`
	OID               string   `json:"oid"`
	MergeBase         string   `json:"merge_base"`
	ChangedFilesCount int      `json:"changed_files_count"`
	TargetStatus      string   `json:"target_status"`
	TargetConflicts   []string `json:"target_conflicts"`
	TargetOverlaps    []string `json:"target_overlaps"`
	changed           []string
}

type mergePlanPairConflict struct {
	A     string   `json:"a"`
	B     string   `json:"b"`
	Files []string `json:"conflict_files"`
}

type mergePlanPairOverlap struct {
	A     string   `json:"a"`
	B     string   `json:"b"`
	Files []string `json:"shared_files"`
}

type mergePlanCluster struct {
	ID               string   `json:"cluster_id"`
	Branches         []string `json:"branches"`
	ConflictFiles    []string `json:"conflict_files"`
	ParallelSafeWith []string `json:"parallel_safe_with"`
	RecommendedOrder []string `json:"recommended_order"`
}

type mergePlanSkip struct {
	Branch string `json:"branch"`
	Reason string `json:"reason"`
}

type mergePlanSchedule struct {
	CleanWave []string           `json:"clean_wave"`
	Clusters  []mergePlanCluster `json:"conflict_clusters"`
	Skipped   []mergePlanSkip    `json:"skipped"`
}

type mergePlanDiagnostics struct {
	ElapsedMS      int64 `json:"elapsed_ms"`
	MergeTreeCalls int   `json:"merge_tree_calls"`
}

type mergePlanResult struct {
	Target            string                  `json:"target"`
	TargetOID         string                  `json:"target_oid"`
	Branches          []mergePlanBranch       `json:"branches"`
	PairwiseConflicts []mergePlanPairConflict `json:"pairwise_conflicts"`
	PairwiseOverlaps  []mergePlanPairOverlap  `json:"pairwise_overlaps"`
	Plan              mergePlanSchedule       `json:"plan"`
	Diagnostics       mergePlanDiagnostics    `json:"diagnostics"`
}

func decodeMergePlan(args map[string]any) (mergePlanRequest, error) {
	req := mergePlanRequest{overlaps: true}
	items, ok := args["branches"].([]any)
	if !ok || len(items) == 0 || len(items) > mergePlanLimit {
		return req, fmt.Errorf("branches must contain 1–%d local branch names", mergePlanLimit)
	}
	seen := map[string]bool{}
	for _, item := range items {
		branch, ok := item.(string)
		if !ok || branch == "" || strings.HasPrefix(branch, "-") {
			return req, fmt.Errorf("branches must contain local branch names, got %q", item)
		}
		if seen[branch] {
			return req, fmt.Errorf("duplicate source branch %q", branch)
		}
		seen[branch] = true
		req.branches = append(req.branches, branch)
	}
	if target, exists := args["target"]; exists {
		req.target, ok = target.(string)
		if !ok || req.target == "" || strings.HasPrefix(req.target, "-") {
			return req, fmt.Errorf("target must be a local branch name")
		}
	}
	if overlaps, exists := args["check_overlaps"]; exists {
		req.overlaps, ok = overlaps.(bool)
		if !ok {
			return req, fmt.Errorf("check_overlaps must be a boolean")
		}
	}
	if format, exists := args["format"]; exists {
		switch format {
		case "json":
			req.json = true
		case "text":
		default:
			return req, fmt.Errorf("format must be text or json")
		}
	}
	return req, nil
}

func (s *Server) handleGitMergePlan(ctx context.Context, id json.RawMessage, args, meta map[string]any) response {
	root, err := s.resolveToolRoot(args, meta)
	if err != nil {
		return toolTextResponse(id, "", err)
	}
	req, err := decodeMergePlan(args)
	if err != nil {
		return toolTextResponse(id, "", err)
	}
	result, err := planGitMerges(ctx, root, s.environ(), req)
	if req.json {
		return toolJSONResponse(id, result, err)
	}
	if err != nil {
		return toolTextResponse(id, "", err)
	}
	return toolTextResponse(id, formatMergePlan(result), nil)
}

type mergePlanComparison struct {
	left, right string
	attr        string
}

type mergePlanProbe struct {
	tree      string
	conflicts []string
}

type mergePlanWork struct {
	git                  mergePlanGit
	drivers              mergePlanDrivers
	paths                map[string]struct{}
	checkedAttributes    map[string]int
	attributeComparisons map[[2]string][]string
	probes               map[mergePlanComparison]mergePlanProbe
	diffs                map[[2]string][]string
	bases                map[[2]string][]string
	calls                int
}

func planGitMerges(ctx context.Context, root string, env []string, req mergePlanRequest) (result mergePlanResult, err error) {
	start := time.Now()
	git, err := newMergePlanGit(ctx, root, env)
	if err != nil {
		return result, err
	}
	target, refs, err := git.snapshot(req)
	if err != nil {
		return result, err
	}
	missingReasons := map[string]string{}
	for _, name := range req.branches {
		if refs[name] == "" {
			missingReasons[name] = git.missingBranchReason(name)
		}
	}
	tips := map[string]struct{}{}
	for _, oid := range refs {
		tips[oid] = struct{}{}
	}
	git, cleanup, err := git.scratch(refs[target], tips)
	if err != nil {
		return result, err
	}
	defer func() {
		if cleanupErr := cleanup(); cleanupErr != nil {
			err = fmt.Errorf("remove merge-plan scratch objects: %w (plan error: %v)", cleanupErr, err)
		}
	}()
	drivers, err := git.drivers()
	if err != nil {
		return result, err
	}
	work := mergePlanWork{
		git: git, drivers: drivers, paths: map[string]struct{}{},
		checkedAttributes: map[string]int{}, attributeComparisons: map[[2]string][]string{},
		probes: map[mergePlanComparison]mergePlanProbe{},
		diffs:  map[[2]string][]string{}, bases: map[[2]string][]string{},
	}
	result = mergePlanResult{
		Target: target, TargetOID: refs[target], Branches: []mergePlanBranch{},
		PairwiseConflicts: []mergePlanPairConflict{}, PairwiseOverlaps: []mergePlanPairOverlap{},
		Plan: mergePlanSchedule{CleanWave: []string{}, Clusters: []mergePlanCluster{}, Skipped: []mergePlanSkip{}},
	}
	if err := work.build(&result, req, refs, missingReasons); err != nil {
		return result, err
	}
	result.Diagnostics = mergePlanDiagnostics{time.Since(start).Milliseconds(), work.calls}
	return result, nil
}

func (w *mergePlanWork) build(result *mergePlanResult, req mergePlanRequest, refs map[string]string, missingReasons map[string]string) error {
	var eligible []int
	for _, name := range req.branches {
		branch := mergePlanBranch{Branch: name, OID: refs[name], TargetConflicts: []string{}, TargetOverlaps: []string{}}
		switch root, stem, ok := parseImplBranchRoot(name); {
		case branch.OID == "":
			branch.TargetStatus = "missing"
		case strings.HasPrefix(name, "impl/") && (!ok || stem == "" || root != result.Target):
			branch.TargetStatus = "target_mismatch"
		default:
			bases, err := w.mergeBases(result.TargetOID, branch.OID)
			if err != nil {
				return fmt.Errorf("compare %q to %q: %w", name, result.Target, err)
			}
			branch.MergeBase = bases[0]
			if branch.MergeBase == branch.OID {
				branch.TargetStatus = "already_merged"
				break
			}
			branch.changed, err = w.changedPaths(branch.MergeBase, branch.OID)
			if err != nil {
				return err
			}
			branch.ChangedFilesCount = len(branch.changed)
			eligible = append(eligible, len(result.Branches))
		}
		if branch.TargetStatus != "" {
			reason := branch.TargetStatus
			if branch.TargetStatus == "missing" {
				if hint := missingReasons[name]; hint != "" {
					reason = hint
				}
			}
			result.Plan.Skipped = append(result.Plan.Skipped, mergePlanSkip{name, reason})
		}
		result.Branches = append(result.Branches, branch)
	}

	sort.Slice(eligible, func(i, j int) bool { return result.Branches[eligible[i]].Branch < result.Branches[eligible[j]].Branch })
	if err := w.preparePaths(*result, eligible); err != nil {
		return err
	}
	if err := w.checkAttributes(result.TargetOID); err != nil {
		return err
	}

	pairs := map[[2]int][]string{}
	for i, idx := range eligible {
		branch := &result.Branches[idx]
		probe, err := w.probe(result.TargetOID, result.TargetOID, branch.OID)
		if err != nil {
			return fmt.Errorf("preview %q into %q: %w", branch.Branch, result.Target, err)
		}
		branch.TargetConflicts = probe.conflicts
		branch.TargetStatus = "clean"
		if len(probe.conflicts) > 0 {
			branch.TargetStatus = "conflict"
		}
		if req.overlaps {
			branch.TargetOverlaps, err = w.overlaps(result.TargetOID, branch.OID, probe.conflicts)
			if err != nil {
				return err
			}
		}

		for _, other := range eligible[i+1:] {
			b := result.Branches[other]
			probe, err := w.probe(result.TargetOID, branch.OID, b.OID)
			if err != nil {
				return fmt.Errorf("preview pair %q and %q: %w", branch.Branch, b.Branch, err)
			}
			if len(probe.conflicts) > 0 {
				pairs[pairKey(idx, other)] = probe.conflicts
				result.PairwiseConflicts = append(result.PairwiseConflicts, mergePlanPairConflict{branch.Branch, b.Branch, probe.conflicts})
			}
			if req.overlaps {
				files, err := w.overlaps(branch.OID, b.OID, probe.conflicts)
				if err != nil {
					return err
				}
				if len(files) > 0 {
					result.PairwiseOverlaps = append(result.PairwiseOverlaps, mergePlanPairOverlap{branch.Branch, b.Branch, files})
				}
			}
		}
	}
	return w.schedule(result, eligible, pairs)
}

func pairKey(a, b int) [2]int { return [2]int{min(a, b), max(a, b)} }

func (w *mergePlanWork) overlaps(left, right string, conflicts []string) ([]string, error) {
	bases, err := w.mergeBases(left, right)
	if err != nil {
		return nil, err
	}
	a, err := w.changedPaths(bases[0], left)
	if err != nil {
		return nil, err
	}
	b, err := w.changedPaths(bases[0], right)
	if err != nil {
		return nil, err
	}
	shared := []string{}
	for _, path := range a {
		if _, found := slices.BinarySearch(b, path); found {
			if _, conflicted := slices.BinarySearch(conflicts, path); !conflicted {
				shared = append(shared, path)
			}
		}
	}
	return shared, nil
}

func formatMergePlan(result mergePlanResult) string {
	var out strings.Builder
	fmt.Fprintf(&out, "Target %s (%s)\n", result.Target, result.TargetOID)
	fmt.Fprintf(&out, "Clean wave: %s\n", strings.Join(result.Plan.CleanWave, ", "))
	for _, c := range result.Plan.Clusters {
		fmt.Fprintf(&out, "%s: %s · %s", c.ID, strings.Join(c.RecommendedOrder, ", "), summarizePlanPaths(c.ConflictFiles))
		if len(c.ParallelSafeWith) > 0 {
			fmt.Fprintf(&out, " · safe with %s", strings.Join(c.ParallelSafeWith, ", "))
		}
		out.WriteByte('\n')
	}
	for _, b := range result.Branches {
		if len(b.TargetOverlaps) > 0 {
			fmt.Fprintf(&out, "%s overlaps target: %s\n", b.Branch, summarizePlanPaths(b.TargetOverlaps))
		}
	}
	if n := len(result.PairwiseOverlaps); n > 0 {
		fmt.Fprintf(&out, "Pairwise overlap hints (%d): ", n)
		for i, pair := range result.PairwiseOverlaps[:min(n, 3)] {
			if i > 0 {
				out.WriteString("; ")
			}
			fmt.Fprintf(&out, "%s + %s: %s", pair.A, pair.B, summarizePlanPaths(pair.Files))
		}
		if n > 3 {
			out.WriteString("; use JSON for remaining pairs")
		}
		out.WriteByte('\n')
	}
	for _, skip := range result.Plan.Skipped {
		fmt.Fprintf(&out, "Skipped %s: %s\n", skip.Branch, skip.Reason)
	}
	return strings.TrimSuffix(out.String(), "\n")
}

func summarizePlanPaths(paths []string) string {
	quoted := make([]string, 0, min(len(paths), 3))
	for _, path := range paths[:min(len(paths), 3)] {
		quoted = append(quoted, fmt.Sprintf("%q", path))
	}
	if n := len(paths) - len(quoted); n > 0 {
		quoted = append(quoted, fmt.Sprintf("+%d more", n))
	}
	return strings.Join(quoted, ", ")
}
