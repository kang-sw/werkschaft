package wswhiteboard

import (
	"context"
	"errors"
	"strconv"
)

// ErrBoardSearchChanged rejects a scan whose owning slot or generation changed.
// Callers must discard the request-owned scorer before retrying.
var ErrBoardSearchChanged = errors.New("whiteboard changed during search")

const boardSearchBatchRecords = 64
const boardSearchBatchBytes = 256 << 10

type boardSearchItem struct {
	topic, label, id, title, answer, quote, anchor, changedAt, answeredAt string
	settled                                                               bool
}

// ScanBoardSearch extracts immutable batches through the registry's held-slot
// callback. Neither the board nor SQL rows survive a visit; decoding and scoring
// run after both the registry and board locks have been released.
func ScanBoardSearch(ctx context.Context, instance, revision uint64, visit func(func(*BoardDB)) bool, search *BoardSearch) error {
	batch := func(read func(*BoardDB) error) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		var err error
		called := false
		held := visit(func(b *BoardDB) {
			called = true
			b.mu.Lock()
			defer b.mu.Unlock()
			if b.closed || b.instance != instance || uint64(b.generation) != revision {
				err = ErrBoardSearchChanged
				return
			}
			if err = ctx.Err(); err == nil {
				err = read(b)
			}
		})
		if !held || !called {
			return ErrBoardSearchChanged
		}
		if err != nil {
			return err
		}
		return ctx.Err()
	}
	text := newBoardSearchText()
	add := func(hit BoardSearchHit) error { return text.add(ctx, search, hit) }
	// Offsets are request-owned cells shared by item and answer hits. Only these
	// identity cells, never pending source text, survive an extraction batch.
	anchors := map[string]map[string]*int{}
	for cursor := 0; ; {
		var rows []boardSearchItem
		done := false
		err := batch(func(b *BoardDB) error {
			size := 0
			for cursor < len(b.state.Items) && len(rows) < boardSearchBatchRecords {
				if err := ctx.Err(); err != nil {
					return err
				}
				item := b.state.Items[cursor]
				label := b.state.Labels[item.Topic]
				if label == "" {
					label = item.Topic
				}
				n := len(item.Title) + len(item.Answer) + len(item.AnswerQuote) + len(item.Topic) + len(label) + len(item.ChangedAt) + len(item.AnsweredAt)
				if len(rows) > 0 && size+n > boardSearchBatchBytes {
					break
				}
				anchor := ""
				if item.Status != StatusOpen && b.display != nil {
					if s := b.display.Topics[item.Topic]; s != nil {
						anchor = s.Facts.Stream.Transitions[item.ID]
					}
				}
				rows = append(rows, boardSearchItem{item.Topic, label, strconv.Itoa(item.ID), item.Title, item.Answer, item.AnswerQuote, anchor, item.ChangedAt, item.AnsweredAt, item.Status != StatusOpen})
				size += n
				cursor++
				if size >= boardSearchBatchBytes {
					break
				}
			}
			done = cursor == len(b.state.Items)
			return nil
		})
		if err != nil {
			return err
		}
		for _, row := range rows {
			var offset *int
			if row.anchor != "" {
				if anchors[row.topic] == nil {
					anchors[row.topic] = map[string]*int{}
				}
				offset = anchors[row.topic][row.anchor]
				if offset == nil {
					offset = new(int)
					anchors[row.topic][row.anchor] = offset
				}
			}
			hit := BoardSearchHit{Kind: "board-item", Topic: row.topic, ID: row.id, Entry: row.anchor, Title: row.title, Hint: row.label, At: boardSearchTime(row.changedAt), VisibleAfter: offset, Settled: row.settled}
			if err := add(hit); err != nil {
				return err
			}
			if row.answer != "" || row.quote != "" {
				hit.Kind, hit.Title, hit.Hint, hit.At = "board-answer", row.answer+" "+row.quote, row.label+" · "+row.title, boardSearchTime(row.answeredAt)
				if err := add(hit); err != nil {
					return err
				}
			}
		}
		if done {
			break
		}
	}
	for topicIndex := 0; ; topicIndex++ {
		var topic, label, body, recap, at string
		done := false
		err := batch(func(b *BoardDB) error {
			if topicIndex >= len(b.state.Topics) {
				done = true
				return nil
			}
			doc := b.state.Topics[topicIndex]
			topic, body, recap, at = doc.Name, doc.Body, doc.Recap, doc.ChangedAt
			label = b.state.Labels[topic]
			if label == "" {
				label = topic
			}
			return nil
		})
		if err != nil {
			return err
		}
		if done {
			break
		}
		if err := add(BoardSearchHit{Kind: "board-topic", Topic: topic, Title: label, At: boardSearchTime(at)}); err != nil {
			return err
		}
		if body != "" || recap != "" {
			if err := add(BoardSearchHit{Kind: "board-body", Topic: topic, Title: recap + " " + body, Hint: label, At: boardSearchTime(at)}); err != nil {
				return err
			}
		}
		before, visible := 0, 0
		seenPanels := map[string]bool{}
		for {
			var rows []boardSearchEntry
			err := batch(func(b *BoardDB) error {
				var err error
				rows, err = b.boardSearchEntriesLocked(ctx, topicIndex, before)
				return err
			})
			if err != nil {
				return err
			}
			if len(rows) == 0 {
				break
			}
			for _, raw := range rows {
				if err := ctx.Err(); err != nil {
					return err
				}
				e, err := raw.decode()
				if err != nil {
					return err
				}
				before = raw.seq
				if !renderableEntry(e) || raw.hidden {
					continue
				}
				offset := visible
				visible++
				if p := anchors[topic][e.ID]; p != nil {
					*p = offset
				}
				title := e.Recap + " " + e.Text
				if raw.embed != "" {
					// A paired reply is visible inside the owning panel, never as a second
					// timeline row. Fetch it in its own bounded ownership visit.
					var reply boardSearchEntry
					if err := batch(func(b *BoardDB) error {
						var err error
						reply, err = b.boardSearchReplyLocked(topicIndex, raw.embed)
						return err
					}); err != nil {
						return err
					}
					paired, err := reply.decode()
					if err != nil {
						return err
					}
					title += " " + paired.Text
				}
				hit := BoardSearchHit{Kind: "board-entry", Topic: topic, Entry: e.ID, Panel: e.PanelID, EntryKind: e.Kind, Title: title, Hint: label, At: boardSearchTime(e.At), VisibleAfter: &offset}
				if err := add(hit); err != nil {
					return err
				}
				if e.Kind == EntryPanel && !seenPanels[e.PanelID] {
					seenPanels[e.PanelID] = true
					hit.Kind = "board-panel"
					if err := add(hit); err != nil {
						return err
					}
				}
			}
		}
	}
	return batch(func(*BoardDB) error { return nil })
}
