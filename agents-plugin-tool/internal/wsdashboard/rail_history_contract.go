package wsdashboard

import (
	"encoding/base64"
	"errors"
	"strconv"
	"strings"

	"github.com/kang-sw/devenv/internal/wsmeta"
)

// Rail history Load More contract (ticket 261212 Phase 2). This file freezes
// the HTTP/JSON/cursor shape shared by the /rail/history handler and the
// frontend model in frontend/src/lib/rail-history-contract.ts; change both
// sides together.
//
// GET /rail/history (GET/HEAD only, Cache-Control: no-store, cross-site
// fetches refused with 403) has two modes:
//
//   - Page mode: ?cursor=<token>&limit=<n>. An empty or absent cursor reads the
//     first page. The response is railHistoryPage. While the migration has not
//     classified the catalog the state is "indexing" with no rows, next "" and
//     exhausted false. The next cursor encodes the last CATALOG row of the page
//     even when the server filtered that row out (for example a pending-hot ID
//     that is still present in the hot index), so the keyset always advances.
//     exhausted is true only when classified and the catalog returned fewer
//     rows than the limit.
//   - Since mode: ?since=<seq>&limit=<n>. Rows whose archive_seq exceeds seq, in
//     archive_seq order. Location archive/pending-hot/conflict rows carry html;
//     location hot rows are removal signals {id, location:"hot", seq}. more is
//     true when the limit was reached; seq is the last covered archive_seq (or
//     the request's since when no row was returned).
//
// Catch-up signal: the rail page source also renders a tiny region
// railHistorySeqRegion (#r-rhseq, sibling of #r-rail) holding
// <span hidden data-archive-seq="N"> with the in-memory archive high-water.
// It must stay outside the r-rail shell, because a shell change makes keyed
// rail-rows fall back to a full rail region swap (keyed_rows.go).
//
// A malformed or wrong-version cursor, a negative or non-numeric since, or a
// non-numeric limit is a 400 with railHistoryError. limit defaults to 50 and is
// clamped to 1..200.
const (
	railHistoryPath          = "/rail/history"
	railHistoryDefaultLimit  = 50
	railHistoryMaxLimit      = 200
	railHistoryCursorVersion = "v1"
	railHistorySeqRegion     = "rhseq"

	railHistoryStateOK       = "ok"
	railHistoryStateIndexing = "indexing"
)

// railHistoryRow is one archived-history entry. HTML is the server-rendered
// "rhrow" template (catalog RowJSON plus counts; no file I/O, no transcript
// hydration) and is empty for location "hot" removal signals.
type railHistoryRow struct {
	ID         string `json:"id"`
	Bucket     string `json:"bucket,omitempty"`
	ActivityMS int64  `json:"activity_ms,omitempty"`
	Location   string `json:"location"`
	Seq        int64  `json:"seq"`
	HTML       string `json:"html,omitempty"`
}

// railHistoryBoundary is the keyset position of the last raw catalog row a
// page scanned, independent of which rows survived pending-hot filtering.
type railHistoryBoundary struct {
	ID         string `json:"id"`
	Bucket     string `json:"bucket"`
	ActivityMS int64  `json:"activity_ms"`
	Seq        int64  `json:"seq,omitempty"`
}

// railHistoryPage is the page-mode response. Seq is the in-memory archive
// high-water seen while serving the page; the client uses it as the starting
// point for later since-mode catch-up. End is the last raw catalog row the
// page scanned (nil when the catalog returned no rows); it can lie past the
// last entry in Rows when pending-hot rows were filtered, so the client must
// treat it, not Rows' tail, as the page's covered boundary.
type railHistoryPage struct {
	State     string               `json:"state"`
	Rows      []railHistoryRow     `json:"rows"`
	Next      string               `json:"next"`
	Exhausted bool                 `json:"exhausted"`
	Seq       int64                `json:"seq"`
	End       *railHistoryBoundary `json:"end,omitempty"`
}

// railHistorySince is the since-mode response.
type railHistorySince struct {
	State string           `json:"state"`
	Rows  []railHistoryRow `json:"rows"`
	More  bool             `json:"more"`
	Seq   int64            `json:"seq"`
}

type railHistoryError struct {
	Error string `json:"error"`
}

var errRailHistoryCursor = errors.New("rail history: invalid cursor")

// encodeRailHistoryCursor renders the opaque keyset token
// base64url-nopad("v1:<bucket>:<activity>:<id>").
func encodeRailHistoryCursor(c wsmeta.CatalogCursor) string {
	raw := railHistoryCursorVersion + ":" + c.BucketDate + ":" + strconv.FormatInt(c.ArchiveActivity, 10) + ":" + c.ReplyID
	return base64.RawURLEncoding.EncodeToString([]byte(raw))
}

// decodeRailHistoryCursor parses a token from encodeRailHistoryCursor. An
// empty token means "first page" and returns (nil, nil). Any other token that
// is not valid base64url, has the wrong version, an invalid YYYYMMDD bucket, a
// non-int64 activity, or an invalid reply ID returns errRailHistoryCursor.
func decodeRailHistoryCursor(tok string) (*wsmeta.CatalogCursor, error) {
	if tok == "" {
		return nil, nil
	}
	raw, err := base64.RawURLEncoding.DecodeString(tok)
	if err != nil {
		return nil, errRailHistoryCursor
	}
	parts := strings.Split(string(raw), ":")
	if len(parts) != 4 || parts[0] != railHistoryCursorVersion {
		return nil, errRailHistoryCursor
	}
	if !validArchiveBucket(parts[1]) {
		return nil, errRailHistoryCursor
	}
	act, err := strconv.ParseInt(parts[2], 10, 64)
	if err != nil {
		return nil, errRailHistoryCursor
	}
	if !ValidReplyID(parts[3]) {
		return nil, errRailHistoryCursor
	}
	return &wsmeta.CatalogCursor{BucketDate: parts[1], ArchiveActivity: act, ReplyID: parts[3]}, nil
}

// parseRailHistoryLimit returns the default for an empty value, clamps numeric
// values into 1..railHistoryMaxLimit, and errors on non-numeric input.
func parseRailHistoryLimit(raw string) (int, error) {
	if raw == "" {
		return railHistoryDefaultLimit, nil
	}
	n, err := strconv.Atoi(raw)
	if err != nil {
		return 0, errors.New("rail history: invalid limit")
	}
	if n < 1 {
		return 1, nil
	}
	if n > railHistoryMaxLimit {
		return railHistoryMaxLimit, nil
	}
	return n, nil
}

// parseRailHistorySince parses since-mode's archive_seq lower bound.
func parseRailHistorySince(raw string) (int64, error) {
	n, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || n < 0 {
		return 0, errors.New("rail history: invalid since")
	}
	return n, nil
}
