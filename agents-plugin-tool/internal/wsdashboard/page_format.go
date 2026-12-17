// Page format helpers build localized template display values.

package wsdashboard

import (
	"encoding/json"
	"fmt"
	"html/template"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/kang-sw/devenv/internal/wsi18n"
	"github.com/kang-sw/devenv/internal/wslive"
)

// releaseRepository is the GitHub owner/name the ws binary is released from,
// the Settings footer's repository link. The plugin's runtime.json
// release_repository says the same for the launcher's binary download, but the
// shared daemon never reads runtime.json, so the value is restated here and a
// test pins the two together.
const releaseRepository = "kang-sw/werkschaft"

// pageFuncs is the template FuncMap for one language: the page helpers and
// the translation funcs t, tn, and tcode, with the Go-built display strings
// (token usage, batch lines, phase and band words) bound to lang.
func pageFuncs(lang string, icons map[string]bool) template.FuncMap {
	return template.FuncMap{
		"icon": func(name string) (template.HTML, error) {
			if !icons[name] {
				return "", fmt.Errorf("dashboard page: no sprite symbol %q", name)
			}
			return template.HTML(`<svg class="i" aria-hidden="true"><use href="#i-` + name + `"/></svg>`), nil
		},
		"railCount": railCount,
		"settingsgear": func(scope, target, worktree string) settingsGear {
			return settingsGear{scope, target, worktree}
		},
		"replyBodyHash":    func(s template.HTML) string { return newRegion(string(s)).Hash },
		"region":           renderRegionElement,
		"clock":            clockText,
		"spanText":         spanText,
		"toolName":         toolName,
		"toolSummaryTitle": toolSummaryTitle,
		"shortID":          shortID,
		"hudJSON": func(v HUDView) (template.JS, error) {
			var strip func([]HUDNode) []HUDNode
			strip = func(in []HUDNode) []HUDNode {
				if len(in) == 0 {
					return in
				}
				out := make([]HUDNode, len(in))
				for i, n := range in {
					if n.OwnRow {
						n.Task = ""
						n.Done = 0
						n.Failed = 0
						n.OutputTps = 0
					}
					n.Children = strip(n.Children)
					out[i] = n
				}
				return out
			}
			v.Roots = strip(v.Roots)
			b, err := json.Marshal(v)
			if err != nil {
				return "", err
			}
			return template.JS(b), nil
		},
		"sinceText":       func(at, ms int64) string { return spanText(max(at-ms+500, 0)) },
		"marked":          func(text string) template.HTML { return markedText(lang, text) },
		"renderSelection": func(s *SelectionView) template.HTML { return renderSelectionInlineHTML(lang, s, nil) },
		// The tool summary's token and batch lines.
		"tokenText":       func(requests int, u *wslive.TokenUsage) string { return tokenText(lang, requests, u) },
		"tokenTitle":      func(requests int, u *wslive.TokenUsage) string { return tokenTitle(lang, requests, u) },
		"estContextText":  estContextText,
		"estContextTitle": estContextTitle,
		"requests":        summaryRequests,
		"batchSpanText":   batchSpanText,
		"batchNums":       func(b wslive.ToolBatch) []batchNum { return batchNums(lang, b) },
		"batchArgs":       batchArgs,
		"argsList":        batchArgsList,
		"auditCallRows":   func(c auditToolsCtx) []auditCallRow { return buildAuditRows(lang, c.Tools, c.DoAnchors, &c) },
		"auditTools":      makeAuditToolsCtx,
		"entryAuditTools": func(e ConvEntry) auditToolsCtx {
			c := makeAuditToolsCtx(e.Key, e.At, e.AtRFC, e.Tools, e.DoAnchors)
			c.frags, c.outer = e.DoFrags, e.DoOuter
			return c
		},
		"atRFC":            formatAtRFC,
		"phaseWord":        func(phase string) string { return phaseWord(lang, phase) },
		"ctxBoundaryTitle": func(kind, arg string) string { return ctxBoundaryTitle(lang, kind, arg) },
		// Retained for the SHA256-pinned historical template fixture (testdata/pre_effects/dashboard.tmpl).
		"flagText":  flagText,
		"limitName": limitName,
		// Translation: t is a table lookup, tn the count form of a key, tcode
		// a lookup whose one placeholder renders as <code>.
		"t":     func(key string, args ...any) string { return wsi18n.T(lang, key, args...) },
		"tn":    func(key string, n int, args ...any) string { return wsi18n.Plural(lang, key, n, args...) },
		"tcode": func(key string, arg string) template.HTML { return codeText(lang, key, arg) },
		// lang is the language this set renders in; langs the available ones;
		// i18n the inline script giving the page scripts their table.
		"lang":      func() string { return effectiveLang(lang) },
		"langs":     wsi18n.Languages,
		"langsJSON": langsJSON,
		"i18n": func() template.JS {
			return wsi18n.ScriptExceptKeeping(lang, []string{"js.settings."}, companionShellSettingsKeepPrefixes)
		},
		// pwa is a page head's manifest link and theme-color metas (pwa.go).
		"pwa":        pwaHead,
		"firstPaint": firstPaintStyle,
		// repoURL is the Settings footer's link to the ws repository.
		"repoURL": func() string { return "https://github.com/" + releaseRepository },
		// Context bar segment captions (pageview_ctxbreakdown.go): the
		// category label, the share ("24%", "<1%"), and approximate tokens.
		"ctxLabel":  func(key string) string { return ctxCategoryLabel(lang, key) },
		"ctxPct":    pctText,
		"ctxApprox": approxTokens,
	}
}

// effectiveLang is lang when a table exists for it, else the default.
func effectiveLang(lang string) string {
	if wsi18n.Supported(lang) {
		return lang
	}
	return wsi18n.Default
}

type langJSONItem struct {
	Code string `json:"code"`
	Name string `json:"name"`
	Tag  string `json:"tag"`
}

// langsJSON encodes the bundled wsi18n language catalog as lowercase JSON
// objects for client scripts (such as the Home tutorial hub's workflow.lang
// picker and one-time browser-locale auto-seed).
func langsJSON() template.JS {
	src := wsi18n.Languages()
	items := make([]langJSONItem, len(src))
	for i, l := range src {
		items[i] = langJSONItem{Code: l.Code, Name: l.Name, Tag: l.Tag}
	}
	raw, _ := json.Marshal(items)
	return template.JS(raw)
}

// codeText is the table text for key with its {0} placeholder drawn as a
// <code> element holding arg; the rest of the text and arg are escaped.
func codeText(lang, key, arg string) template.HTML {
	text, _ := wsi18n.Lookup(lang, key)
	before, after, found := strings.Cut(text, "{0}")
	if !found {
		return template.HTML(template.HTMLEscapeString(text))
	}
	return template.HTML(template.HTMLEscapeString(before) + "<code>" + template.HTMLEscapeString(arg) + "</code>" + template.HTMLEscapeString(after))
}

// phaseWord is a lead or agent phase's display word.
func phaseWord(lang, phase string) string {
	switch phase {
	case "permission":
		return wsi18n.T(lang, "phase.approval")
	case "thinking":
		return wsi18n.T(lang, "phase.thinking")
	case "replying":
		return wsi18n.T(lang, "phase.replying")
	case "tool":
		return wsi18n.T(lang, "phase.tool")
	case "compacting":
		return wsi18n.T(lang, "phase.compacting")
	case "idle":
		return wsi18n.T(lang, "phase.idle")
	}
	return phase
}

func ctxBoundaryTitle(lang, icon, arg string) string {
	switch icon {
	case "zap":
		return wsi18n.T(lang, "band.ctx.boundary.hard", arg)
	case "bell-ring":
		return wsi18n.T(lang, "band.ctx.boundary.m2", arg)
	case "bell":
		return wsi18n.T(lang, "band.ctx.boundary.m1", arg)
	case "info":
		return wsi18n.T(lang, "band.ctx.boundary.soft", arg)
	}
	return ""
}

func flagText(flag string) string {
	if flag == "near limit" {
		return "near limit"
	}
	return "high"
}

func limitName(name string) string {
	if name == "weekly" {
		return "weekly"
	}
	return "5-hour"
}

// clockText is a time's fallback text, UTC and fixed, so a region's HTML
// does not change with the time it was rendered at; the page script replaces
// it with local or relative time.
func clockText(ms int64) string {
	if ms <= 0 {
		return ""
	}
	return time.UnixMilli(ms).UTC().Format("15:04:05Z")
}

// agyLowerHex8 reports whether s is exactly eight lowercase hex characters.
func agyLowerHex8(s string) bool {
	if len(s) != 8 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

// agyMCPToolSuffix strips agy's single-underscore ws MCP server prefix and
// optional session alias from name. The alias is validated on the original
// spelling before any case folding, and malformed segments stay in the suffix.
func agyMCPToolSuffix(name string) (string, bool) {
	rest, ok := strings.CutPrefix(name, "mcp_")
	if !ok {
		return "", false
	}
	switch {
	case strings.HasPrefix(rest, "wsflow_"):
		rest = rest[len("wsflow_"):]
	case strings.HasPrefix(rest, "ws_"):
		rest = rest[len("ws_"):]
	default:
		return "", false
	}
	if len(rest) >= 9 && rest[8] == '_' && agyLowerHex8(rest[:8]) {
		rest = rest[9:]
	}
	if rest == "" {
		return "", false
	}
	return rest, true
}

// toolName is a tool's display name: an MCP tool, mcp__<server>__<tool> or
// agy's mcp_<server>[_<8hex>]_<tool>, shows as <tool> (the server name may
// itself hold single underscores). Detailed audit rows keep the raw title.
func toolName(name string) string {
	if rest, ok := strings.CutPrefix(name, "mcp__"); ok {
		if _, tool, found := strings.Cut(rest, "__"); found && tool != "" {
			return tool
		}
	}
	if suffix, ok := agyMCPToolSuffix(name); ok {
		return suffix
	}
	return name
}

// toolSummaryTitle preserves AGY server aliases in approval and batch
// tooltips while keeping the abbreviated titles used by legacy adapters.
func toolSummaryTitle(name string) string {
	if _, ok := agyMCPToolSuffix(name); ok {
		return name
	}
	return toolName(name)
}

// shortID is the leading part of an agent or reply id, enough to tell rows
// apart without a 17-character hex string taking the row.
func shortID(id string) string {
	if r := []rune(id); len(r) > 6 {
		return string(r[:6])
	}
	return id
}

// spanText is a duration's text.
func spanText(ms int64) string {
	d := time.Duration(ms) * time.Millisecond
	switch {
	case d < time.Minute:
		return strconv.Itoa(int(d/time.Second)) + "s"
	case d < time.Hour:
		return fmt.Sprintf("%dm %ds", int(d/time.Minute), int(d%time.Minute/time.Second))
	}
	return fmt.Sprintf("%dh %dm", int(d/time.Hour), int(d%time.Hour/time.Minute))
}

// batchSpanText is one batch's duration: tenths of a second under ten
// seconds, since most batches take one or two, else spanText.
func batchSpanText(ms int64) string {
	switch {
	case ms < 100:
		return "<0.1s"
	case ms < 10_000:
		return strconv.FormatFloat(float64(ms)/1000, 'f', 1, 64) + "s"
	}
	return spanText(ms)
}

// compactTokens is a token count in compact form: 950, 1.2k, 12.3k, 210k, 1.4M.
func compactTokens(n int64) string {
	switch {
	case n < 1000:
		return strconv.FormatInt(n, 10)
	case n < 99_950:
		return strconv.FormatFloat(float64(n)/1000, 'f', 1, 64) + "k"
	case n < 999_500:
		return strconv.FormatInt((n+500)/1000, 10) + "k"
	}
	return strconv.FormatFloat(float64(n)/1e6, 'f', 1, 64) + "M"
}

// estContextTokens estimates the context tokens added by a tool call's input
// and output bytes: (inBytes + outBytes) / 4, rounded to the nearest integer
// and floored at 1 when any bytes were transferred. Mirrors auEstContextTokens.
func estContextTokens(inBytes, outBytes int) int64 {
	total := int64(max(inBytes, 0)) + int64(max(outBytes, 0))
	if total <= 0 {
		return 0
	}
	return max(int64(1), (total+2)/4)
}

// fmtBytes formats a byte count identically to auFmtBytes in JS.
func fmtBytes(n int64) string {
	if n <= 0 {
		return "0 B"
	}
	if n < 1024 {
		return strconv.FormatInt(n, 10) + " B"
	}
	if n < 1048576 {
		return strconv.FormatFloat(float64(n)/1024, 'f', 1, 64) + " KB"
	}
	return strconv.FormatFloat(float64(n)/1048576, 'f', 1, 64) + " MB"
}

func estContextText(inBytes, outBytes int) string {
	est := estContextTokens(inBytes, outBytes)
	if est <= 0 {
		return ""
	}
	return "+" + compactTokens(est)
}

func estContextTitle(inBytes, outBytes int) string {
	est := estContextTokens(inBytes, outBytes)
	if est <= 0 {
		return ""
	}
	return "~" + compactTokens(est) + " tok (in " + fmtBytes(int64(max(inBytes, 0))) + " + out " + fmtBytes(int64(max(outBytes, 0))) + ")"
}

// tokenText is a token usage in one compact line: the model requests it
// covers when more than one, the whole prompt the model read (input plus
// cache reads and writes) with the cache-write part as a trailing +N when
// there was any, then the output.
func tokenText(lang string, requests int, u *wslive.TokenUsage) string {
	if u == nil {
		return ""
	}
	var parts []string
	if requests > 1 {
		parts = append(parts, wsi18n.T(lang, "tok.calls", requests))
	}
	prompt := wsi18n.T(lang, "tok.prompt", compactTokens(u.Input+u.CacheRead+u.CacheWrite))
	if u.CacheWrite > 0 {
		prompt += " +" + compactTokens(u.CacheWrite)
	}
	parts = append(parts, prompt, wsi18n.T(lang, "tok.out", compactTokens(u.Output)))
	return strings.Join(parts, " · ")
}

// tokenTitle is a token usage's exact counts, for a title attribute: every
// part tokenText folds together, named.
func tokenTitle(lang string, requests int, u *wslive.TokenUsage) string {
	if u == nil {
		return ""
	}
	title := wsi18n.T(lang, "tok.title", commafy(u.Input+u.CacheRead+u.CacheWrite),
		commafy(u.Input), commafy(u.CacheRead), commafy(u.CacheWrite), commafy(u.Output))
	if requests > 1 {
		title = wsi18n.T(lang, "tok.title.calls", requests) + " · " + title
	}
	return title
}

// summaryRequests is the model requests a tool summary covers: one per
// usage-carrying batch when usage is reported, otherwise one per historical
// batch. Omitted batches remain counted in either case.
func summaryRequests(s *wslive.ToolSummary) int {
	requests := 0
	for _, batch := range s.Batches {
		if batch.Usage != nil {
			requests++
		}
	}
	if requests == 0 {
		requests = len(s.Batches)
	}
	return requests + s.BatchesOmitted
}

// batchNum is one number on a tool summary batch line: its text, a title
// naming it with the exact value, the separator before it, and an optional
// class.
type batchNum struct {
	Sep, Text, Title, Class string
}

// batchNums is a tool summary batch line's trailing numbers, unlabelled:
// its duration, failed calls, and the request's prompt (input plus cache
// reads and writes, the cache-write part as a trailing +N) and output, each
// with its own title. A batch without per-call tools (an older adapter's)
// leads with its call count, which its chips cannot show; so does one whose
// calls outnumber those it named.
func batchNums(lang string, b wslive.ToolBatch) []batchNum {
	var nums []batchNum
	add := func(sep, text, title, class string) {
		if len(nums) == 0 {
			sep = ""
		}
		nums = append(nums, batchNum{Sep: sep, Text: text, Title: title, Class: class})
	}
	named := 0
	for _, t := range b.Tools {
		named += t.Calls
	}
	if named < b.Calls {
		add(" · ", "×"+strconv.Itoa(b.Calls), wsi18n.Plural(lang, "batch.calls", b.Calls), "")
	}
	if b.DurationMs > 0 {
		add(" · ", batchSpanText(b.DurationMs), wsi18n.T(lang, "batch.duration", commafy(b.DurationMs)), "")
	}
	if b.Failed > 0 {
		add(" · ", "✗"+strconv.Itoa(b.Failed), wsi18n.T(lang, "count.failed", b.Failed), "bf")
	}
	if u := b.Usage; u != nil {
		prompt := u.Input + u.CacheRead + u.CacheWrite
		add(" · ", compactTokens(prompt), wsi18n.T(lang, "tok.title.prompt", commafy(prompt), commafy(u.Input), commafy(u.CacheRead), commafy(u.CacheWrite)), "")
		if u.CacheWrite > 0 {
			add(" ", "+"+compactTokens(u.CacheWrite), wsi18n.T(lang, "tok.title.cachewrite", commafy(u.CacheWrite)), "")
		}
		add(" · ", compactTokens(u.Output), wsi18n.T(lang, "tok.out", commafy(u.Output)), "")
	}
	if tok := estContextText(b.InBytes, b.OutBytes); tok != "" {
		add(" · ", tok, estContextTitle(b.InBytes, b.OutBytes), "btok")
	}
	return nums
}

// batchArgs is a one-call batch's argument preview, shown after its tool
// name; empty for a batch of several calls or one that carried none.
func batchArgs(b wslive.ToolBatch) string {
	if b.Calls != 1 || len(b.CallArgs) != 1 {
		return ""
	}
	return b.CallArgs[0].ArgsPreview
}

// batchArgsList is a batch of several calls' "name args" lines, one per
// carried call, for the row's title; empty for a one-call batch (its args
// show inline) or one that carried no argument preview.
func batchArgsList(b wslive.ToolBatch) string {
	if b.Calls < 2 || len(b.CallArgs) == 0 {
		return ""
	}
	lines := make([]string, len(b.CallArgs))
	for i, c := range b.CallArgs {
		lines[i] = strings.TrimSpace(toolName(c.Name) + " " + c.ArgsPreview)
	}
	return strings.Join(lines, "\n")
}

type auditCallRow struct {
	// Running metadata is template-only; persisted summaries never carry it.
	Running           bool
	RunningAt         int64
	OthersRunning     int
	Sumi, DoID, DoSeq string
	DoFrag            string
	DoInner, DoHead   bool
	InBytes, OutBytes int

	ParentID      string
	ID            string
	Name          string
	ShortName     string
	Category      string
	ArgsPreview   string
	Failed        bool
	DurationMs    int64
	Duration      string
	DurationTitle string
	TokText       string
	TokTitle      string
	IsSummary     bool
}

type auditToolsCtx struct {
	// live distinguishes in-flight snapshot rows from historical summaries.
	live      bool
	runningAt int64
	DoAnchors map[string]string
	frags     map[string]*doFragment
	outer     map[string]string

	Entry string
	AtUTC string
	Tools *wslive.ToolSummary
}

func formatAtRFC(ms int64, rfc string) string {
	if rfc != "" {
		return rfc
	}
	if ms <= 0 {
		return ""
	}
	return time.UnixMilli(ms).UTC().Format(time.RFC3339Nano)
}

func makeAuditToolsCtx(entry string, at int64, atRFC string, tools *wslive.ToolSummary, anchors ...map[string]string) auditToolsCtx {
	var a map[string]string
	if len(anchors) > 0 {
		a = anchors[0]
	}
	return auditToolsCtx{Entry: entry, AtUTC: formatAtRFC(at, atRFC), Tools: tools, DoAnchors: a}
}

// auditBatchNames prefers exact tallies over the adapter's name list.
// Derive both strings from the original names, even for mixed batches.
func auditBatchNames(lang string, b wslive.ToolBatch) (title, label string) {
	var names []string
	if len(b.Tools) > 0 {
		names = make([]string, len(b.Tools))
		for i, t := range b.Tools {
			names[i] = t.Name
		}
	} else {
		names = slices.Clone(b.Names)
	}
	count := wsi18n.Plural(lang, "batch.calls", b.Calls)
	titles := make([]string, len(names))
	for i, name := range names {
		titles[i] = toolSummaryTitle(name)
		names[i] = toolName(name)
	}
	title = strings.Join(titles, ", ")
	if title == "" {
		return count, count
	}
	return title + " · " + count, strings.Join(names, ", ") + " · " + count
}

// buildAuditCallRows constructs flat audit rows and ws/do membership in one
// traversal. Final emission follows collected index links so later outer rows
// can own their earlier children without rescanning the summary.
func buildAuditCallRows(lang string, s *wslive.ToolSummary, anchors ...map[string]string) []auditCallRow {
	var a map[string]string
	if len(anchors) > 0 {
		a = anchors[0]
	}
	return buildAuditRows(lang, s, a, nil)
}

func buildAuditRows(lang string, s *wslive.ToolSummary, anchors map[string]string, live *auditToolsCtx) []auditCallRow {
	groups := newDoRows(lang, []map[string]string{anchors})

	var rows []auditCallRow
	if s == nil {
		return rows
	}
	var shownFailed, shownIn, shownOut int
	for _, b := range s.Batches {
		others := 0
		if live != nil && live.live && len(b.CallArgs) == 1 && b.Calls > 1 && b.CallArgs[0].ID == "" {
			// ToolGap carries every known in-flight call. Its older-adapter
			// fallback alone has one anonymous preview for multiple calls.
			// Fold that remainder into +N instead of duplicating it as a row.
			others = b.Calls - 1
			b.Calls = 1
		}
		shownFailed += b.Failed
		shownIn += max(b.InBytes, 0)
		shownOut += max(b.OutBytes, 0)
		if len(b.CallArgs) > 0 {
			allFailed := b.Failed > 0 && b.Failed >= b.Calls
			singleDur := int64(0)
			if b.Calls == 1 && b.DurationMs > 0 {
				singleDur = b.DurationMs
			}
			var argsFailed, argsIn, argsOut int
			for ci, c := range b.CallArgs {
				failed := c.Failed || allFailed
				if failed {
					argsFailed++
				}
				argsIn += max(c.InBytes, 0)
				argsOut += max(c.OutBytes, 0)
				row := auditCallRow{
					ID:      c.ID,
					InBytes: c.InBytes, OutBytes: c.OutBytes,
					ParentID:    c.ParentID,
					Name:        c.Name,
					ShortName:   toolName(c.Name),
					Category:    toolFamilyCategory(c.Name),
					ArgsPreview: c.ArgsPreview,
					Failed:      failed,
					TokText:     estContextText(c.InBytes, c.OutBytes),
					TokTitle:    estContextTitle(c.InBytes, c.OutBytes),
				}
				if ci == 0 {
					row.OthersRunning = others
				}
				if singleDur > 0 {
					row.DurationMs = singleDur
					row.Duration = batchSpanText(singleDur)
					row.DurationTitle = wsi18n.T(lang, "batch.duration", commafy(singleDur))
				}
				if c.ID == "" {
					row.IsSummary = true
				}
				rows = append(rows, row)
				groups.add(&rows[len(rows)-1], len(rows)-1)
			}
			if rest := b.Calls - len(b.CallArgs); rest > 0 {
				label := wsi18n.Plural(lang, "batch.calls", rest)
				remIn := max(b.InBytes-argsIn, 0)
				remOut := max(b.OutBytes-argsOut, 0)
				rows = append(rows, auditCallRow{
					Name:      label,
					ShortName: label,
					Category:  turnBatchCategory(b),
					Failed:    b.Failed > argsFailed,
					TokText:   estContextText(remIn, remOut),
					TokTitle:  estContextTitle(remIn, remOut),
					IsSummary: true,
				})
			}
			continue
		}
		if b.Calls > 0 {
			title, short := auditBatchNames(lang, b)
			row := auditCallRow{
				Name:      title,
				ShortName: short,
				Category:  turnBatchCategory(b),
				Failed:    b.Failed > 0,
				TokText:   estContextText(b.InBytes, b.OutBytes),
				TokTitle:  estContextTitle(b.InBytes, b.OutBytes),
				IsSummary: true,
			}
			if b.DurationMs > 0 {
				row.DurationMs = b.DurationMs
				row.Duration = batchSpanText(b.DurationMs)
				row.DurationTitle = wsi18n.T(lang, "batch.duration", commafy(b.DurationMs))
			}
			rows = append(rows, row)
			groups.add(&rows[len(rows)-1], len(rows)-1)
		}
	}
	if s.BatchesOmitted > 0 {
		label := wsi18n.T(lang, "tools.more", s.BatchesOmitted)
		remIn := max(s.InBytes-shownIn, 0)
		remOut := max(s.OutBytes-shownOut, 0)
		rows = append(rows, auditCallRow{
			Name:      label,
			ShortName: label,
			Category:  "think",
			Failed:    s.Failed > shownFailed,
			TokText:   estContextText(remIn, remOut),
			TokTitle:  estContextTitle(remIn, remOut),
			IsSummary: true,
		})
	}
	if live != nil && live.frags != nil && s.Calls == 1 {
		rows = fragmentRows(lang, rows, live.frags)
	} else {
		// Historical multi-call summaries retain their same-summary nesting.
		rows = groups.finish(rows)
		if live != nil && live.frags != nil {
			kept := rows[:0]
			for _, row := range rows {
				if f := live.frags[row.DoSeq]; row.DoHead && f != nil {
					if !f.Head {
						continue
					}
					row.DoFrag = f.Key
					row.ArgsPreview = wsi18n.Plural(lang, "batch.calls", f.Count)
					row.Duration = batchSpanText(f.DurationMs)
					row.TokText = estContextText(f.In, f.Out)
				}
				kept = append(kept, row)
			}
			rows = kept
		}
	}
	if live != nil {
		for i := range rows {
			if id := live.outer[rows[i].ID]; id != "" && !rows[i].DoInner {
				rows[i].DoID = id
			}
		}
	}
	if live != nil && live.live {
		for i := range rows {
			rows[i].Running = true
		}
		if len(rows) > 0 {
			rows[0].RunningAt = live.runningAt
		}
	}
	return rows
}

// railCount keeps rail icon subscripts compact while titles retain the full count.
func railCount(n int) string {
	if n <= 0 {
		return ""
	}
	if n >= 100 {
		return "99+"
	}
	return fmt.Sprint(n)
}
