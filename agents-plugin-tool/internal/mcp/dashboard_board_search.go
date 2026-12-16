package mcp

import (
	"context"
	"errors"
	"io"
	"os"
	"strings"
	"unicode"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

var _ wsdashboard.BoardSearchSource = (*DashboardSessionSource)(nil)

// ReadBoardSearch resolves only session identity; search never materializes a
// record or board snapshot. A cold request gets one normal lazy admission.
func (src *DashboardSessionSource) ReadBoardSearch(ctx context.Context, reg wsdashboard.Registration, mode, query string) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if !wsdashboard.ValidBoardSearchMode(mode) {
		return nil, errors.New("invalid board search mode")
	}
	if reg.Agent {
		return encodeBoardSearch(ctx, wswhiteboard.BoardSearchResponse{Complete: true, Results: []wswhiteboard.BoardSearchHit{}})
	}
	if !wsdashboard.ValidReplyID(reg.ReplyID) || src.store == nil {
		return nil, os.ErrNotExist
	}
	stores := src.store.boards
	empty := func() ([]byte, error) {
		return encodeBoardSearch(ctx, wswhiteboard.BoardSearchResponse{Complete: true, Results: []wswhiteboard.BoardSearchHit{}})
	}
	if stores == nil {
		return empty()
	}
	// reg is validated by the dashboard index. Like ArchiveCounts, warm reads
	// use its reply ID directly without resolving keys or touching files.
	held := stores.peekHeldByReplyID(reg.ReplyID, func(*wswhiteboard.BoardDB) {})
	if !held {
		d, err := src.store.dirs()
		if err != nil {
			return nil, err
		}
		var key string
		var identity sessionRecord
		for attempt := 0; attempt < 2 && key == ""; attempt++ {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			keys, err := src.keysFor(d, reg.ReplyID, attempt > 0)
			if err != nil {
				return nil, err
			}
			for _, candidate := range keys {
				record, _, err := loadRecordWith(d, candidate, partKey, nil, src.readRecordFile)
				if err != nil {
					continue
				}
				if record.Root != reg.Project || record.Scope != string(roleLead) || record.Parent != "" {
					return nil, os.ErrNotExist
				}
				key, identity = candidate, record
				break
			}
		}
		if key == "" {
			return nil, os.ErrNotExist
		}
		_, _, err = loadRecordWithBoard(d, key, partKey|partWhiteboard, nil, src.readRecordFile, func(_ *sessionRecord, _ string, _ io.Writer, legacy legacyBoardReader) error {
			if err := ctx.Err(); err != nil {
				return err
			}
			return stores.useLegacy(identity.Root, key, legacy, false, func(*whiteboardSlot) error { return ctx.Err() })
		})
		if err != nil {
			return nil, err
		}
	}
	// Match the scorer's ECMAScript trim semantics; Clone prevents a tiny
	// normalized cache key from retaining an arbitrarily large query buffer.
	cacheQuery := strings.Clone(strings.TrimFunc(query, func(r rune) bool {
		return r == '\uFEFF' || (unicode.IsSpace(r) && r != '\u0085')
	}))
	visit := func(fn func(*wswhiteboard.BoardDB)) bool {
		if ctx.Err() != nil {
			return false
		}
		ok := stores.peekHeldByReplyID(reg.ReplyID, fn)
		stores.observeBoardSearch("batch")
		return ok
	}
	latest := uint64(0)
	for attempt := 0; attempt < 2; attempt++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		var instance, revision uint64
		var raw []byte
		stores.peekHeldByReplyID(reg.ReplyID, func(b *wswhiteboard.BoardDB) {
			instance, revision = b.Instance(), b.Revision()
			raw = stores.search.lookup(boardSearchCacheKey{reg.ReplyID, instance, revision, mode, cacheQuery})
		})
		latest = revision
		if raw != nil {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			return raw, nil
		}
		if instance == 0 && attempt == 0 {
			return empty()
		}
		var scanErr error
		if instance == 0 {
			scanErr = wswhiteboard.ErrBoardSearchChanged
		} else {
			search := wswhiteboard.NewBoardSearch(mode, query)
			scanErr = wswhiteboard.ScanBoardSearch(ctx, instance, revision, visit, search)
			if scanErr == nil {
				stores.observeBoardSearch("scanned")
				var hits []wswhiteboard.BoardSearchHit
				hits, scanErr = search.Results(ctx)
				if scanErr == nil {
					raw, scanErr = encodeBoardSearch(ctx, wswhiteboard.BoardSearchResponse{Revision: int(revision), Complete: true, Results: hits})
				}
				if scanErr == nil {
					stores.observeBoardSearch("encoded")
					// Encoding is cancellable and outside ownership locks. Validate and
					// publish atomically with respect to writes and instance replacement.
					published := false
					latest = 0
					stores.peekHeldByReplyID(reg.ReplyID, func(b *wswhiteboard.BoardDB) {
						latest = b.Revision()
						if b.Instance() == instance && latest == revision && ctx.Err() == nil {
							stores.search.store(boardSearchCacheKey{reg.ReplyID, instance, revision, mode, cacheQuery}, raw)
							published = true
						}
					})
					if err := ctx.Err(); err != nil {
						return nil, err
					}
					if published {
						return raw, nil
					}
					scanErr = wswhiteboard.ErrBoardSearchChanged
				}
			}
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if !errors.Is(scanErr, wswhiteboard.ErrBoardSearchChanged) {
			return nil, scanErr
		}
		latest = 0
		stores.peekHeldByReplyID(reg.ReplyID, func(b *wswhiteboard.BoardDB) { latest = b.Revision() })
		if attempt == 0 {
			stores.observeBoardSearch("retry")
		}
	}
	return encodeBoardSearch(ctx, wswhiteboard.BoardSearchResponse{Revision: int(latest), Complete: false, Results: []wswhiteboard.BoardSearchHit{}})
}
