package wsdashboard

// Report HTTP contract (dashboard browser access guard applies):
//
//   POST /api/insights/jobs
//     {range:"7d"|"30d"|"all", workspace:""|workspaceKey,
//      preset:"personal_full"|"shareable", sections:["01",...,"08","snapshot"],
//      llm:false|true, harness?:"codex"|otherOfferedHarnessID}
//     -> 202 {job_id}. Unknown keys and invalid filters -> 400 {code,error},
//     localized with the dashboard request locale. llm:true is accepted ONLY
//     here, following explicit browser confirmation. Unavailable routing ->
//     400 llm_unavailable; no call occurs. harness is used only for llm:true;
//     omitted harness uses the options default frozen at admission.
//     One ephemeral one-shot call, role insights, medium slot, max 8000 output
//     tokens, max one turn. No automatic retry or runner-interface changes.
//     Narrative uses workflow.lang; chrome uses the request dashboard locale.
//     Model/effort/provider are resolved per harness before queueing; no
//     cross-harness account fallback.
//     Defaults: range=7d, workspace="" (machine-wide), preset=personal_full,
//     llm=false. Omitted sections: static=01/03/05, LLM=01–08, plus snapshot for
//     personal_full. Shareable always strips 08 and raw quotes. [] selects no
//     sections. Frozen snapshot details always exist in Full, and are full-only
//     when "snapshot" is unselected. Narrative slots are empty in version 1.
//
//   GET /api/insights/llm/options?range=7d|30d|all&workspace=workspaceKey
//     -> {harnesses:[{id,label,model,effort}], default:"harnessID"|"",
//         estimate:{input_tokens,output_cap_tokens:8000,seconds}}.
//     Defaults range=7d, workspace="" (machine-wide). Unknown workspace/range
//     -> 400 invalid_request; oversized RAM pack -> 400 evidence_limit.
//     RAM-only estimates can be smaller than the asynchronously hydrated pack.
//     A report job hydrates bounded evidence in the background; an oversized
//     hydrated pack fails that job with evidence_limit, after 202 admission.
//     UI-only; never starts a call or writes a file. Harnesses are the pool's
//     SupportsHarness intersection with configured medium slots. default uses
//     the most recently active eligible lead session, falling back to the
//     first sorted offered id or "" when unavailable. Startup/settings refresh
//     cached routing off the request path. Snapshot, excerpts, routing and
//     session activity are RAM-only reads (zero request-path file operations).
//     Input estimate = ceil((UTF-8 pack bytes + prompt bytes)/3). Seconds =
//     ceil(input_tokens/1000) + ceil(output_cap_tokens/40), a planning estimate.
//     Both share rate/cap constants with the editorial timeout: the maximum
//     256 KiB pack plus the embedded prompt, with a 60s margin (currently
//     349s). Frontend LLM_POLL_MAX=420 covers that budget plus rendering;
//     TestInsightsEditorialTimeoutCoversEstimate guards the cross-language bound.
//     Drawer estimates use localized seconds below 60s and rounded-up minutes
//     from 60s onward.
//
//   GET /api/insights/jobs/{job_id}
//     -> {job_id,status:"queued"|"running"|"failed"|"done",reason?,report_id?}.
//     Only done has report_id; failed has a localized prefix and readable
//     validation reason. Invalid LLM JSON/citations/caps fail before any file
//     or index row exists. No automatic retry. Jobs are RAM-only and disappear
//     at restart. One generation at a time; at most 256 terminal jobs retained.
//
//   GET /api/insights/reports
//     -> {reports:[wsmeta.InsightsReport]}, newest first, from RAM only.
//     id,title,created_ms,range,scope_label,workspace_keys,preset,llm,harness,
//     model,tokens,persona,teaser,metrics,size,sha256,schema_version.
//     metrics has three {metric_key,label,value} gallery tiles. Static reports
//     use llm=false, harness/model/persona/teaser="", tokens=null. Token usage
//     is reported {input,output,cache_read,cache_write}; null means unavailable.
//     LLM rows/footer record harness/model and usage. persona/teaser hold the
//     first/second editorial section summaries.
//
//   GET /api/insights/reports/{id}/frame
//     -> stored text/html. Header CSP retains frame-ancestors 'self'; meta CSP
//     omits frame-ancestors (unsupported in meta). Viewer iframe:
//     sandbox="allow-scripts", allow="clipboard-write"; omit allow-same-origin.
//     The parent page must admit frame-src 'self'. Variant control posts
//     {type:"insights-variant",variant:"full"|"shareable"} with targetOrigin="*"
//     (sandbox frames have opaque origins). No iframe state crosses back to the
//     dashboard. The report also has its own native checkbox/CSS toggle.
//
//   GET /api/insights/reports/{id}/download?variant=full|shareable
//     -> attachment HTML, date/id filename; default variant=full.
//     Shareable removes full-only nodes structurally then masks identities,
//     workspace roots, home and remaining absolute paths SERVER-SIDE. Hidden
//     full-only privacy metadata retains mappings across restarts. Runtime/CSS
//     contain no user values. The literal selector "full-only" may remain;
//     no such DOM node remains.
//
//   DELETE /api/insights/reports/{id}
//     -> 204, file and index row removed; 404 if absent. UI supplies the
//     1.5-second hold. A staged .deleting rename plus one index commit is one
//     action, and startup recovers either side of an interrupted delete.
//     No automatic report retention. No report writes inside workspace roots.
//
// Version 1 is insightsReportDocument: identity, generation locale/theme,
// scope/preset/sections, frozen InsightsOverview, Figures with metric_key and
// prose label (no author-supplied value). Strict decoding rejects unknown keys,
// field/collection caps and unattached numeric labels. Numeric keys use
// dot-separated snapshot JSON names/array indices; only numeric leaves qualify.
// Nullable metrics format as "—". Existing v1 files reopen unchanged.
//
// Version 2 adds Editorial {sections:[{id,summary,items,loop?,underused?}]},
// Evidence [{id,kind,source_ref,workspace,date,time,quote}] and Generation
// {harness,model,effort,language,tokens?}; Snapshot/Figures remain deterministic.
// Exactly eight ordered sections: 01 persona, 02 domains, 03 work loop,
// 04 highlights, 05 friction incidents, 06 prescriptions/underused capabilities,
// 07 horizon, 08 personal ending. A passage is {text,cites:[metricKey|evidenceID]}.
// Items have title/body passages, optional figures [{metric_key,label}], quote
// {text,evidence_id} (05/08 only), code passage (06 only). loop (03 only) is a
// passage list; underused (06 only) is an item list. Unknown JSON keys fail.
// Figure labels are short captions: quote-bearing labels are rejected.
// Figure values come only from metric keys; complete narrative numbers (sign,
// exponent, decimals and separators included) are checked against cited formatted
// metrics, complete evidence date/time and verbatim evidence numbers. Structural
// numbering and identifiers are excluded. Remaining tokens populate additive
// passage warnings [{code:"unverified_number",token}] (omitempty), rendered as
// localized non-fatal notices; otherwise valid reports still complete.
// Quoted spans, including paired ASCII single quotes but excluding prose
// apostrophes, must be whitespace-normalized substrings of cited evidence.
// Unknown ids/keys, overlong fields and oversized collections fail.
//
// Caps are constants in insights_report_editorial.go: 12 excerpts per kind,
// 480 quote runes, 256 KiB pack, 64 KiB reply, 1600 runes per passage, 160 title
// runes, 8 items/loop/underused entries per section, 12 citations per passage,
// 4 figures per item. The RAM projection retains 4096 redacted excerpts.
// Rank failures first, then recency; highlights are successful replies/turns.
// Frozen snapshot and bounded wsredact-redacted evidence are model input.
// Redact excerpts before truncation, again before persistence. Source session
// ids are collected after background hydration; current native identities
// from RAM-owned agent records are frozen into the privacy manifest at admission; cold summaries retain native IDs
// without hydrating records. Startup identities remain as history.
// Template text is escaped; section 08, raw quotes and passages with inline
// quotes are full-only.
//
// The v2 template renders all eight structures in approved order, plus the
// deterministic 01 strip, 03 hour chart/totals and 05 friction bars. No model
// HTML is trusted. Prescription copy controls use data-report-copy="<block id>",
// data-copied/data-manual localized labels and a sibling [data-copy-status]
// live region. Clipboard falls back to manual selection; print calls
// window.print. In-document Print/PDF and Personal Full HTML save need runtime;
// while embedded they point users to opening the standalone report, preserving
// the scripts-only iframe sandbox. Shareable download uses the server masking pass. No network/Node dependency.
//
// sha256 is the SOURCE digest of encoding/json.Marshal(validated, redacted
// insightsReportDocument), without trailing newline. It excludes HTML/CSS,
// runtime, random CSP nonce and private identity metadata. The Shareable footer
// retains this digest; it is not a hash of transformed download bytes.
//
// generatedAsset caches insights-report-runtime.mjs at host startup. Without a
// frontend build, no script-dependent buttons are emitted; native checkbox/CSS
// variants, browser print and readable offline HTML remain available. Never
// inline report values into trusted JS/CSS.
//
// Storage: HTML is Type 5 at d.dir/insights/reports/<id>.html (4 MiB cap,
// exclusive create, one write). wsmeta.insights_reports is Type 2, additive
// CREATE TABLE IF NOT EXISTS with no SchemaVersion bump (T0). LLM audit fields
// use the existing additive JSON row shape; old writes retain unrelated rows.
// Load once at startup. Gallery/job/options reads use RAM; opening calls
// ReadFile once. Generation performs one file create/write/close and one index
// WAL commit. Shutdown joins accepted jobs before metadata closes. Full-only
// identity metadata is hidden even while runtime selects Personal Full.
