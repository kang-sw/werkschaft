package wswhiteboard

import "fmt"

type chartSnapshotInput struct {
	data map[string]any
}

type chartSnapshotView struct {
	data     *chartSnapshotInput
	lookups  []*chartSnapshotInput
	children []*chartSnapshotView
	repeat   int
	facet    bool
}

func chartSnapshotGenerator(data map[string]any) bool {
	for _, key := range []string{"sequence", "graticule", "sphere"} {
		if _, ok := data[key]; ok {
			return true
		}
	}
	return false
}

func validateChartSnapshotData(value any) error {
	if value == nil {
		return nil
	}
	data, ok := value.(map[string]any)
	if !ok {
		return fmt.Errorf("chart data must be an object")
	}
	if name, exists := data["name"]; exists {
		if _, ok := name.(string); !ok {
			return fmt.Errorf("data.name must be a string")
		}
	}
	if value := data["format"]; value != nil {
		format, ok := value.(map[string]any)
		if !ok {
			return fmt.Errorf("data.format must be a static object")
		}
		if _, exists := format["signal"]; exists {
			return fmt.Errorf("data.format must be a static object")
		}
		for _, key := range []string{"type", "property", "feature", "mesh"} {
			if value, exists := format[key]; exists {
				if _, ok := value.(string); !ok {
					if key == "feature" || key == "mesh" {
						return fmt.Errorf("data.format requires a static feature or mesh")
					}
					return fmt.Errorf("data.format.%s must be a static string", key)
				}
			}
		}
	}
	kinds := 0
	for _, key := range []string{"values", "sequence", "sphere", "graticule"} {
		if _, exists := data[key]; exists {
			kinds++
		}
	}
	if kinds > 1 {
		return fmt.Errorf("ambiguous chart data source")
	}
	return nil
}

// Saturate rather than overflowing before the expanded-view budget check.
func chartSnapshotProduct(a, b int) int {
	if a == 0 || b == 0 {
		return 0
	}
	if a > chartMaxRows || b > chartMaxRows || a > chartMaxRows/b {
		return chartMaxRows + 1
	}
	return a * b
}

func chartSnapshotRepeatCount(value any) int {
	fieldsCount := func(value any) int {
		fields, ok := value.([]any)
		if !ok {
			return 0
		}
		for _, field := range fields {
			if _, ok := field.(string); !ok {
				return 0
			}
		}
		return len(fields)
	}
	if _, ok := value.([]any); ok {
		return fieldsCount(value)
	}
	repeat, ok := value.(map[string]any)
	if !ok || len(repeat) == 0 {
		return 0
	}
	count := 1
	for key, fields := range repeat {
		if key != "row" && key != "column" && key != "layer" {
			return 0
		}
		n := fieldsCount(fields)
		if n == 0 {
			return 0
		}
		count = chartSnapshotProduct(count, n)
	}
	return count
}

// prepareChartSnapshot mirrors the static source planner. Inputs are allocated
// once per view, so replaying repeats preserves their source identity.
func prepareChartSnapshot(spec map[string]any) (*chartSnapshotView, error) {
	if value, exists := spec["datasets"]; exists {
		if _, ok := value.(map[string]any); !ok {
			return nil, fmt.Errorf("datasets must be an object")
		}
	}
	remaining := chartMaxRows
	var prepare func(map[string]any, int, bool, bool) (*chartSnapshotView, error)
	prepare = func(view map[string]any, copies int, hoisted, inLayer bool) (*chartSnapshotView, error) {
		transforms, _ := view["transform"].([]any)
		cost := chartSnapshotProduct(copies, 1+len(transforms))
		if cost > remaining {
			return nil, fmt.Errorf("chart repeat expansion exceeds %d nodes", chartMaxRows)
		}
		remaining -= cost
		if err := validateChartSnapshotData(view["data"]); err != nil {
			return nil, err
		}
		_, facet := view["facet"]
		repeatValue, repeat := view["repeat"]
		lists := []string{}
		for _, key := range []string{"layer", "hconcat", "vconcat", "concat"} {
			if _, exists := view[key]; exists {
				lists = append(lists, key)
			}
		}
		compositions := len(lists)
		if facet {
			compositions++
		}
		if repeat {
			compositions++
		}
		_, mark := view["mark"]
		if compositions > 1 || (repeat && mark) {
			return nil, fmt.Errorf("ambiguous chart composition or repeat")
		}
		child, _ := view["spec"].(map[string]any)
		repeatObject, _ := repeatValue.(map[string]any)
		_, layer := repeatObject["layer"]
		count := 1
		if repeat {
			count = chartSnapshotRepeatCount(repeatValue)
		}
		if repeat && (child == nil || inLayer || count == 0) {
			return nil, fmt.Errorf("invalid or unsupported chart repeat")
		}
		if inLayer && (facet || (len(lists) > 0 && lists[0] != "layer")) {
			return nil, fmt.Errorf("invalid chart repeat or layer child")
		}
		if copies > 0 && !repeat && len(lists) == 0 && ((facet && child == nil) || (!facet && !chartSnapshotTruthy(view["mark"]))) {
			return nil, fmt.Errorf("invalid chart repeat child")
		}
		hoist := repeat && !layer
		var data any
		if !hoisted {
			data = view["data"]
			if hoist && child["data"] != nil {
				data = child["data"]
			}
		}
		plan := &chartSnapshotView{repeat: count, facet: facet}
		if obj, ok := data.(map[string]any); ok {
			if copies > 1 && chartSnapshotTruthy(obj["name"]) && chartSnapshotGenerator(obj) {
				return nil, fmt.Errorf("ambiguous dataset override for repeated generator name")
			}
			plan.data = &chartSnapshotInput{data: obj}
		}
		for _, value := range transforms {
			t, ok := value.(map[string]any)
			if !ok {
				continue
			}
			if _, exists := t["lookup"]; !exists {
				continue
			}
			from, ok := t["from"].(map[string]any)
			if !ok {
				continue
			}
			for _, key := range []string{"calculate", "filter", "bin", "timeUnit", "aggregate"} {
				if _, exists := t[key]; exists {
					return nil, fmt.Errorf("ambiguous chart lookup transform")
				}
			}
			if err := validateChartSnapshotData(from["data"]); err != nil {
				return nil, err
			}
			if obj, ok := from["data"].(map[string]any); ok {
				if copies > 1 && chartSnapshotTruthy(obj["name"]) && chartSnapshotGenerator(obj) {
					return nil, fmt.Errorf("ambiguous dataset override for repeated lookup")
				}
				plan.lookups = append(plan.lookups, &chartSnapshotInput{data: obj})
			}
		}
		if child != nil && (facet || repeat) {
			nextCopies := copies
			if repeat {
				if nextCopies == 0 {
					nextCopies = 1
				}
				nextCopies = chartSnapshotProduct(nextCopies, count)
			}
			next, err := prepare(child, nextCopies, hoist, layer)
			if err != nil {
				return nil, err
			}
			plan.children = append(plan.children, next)
		}
		for _, key := range lists {
			list, ok := view[key].([]any)
			if !ok || len(list) == 0 {
				return nil, fmt.Errorf("invalid chart composition or repeat")
			}
			for _, value := range list {
				entry, ok := value.(map[string]any)
				if !ok {
					return nil, fmt.Errorf("invalid chart composition or repeat")
				}
				next, err := prepare(entry, copies, false, key == "layer")
				if err != nil {
					return nil, err
				}
				plan.children = append(plan.children, next)
			}
		}
		return plan, nil
	}
	root, err := prepare(spec, 0, false, false)
	if err != nil {
		return nil, err
	}
	if root.data == nil {
		// Non-layer repeat hoists a non-null child source; otherwise preserve
		// the effective root's omitted versus explicit-null distinction.
		effective, present := spec["data"]
		if repeat, exists := spec["repeat"]; exists {
			obj, _ := repeat.(map[string]any)
			if _, layer := obj["layer"]; !layer {
				child, _ := spec["spec"].(map[string]any)
				if child["data"] != nil {
					effective, present = child["data"], true
				}
			}
		}
		if present && effective == nil {
			root.data = &chartSnapshotInput{data: map[string]any{"values": []any{}}}
		} else {
			root.data = &chartSnapshotInput{data: map[string]any{"name": "source"}}
		}
	}
	return root, nil
}
