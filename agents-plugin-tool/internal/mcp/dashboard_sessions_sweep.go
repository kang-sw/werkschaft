package mcp

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wsstate"
)

var _ wsdashboard.SweepSessionSource = (*DashboardSessionSource)(nil)

// ReadSession reads the session record behind reg. With no error it reports
// false only when no top-level lead identity at reg.Project maps to reg.ReplyID.
// Lock, I/O and decode errors leave the last valid index entry intact.
//
// The fingerprint covers everything the session page shows: the record
// (the board, todos, and agenda), the live stores (snapshot, ring, and the
// board-answer inbox's held and drained entry names), the inputs of the
// board's panels that live outside the record (boardPrint), the mailbox
// history entry names, and the resolved contacts (cwd included: it labels
// the peer row). It builds no panel: a nudge arrives up to several times a
// second, and the panels read every listed ticket in full, so only the page
// read a changed fingerprint wakes renders them. A contact's liveness is
// left out: it is derived from the clock, and a re-read that differs only
// by the time is no change.
func (src *DashboardSessionSource) ReadSession(reg wsdashboard.Registration) (wsdashboard.SessionData, bool, error) {
	return src.readSession(reg, nil)
}

// ReadSessionSweep serves periodic Index.Refresh() safety sweeps while
// expiring validation while retaining shared record bytes for metadata checks,
// and deduplicating per-project ticket directory scans across the sweep.
func (src *DashboardSessionSource) ReadSessionSweep(reg wsdashboard.Registration, sweep *wsdashboard.RefreshSweep) (wsdashboard.SessionData, bool, error) {
	return src.readSession(reg, sweep)
}

func (src *DashboardSessionSource) readSession(reg wsdashboard.Registration, sweep *wsdashboard.RefreshSweep) (wsdashboard.SessionData, bool, error) {
	if sweep != nil {
		src.expireSessionForSweep(reg)
	} else {
		src.invalidateSession(reg)
	}
	if src.nonLiveRead != nil {
		src.nonLiveRead("record")
		src.nonLiveRead("board")
	}
	// Board metadata carries all open items and revision/instance counters
	// (folded by boardPrintWithSweep), avoiding eager full-history SQLite loads
	// and multi-megabyte full-board JSON snapshots during index sweeps.
	key, raw, record, ok, err := src.lookupRecordMode(reg, boardReadMetadata, false, true)
	if !ok || err != nil {
		return wsdashboard.SessionData{}, false, err
	}
	h := sha256.New()
	h.Write(raw)
	if record.Whiteboard != nil {
		if src.nonLiveRead != nil {
			src.nonLiveRead("tickets")
		}
		// Only a boarded record folds the reply print; a board-less session
		// never loads its entry here (contacts below read through their own
		// revision-validated memo, which loads nothing when absent).
		entry, queueLen, repliesOK := src.loadReplies(reg.ReplyID)
		boardPrintWithSweep(h, key, record, reg.ReplyID, entry, queueLen, repliesOK, sweep)
	}
	if src.nonLiveRead != nil {
		src.nonLiveRead("mailbox-history")
	}
	io.WriteString(h, "\x00history")
	if history, err := readMailboxHistory("", key); err == nil {
		for _, r := range history {
			io.WriteString(h, "\x00"+r.Name)
		}
	}
	io.WriteString(h, "\x00contacts")
	for _, c := range src.readContacts(reg) {
		fmt.Fprintf(h, "\x00%s\x01%s\x01%s\x01%s", c.Address, c.ReplyID, c.LastExchange.UTC().Format(time.RFC3339), c.Cwd)
	}
	return src.readLiveSession(reg, wsdashboard.SessionData{
		HasBoard:           record.Whiteboard != nil,
		CountPolicy:        record.Whiteboard.OpenAskCountExcluding(record.boardHeld),
		OpenAskIDs:         record.Whiteboard.OpenAskIDs(),
		CountUnheldAcks:    record.Whiteboard.OpenAckCountExcluding(record.boardHeld),
		OpenAckIDs:         record.Whiteboard.OpenAckIDsExcluding(record.boardHeld),
		Resumable:          record.HarnessSession != "" && record.HarnessCwd != "",
		NonLiveFingerprint: hex.EncodeToString(h.Sum(nil)[:16]),
	}, wsdashboard.AllLiveStores, false)
}

// ReadLiveSession keeps the last authoritative record/board/ticket/mailbox
// fingerprint. Runner writes touch only snapshot, ring and inbox evidence;
// a Nudge, Refresh or board poke still calls ReadSession for both halves.
func (src *DashboardSessionSource) ReadLiveSession(reg wsdashboard.Registration, previous wsdashboard.SessionData, stores wsdashboard.LiveStores) (wsdashboard.SessionData, bool, error) {
	return src.readLiveSession(reg, previous, stores, true)
}

func (src *DashboardSessionSource) readLiveSession(reg wsdashboard.Registration, previous wsdashboard.SessionData, stores wsdashboard.LiveStores, invalidateSnapshot bool) (wsdashboard.SessionData, bool, error) {
	h := sha256.New()
	io.WriteString(h, previous.NonLiveFingerprint)
	if dir, err := src.resolveStateDir(); err == nil {
		if invalidateSnapshot {
			src.snapshots.Invalidate(dir, reg.ReplyID)
		}
		previous.LiveStores, previous.SnapshotUpdatedAt, previous.SnapshotStaleAt = src.snapshots.ReadLiveStoresClock(h, dir, reg.ReplyID, src.clock(), previous.LiveStores, stores)
	}
	fp := hex.EncodeToString(h.Sum(nil)[:16])
	src.mu.Lock()
	prev, had := src.prints[reg.ReplyID]
	if src.prints == nil {
		src.prints = map[string]string{}
	}
	src.prints[reg.ReplyID] = fp
	src.mu.Unlock()
	if had && prev == fp {
		src.readsUnchanged.Add(1)
	} else {
		src.readsChanged.Add(1)
	}
	previous.Fingerprint = fp
	return previous, true, nil
}

// boardPrint folds into h the inputs of the served board's panels that
// live outside the session record, from metadata alone: the board memo's
// non-file inputs (boardMemoBase: the mailbox listening marker's presence,
// process, and liveness, and the session's reply-registry print, its
// contacts and reply-id unread count) and the ticket directories' listing
// (ticketBoardPrint). The mailbox history and the resolved contacts are
// folded by ReadSession itself; the served panels read no named mailbox
// store (servedWhiteboardPanels).
func boardPrint(h io.Writer, key string, record sessionRecord, replyID string, entry wsmailbox.ReplyEntry, queueLen int, repliesOK bool) {
	boardPrintWithSweep(h, key, record, replyID, entry, queueLen, repliesOK, nil)
}

func boardPrintWithSweep(h io.Writer, key string, record sessionRecord, replyID string, entry wsmailbox.ReplyEntry, queueLen int, repliesOK bool, sweep *wsdashboard.RefreshSweep) {
	// Preserve replyPrint's exact output for the single entry it read: "-"
	// when the registry did not read, else its contacts JSON (nil contacts
	// marshal as "null") and queue length — now via formatSessionMailPrint
	// over a snapshot carrying just this entry, leaving replyPrint itself
	// to the fallback path that still references it.
	print := "-"
	if repliesOK {
		print = formatSessionMailPrint(wsmailbox.SessionMailSnapshot{Contacts: entry.Contacts, ReplyQueueLen: queueLen}, false)
	}
	fmt.Fprintf(h, "\x00board\x00%s", boardMemoBase(key, record, "", nil, print))
	if sweep != nil {
		printed := sweep.MemoString("ticketBoard:"+filepath.Clean(record.Root), func() string {
			var b strings.Builder
			ticketBoardPrint(&b, record.Root)
			return b.String()
		})
		io.WriteString(h, printed)
		return
	}
	ticketBoardPrint(h, record.Root)
}

// ticketBoardStatuses are the ticket directories the ticket panel lists.
var ticketBoardStatuses = []string{"ready", "todo"}

// ticketBoardPrint folds the ticket panel's directories into h: each
// ticket file's name, size, and modification time, read from the directory
// listing alone, so an add, remove, rename, or edit changes it without a
// ticket being read. An edit that keeps both size and modification time
// within the filesystem's timestamp resolution is missed until the next
// change.
func ticketBoardPrint(h io.Writer, root string) {
	for _, status := range ticketBoardStatuses {
		entries, err := wsstate.ReadDir(filepath.Join(root, "ai-docs", "tickets", status))
		if err != nil {
			fmt.Fprintf(h, "\x00tickets\x00%s\x00-", status)
			continue
		}
		fmt.Fprintf(h, "\x00tickets\x00%s", status)
		for _, e := range entries {
			if e.IsDir() || filepath.Ext(e.Name()) != ".md" {
				continue
			}
			if info, err := e.Info(); err == nil {
				fmt.Fprintf(h, "\x00%s\x01%d\x01%d", e.Name(), info.Size(), info.ModTime().UnixNano())
			} else {
				fmt.Fprintf(h, "\x00%s\x01-", e.Name())
			}
		}
	}
}
