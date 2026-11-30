package mcp

import (
	"fmt"
	"slices"
	"sort"
	"strings"
)

func (w *mergePlanWork) schedule(result *mergePlanResult, eligible []int, pairs map[[2]int][]string) error {
	sort.SliceStable(eligible, func(i, j int) bool {
		return result.Branches[eligible[i]].ChangedFilesCount < result.Branches[eligible[j]].ChangedFilesCount
	})
	tip := result.TargetOID
	var wave []int
	accepted := map[int]bool{}
	evidence := map[int][]string{}
	pairOnly := map[int]bool{}

	admit := func(idx int, probe mergePlanProbe) error {
		branch := result.Branches[idx]
		next, err := w.simulate(tip, branch.OID, probe.tree)
		if err != nil {
			return fmt.Errorf("simulate integration of %q: %w", branch.Branch, err)
		}
		tip = next
		accepted[idx] = true
		wave = append(wave, idx)
		result.Plan.CleanWave = append(result.Plan.CleanWave, branch.Branch)
		return nil
	}
	waveConflicts := func(idx int) []string {
		set := map[string]struct{}{}
		for _, merged := range wave {
			for _, path := range pairs[pairKey(idx, merged)] {
				set[path] = struct{}{}
			}
		}
		return sortedPlanPaths(set)
	}
	for _, idx := range eligible {
		branch := result.Branches[idx]
		if branch.TargetStatus != "clean" || len(waveConflicts(idx)) > 0 {
			continue
		}
		probe, err := w.probe(tip, tip, branch.OID)
		if err != nil {
			return fmt.Errorf("preview cumulative integration of %q: %w", branch.Branch, err)
		}
		if len(probe.conflicts) == 0 {
			if err := admit(idx, probe); err != nil {
				return err
			}
		}
	}
	// A conflict can disappear after another branch lands. Restart after
	// each admission so final evidence always describes one post-wave tip.
	// Cached previews bound work to one per candidate and simulated tip.
	for {
		admitted := false
		for _, idx := range eligible {
			if accepted[idx] {
				continue
			}
			branch := result.Branches[idx]
			probe, err := w.probe(tip, tip, branch.OID)
			if err != nil {
				return fmt.Errorf("preview post-wave integration of %q: %w", branch.Branch, err)
			}
			evidence[idx] = probe.conflicts
			pairOnly[idx] = false
			if len(probe.conflicts) > 0 {
				continue
			}
			if files := waveConflicts(idx); len(files) > 0 {
				evidence[idx] = files
				pairOnly[idx] = true
				continue
			}
			if err := admit(idx, probe); err != nil {
				return err
			}
			delete(evidence, idx)
			admitted = true
			break
		}
		if !admitted {
			break
		}
	}

	postWaveChanges := map[int][]string{}
	for idx := range evidence {
		branch := result.Branches[idx]
		bases, err := w.mergeBases(tip, branch.OID)
		if err != nil {
			return err
		}
		for _, base := range bases {
			paths, err := w.changedPaths(base, branch.OID)
			if err != nil {
				return err
			}
			postWaveChanges[idx] = append(postWaveChanges[idx], paths...)
		}
	}
	result.Plan.Clusters = mergePlanClusters(result.Branches, pairs, evidence, pairOnly, postWaveChanges)
	return nil
}

func mergePlanClusters(branches []mergePlanBranch, pairs map[[2]int][]string, evidence map[int][]string, pairOnly map[int]bool, postWaveChanges map[int][]string) []mergePlanCluster {
	pending := make([]int, 0, len(evidence))
	for idx := range evidence {
		pending = append(pending, idx)
	}
	sort.Slice(pending, func(i, j int) bool { return branches[pending[i]].Branch < branches[pending[j]].Branch })
	visited := map[int]bool{}
	clusters := []mergePlanCluster{}
	repairPaths := []map[string]struct{}{}
	for _, start := range pending {
		if visited[start] {
			continue
		}
		group := []int{start}
		visited[start] = true
		for i := 0; i < len(group); i++ {
			a := group[i]
			for _, b := range pending {
				if visited[b] || pairOnly[a] || pairOnly[b] {
					continue
				}
				if len(pairs[pairKey(a, b)]) > 0 || sharePlanPaths(evidence[a], evidence[b]) {
					visited[b] = true
					group = append(group, b)
				}
			}
		}
		cluster := mergePlanCluster{ID: fmt.Sprintf("cluster-%d", len(clusters)+1), ParallelSafeWith: []string{}}
		conflicts := map[string]struct{}{}
		touched := map[string]struct{}{}
		for _, idx := range group {
			branch := branches[idx]
			cluster.Branches = append(cluster.Branches, branch.Branch)
			for _, path := range branch.changed {
				touched[path] = struct{}{}
			}
			for _, path := range postWaveChanges[idx] {
				touched[path] = struct{}{}
			}
			for _, path := range evidence[idx] {
				conflicts[path] = struct{}{}
				touched[path] = struct{}{}
			}
		}
		for i, a := range group {
			for _, b := range group[i+1:] {
				for _, path := range pairs[pairKey(a, b)] {
					conflicts[path] = struct{}{}
					touched[path] = struct{}{}
				}
			}
		}
		if pairOnly[start] {
			// A successful cumulative probe supplies no repair evidence.
			// Leave concurrency unknown until the lead replans on the real tip.
			touched = nil
		}
		sort.Strings(cluster.Branches)
		cluster.ConflictFiles = sortedPlanPaths(conflicts)
		sort.Slice(group, func(i, j int) bool {
			a, b := group[i], group[j]
			if len(evidence[a]) != len(evidence[b]) {
				return len(evidence[a]) < len(evidence[b])
			}
			return branches[a].Branch < branches[b].Branch
		})
		for _, idx := range group {
			cluster.RecommendedOrder = append(cluster.RecommendedOrder, branches[idx].Branch)
		}
		clusters = append(clusters, cluster)
		repairPaths = append(repairPaths, touched)
	}
	for i := range clusters {
		for j := i + 1; j < len(clusters); j++ {
			if repairPaths[i] != nil && repairPaths[j] != nil && independentPlanPaths(repairPaths[i], repairPaths[j]) {
				clusters[i].ParallelSafeWith = append(clusters[i].ParallelSafeWith, clusters[j].ID)
				clusters[j].ParallelSafeWith = append(clusters[j].ParallelSafeWith, clusters[i].ID)
			}
		}
	}
	return clusters
}

func sharePlanPaths(a, b []string) bool {
	for _, path := range a {
		if _, found := slices.BinarySearch(b, path); found {
			return true
		}
	}
	return false
}

func independentPlanPaths(a, b map[string]struct{}) bool {
	// A file/directory collision may have no identical path on both sides.
	for path := range a {
		if _, same := b[path]; same || planPrefixIn(path, b) != "" {
			return false
		}
	}
	for path := range b {
		if planPrefixIn(path, a) != "" {
			return false
		}
	}
	return true
}

func planPrefixIn(path string, paths map[string]struct{}) string {
	for {
		separator := strings.LastIndexByte(path, '/')
		if separator < 0 {
			return ""
		}
		path = path[:separator]
		if _, found := paths[path]; found {
			return path
		}
	}
}
