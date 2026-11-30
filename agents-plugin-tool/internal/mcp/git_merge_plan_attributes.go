package mcp

import (
	"fmt"
	"strings"
)

type mergePlanDrivers struct {
	defaultMerge string
	merge        map[string]bool
	filters      map[string]string
	renormalize  bool
}

func (g mergePlanGit) drivers() (mergePlanDrivers, error) {
	drivers := mergePlanDrivers{merge: map[string]bool{}, filters: map[string]string{}}
	out, err := g.run("config", "--null", "--list", "--includes")
	if err != nil {
		return drivers, err
	}
	for _, record := range nulPlanFields(out) {
		key, value, _ := strings.Cut(record, "\n")
		switch {
		case key == "merge.default":
			drivers.defaultMerge = value
		case strings.HasPrefix(key, "merge.") && strings.HasSuffix(key, ".driver"):
			drivers.merge[strings.TrimSuffix(strings.TrimPrefix(key, "merge."), ".driver")] = true
		case strings.HasPrefix(key, "filter."):
			for _, suffix := range []string{".clean", ".process", ".smudge"} {
				if strings.HasSuffix(key, suffix) {
					name := strings.TrimSuffix(strings.TrimPrefix(key, "filter."), suffix)
					drivers.filters[name] = key
				}
			}
		}
	}
	out, code, err := g.command(nil, "config", "--bool", "--get", "merge.renormalize")
	if err != nil && code != 1 {
		return drivers, err
	}
	drivers.renormalize = strings.TrimSpace(string(out)) == "true"
	return drivers, nil
}

func (w *mergePlanWork) preparePaths(result mergePlanResult, eligible []int) error {
	// No external driver means no per-pair attribute path discovery. A
	// capability check still runs before using Git's merge implementation.
	if !w.drivers.external() {
		return nil
	}
	for i, idx := range eligible {
		a := result.Branches[idx].OID
		if err := w.collectAttributePaths(result.TargetOID, a); err != nil {
			return err
		}
		for _, other := range eligible[i+1:] {
			if err := w.collectAttributePaths(a, result.Branches[other].OID); err != nil {
				return err
			}
		}
	}
	return nil
}

func (w *mergePlanWork) collectAttributePaths(a, b string) error {
	key := [2]string{a, b}
	if _, found := w.attributeComparisons[key]; found {
		return nil
	}
	bases, err := w.mergeBases(a, b)
	if err != nil {
		return err
	}
	comparison := map[string]struct{}{}
	for _, base := range bases {
		for _, tip := range []string{a, b} {
			paths, err := w.changedPaths(base, tip)
			if err != nil {
				return err
			}
			for _, path := range paths {
				comparison[path] = struct{}{}
			}
		}
	}
	// Recursive virtual merge bases can touch files absent from both tips.
	for i, base := range bases {
		for _, other := range bases[i+1:] {
			if err := w.collectAttributePaths(base, other); err != nil {
				return err
			}
			for _, path := range w.attributeComparisons[[2]string{base, other}] {
				comparison[path] = struct{}{}
			}
		}
	}
	// Git may rename a file to an unused synthesized name during a
	// file/directory conflict, then run a low-level content merge there.
	// The attribute rules for that name cannot be inferred from either tree.
	for _, path := range sortedPlanPaths(comparison) {
		if parent := planPrefixIn(path, comparison); parent != "" {
			return fmt.Errorf("merge preview cannot verify %s for a synthesized conflict path at %q (changed path %q)", w.drivers.externalSettings(), parent, path)
		}
		w.paths[path] = struct{}{}
	}
	w.attributeComparisons[key] = sortedPlanPaths(comparison)
	return nil
}

func (d mergePlanDrivers) external() bool {
	return len(d.merge) > 0 || (d.renormalize && len(d.filters) > 0)
}

func (d mergePlanDrivers) externalSettings() string {
	settings := map[string]struct{}{}
	for name := range d.merge {
		settings["merge."+name+".driver"] = struct{}{}
	}
	if d.renormalize {
		for _, setting := range d.filters {
			settings[setting] = struct{}{}
		}
	}
	return summarizePlanPaths(sortedPlanPaths(settings))
}

func (w *mergePlanWork) checkAttributes(oid string) error {
	checked, ok := w.checkedAttributes[oid]
	if ok && checked == len(w.paths) {
		return nil
	}
	paths := sortedPlanPaths(w.paths)
	input := ""
	if len(paths) > 0 {
		input = strings.Join(paths, "\x00") + "\x00"
	}
	out, _, err := w.git.command(strings.NewReader(input), "--attr-source="+oid, "check-attr", "--all", "-z", "--stdin")
	if err != nil {
		return fmt.Errorf("merge preview requires explicit Git attribute sources (--attr-source): %w", err)
	}
	fields := nulPlanFields(out)
	if len(fields)%3 != 0 {
		return fmt.Errorf("invalid Git check-attr output")
	}
	mergeValues := map[string]string{}
	refusals := map[string]map[string]struct{}{}
	add := func(setting, path string) {
		if refusals[setting] == nil {
			refusals[setting] = map[string]struct{}{}
		}
		refusals[setting][path] = struct{}{}
	}
	for i := 0; i < len(fields); i += 3 {
		path, attr, value := fields[i], fields[i+1], fields[i+2]
		switch attr {
		case "merge":
			mergeValues[path] = value
		case "filter":
			if setting := w.drivers.filters[value]; w.drivers.renormalize && setting != "" {
				add("merge.renormalize with "+setting, path)
			}
		}
	}
	for _, path := range paths {
		name, explicit := mergeValues[path]
		if !explicit {
			name = w.drivers.defaultMerge
		}
		// check-attr prints set/unset exactly like literal driver names
		// with those spellings. Treat a configured ambiguous name as unsafe.
		if w.drivers.merge[name] {
			setting := "merge." + name + ".driver"
			if !explicit {
				setting = "merge.default via " + setting
			}
			add(setting, path)
		}
	}
	if len(refusals) > 0 {
		settings := map[string]struct{}{}
		for setting := range refusals {
			settings[setting] = struct{}{}
		}
		var detail []string
		for _, setting := range sortedPlanPaths(settings) {
			detail = append(detail, fmt.Sprintf("%s for %s", setting, summarizePlanPaths(sortedPlanPaths(refusals[setting]))))
		}
		return fmt.Errorf("merge preview refused external Git commands: %s", strings.Join(detail, "; "))
	}
	w.checkedAttributes[oid] = len(w.paths)
	return nil
}
