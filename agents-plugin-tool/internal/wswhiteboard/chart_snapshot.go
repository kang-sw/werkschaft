package wswhiteboard

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"regexp"
	"strings"
)

var chartGeneratedSourceName = regexp.MustCompile(`^source_[0-9]+$`)

// chartSnapshotJSON returns a bounded, HTML-safe snapshot without changing lint policy.
func chartSnapshotJSON(env Env, src, dataSrc *string, body string) (string, error) {
	if src != nil && dataSrc != nil {
		return "", fmt.Errorf("chart src and data-src are mutually exclusive")
	}
	if src == nil && dataSrc == nil {
		return "", fmt.Errorf("chart source attribute is required")
	}
	path := src
	if dataSrc != nil {
		path = dataSrc
	}
	if strings.TrimSpace(*path) == "" {
		return "", fmt.Errorf("chart source path must not be empty")
	}
	var spec map[string]any
	var err error
	if src != nil {
		if strings.TrimSpace(body) != "" {
			return "", fmt.Errorf("chart src conflicts with inline body")
		}
	} else {
		spec, err = chartSnapshotObject(body)
		if err != nil {
			return "", err
		}
		if data, exists := spec["data"]; exists {
			obj, ok := data.(map[string]any)
			if !ok {
				return "", fmt.Errorf("chart data must be an object")
			}
			for _, key := range []string{"values", "url", "sequence", "graticule", "sphere"} {
				if _, exists := obj[key]; exists {
					return "", fmt.Errorf("chart data-src conflicts with data.%s", key)
				}
			}
		}
		names := make(map[string]bool)
		chartSnapshotWalk(spec, "", func(obj map[string]any, key string) {
			if key == "datasets" {
				for name := range obj {
					names[name] = true
				}
			}
		})
		data, _ := spec["data"].(map[string]any)
		name, _ := data["name"].(string)
		if name != "" {
			if names[name] || chartGeneratedSourceName.MatchString(name) {
				return "", fmt.Errorf("chart data.name collides with a dataset source")
			}
		} else {
			for name := range names {
				if chartGeneratedSourceName.MatchString(name) {
					return "", fmt.Errorf("chart unnamed data collides with a generated dataset source")
				}
			}
		}
	}
	raw, err := readChartSource(env, *path)
	if err != nil {
		return "", err
	}
	if src != nil {
		spec, err = chartSnapshotObject(raw)
	} else {
		var payload any
		payload, err = chartSnapshotDecode(raw)
		if err == nil {
			switch payload.(type) {
			case []any, map[string]any:
				data, _ := spec["data"].(map[string]any)
				if data == nil {
					data = make(map[string]any)
					spec["data"] = data
				}
				data["values"] = payload
			default:
				err = fmt.Errorf("chart data-src must contain a JSON array or object")
			}
		}
	}
	if err != nil {
		return "", err
	}
	rows := 0
	chartSnapshotWalk(spec, "", func(obj map[string]any, key string) {
		if err != nil {
			return
		}
		if key == "data" {
			if _, exists := obj["url"]; exists {
				err = fmt.Errorf("external data.url is not allowed")
			}
			rows += chartSnapshotRows(obj["values"])
		}
		if key == "datasets" {
			for _, entry := range obj {
				if dataset, ok := entry.(map[string]any); ok {
					if _, exists := dataset["url"]; exists {
						err = fmt.Errorf("external datasets URLs are not allowed")
					}
				}
				rows += chartSnapshotRows(entry)
			}
		}
		if key == "mark" && obj["type"] == "image" {
			err = fmt.Errorf("image marks are not allowed")
		}
		if mark, ok := obj["mark"].(string); ok && mark == "image" {
			err = fmt.Errorf("image marks are not allowed")
		}
	})
	if err != nil {
		return "", err
	}
	if rows > chartMaxRows {
		return "", fmt.Errorf("chart exceeds %d inline rows", chartMaxRows)
	}
	var compact bytes.Buffer
	if src != nil {
		err = json.Compact(&compact, []byte(raw))
	} else {
		// RawMessage preserves payload number spelling through injection.
		spec["data"].(map[string]any)["values"] = json.RawMessage(raw)
		var encoded []byte
		encoded, err = json.Marshal(spec)
		compact.Write(encoded)
	}
	if err != nil {
		return "", err
	}
	var safe bytes.Buffer
	json.HTMLEscape(&safe, compact.Bytes())
	if safe.Len() > chartMaxBytes {
		return "", fmt.Errorf("chart JSON exceeds 256 KiB")
	}
	result := safe.String()
	if strings.Contains(strings.ToLower(result), "</v:chart>") || strings.Contains(strings.ToLower(result), "</ws:view>") {
		return "", fmt.Errorf("chart JSON contains a closing tag")
	}
	return result, nil
}

func chartSnapshotDecode(body string) (any, error) {
	d := json.NewDecoder(strings.NewReader(body))
	d.UseNumber()
	var value any
	if err := d.Decode(&value); err != nil {
		return nil, fmt.Errorf("invalid chart JSON: %w", err)
	}
	var extra any
	if err := d.Decode(&extra); err != io.EOF {
		return nil, fmt.Errorf("chart JSON must contain exactly one value")
	}
	return value, nil
}

func chartSnapshotObject(body string) (map[string]any, error) {
	value, err := chartSnapshotDecode(body)
	if err != nil {
		return nil, err
	}
	obj, ok := value.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("chart specification must be a JSON object")
	}
	return obj, nil
}

// Arrays inherit their containing key, matching chart.ts walkSpec.
func chartSnapshotWalk(value any, key string, visit func(map[string]any, string)) {
	switch node := value.(type) {
	case []any:
		for _, item := range node {
			chartSnapshotWalk(item, key, visit)
		}
	case map[string]any:
		visit(node, key)
		for childKey, child := range node {
			chartSnapshotWalk(child, childKey, visit)
		}
	}
}

func chartSnapshotRows(value any) int {
	switch node := value.(type) {
	case []any:
		return len(node)
	case map[string]any:
		return 1
	case string:
		return strings.Count(node, "\n") + 1
	default:
		return 0
	}
}
