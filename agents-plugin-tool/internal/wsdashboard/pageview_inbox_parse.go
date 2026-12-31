package wsdashboard

import (
	"cmp"
	"html/template"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/kang-sw/devenv/internal/wsi18n"
	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wslive"
)

// Answers are the held message's chips and topic notes as the capsules a
// delivered message's answer block shows (ConvEntry.Answers), one per chip.
func (h HeldView) Answers() []wsinbox.AnswerLine {
	var out []wsinbox.AnswerLine
	for _, c := range h.Chips {
		out = append(out, wsinbox.AnswerLine{IDs: c.ID, Value: c.Answer, Note: c.Note})
	}
	for _, t := range h.Topics {
		out = append(out, wsinbox.AnswerLine{Topic: t.Topic, Note: t.Note})
	}
	return out
}

// AttachmentView is one image a message carries. Src is the attachment
// route's URL when Path names a file in this session's attachments
// directory; the page shows any other path as text. Num is the image's
// number, which the message's "[Image #N]" markers name it by; 0 for an
// image a message carried before images were numbered.
type AttachmentView struct {
	Path, Name, Src string
	Num             int
}

// attachmentView maps image n's path to its view: a thumbnail for a file
// that exists in attachDir, the session replyID's attachments directory,
// else the path, so a removed attachment shows as text, not a broken image.
func attachmentView(attachDir, replyID string, n int, path string) AttachmentView {
	if name, ok := wsinbox.AttachmentName(attachDir, path); ok && ValidReplyID(replyID) && regularFile(path) {
		return AttachmentView{Path: path, Name: name, Src: AttachmentSrc(replyID, name), Num: n}
	}
	return AttachmentView{Path: path, Num: n}
}

// markedText renders a message text with each image marker
// (wsinbox.ImageMarker) as a tag, escaping the rest; the page shows the text
// as it is otherwise, whitespace kept.
func markedText(lang, text string) template.HTML {
	var b strings.Builder
	last := 0
	wsinbox.ImageMarkers(text, func(start, end, n int) {
		b.WriteString(template.HTMLEscapeString(text[last:start]))
		b.WriteString(`<span class="imgtag" title="` + template.HTMLEscapeString(wsi18n.T(lang, "imgtag.title", n)) + `">#` + strconv.Itoa(n) + `</span>`)
		last = end
	})
	b.WriteString(template.HTMLEscapeString(text[last:]))
	return template.HTML(b.String())
}

func regularFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular()
}

// SelectionContentPart is an ordered display segment of existing Parts text.
// Plain keeps failed selection/capture envelopes opaque, including image-like text.
// Selection source and memo are decoded once by ParseSelections and escaped
// by html/template, never passed through markedText or a second parser.
type SelectionContentPart struct {
	Capture     *CaptureView
	Text        string
	Plain       bool
	Selection   *SelectionView
	UserCommand *wsinbox.UserCommand
}

type SelectionView struct {
	Mentions []wsinbox.Mention
	Comment  string
	Images   []AttachmentView
}

// selectionViews associates thumbnails by the current message's numbers, not
// across messages. Missing references retain their number; the original path
// line remains ordinary text through userImages' existing fallback. It also
// splits valid <ws:ucmd> blocks into structured UserCommand segments.
func selectionViews(parts []wsinbox.SelectionPart, images []AttachmentView) ([]SelectionContentPart, []AttachmentView) {
	grouped := false
	used := map[int]bool{}
	var out []SelectionContentPart
	for _, p := range parts {
		isSelectionOpaque := strings.Contains(p.Text, "<wb:selection")
		if p.Selection != nil || isSelectionOpaque {
			grouped = true
			v := SelectionContentPart{Text: p.Text, Plain: isSelectionOpaque}
			if s := p.Selection; s != nil {
				v.Selection = &SelectionView{Mentions: s.Mentions, Comment: s.Comment}
				for _, n := range s.Images {
					if used[n] {
						continue
					}
					img := AttachmentView{Num: n}
					for _, candidate := range images {
						if candidate.Num == n {
							img = candidate
							break
						}
					}
					v.Selection.Images = append(v.Selection.Images, img)
					used[n] = true
				}
			}
			out = append(out, v)
			continue
		}
		for _, cp := range wsinbox.ParseCaptures(p.Text) {
			if cp.Capture != nil {
				grouped = true
				v := &CaptureView{Capture: *cp.Capture}
				if n := cp.Capture.Image; n != nil && !used[*n] {
					img := AttachmentView{Num: *n}
					for _, candidate := range images {
						if candidate.Num == *n {
							img = candidate
							break
						}
					}
					v.Image = &img
					used[*n] = true
				}
				out = append(out, SelectionContentPart{Text: cp.Text, Capture: v})
			} else if cp.Opaque {
				grouped = true
				out = append(out, SelectionContentPart{Text: cp.Text, Plain: true})
			} else if strings.Contains(cp.Text, "<ws:ucmd") {
				for _, up := range wsinbox.ParseUserCommands(cp.Text) {
					if up.Command != nil {
						grouped = true
					}
					out = append(out, SelectionContentPart{Text: up.Text, UserCommand: up.Command})
				}
			} else {
				out = append(out, SelectionContentPart{Text: cp.Text})
			}
		}
	}
	if !grouped {
		return nil, images
	}
	var loose []AttachmentView
	for _, img := range images {
		if !used[img.Num] {
			loose = append(loose, img)
		}
	}
	return out, loose
}

// splitSelectionContent takes prose after attachment and leading block extraction.
// Extract image definitions only outside selections and <ws:ucmd> blocks so
// source/memo/command lines stay literal.
func splitSelectionContent(text, attachDir, replyID string) (string, []SelectionContentPart, []AttachmentView) {
	parts := wsinbox.ParseSelections(text)
	var images []AttachmentView
	var rest strings.Builder
	for i, p := range parts {
		// ParseSelections deliberately merges failed envelopes with adjacent
		// plain text. Keep that entire segment opaque rather than guessing a
		// second boundary grammar or extracting an image from a failed group.
		if p.Selection == nil && !strings.Contains(p.Text, "<wb:selection") {
			caps := wsinbox.ParseCaptures(p.Text)
			var seg strings.Builder
			for j, cp := range caps {
				if cp.Capture != nil || cp.Opaque {
					seg.WriteString(cp.Text)
					continue
				}
				cleaned, found := userImagesOutsideCommands(cp.Text, attachDir, replyID)
				images = append(images, found...)
				prevCapture := j > 0 && caps[j-1].Capture != nil
				nextCapture := j+1 < len(caps) && caps[j+1].Capture != nil
				if prevCapture && !strings.HasPrefix(cleaned, "\n") {
					seg.WriteByte('\n')
				}
				seg.WriteString(cleaned)
				if nextCapture && !strings.HasSuffix(cleaned, "\n") {
					seg.WriteByte('\n')
				}
			}
			parts[i].Text = seg.String()
		}
		rest.WriteString(parts[i].Text)
	}
	content, loose := selectionViews(parts, images)
	return rest.String(), content, loose
}

// userBlockProjection is shared by rendering and the copy route. Extend this
// per-block seam for display-only system rows without introducing file I/O.
type userBlockProjection struct {
	text, at     string
	parse, voice bool
	exec         *ExecNoticeView
	stamps       []deliveredStamp
	stampsOnly   bool
	systems      []deliveredSystem
	systemOnly   bool
}

func projectUserBlocks(text string) []userBlockProjection {
	blocks, ok := wsinbox.ParseUserMessages(text)
	if !ok {
		return []userBlockProjection{{text: text}}
	}
	blocks = rejoinOpaqueUserBlocks(text, blocks)
	enveloped := hasUserEnvelope(blocks)
	out := make([]userBlockProjection, 0, len(blocks))
	project := func(b wsinbox.UserMessage) userBlockProjection {
		p := userBlockProjection{text: b.Text, at: b.At, parse: !enveloped || b.At != ""}
		if ev, at, ok := parseExecNoticeWithAt(b.Text); ok {
			p.exec = ev
			if p.at == "" {
				p.at = at
			}
		} else {
			if p.parse {
				p.voice, p.text = wsinbox.ParseVoiceInput(p.text)
			}
			p.text, p.systems = projectDeliveredSystems(p.text)
			p.text, p.stamps = projectDeliveredStamps(p.text)
			p.stampsOnly = len(p.stamps) > 0 && strings.TrimSpace(p.text) == ""
			p.systemOnly = len(p.systems) > 0 && strings.TrimSpace(p.text) == ""
		}
		return p
	}
	// Without a user envelope the scanner may have trimmed legacy prose or
	// split a quoted cron tag mid-line. Only trust distinct, line-separated
	// spans here. Otherwise match against the original bytes exactly once.
	if !enveloped && !separateVerbatimBlocks(text, blocks) {
		return []userBlockProjection{project(wsinbox.UserMessage{Text: text})}
	}
	hasSystems := false
	for _, b := range blocks {
		p := project(b)
		hasSystems = hasSystems || len(p.systems) > 0
		out = append(out, p)
	}
	// Cron/verbatim spans deliberately have no At. Retain their per-block
	// projection when a valid system row exists, including mixed plain batches.
	// Otherwise preserve the original plain/legacy exec fallback byte-for-byte.
	if !enveloped && !hasSystems {
		return []userBlockProjection{project(wsinbox.UserMessage{Text: text})}
	}
	return out
}

// The inbox scanner recognizes cron/exec before length-framed attachments.
// Rejoin only boundaries inside opaque content, using original byte spans so
// both rendering and copying retain the same chips and top-level order.
func rejoinOpaqueUserBlocks(text string, blocks []wsinbox.UserMessage) []wsinbox.UserMessage {
	if len(blocks) < 2 {
		return blocks
	}
	tags := []string{"<textref", "<textfile", "<binfile", "<wb:selection", "<ws:capture", "<ws:ucmd"}
	trusted := make([]bool, len(blocks))
	needed := false
	for i, b := range blocks {
		trusted[i] = b.At != "" || strings.HasPrefix(b.Text, "<ws:cron") || strings.HasPrefix(b.Text, "<ws:exec")
		if !trusted[i] {
			for _, tag := range tags {
				needed = needed || strings.Contains(b.Text, tag)
			}
		}
	}
	if !needed {
		return blocks
	}
	starts, ends := make([]int, len(blocks)), make([]int, len(blocks))
	pos := 0
	for i, b := range blocks {
		if b.At != "" {
			// User bodies can be unescaped; their raw closing delimiter cannot
			// occur in the body and is the scanner's authoritative boundary.
			end := strings.Index(text[pos:], "</ws:user>")
			if end < 0 {
				return blocks
			}
			ends[i] = pos + end + len("</ws:user>")
		} else {
			start := strings.Index(text[pos:], b.Text)
			if start < 0 {
				return blocks
			}
			starts[i] = pos + start
			ends[i] = starts[i] + len(b.Text)
		}
		pos = ends[i]
	}

	// Each existing opaque parser runs once, never once per scanner fragment.
	opaque := map[int]int{}
	pos = 0
	for _, p := range wsinbox.ParseTextBlocks(text) {
		if p.TextRef != nil || p.TextFile != nil || p.BinFile != nil {
			opaque[pos] = pos + len(p.Text)
		}
		pos += len(p.Text)
	}
	pos = 0
	for _, p := range wsinbox.ParseSelections(text) {
		if p.Selection != nil {
			opaque[pos] = pos + len(p.Text)
		}
		pos += len(p.Text)
	}
	pos = 0
	for _, p := range wsinbox.ParseCaptures(text) {
		if p.Capture != nil {
			opaque[pos] = pos + len(p.Text)
		}
		pos += len(p.Text)
	}
	pos = 0
	for _, p := range wsinbox.ParseUserCommands(text) {
		if p.Command != nil {
			opaque[pos] = pos + len(p.Text)
		}
		pos += len(p.Text)
	}

	out := make([]wsinbox.UserMessage, 0, len(blocks))
	for i := 0; i < len(blocks); i++ {
		b, first := blocks[i], i
		if !trusted[i] {
			for pos = starts[i]; pos < ends[i]; {
				start := pos
				found := false
				for start < ends[i] {
					for _, tag := range tags {
						found = found || strings.HasPrefix(text[start:ends[i]], tag)
					}
					if found {
						break
					}
					start++
				}
				if !found {
					break
				}
				end, ok := opaque[start]
				if !ok {
					// A failed envelope has no trustworthy end. Keep its legacy
					// tail opaque only until the next decoded user boundary.
					for i+1 < len(blocks) && blocks[i+1].At == "" {
						i++
					}
					break
				}
				for i+1 < len(blocks) && ends[i] < end {
					i++
				}
				pos = end
			}
			if i != first {
				b = wsinbox.UserMessage{Text: text[starts[first]:ends[i]]}
			}
		}
		out = append(out, b)
	}
	return out
}

func separateVerbatimBlocks(text string, blocks []wsinbox.UserMessage) bool {
	if len(blocks) < 2 {
		return false
	}
	for i, b := range blocks {
		if i > 0 {
			if !strings.HasPrefix(text, "\n") {
				return false
			}
			text = strings.TrimLeft(text, "\n")
		}
		var ok bool
		if text, ok = strings.CutPrefix(text, b.Text); !ok {
			return false
		}
	}
	return text == ""
}

// splitUserEntries keeps one stream root and direct user-bubble siblings.
// A stamp-only batch still acknowledges optimistic outbox delivery.
func splitUserEntries(entries []ConvEntry, attachDir, replyID string) {
	for i, e := range entries {
		if e.Kind != wslive.RingUser {
			continue
		}
		var views []ConvEntry
		hasRows := false
		for blockIndex, p := range projectUserBlocks(e.Text) {
			v := e
			v.Key, v.Text, v.EnvelopeAt = "", p.text, p.at
			v.UserBlocks = nil
			v.ExecNotice, v.DeliveredStamps, v.StampsOnly = p.exec, p.stamps, p.stampsOnly
			v.DeliveredSystems, v.SystemOnly = p.systems, p.systemOnly
			for rowIndex := range v.DeliveredSystems {
				v.DeliveredSystems[rowIndex].Key = e.Key + "-system-" + strconv.Itoa(blockIndex) + "-" + strconv.Itoa(rowIndex)
			}
			v.VoiceInput = p.voice
			hasRows = hasRows || len(p.stamps) > 0 || len(p.systems) > 0
			if p.at != "" {
				if at, err := time.Parse("2006-01-02T15:04-07:00", p.at); err == nil {
					v.At = at.UnixMilli()
				}
			}
			if p.exec == nil && p.parse && !p.stampsOnly && !p.systemOnly {
				parseUserContentBody(&v, attachDir, replyID)
			}
			views = append(views, v)
		}
		if len(views) == 1 && !hasRows {
			views[0].Key = e.Key
			entries[i] = views[0]
		} else if len(views) > 0 {
			entries[i].UserBlocks = views
		}
	}
}

func parseExecNoticeWithAt(text string) (*ExecNoticeView, string, bool) {
	if blk, ok := wsinbox.ParseExecBlock(text); ok {
		ev, ok := parseExecNotice(blk.Body)
		return ev, blk.At, ok
	}
	ev, ok := parseExecNotice(text)
	return ev, "", ok
}

// countUserEntries counts RingUser entries that still contain at least one
// user bubble after splitUserEntries classifies legacy ws/exec notices.
func countUserEntries(entries []ConvEntry) int {
	n := 0
	for _, e := range entries {
		if e.Kind != wslive.RingUser {
			continue
		}
		if len(e.UserBlocks) > 0 {
			for _, b := range e.UserBlocks {
				if b.ExecNotice == nil && !b.StampsOnly && !b.SystemOnly {
					n++
					break
				}
			}
			continue
		}
		if e.ExecNotice == nil && !e.StampsOnly && !e.SystemOnly {
			n++
		}
	}
	return n
}

func hasUserEnvelope(blocks []wsinbox.UserMessage) bool {
	for _, b := range blocks {
		if b.At != "" {
			return true
		}
	}
	return false
}

// userBlockTexts returns exactly one raw text per rendered user bubble,
// omitting display-only rows. Projection is pure even for attachment bodies.
func userBlockTexts(text string) []string {
	var out []string
	for _, p := range projectUserBlocks(text) {
		if p.exec == nil && !p.stampsOnly && !p.systemOnly {
			out = append(out, p.text)
		}
	}
	return out
}

func parseUserContent(e *ConvEntry, attachDir, replyID string) {
	if voice, rest := wsinbox.ParseVoiceInput(e.Text); voice {
		e.VoiceInput = true
		e.Text = rest
	}
	parseUserContentBody(e, attachDir, replyID)
}

// parseUserContentBody hydrates a block after the shared projection has stripped
// exactly one leading voice tag. Direct parseUserContent callers use its wrapper.
func parseUserContentBody(e *ConvEntry, attachDir, replyID string) {
	var text string
	text, e.TextRefs, e.TextFiles, e.BinFiles = stripMessageAttachments(e.Text, attachDir, replyID)
	if lines, rest, ok := wsinbox.ParseAnswerBlock(text); ok {
		e.Answers, text = lines, rest
	}
	e.Mentions, text = wsinbox.ParseMentions(text)
	e.CloseRequests, text = wsinbox.ParseCloseRequests(text)
	e.Picks, e.Consoles, text = wsinbox.ParseWebElements(text)
	e.Text, e.Content, e.Images = splitSelectionContent(text, attachDir, replyID)
}

// userImages takes the image lines (wsinbox.ParseImageLine: the numbered
// form and the older unnumbered one) that name this session's existing
// attachments out of a delivered user message, returning the text left and
// their views. A line naming any other path, or a removed attachment, stays
// in the text.
func userImages(text, attachDir, replyID string) (string, []AttachmentView) {
	if !strings.Contains(text, "[image: ") && !strings.Contains(text, "Image #") {
		return text, nil
	}
	var kept []string
	var images []AttachmentView
	for _, line := range strings.Split(text, "\n") {
		if n, path, ok := wsinbox.ParseImageLine(strings.TrimSpace(line)); ok {
			if v := attachmentView(attachDir, replyID, n, path); v.Src != "" {
				images = append(images, v)
				continue
			}
		}
		// Keep one blank line where a removed block left two.
		if strings.TrimSpace(line) == "" && len(kept) > 0 && strings.TrimSpace(kept[len(kept)-1]) == "" {
			continue
		}
		kept = append(kept, line)
	}
	if len(images) == 0 {
		return text, nil
	}
	return strings.Trim(strings.Join(kept, "\n"), "\n"), images
}

// SentMark is the latest answer sent for one board item, from the inbox:
// Held while the message holding it is undrained.
type SentMark struct {
	ID, Answer, Note string
	Held             bool
}

// heldViews lists the held entries in the order given, the inbox's queue
// order (wsinbox.Held: steered, then the rest); attachDir and replyID map
// their images as attachmentView does.
func heldViews(held []wsinbox.Record, attachDir, replyID string) []HeldView {
	return heldViewsWithSteer(held, attachDir, replyID, true)
}

func heldViewsWithSteer(held []wsinbox.Record, attachDir, replyID string, canSteer bool) []HeldView {
	out := make([]HeldView, 0, len(held))
	for _, r := range held {
		v := HeldView{SystemNotice: r.Entry.SystemNotice, CanSteer: canSteer, ID: r.ID(), Steer: r.Entry.Steer, SteeredFrom: r.Entry.SteeredFrom, VoiceInput: r.Entry.VoiceInput, At: r.Entry.SentAt, Parts: r.Entry.Parts, Chips: r.Entry.Chips, Topics: r.Entry.Topics, Mentions: r.Entry.Mentions, CloseRequests: r.Entry.CloseRequests, StagedActions: r.Entry.StagedActions, Picks: r.Entry.Picks, Consoles: r.Entry.Consoles, Command: r.Entry.Command}
		if id, ok := r.Entry.ExecNotice(); ok {
			raw := strings.Join(r.Entry.Parts, "\n\n")
			if ev, ok := parseExecNotice(raw); ok {
				v.ExecNotice = ev
			} else {
				head := strings.TrimSpace(strings.SplitN(raw, "\n", 2)[0])
				v.ExecNotice = &ExecNoticeView{
					ID:      id,
					State:   "ended",
					Summary: execCommandSummary(head, id),
					Output:  raw,
				}
			}
			out = append(out, v)
			continue
		}
		nums := r.Entry.Nums()
		for i, path := range r.Entry.Images {
			v.Images = append(v.Images, attachmentView(attachDir, replyID, nums[i], path))
		}
		v.Parts = make([]string, len(r.Entry.Parts))
		for i, p := range r.Entry.Parts {
			prose, refs, files, bins := stripMessageAttachments(p, attachDir, replyID)
			v.Parts[i] = prose
			v.TextRefs = append(v.TextRefs, refs...)
			v.TextFiles = append(v.TextFiles, files...)
			v.BinFiles = append(v.BinFiles, bins...)
		}
		v.Content, v.Images = selectionViews(wsinbox.ParseSelections(strings.Join(v.Parts, "\n\n")), v.Images)
		out = append(out, v)
	}
	return out
}

// newestTurn is the conversation's newest finished turn: the newest RingTurn
// record of ring (oldest first); false when ring holds none.
func newestTurn(ring []wslive.RingRecord) (wslive.RingRecord, bool) {
	for i := len(ring) - 1; i >= 0; i-- {
		if ring[i].Kind == wslive.RingTurn {
			return ring[i], true
		}
	}
	return wslive.RingRecord{}, false
}

// turnStart is a finished turn's start, epoch milliseconds: its record's
// time less its duration. False when the turn carries no duration (its
// turn_end came after the state lost the turn's start, as across a daemon
// restart): its start would read as its end, and a chip sent during the
// turn would count as sent before it.
//
// The start is approximate. At is the ring file's write stamp, taken after
// the adapter's turn_end reached ws-mcp and the ring flushed, while
// DurationMs comes from the event clocks, so the start runs late by that
// latency. The answer check's held-message gate and its coalescing delay
// absorb it.
func turnStart(turn wslive.RingRecord) (int64, bool) {
	if turn.DurationMs <= 0 {
		return 0, false
	}
	return turn.At.UnixMilli() - turn.DurationMs, true
}

// settledTurnStart is the start of the conversation's newest finished turn
// (newestTurn, turnStart); 0 when there is none or it has no usable start.
// A chip sent before it was in the inbox when that turn began, and both
// adapters drain the inbox as a turn starts, so the turn has handled it.
func settledTurnStart(ring []wslive.RingRecord) int64 {
	turn, ok := newestTurn(ring)
	if !ok {
		return 0
	}
	start, _ := turnStart(turn)
	return start
}

// sentMarks derives each board item's sent mark from the inbox: the newest
// chip for the item across the drained records and then the held entries, so
// a held answer shows over an earlier delivered one. The drained records are
// on disk, so a mark survives a page reload while the newest DrainedCap
// records hold it. reasked maps a board item's ID to its latest re-ask time
// (epoch ms, PageContent.Reasked): a chip for it sent before that time
// answered an earlier ask and marks nothing, so the item waits on the user
// again. A chip without a send time (written before chips carried one)
// keeps its mark.
//
// settled is the newest settled turn's start (settledTurnStart, 0 for none):
// a drained note-only chip (no answer value) sent before it was delivered
// to a turn that has finished, so it clears its item's mark, and the item
// waits on the user again; an older value chip's mark does not come back.
// The note stays in the delivered message and the drained record. A held
// chip, and a value chip, keep their marks.
func sentMarks(drained, held []wsinbox.Record, reasked map[int]int64, settled int64) []SentMark {
	var order []string
	seen := map[string]bool{}
	marks := map[string]SentMark{}
	stale := func(c wsinbox.Chip) bool {
		if c.SentAt == 0 || len(reasked) == 0 {
			return false
		}
		id, err := strconv.Atoi(c.ID)
		if err != nil {
			return false
		}
		at, ok := reasked[id]
		return ok && c.SentAt < at
	}
	add := func(records []wsinbox.Record, isHeld bool) {
		// The newest send's chip wins, so read the chips in send order: a
		// steer moves an entry ahead of later sends in queue order (held)
		// and gives it a newer name (drained). A chip's own send time
		// counts (an entry merged before sends stopped merging holds chips
		// of several sends), its entry's when it has none; the sort is
		// stable, so a tie keeps the given order.
		type timed struct {
			c  wsinbox.Chip
			at int64
		}
		var list []timed
		for _, r := range records {
			for _, c := range r.Entry.Chips {
				at := c.SentAt
				if at == 0 {
					at = r.Entry.SentAt
				}
				list = append(list, timed{c, at})
			}
		}
		slices.SortStableFunc(list, func(a, b timed) int { return cmp.Compare(a.at, b.at) })
		for _, tc := range list {
			c := tc.c
			if stale(c) {
				continue
			}
			if !isHeld && c.Answer == "" && c.SentAt > 0 && c.SentAt < settled {
				delete(marks, c.ID)
				continue
			}
			if !seen[c.ID] {
				seen[c.ID] = true
				order = append(order, c.ID)
			}
			marks[c.ID] = SentMark{ID: c.ID, Answer: c.Answer, Note: c.Note, Held: isHeld}
		}
	}
	add(drained, false)
	add(held, true)
	out := make([]SentMark, 0, len(order))
	for _, id := range order {
		if m, ok := marks[id]; ok {
			out = append(out, m)
		}
	}
	return out
}

// userImagesOutsideCommands keeps command bodies opaque during image extraction.
func userImagesOutsideCommands(text, attachDir, replyID string) (string, []AttachmentView) {
	var images []AttachmentView
	var cleanedText string

	if strings.Contains(text, "<ws:ucmd") {
		ups := wsinbox.ParseUserCommands(text)
		var seg strings.Builder
		for j, up := range ups {
			if up.Command != nil {
				seg.WriteString(up.Text)
				continue
			}
			cleaned, found := userImages(up.Text, attachDir, replyID)
			images = append(images, found...)
			prevCmd := j > 0 && ups[j-1].Command != nil
			nextCmd := j+1 < len(ups) && ups[j+1].Command != nil
			if cleaned == "" {
				if prevCmd && nextCmd {
					seg.WriteByte('\n')
				}
				continue
			}
			if prevCmd && !strings.HasPrefix(cleaned, "\n") && !strings.HasPrefix(cleaned, "\r\n") {
				seg.WriteByte('\n')
			}
			seg.WriteString(cleaned)
			if nextCmd && !strings.HasSuffix(cleaned, "\n") {
				seg.WriteByte('\n')
			}
		}
		cleanedText = seg.String()
	} else {
		var found []AttachmentView
		cleanedText, found = userImages(text, attachDir, replyID)
		images = append(images, found...)
	}
	return cleanedText, images
}
