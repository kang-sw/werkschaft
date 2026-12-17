package wsdashboard

import (
	"bytes"
	"encoding/json"
	"fmt"
	"html/template"
	"net/http"
	"path/filepath"
	"time"

	"github.com/kang-sw/devenv/internal/wsmeta"
)

// railHistoryRowView is the view model for the "rhrow" template, derived
// exclusively from a wsmeta.CatalogRow (RowJSON + catalog counts/columns) and
// the daemon's current retention duration with zero filesystem I/O.
type railHistoryRowView struct {
	ReplyID      string
	Location     string
	BucketDate   string
	ActivityMS   int64
	Href         string
	Conflict     bool
	DisplayLabel string
	HasLabel     bool
	Project      string
	Workspace    string
	UnreadMail   int
	OpenAsks     int
	OpenAcks     int
	OpenTotal    int
	DeleteAt     int64
}

func buildRailHistoryRowView(cr wsmeta.CatalogRow, retention time.Duration) railHistoryRowView {
	var s Session
	if len(cr.RowJSON) > 0 {
		_ = json.Unmarshal(cr.RowJSON, &s)
	}
	s.ReplyID, s.Live = cr.ReplyID, false
	conflict := cr.Location == wsmeta.ArchiveConflict
	href := "/s/" + cr.ReplyID
	if conflict {
		href += "?copy=archive"
	}
	var deleteAt int64
	if cr.ExpiryClass != "" && cr.ExpiryBasisAt > 0 {
		deleteAt = railRowDeleteAt(cr.ExpiryBasisAt, retention)
	}
	return railHistoryRowView{
		ReplyID:      cr.ReplyID,
		Location:     string(cr.Location),
		BucketDate:   cr.BucketDate,
		ActivityMS:   cr.ArchiveActivity,
		Href:         href,
		Conflict:     conflict,
		DisplayLabel: railRowDisplayLabel(s.Label, cr.ReplyID),
		HasLabel:     s.Label != "",
		Project:      s.Project,
		Workspace:    railHistoryWorkspaceBase(s.Project),
		UnreadMail:   cr.UnreadMail,
		OpenAsks:     cr.OpenAsks,
		OpenAcks:     cr.OpenAcks,
		OpenTotal:    cr.OpenAsks + cr.OpenAcks,
		DeleteAt:     deleteAt,
	}
}

func railHistoryWorkspaceBase(project string) string {
	if project == "" {
		return ""
	}
	clean := filepath.Clean(project)
	base := filepath.Base(clean)
	if base == "" || base == "." || base == string(filepath.Separator) {
		return clean
	}
	return base
}

func renderRailHistoryRow(tmpl *template.Template, cr wsmeta.CatalogRow, retention time.Duration) (string, error) {
	var buf bytes.Buffer
	if err := tmpl.ExecuteTemplate(&buf, "rhrow", buildRailHistoryRowView(cr, retention)); err != nil {
		return "", fmt.Errorf("dashboard rhrow %s: %w", cr.ReplyID, err)
	}
	return buf.String(), nil
}

func writeRailHistoryJSON(w http.ResponseWriter, r *http.Request, status int, value any) {
	if r.Method == http.MethodHead {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.WriteHeader(status)
		return
	}
	writeJSON(w, status, value)
}

// handleRailHistory serves GET|HEAD /rail/history in page mode (?cursor&limit)
// and since mode (?since&limit) per rail_history_contract.go.
func (d *Daemon) handleRailHistory(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if crossSiteFetch(r) {
		http.Error(w, "cross-origin request refused", http.StatusForbidden)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	if d.archive == nil || d.meta == nil {
		http.NotFound(w, r)
		return
	}
	q := r.URL.Query()
	limit, err := parseRailHistoryLimit(q.Get("limit"))
	if err != nil {
		writeRailHistoryJSON(w, r, http.StatusBadRequest, railHistoryError{Error: err.Error()})
		return
	}
	sinceMode := q.Has("since")
	var since int64
	var cursor *wsmeta.CatalogCursor
	if sinceMode {
		since, err = parseRailHistorySince(q.Get("since"))
		if err != nil {
			writeRailHistoryJSON(w, r, http.StatusBadRequest, railHistoryError{Error: err.Error()})
			return
		}
	} else {
		cursor, err = decodeRailHistoryCursor(q.Get("cursor"))
		if err != nil {
			writeRailHistoryJSON(w, r, http.StatusBadRequest, railHistoryError{Error: err.Error()})
			return
		}
	}
	classified, err := d.archive.isClassified(r.Context())
	if err != nil {
		fmt.Fprintf(d.log, "dashboard: rail history state: %v\n", err)
		http.Error(w, "archive unavailable", http.StatusInternalServerError)
		return
	}
	if !classified {
		if sinceMode {
			writeRailHistoryJSON(w, r, http.StatusOK, railHistorySince{
				State: railHistoryStateIndexing,
				Rows:  []railHistoryRow{},
				More:  false,
				Seq:   since,
			})
			return
		}
		writeRailHistoryJSON(w, r, http.StatusOK, railHistoryPage{
			State:     railHistoryStateIndexing,
			Rows:      []railHistoryRow{},
			Next:      "",
			Exhausted: false,
			Seq:       d.archive.seqHighValue(),
		})
		return
	}
	assets, err := loadDashboardAssets()
	if err != nil {
		fmt.Fprintf(d.log, "dashboard: rail history assets: %v\n", err)
		http.Error(w, "render failed", http.StatusInternalServerError)
		return
	}
	lang, _ := requestLang(r)
	tmpl := assets.templateFor(lang)
	retention := d.sessionRetention()

	if sinceMode {
		d.serveRailHistorySince(w, r, tmpl, retention, since, limit)
		return
	}
	d.serveRailHistoryPage(w, r, tmpl, retention, cursor, limit)
}

func (d *Daemon) serveRailHistoryPage(w http.ResponseWriter, r *http.Request, tmpl *template.Template, retention time.Duration, cursor *wsmeta.CatalogCursor, limit int) {
	// Capture RAM high-water before reading the page so any concurrent commit
	// landing during or after CatalogPage stays above seq for since catch-up.
	seq := d.archive.seqHighValue()
	catRows, err := d.meta.CatalogPage(r.Context(), cursor, limit)
	if err != nil {
		fmt.Fprintf(d.log, "dashboard: rail history page: %v\n", err)
		http.Error(w, "archive unavailable", http.StatusInternalServerError)
		return
	}
	rows := make([]railHistoryRow, 0, len(catRows))
	for _, cr := range catRows {
		if cr.Location == wsmeta.ArchivePendingHot && d.index != nil {
			if _, inHot := d.index.PeekSession(cr.ReplyID); inHot {
				continue
			}
		}
		html, err := renderRailHistoryRow(tmpl, cr, retention)
		if err != nil {
			fmt.Fprintf(d.log, "dashboard: %v\n", err)
			http.Error(w, "render failed", http.StatusInternalServerError)
			return
		}
		rows = append(rows, railHistoryRow{
			ID:         cr.ReplyID,
			Bucket:     cr.BucketDate,
			ActivityMS: cr.ArchiveActivity,
			Location:   string(cr.Location),
			Seq:        cr.ArchiveSeq,
			HTML:       html,
		})
	}
	exhausted := len(catRows) < limit
	next := ""
	var end *railHistoryBoundary
	if len(catRows) > 0 {
		// The raw catalog tail bounds the scanned range even when filtering
		// dropped it, so the client can route later since rows into it.
		last := catRows[len(catRows)-1]
		end = &railHistoryBoundary{
			ID:         last.ReplyID,
			Bucket:     last.BucketDate,
			ActivityMS: last.ArchiveActivity,
			Seq:        last.ArchiveSeq,
		}
		if !exhausted {
			next = encodeRailHistoryCursor(wsmeta.CatalogCursor{
				BucketDate:      last.BucketDate,
				ArchiveActivity: last.ArchiveActivity,
				ReplyID:         last.ReplyID,
			})
		}
	}
	writeRailHistoryJSON(w, r, http.StatusOK, railHistoryPage{
		State:     railHistoryStateOK,
		Rows:      rows,
		Next:      next,
		Exhausted: exhausted,
		Seq:       seq,
		End:       end,
	})
}

func (d *Daemon) serveRailHistorySince(w http.ResponseWriter, r *http.Request, tmpl *template.Template, retention time.Duration, since int64, limit int) {
	high := d.archive.seqHighValue()
	catRows, err := d.meta.CatalogArchivedSince(r.Context(), since, limit)
	if err != nil {
		fmt.Fprintf(d.log, "dashboard: rail history since: %v\n", err)
		http.Error(w, "archive unavailable", http.StatusInternalServerError)
		return
	}
	more := len(catRows) == limit
	// Avoid splitting a multi-member archive commit sharing one archive_seq
	// across an integer ?since= watermark.
	if more && len(catRows) > 0 {
		last := catRows[len(catRows)-1]
		tail, err := d.meta.CatalogSeqTail(r.Context(), last.ArchiveSeq, last.ReplyID)
		if err != nil {
			fmt.Fprintf(d.log, "dashboard: rail history since tail: %v\n", err)
			http.Error(w, "archive unavailable", http.StatusInternalServerError)
			return
		}
		if len(tail) > 0 {
			if catRows[0].ArchiveSeq < last.ArchiveSeq {
				cut := len(catRows)
				for cut > 0 && catRows[cut-1].ArchiveSeq == last.ArchiveSeq {
					cut--
				}
				catRows = catRows[:cut]
			} else {
				catRows = append(catRows, tail...)
			}
		}
	}
	coveredSeq := since
	rows := make([]railHistoryRow, 0, len(catRows))
	for _, cr := range catRows {
		coveredSeq = cr.ArchiveSeq
		switch cr.Location {
		case wsmeta.ArchiveHot:
			rows = append(rows, railHistoryRow{
				ID:       cr.ReplyID,
				Location: string(wsmeta.ArchiveHot),
				Seq:      cr.ArchiveSeq,
			})
		case wsmeta.ArchiveArchived, wsmeta.ArchivePendingHot, wsmeta.ArchiveConflict:
			if cr.Location == wsmeta.ArchivePendingHot && d.index != nil {
				if _, inHot := d.index.PeekSession(cr.ReplyID); inHot {
					continue
				}
			}
			html, err := renderRailHistoryRow(tmpl, cr, retention)
			if err != nil {
				fmt.Fprintf(d.log, "dashboard: %v\n", err)
				http.Error(w, "render failed", http.StatusInternalServerError)
				return
			}
			rows = append(rows, railHistoryRow{
				ID:         cr.ReplyID,
				Bucket:     cr.BucketDate,
				ActivityMS: cr.ArchiveActivity,
				Location:   string(cr.Location),
				Seq:        cr.ArchiveSeq,
				HTML:       html,
			})
		}
	}
	if !more && high > coveredSeq {
		coveredSeq = high
	}
	writeRailHistoryJSON(w, r, http.StatusOK, railHistorySince{
		State: railHistoryStateOK,
		Rows:  rows,
		More:  more,
		Seq:   coveredSeq,
	})
}
