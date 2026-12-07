package wsdashboard

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"html/template"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/kang-sw/devenv/internal/wsdevassets"
	"github.com/kang-sw/devenv/internal/wsi18n"
	"github.com/kang-sw/devenv/internal/wsmeta"
)

//go:embed assets/insights-report.tmpl assets/insights-report.css
var insightsReportAssets embed.FS

const insightsReportRuntimeModule = "insights-report-runtime.mjs"

// Cache generated code before accepting requests. A clean source checkout has
// no generated module: the report remains readable/printable and its native
// checkbox + CSS variant toggle works without JavaScript.
var insightsReportRuntime = sync.OnceValue(func() []byte {
	raw, _ := generatedAssetFor(wsdevassets.Embedded(), insightsReportRuntimeModule)
	return raw
})

type insightsReportBar struct {
	X, Y, Height      int64
	Label, Value, Max string
	Numeric           int64
}
type insightsReportView struct {
	Standalone                                                            string
	Editorial                                                             []insightsEditorialSectionView
	Copy, Underused, PDF, Save, Audit, TokensUnavailable, SaveShareable   string
	Copied, Manual                                                        string
	SnapshotPersonal                                                      bool
	Doc                                                                   insightsReportDocument
	CSS                                                                   template.CSS
	Runtime                                                               template.JS
	HasRuntime, Shareable, Activity                                       bool
	Nonce, CSP, MetaCSP, SHA256, SnapshotJSON, PrivacyJSON                string
	Full, Share, Print, Static, Range, Created, Offline, Glance, Work     string
	HoursTitle, Timezone, SessionsTitle, FanoutUnavailable, FrictionTitle string
	SnapshotTitle, HashLabel, SchemaLabel                                 string
	Metrics, Roles                                                        []wsmeta.InsightsReportTile
	Hours, Friction                                                       []insightsReportBar
}

func insightsReportCSP(nonce string) string {
	return "default-src 'none'; script-src 'nonce-" + nonce + "'; style-src 'unsafe-inline'; img-src data:; connect-src 'none'; base-uri 'none'; form-action 'none'; frame-ancestors 'self'"
}

func renderInsightsReport(doc insightsReportDocument, privacy insightsReportPrivacy, runtime []byte) ([]byte, string, string, error) {
	if err := doc.validate(); err != nil {
		return nil, "", "", err
	}
	// Canonical source digest: encoding/json.Marshal of the validated, redacted
	// document, no trailing newline. Excludes HTML, runtime, CSS, CSP nonce and
	// privacy lookup metadata. Shareable footer retains this SOURCE digest.
	canonical, err := json.Marshal(doc)
	if err != nil {
		return nil, "", "", err
	}
	digest := sha256.Sum256(canonical)
	hash := hex.EncodeToString(digest[:])
	var seed [16]byte
	if _, err = rand.Read(seed[:]); err != nil {
		return nil, "", "", err
	}
	nonce := hex.EncodeToString(seed[:])
	css, _ := insightsReportAssets.ReadFile("assets/insights-report.css")
	raw, _ := insightsReportAssets.ReadFile("assets/insights-report.tmpl")
	tmpl, err := template.New("report").Parse(string(raw))
	if err != nil {
		return nil, "", "", err
	}
	t := func(key string, args ...any) string {
		fullKey := "js.insights." + key
		return wsi18n.T(doc.Locale, fullKey, args...)
	}
	v := insightsReportView{Doc: doc, CSS: template.CSS(css), Runtime: template.JS(runtime), HasRuntime: len(runtime) > 0,
		Nonce: nonce, CSP: insightsReportCSP(nonce), MetaCSP: strings.Split(insightsReportCSP(nonce), "; frame-ancestors")[0], SHA256: hash, Shareable: doc.Preset == "shareable",
		Copied: wsi18n.T(doc.Locale, "js.insights.report.copied"),
		Manual: wsi18n.T(doc.Locale, "js.insights.report.manual"),
		Full:   wsi18n.T(doc.Locale, "js.insights.report.full"), Share: wsi18n.T(doc.Locale, "js.insights.report.shareable"), Print: wsi18n.T(doc.Locale, "js.insights.report.print"), Static: wsi18n.T(doc.Locale, "js.insights.report.static"),
		Range: t("range." + doc.Snapshot.Range), Created: time.UnixMilli(doc.CreatedMs).In(time.Local).Format(wsi18n.T(doc.Locale, "js.insights.report.created_layout")),
		Offline: wsi18n.T(doc.Locale, "js.insights.report.offline"), Glance: wsi18n.T(doc.Locale, "js.insights.report.glance"), Work: wsi18n.T(doc.Locale, "js.insights.report.work"),
		HoursTitle: t("hours.title"), Timezone: t("hours.tz", doc.Snapshot.Timezone), SessionsTitle: t("kpi.sessions"),
		FanoutUnavailable: wsi18n.T(doc.Locale, "js.insights.report.fanout_unavailable"), FrictionTitle: t("friction.title"),
		SnapshotTitle: wsi18n.T(doc.Locale, "js.insights.report.snapshot"), HashLabel: wsi18n.T(doc.Locale, "js.insights.report.source_hash"), SchemaLabel: wsi18n.T(doc.Locale, "js.insights.report.schema")}
	v.Editorial = insightsEditorialViews(doc, len(runtime) > 0)
	v.Standalone = wsi18n.T(doc.Locale, "js.insights.report.standalone")
	v.SaveShareable = wsi18n.T(doc.Locale, "js.insights.report.save_shareable")
	v.Copy = wsi18n.T(doc.Locale, "js.insights.report.copy")
	v.Underused = wsi18n.T(doc.Locale, "js.insights.report.underused")
	v.PDF = wsi18n.T(doc.Locale, "js.insights.report.pdf")
	v.Save = wsi18n.T(doc.Locale, "js.insights.report.save")
	v.TokensUnavailable = wsi18n.T(doc.Locale, "js.insights.report.tokens_unavailable")
	if doc.Generation != nil {
		v.Static = wsi18n.T(doc.Locale, "js.insights.report.editorial")
		g := doc.Generation
		v.Audit = g.Harness + " · " + g.Model
		if g.Tokens != nil {
			u := g.Tokens
			v.Audit += " · " + wsi18n.T(doc.Locale, "js.insights.report.tokens", u.Input, u.Output, u.CacheRead, u.CacheWrite)
		} else {
			v.Audit += " · " + v.TokensUnavailable
		}
	}
	selected := map[string]bool{}
	for _, s := range doc.Sections {
		selected[s] = true
	}
	v.SnapshotPersonal = !selected["snapshot"]
	if selected["01"] {
		for _, f := range doc.Figures {
			value, _ := insightsReportMetric(doc.Snapshot, f.MetricKey)
			v.Metrics = append(v.Metrics, wsmeta.InsightsReportTile{MetricKey: f.MetricKey, Label: f.Label, Value: value})
		}
	}
	if selected["03"] {
		v.Activity = true
		maximum := int64(1)
		for _, n := range doc.Snapshot.Hours {
			maximum = max(maximum, n)
		}
		for i, n := range doc.Snapshot.Hours {
			height := n * 96 / maximum
			v.Hours = append(v.Hours, insightsReportBar{X: int64(i) * 12, Y: 100 - height, Height: height, Label: strconv.Itoa(i), Value: strconv.FormatInt(n, 10), Max: strconv.FormatInt(maximum, 10)})
		}
		for _, f := range []insightsReportFigure{{"metrics.lead_sessions", t("kpi.lead")}, {"metrics.worker_sessions", t("kpi.worker")}, {"metrics.answer_inputs", t("intervene.answers")}, {"metrics.voice_inputs", t("intervene.voice")}} {
			value, ok := insightsReportMetric(doc.Snapshot, f.MetricKey)
			if !ok {
				value = "—"
			}
			v.Roles = append(v.Roles, wsmeta.InsightsReportTile{MetricKey: f.MetricKey, Label: f.Label, Value: value})
		}
	}
	if selected["05"] {
		maximum := int64(1)
		for _, f := range doc.Snapshot.Friction {
			if f.Count != nil {
				maximum = max(maximum, *f.Count)
			}
		}
		for _, f := range doc.Snapshot.Friction {
			if f.Kind == "keyword" && f.Count != nil && *f.Count == 0 {
				// Every locale's regression keyword is counted; an unmatched one
				// is noise in the report and stays in the frozen snapshot below.
				continue
			}
			label := t("friction." + f.Kind)
			if f.Kind == "keyword" {
				label = t("friction.keyword", f.Keyword)
			}
			value := "—"
			var n int64
			if f.Count != nil {
				n = *f.Count
				value = strconv.FormatInt(n, 10)
			}
			v.Friction = append(v.Friction, insightsReportBar{Label: label, Value: value, Numeric: n, Max: strconv.FormatInt(maximum, 10)})
		}
	}
	snapshot, _ := json.MarshalIndent(doc.Snapshot, "", "  ")
	v.SnapshotJSON = string(snapshot)
	private, _ := json.Marshal(privacy)
	v.PrivacyJSON = string(private)
	var out bytes.Buffer
	if err = tmpl.Execute(&out, v); err != nil {
		return nil, "", "", err
	}
	if out.Len() > insightsReportMaxBytes {
		return nil, "", "", fmt.Errorf("report exceeds size limit")
	}
	return out.Bytes(), v.CSP, hash, nil
}

// Redact every snapshot string before storage, including future quote fields.
// Round-tripping values, rather than JSON bytes, avoids breaking JSON escapes.
func redactInsightsReportSnapshot(snapshot InsightsOverview) InsightsOverview {
	raw, _ := json.Marshal(snapshot)
	var v any
	_ = json.Unmarshal(raw, &v)
	redactInsightsReportStrings(&v)
	raw, _ = json.Marshal(v)
	var cleaned InsightsOverview
	_ = json.Unmarshal(raw, &cleaned)
	return cleaned
}

func insightsReportFigures(lang string) []insightsReportFigure {
	t := func(k string) string {
		fullKey := "js.insights." + k
		return wsi18n.T(lang, fullKey)
	}
	return []insightsReportFigure{
		{"metrics.sessions", t("kpi.sessions")}, {"metrics.tool_calls", t("kpi.tool_calls")},
		{"metrics.turns", t("kpi.turns")}, {"metrics.tool_failure_rate", t("kpi.failure_rate")},
	}
}

// Generated script is build-owned code, never report text. Reject an accidental
// closing script sequence before granting template.JS trust.
func validInsightsReportRuntime(raw []byte) bool {
	return !strings.Contains(strings.ToLower(string(raw)), "</script")
}
