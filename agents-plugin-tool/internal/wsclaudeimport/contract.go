// Package wsclaudeimport imports a native Claude Code JSONL transcript into a
// fresh hosted lead session: bounded discovery and preview of transcripts,
// a streaming lightweight digest for an ephemeral summarization call, a
// line-boundary read-only snapshot of the raw transcript, and the persisted
// handoff rendered into the new session's lead instructions.
//
// The package depends only on the standard library, so the dashboard
// (routes and jobs), the agent runner (instruction rendering) and the MCP
// server (snapshot ownership guard) can all import it.
//
// Native Claude Code's project-directory mangling and JSONL record layout are
// an external producer contract: discovery and parsing are best-effort,
// unknown record types and fields are skipped, and a transcript whose head
// yields no user turn is still listed with an empty first prompt.
package wsclaudeimport

import (
	"fmt"
	"strconv"
	"strings"
)

// Size and paging limits. Every read path is bounded by one of these.
const (
	// HeadReadBytes bounds the head read used to extract a listed
	// transcript's first prompt, session id and cwd.
	HeadReadBytes = 16 << 10
	// PreviewTailBytes bounds the suffix a preview reads.
	PreviewTailBytes = 64 << 10
	// DigestBudgetBytes is the hard UTF-8 budget of a preprocessed digest.
	DigestBudgetBytes = 192 << 10
	// MaxSourceBytes is the largest transcript accepted for import.
	MaxSourceBytes = 256 << 20
	// SnapshotPartMaxBytes bounds one snapshot part unless a single line is
	// larger, in which case that line occupies its own part.
	SnapshotPartMaxBytes = 48 << 20
	// FSReadScanCapBytes mirrors the MCP fs.read scan cap: text reads cannot
	// reach lines beyond it and JSON reads refuse larger files.
	FSReadScanCapBytes = 64 << 20
	// LargeTranscriptBytes marks a listed transcript as large.
	LargeTranscriptBytes = 5 << 20
	// DefaultPageSize and MaxPageSize bound list pages.
	DefaultPageSize = 8
	MaxPageSize     = 50
	// HeadCacheMaxEntries and HeadCacheMaxBytes bound the head LRU.
	HeadCacheMaxEntries = 512
	HeadCacheMaxBytes   = 2 << 20
)

// File and directory names.
const (
	// HandoffFileName is the persisted handoff inside a session directory.
	HandoffFileName = "import-handoff.json"
	// HandoffVersion is ImportHandoff.Version.
	HandoffVersion = 1
	// StagingDirName is the daemon-directory child under which an import
	// job stages its files (<daemonDir>/claude-import-staging/<job_id>/).
	StagingDirName = "claude-import-staging"
	// AttributionRole attributes import summarization calls in the
	// ephemeral call log.
	AttributionRole = "claude-import"
	// SourceHarness is ImportHandoff.SourceHarness.
	SourceHarness = "claude"

	snapshotPartPrefix = "imported-claude-transcript."
	snapshotPartSuffix = ".jsonl"
)

// SnapshotPartName is the file name of the 1-based index-th snapshot part:
// imported-claude-transcript.001.jsonl, .002, ... (at least three digits).
func SnapshotPartName(index int) string {
	return fmt.Sprintf("%s%03d%s", snapshotPartPrefix, index, snapshotPartSuffix)
}

// IsSnapshotPartName reports whether name (a base name) is a snapshot part
// name as SnapshotPartName produces it.
func IsSnapshotPartName(name string) bool {
	mid, ok := strings.CutPrefix(name, snapshotPartPrefix)
	if !ok {
		return false
	}
	digits, ok := strings.CutSuffix(mid, snapshotPartSuffix)
	if !ok || len(digits) < 3 {
		return false
	}
	n, err := strconv.Atoi(digits)
	return err == nil && n >= 1 && digits == fmt.Sprintf("%03d", n)
}

// IsImportFileName reports whether name (a base name) is a session-private
// import file: a snapshot part or the handoff.
func IsImportFileName(name string) bool {
	return name == HandoffFileName || IsSnapshotPartName(name)
}

// Summary is the structured handoff the summarization call returns. Its
// JSON names are the summarizer's response schema and the job API's
// summary_preview.
type Summary struct {
	GoalAndContext           string   `json:"goal_and_context"`
	CurrentWork              string   `json:"current_work"`
	Decisions                []string `json:"decisions"`
	FilesAndArtifacts        []string `json:"files_and_artifacts"`
	OpenQuestionsOrNextSteps []string `json:"open_questions_or_next_steps"`
	Caveats                  []string `json:"caveats,omitempty"`
}

// ImportHandoff is <sessionDir>/import-handoff.json (Type 5 plain file,
// 0600, written once atomically). SnapshotPaths are part file names
// relative to the session directory, in order.
type ImportHandoff struct {
	Version                  int      `json:"version"`
	SourceHarness            string   `json:"source_harness"`
	SourceSessionID          string   `json:"source_session_id"`
	SourceWorkspace          string   `json:"source_workspace"`
	ImportedAt               string   `json:"imported_at"`
	SnapshotPaths            []string `json:"snapshot_paths"`
	SnapshotSizeBytes        int64    `json:"snapshot_size_bytes"`
	GoalAndContext           string   `json:"goal_and_context"`
	CurrentWork              string   `json:"current_work"`
	Decisions                []string `json:"decisions"`
	FilesAndArtifacts        []string `json:"files_and_artifacts"`
	OpenQuestionsOrNextSteps []string `json:"open_questions_or_next_steps"`
	Caveats                  []string `json:"caveats,omitempty"`
}

// ReadRoute names how the importing session's harness reads its snapshot,
// so the rendered nudge names a tool the harness actually has.
type ReadRoute int

const (
	// ReadRouteNative: the harness's own file-read tool with bounded
	// offset/limit (Claude while native reads are kept).
	ReadRouteNative ReadRoute = iota
	// ReadRouteDirectFS: the ws fs.read tool called directly.
	ReadRouteDirectFS
	// ReadRouteCodeModeFS: ws.fs.read inside the ws do tool (code mode).
	ReadRouteCodeModeFS
)

// ListItem is one listed transcript (GET /api/claude-import/sessions).
type ListItem struct {
	SessionID       string `json:"session_id"`
	FilePath        string `json:"file_path"`
	FirstPrompt     string `json:"first_prompt"`
	UpdatedAt       string `json:"updated_at"`
	SizeBytes       int64  `json:"size_bytes"`
	LargeTranscript bool   `json:"large_transcript"`
	Cwd             string `json:"cwd"`
}

// ListResult is the list endpoint's 200 body.
type ListResult struct {
	SearchTruncated bool       `json:"search_truncated,omitempty"`
	Workspace       string     `json:"workspace"`
	SourceDirs      []string   `json:"source_dirs"`
	Total           int        `json:"total"`
	Page            int        `json:"page"`
	PageSize        int        `json:"page_size"`
	Items           []ListItem `json:"items"`
}

// Turn is one conversation turn shown in a preview.
type Turn struct {
	Role      string `json:"role"` // "user" | "assistant"
	Text      string `json:"text"`
	Timestamp string `json:"timestamp,omitempty"`
}

// PreviewResult is the preview endpoint's 200 body.
type PreviewResult struct {
	SessionID     string `json:"session_id"`
	FilePath      string `json:"file_path"`
	SizeBytes     int64  `json:"size_bytes"`
	PreviewBytes  int    `json:"preview_bytes"`
	TruncatedHead bool   `json:"truncated_head"`
	Turns         []Turn `json:"turns"`
}

// PartRange is one snapshot part: Length bytes of the source from Offset.
// Consecutive ranges tile [0, SourceSize) and every boundary but the last
// falls right after a newline.
type PartRange struct {
	Offset int64
	Length int64
}

// DigestStats reports what preprocessing kept and dropped.
type DigestStats struct {
	Records        int // JSONL lines seen
	Turns          int // conversation turns extracted
	KeptTurns      int // turns present in the digest
	ElidedTurns    int // middle turns elided or compressed
	OversizedLines int // lines over the per-line safety cap (skipped)
	SkippedBytes   int64
}

// Preprocessed is a streaming preprocessor's single-pass result.
type Preprocessed struct {
	// Digest is the bounded UTF-8 digest (<= DigestBudgetBytes).
	Digest string
	// SourceSize is the byte prefix consumed; the snapshot copies exactly it.
	SourceSize int64
	// SourceSHA256 hashes exactly [0, SourceSize), including skipped records,
	// binding summary input to snapshot bytes without another source read.
	SourceSHA256 [32]byte
	// Parts is the line-boundary snapshot plan over [0, SourceSize).
	Parts []PartRange
	// SessionID, Cwd and FirstPrompt come from the first records carrying
	// them (any may be empty).
	SessionID   string
	Cwd         string
	FirstPrompt string
	Stats       DigestStats
	// Caveats are user-facing notes the job adds to the handoff (for
	// example a single line larger than FSReadScanCapBytes).
	Caveats []string
}
