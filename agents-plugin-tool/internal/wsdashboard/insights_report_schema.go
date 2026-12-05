package wsdashboard

import (
	"bytes"
	"encoding/json"
	"fmt"
	"github.com/kang-sw/devenv/internal/wsi18n"
	"io"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Version 1 is static-only. Editorial v2 adds typed optional sections 01–08
// beside Snapshot and Figures, with evidence/citation validation before render.
// Never add raw HTML or model-supplied numeric values to a figure.
const insightsReportSchemaVersion = 1
const insightsReportMaxBytes = 4 << 20

type insightsReportFigure struct {
	MetricKey string `json:"metric_key"`
	Label     string `json:"label"`
}

type insightsReportDocument struct {
	SchemaVersion int                       `json:"schema_version"`
	ID            string                    `json:"id"`
	Title         string                    `json:"title"`
	CreatedMs     int64                     `json:"created_ms"`
	Locale        string                    `json:"locale"`
	Theme         string                    `json:"theme"`
	ScopeLabel    string                    `json:"scope_label"`
	Preset        string                    `json:"preset"`
	Sections      []string                  `json:"sections"`
	Snapshot      InsightsOverview          `json:"snapshot"`
	Figures       []insightsReportFigure    `json:"figures"`
	Editorial     *insightsEditorial        `json:"editorial,omitempty"`
	Evidence      []insightsEvidence        `json:"evidence,omitempty"`
	Generation    *insightsReportGeneration `json:"generation,omitempty"`
}

func decodeInsightsReport(raw []byte) (insightsReportDocument, error) {
	var doc insightsReportDocument
	if len(raw) > insightsReportMaxBytes {
		return doc, fmt.Errorf("report exceeds size limit")
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&doc); err != nil {
		return doc, err
	}
	if err := dec.Decode(new(any)); err != io.EOF {
		return doc, fmt.Errorf("expected one report object")
	}
	return doc, doc.validate()
}

func (doc insightsReportDocument) validate() error {
	if doc.SchemaVersion != insightsReportSchemaVersion && doc.SchemaVersion != insightsEditorialVersion {
		return fmt.Errorf("unsupported report schema version")
	}
	if !wsi18n.Supported(doc.Locale) || (doc.Theme != "light" && doc.Theme != "dark") {
		return fmt.Errorf("invalid report locale or theme")
	}
	if !insightsReportID.MatchString(doc.ID) {
		return fmt.Errorf("invalid report id")
	}
	for _, field := range []struct {
		text string
		cap  int
	}{
		{doc.Title, 240}, {doc.ScopeLabel, 1024}, {doc.Locale, 16}, {doc.Theme, 16},
	} {
		if utf8.RuneCountInString(field.text) > field.cap {
			return fmt.Errorf("report text exceeds field limit")
		}
	}
	if doc.Preset != "personal_full" && doc.Preset != "shareable" {
		return fmt.Errorf("invalid preset")
	}
	if len(doc.Figures) > 32 {
		return fmt.Errorf("too many figures")
	}
	for _, f := range doc.Figures {
		if len(f.MetricKey) > 256 {
			return fmt.Errorf("metric key exceeds field limit")
		}
		if utf8.RuneCountInString(f.Label) > 160 {
			return fmt.Errorf("figure label exceeds field limit")
		}
		// Labels are prose only; all figures must come from a frozen metric key.
		if strings.ContainsAny(f.Label, "0123456789") {
			return fmt.Errorf("untied number in figure label")
		}
		if _, ok := insightsReportMetric(doc.Snapshot, f.MetricKey); !ok {
			return fmt.Errorf("unknown snapshot metric key %q", f.MetricKey)
		}
	}
	if err := validateInsightsReportSource(reflect.ValueOf(doc.Snapshot)); err != nil {
		return err
	}
	if doc.SchemaVersion == insightsReportSchemaVersion {
		if doc.Editorial != nil || len(doc.Evidence) > 0 || doc.Generation != nil {
			return fmt.Errorf("editorial fields require schema version 2")
		}
	} else {
		if doc.Editorial == nil || doc.Generation == nil {
			return fmt.Errorf("editorial and generation metadata required for schema version 2")
		}
		g := doc.Generation
		if g.Harness == "" || g.Model == "" || len(g.Harness) > 128 || len(g.Model) > 256 || len(g.Effort) > 64 || len(g.Language) > 128 {
			return fmt.Errorf("invalid generation metadata")
		}
		if g.Tokens != nil && (g.Tokens.Input < 0 || g.Tokens.Output < 0 || g.Tokens.CacheRead < 0 || g.Tokens.CacheWrite < 0) {
			return fmt.Errorf("invalid token usage")
		}
		if err := doc.Editorial.validate(insightsEvidencePack{Snapshot: doc.Snapshot, Evidence: doc.Evidence}); err != nil {
			return err
		}
	}
	return validateInsightsReportSections(doc.Sections)
}

var insightsReportID = regexp.MustCompile(`^[a-f0-9]{32}$`)

func validateInsightsReportSections(sections []string) error {
	if len(sections) > 9 {
		return fmt.Errorf("too many sections")
	}
	seen := map[string]bool{}
	for _, s := range sections {
		switch s {
		case "01", "02", "03", "04", "05", "06", "07", "08", "snapshot":
		default:
			return fmt.Errorf("invalid section %q", s)
		}
		if seen[s] {
			return fmt.Errorf("duplicate section")
		}
		seen[s] = true
	}
	return nil
}

// Metric keys are JSON field paths, with decimal indices into arrays. Only
// typed numeric leaves qualify; a null object/string is never a metric.
func insightsReportMetric(o InsightsOverview, key string) (string, bool) {
	value, ok := insightsReportMetricValue(reflect.ValueOf(o), strings.Split(key, "."))
	if !ok {
		return "", false
	}
	for value.Kind() == reflect.Pointer {
		if value.IsNil() {
			return "—", true
		}
		value = value.Elem()
	}
	var number string
	switch value.Kind() {
	case reflect.Int, reflect.Int64, reflect.Int32:
		number = strconv.FormatInt(value.Int(), 10)
	case reflect.Float32, reflect.Float64:
		number = strconv.FormatFloat(value.Float(), 'f', -1, 64)
	default:
		return "", false
	}
	if strings.HasSuffix(key, "_rate") || strings.HasSuffix(key, "_ratio") {
		n, _ := strconv.ParseFloat(number, 64)
		return strconv.FormatFloat(n*100, 'f', 1, 64) + "%", true
	}
	return number, true
}
func insightsReportMetricValue(v reflect.Value, parts []string) (reflect.Value, bool) {
	if len(parts) == 0 {
		kind := v.Kind()
		if kind == reflect.Pointer {
			kind = v.Type().Elem().Kind()
		}
		switch kind {
		case reflect.Int, reflect.Int32, reflect.Int64, reflect.Float32, reflect.Float64:
			return v, true
		}
		return reflect.Value{}, false
	}
	if v.Kind() == reflect.Pointer {
		if v.IsNil() {
			return reflect.Value{}, false
		}
		v = v.Elem()
	}
	switch v.Kind() {
	case reflect.Struct:
		typ := v.Type()
		for i := 0; i < v.NumField(); i++ {
			field := typ.Field(i)
			tag := strings.Split(field.Tag.Get("json"), ",")[0]
			if field.Anonymous && tag == "" {
				if result, ok := insightsReportMetricValue(v.Field(i), parts); ok {
					return result, true
				}
			}
			if tag == parts[0] {
				return insightsReportMetricValue(v.Field(i), parts[1:])
			}
		}
	case reflect.Array, reflect.Slice:
		i, err := strconv.Atoi(parts[0])
		if err == nil && i >= 0 && i < v.Len() {
			return insightsReportMetricValue(v.Index(i), parts[1:])
		}
	}
	return reflect.Value{}, false
}

// Snapshot text is source-owned, with a larger cap than editorial prose, but
// still bounded before render. The complete document is independently capped.
func validateInsightsReportSource(v reflect.Value) error {
	switch v.Kind() {
	case reflect.String:
		if utf8.RuneCountInString(v.String()) > 4096 {
			return fmt.Errorf("snapshot text exceeds field limit")
		}
	case reflect.Struct:
		for i := 0; i < v.NumField(); i++ {
			if err := validateInsightsReportSource(v.Field(i)); err != nil {
				return err
			}
		}
	case reflect.Pointer:
		if !v.IsNil() {
			return validateInsightsReportSource(v.Elem())
		}
	case reflect.Slice, reflect.Array:
		if v.Len() > 10000 {
			return fmt.Errorf("snapshot collection exceeds limit")
		}
		for i := 0; i < v.Len(); i++ {
			if err := validateInsightsReportSource(v.Index(i)); err != nil {
				return err
			}
		}
	}
	return nil
}
