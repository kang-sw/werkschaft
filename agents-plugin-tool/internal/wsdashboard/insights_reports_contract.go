package wsdashboard

// Static report HTTP contract (dashboard browser access guard applies):
//
//   POST /api/insights/jobs
//     {range:"7d"|"30d"|"all", workspace:""|workspaceKey,
//      preset:"personal_full"|"shareable", sections:["01",...,"08","snapshot"],
//      llm:false}
//     -> 202 {job_id}. Unknown keys, invalid filters and llm:true -> 400
//     {code,error}, localized with the dashboard request locale. In this version
//     llm:true returns code "llm_unavailable" and spends no tokens.
//     Defaults: range=7d, workspace="" (machine-wide), preset=personal_full,
//     llm=false. Omitted sections: 01/03/05 plus snapshot for personal_full;
//     Shareable defaults to 01/03/05. [] selects no static sections. The frozen
//     snapshot details always exist in Full, and are full-only when "snapshot"
//     is unselected. Narrative-only selections render nothing in version 1.
//
//   GET /api/insights/jobs/{job_id}
//     -> {job_id,status:"queued"|"running"|"failed"|"done",reason?,report_id?}.
//     Only done has report_id; failed has a localized reason. No automatic
//     retry. Jobs are RAM-only and disappear at restart. One generation at a
//     time; the most recent 256 terminal job entries remain available.
//
//   GET /api/insights/reports
//     -> {reports:[wsmeta.InsightsReport]}, newest first, from RAM only.
//     id,title,created_ms,range,scope_label,workspace_keys,preset,llm,harness,
//     model,tokens,persona,teaser,metrics,size,sha256,schema_version.
//     metrics has three {metric_key,label,value} gallery tiles. Static reports
//     use llm=false, harness/model/persona/teaser="", tokens=null. Token usage
//     (when present later) is {input,output,cache_read,cache_write}.
//
//   GET /api/insights/reports/{id}/frame
//     -> stored text/html with the stored CSP in both meta and response header.
//     Viewer iframe: sandbox="allow-scripts", allow="clipboard-write"; omit
//     allow-same-origin. The parent page must admit frame-src 'self'. Variant
//     control posts {type:"insights-variant",variant:"full"|"shareable"} to the
//     frame with targetOrigin="*" (sandbox frames have opaque origins).
//     No iframe state crosses back to the dashboard. The report also has its
//     own native checkbox/CSS toggle.
//
//   GET /api/insights/reports/{id}/download?variant=full|shareable
//     -> attachment HTML, sensible date/id filename; default variant=full.
//     Shareable removes full-only nodes structurally then masks identities,
//     workspace roots, home and remaining absolute paths SERVER-SIDE. A hidden
//     full-only privacy manifest retains identity/root mappings across restarts.
//     The runtime/CSS contain no user values. A shared file may still contain
//     the literal selector text "full-only"; it contains no such DOM node.
//
//   DELETE /api/insights/reports/{id}
//     -> 204, file and index row removed; 404 if absent. UI supplies the
//     1.5-second hold. A staged .deleting rename plus one index commit is one
//     action, and startup recovers either side of an interrupted delete.
//     No automatic report retention. No report writes inside workspace roots.
//
// Schema and editorial extension:
//
// Version 1 is insightsReportDocument: identity, generation locale/theme,
// scope/preset/selected sections, frozen InsightsOverview, and Figures holding
// metric_key + prose label (no author-supplied numeric value). Strict decoding
// rejects unknown members, field/collection caps and unattached numeric labels.
// Numeric metric keys use dot-separated snapshot JSON names and array indices;
// only typed numeric leaves qualify, nullable numeric metrics format as "—".
//
// Version 2 should add typed optional section fields 01–08 in approved order,
// plus typed evidence records, citation lists and token/harness/model metadata.
// Keep Snapshot/Figures and renderInsightsReport as the deterministic boundary;
// decode by schema_version before validation, retaining v1 support. The v2
// validator must check every narrative digit against formatted cited metric
// values or cited evidence timestamps and normalize/verify quote substrings.
// Resolve figures through insightsReportMetric. Redact every evidence string
// through wsredact before prompt/storage. Supply source session/reply ids to the privacy
// manifest; mark section 08 and raw quotes data-variant="full-only".
//
// The template currently has static slots 01 (strip), 03 (hour chart, lead/worker
// totals, intervention counts; concurrent fan-out explicitly unavailable),
// 05 (friction bars), snapshot details and footer. Add editorial structures to
// insightsReportView and the embedded template, never raw HTML from the model.
// Prescription copy controls use data-report-copy="<block id>",
// data-copied/data-manual localized labels and a sibling [data-copy-status]
// live region. The runtime attempts clipboard, then selects the block for
// manual Ctrl/Cmd+C; print calls window.print. No network/Node dependency.
//
// sha256 is the SOURCE digest of encoding/json.Marshal(validated, redacted
// insightsReportDocument), with no trailing newline. It excludes HTML, CSS,
// runtime, random CSP nonce and the private identity lookup manifest. The
// Shareable footer deliberately retains that source digest; it is not a hash
// of the transformed download bytes.
//
// generatedAsset loads and caches insights-report-runtime.mjs at host startup.
// Without a frontend build the renderer emits no script or script-dependent
// buttons; native checkbox/CSS variants, browser print and readable offline
// HTML remain available. Never inline report values into trusted JS/CSS.
//
// Storage: HTML is Type 5 at d.dir/insights/reports/<id>.html (4 MiB cap,
// exclusive create, one write). wsmeta.insights_reports is Type 2, additive
// CREATE TABLE IF NOT EXISTS with no SchemaVersion bump (T0). Load once at
// startup. Gallery/job reads use RAM; opening calls ReadFile once. Generation
// performs one file create/write/close and one index WAL commit. Shutdown joins
// accepted jobs before closing metadata. Full-only identity metadata is hidden
// by CSS even while the runtime selects Personal Full.
