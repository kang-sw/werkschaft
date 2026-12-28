package wsdashboard

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/kang-sw/devenv/internal/wsinbox"
)

// One message send, staged once for both delivery paths. A direct send
// resolves, writes and publishes its attachments in one d.inboxMu hold. A
// pre-router candidate stages them under d.inboxMu, releases the lock for
// classification, and commits under PageInput. Until it commits or rolls
// back, its referenced and new attachment names stay pinned against every
// sweep (d.attachPins).

// messageWrite is also used for server-generated messages, which always
// take the ordinary delivery path.
func (d *Daemon) messageWrite(dir, replyID string, raw []byte, local bool, now time.Time) (int, any) {
	req, code, msg := decodeMessage(raw)
	if code != 0 {
		return code, msg
	}
	return d.writeMessage(dir, replyID, req, local, now, &pageMessageRoute{})
}

// messageInput is a send's uploads, decoded once before any lock.
type messageInput struct {
	images []decodedImage
	files  []messageFile // text files, then binary files
}

const errCommandStagedActions = "a slash command carries no staged actions"

// checkMessage runs every check that needs no lock. A nonzero status
// answers the request: a refusal, or a slash command's outcome.
func (d *Daemon) checkMessage(dir, replyID string, req *messageRequest, local bool, now time.Time) (messageInput, int, any) {
	var in messageInput
	in.images = make([]decodedImage, 0, len(req.Images))
	for _, up := range req.Images {
		img, status, msg := decodeImage(up)
		if status != http.StatusOK {
			return in, status, msg
		}
		in.images = append(in.images, img)
	}
	textFiles, status, msg := decodeMessageFiles(req.TextFiles, req.TextFileRefs, false)
	if status != http.StatusOK {
		return in, status, msg
	}
	files, status, msg := decodeMessageFiles(req.Files, req.FileRefs, true)
	if status != http.StatusOK {
		return in, status, msg
	}
	if req.Command != "" && len(req.StagedActions) != 0 {
		return in, http.StatusBadRequest, errCommandStagedActions
	}
	typed := req.Text
	if status, answer := d.companionOptimizeCommand(replyID, req, local); status != 0 {
		return in, status, answer
	}
	if req.Text != typed && len(req.StagedActions) != 0 { // typed as "/name", expanded above
		return in, http.StatusBadRequest, errCommandStagedActions
	}
	if req.Command != "" {
		status, answer := d.sendCommand(dir, replyID, *req, local, now)
		return in, status, answer
	}
	if err := validateFilePairing(dir, replyID, req.Text, textFiles, files); err != nil {
		return in, http.StatusBadRequest, err.Error()
	}
	// A hosted backend passes a plain message verbatim, and Pi and hosted
	// Claude run a leading-slash line as a command, so a LAN viewer's text
	// starting with / would bypass the command gate. Refused, not escaped:
	// escaping would change the text the user typed.
	if !local && strings.HasPrefix(strings.TrimLeftFunc(req.Text, unicode.IsSpace), "/") {
		return in, http.StatusForbidden, "a message starting with / runs as a slash command; slash commands run only from a browser on this machine"
	}
	in.files = append(textFiles, files...)
	return in, 0, nil
}

// writeMessage publishes one send under d.inboxMu and any board
// incarnation lock. A staged candidate was checked before classification.
func (d *Daemon) writeMessage(dir, replyID string, req messageRequest, local bool, now time.Time, candidate *pageMessageRoute) (int, any) {
	var in messageInput
	if candidate.staged == nil {
		var status int
		var answer any
		if in, status, answer = d.checkMessage(dir, replyID, &req, local, now); status != 0 {
			return status, answer
		}
	}
	d.inboxMu.Lock()
	defer d.inboxMu.Unlock()
	if req.BoardIncarnation != nil && req.boardLinks() {
		unlock, admitted := d.lockBoardIncarnation(replyID, req.BoardIncarnation)
		if !admitted {
			return http.StatusConflict, "board-replaced"
		}
		defer unlock() // send and steer both use inbox -> incarnation order
	}
	var status int
	var answer any
	if candidate.staged != nil {
		status, answer = d.commitPageMessage(dir, replyID, req, candidate, now)
	} else {
		status, answer = d.sendHandoff(dir, replyID, req, in, local, now, candidate.handoff)
	}
	if status == http.StatusOK && hasBoardAnswer(req) {
		if d.answerPending == nil {
			d.answerPending = make(map[string]bool)
		}
		d.answerPending[replyID] = true
	}
	return status, answer
}

// sendMessage holds one checked message under d.inboxMu.
func (d *Daemon) sendMessage(dir, replyID string, req messageRequest, images []decodedImage, files []messageFile, operator bool, now time.Time) (int, any) {
	return d.sendHandoff(dir, replyID, req, messageInput{images, files}, operator, now, nil)
}

// sendHandoff is sendMessage with an optional resolved handoff. Its context
// is formatted after stageMessageFiles' sweep, still under d.inboxMu, and
// wsinbox appends it after validating the user's own fields.
func (d *Daemon) sendHandoff(dir, replyID string, req messageRequest, in messageInput, operator bool, now time.Time, h *routerHandoff) (int, any) {
	st, status, msg := d.stageMessageFiles(dir, replyID, req, in, now)
	if status != http.StatusOK {
		return status, msg
	}
	handoff := h.context(wsinbox.AttachmentsDir(dir))
	committed := false
	defer func() {
		if !committed {
			st.removeWritten()
		}
	}()
	if req.Steer && !d.canSteerInbox(replyID) {
		req.Steer = false
	}
	entry := st.entry(req, operator)
	var name string
	var err error
	switch {
	case handoff != "":
		name, _, err = wsinbox.SendRouterHandoff(dir, entry, now, hasBoardAnswer(req), handoff)
	case hasBoardAnswer(req):
		name, _, err = wsinbox.SendJournaled(dir, entry, now)
	default:
		name, _, err = wsinbox.Send(dir, entry, now)
	}
	if err != nil {
		return d.messageSendError(err)
	}
	committed = true
	return http.StatusOK, messageAck(wsinbox.Record{Name: name}.ID(), entry.Steer, req)
}

// messageAck is a Lead delivery's answer. merged is always false now; the
// field stays for callers that read it.
func messageAck(id string, steered bool, req messageRequest) map[string]any {
	return map[string]any{
		"id": id, "merged": false, "steered": steered,
		"textFiles": len(req.TextFiles) + len(req.TextFileRefs), "files": len(req.Files) + len(req.FileRefs),
	}
}

// messageFiles is one send's attachments after staging.
type messageFiles struct {
	dir   string
	text  string   // the user's text with file blocks appended
	paths []string // image paths: references, then uploads
	nums  []int
	// written lists the files this send created; refs the names it reuses.
	written, refs []string
	pinned        []string
	routing       []wsinbox.RouterAttachment
	settled       bool
}

// stageMessageFiles runs under d.inboxMu: resolve references before the
// sweep (sparing them: a re-send of a message cancelled more than a day ago
// references attachments no entry lists), then write new uploads. On a
// refusal it has removed every file it wrote.
func (d *Daemon) stageMessageFiles(dir, replyID string, req messageRequest, in messageInput, now time.Time) (*messageFiles, int, string) {
	attachDir := wsinbox.AttachmentsDir(dir)
	if len(req.RefNums) != 0 && len(req.RefNums) != len(req.Refs) {
		return nil, http.StatusBadRequest, fmt.Sprintf("%d image numbers for %d attachments", len(req.RefNums), len(req.Refs))
	}
	st := &messageFiles{dir: dir}
	for i, ref := range req.Refs {
		if !wsinbox.ValidAttachmentName(ref) {
			return nil, http.StatusBadRequest, fmt.Sprintf("attachment %q is not an image of this session", ref)
		}
		path := filepath.Join(attachDir, ref)
		if info, err := os.Lstat(path); err != nil || !info.Mode().IsRegular() {
			return nil, http.StatusBadRequest, fmt.Sprintf("attachment %q no longer exists: attach the image again", ref)
		}
		n := 0
		if len(req.RefNums) != 0 {
			n = req.RefNums[i]
		}
		st.paths, st.nums, st.refs = append(st.paths, path), append(st.nums, n), append(st.refs, ref)
		st.routing = append(st.routing, wsinbox.RouterAttachment{Name: ref, MIME: imageMIME(ref), Path: path})
	}
	files := in.files
	for i := range files {
		if files[i].ref == "" {
			continue
		}
		if status, msg := files[i].resolveRef(attachDir); status != http.StatusOK {
			return nil, status, msg
		}
		st.refs = append(st.refs, files[i].ref)
	}
	d.sweepAttachments(dir, now, d.companionStudioCaptureRefs(replyID, slices.Clone(st.refs)))
	written, err := writeAttachments(attachDir, in.images, files)
	st.written = written
	if err != nil {
		st.removeWritten()
		fmt.Fprintf(d.log, "dashboard: write attachments: %v\n", err)
		return nil, http.StatusInternalServerError, "could not store the attachments"
	}
	for i, img := range in.images {
		path := written[i]
		st.paths, st.nums = append(st.paths, path), append(st.nums, img.n)
		st.routing = append(st.routing, wsinbox.RouterAttachment{Name: cmpName(img.name, path), MIME: img.mime, Path: path})
	}
	if st.text, err = appendFileBlocks(req.Text, files); err != nil {
		st.removeWritten()
		return nil, http.StatusBadRequest, err.Error()
	}
	for _, file := range files { // in delivery order after appendFileBlocks
		mime := "text/plain"
		if file.binary {
			mime = "application/octet-stream"
		}
		st.routing = append(st.routing, wsinbox.RouterAttachment{Name: cmpName(file.name, file.path), MIME: mime, Path: file.path})
	}
	return st, http.StatusOK, ""
}

func cmpName(name, path string) string {
	if name != "" {
		return name
	}
	return filepath.Base(path)
}

// entry is the Lead delivery of this send. Routing keeps the user's own
// text apart from the file blocks for classification; it is never stored.
func (st *messageFiles) entry(req messageRequest, operator bool) wsinbox.Entry {
	e := req.entry(operator)
	e.Parts[0] = st.text
	e.Images, e.ImageNums = st.paths, st.nums
	e.Routing = &wsinbox.RouterInput{Text: req.Text, Attachments: slices.Clone(st.routing)}
	return e
}

func (st *messageFiles) removeWritten() {
	for _, path := range st.written {
		_ = os.Remove(path)
	}
	st.written = nil
}

// sweepAttachments is the only attachment sweep: it spares keep and every
// in-flight staged send's names. Under d.inboxMu.
func (d *Daemon) sweepAttachments(dir string, now time.Time, keep []string) {
	for name := range d.attachPins[dir] {
		keep = append(keep, name)
	}
	wsinbox.SweepAttachments(dir, now, attachmentSweepAge, keep...)
}

// pinAttachments holds st's references and new files until settle. Under
// d.inboxMu.
func (d *Daemon) pinAttachments(st *messageFiles) {
	st.pinned = slices.Clone(st.refs)
	for _, path := range st.written {
		st.pinned = append(st.pinned, filepath.Base(path))
	}
	if len(st.pinned) == 0 {
		return
	}
	if d.attachPins == nil {
		d.attachPins = make(map[string]map[string]int)
	}
	pins := d.attachPins[st.dir]
	if pins == nil {
		pins = make(map[string]int)
		d.attachPins[st.dir] = pins
	}
	for _, name := range st.pinned {
		pins[name]++
	}
}

// settleAttachments ends staging once, under d.inboxMu. A committed send
// keeps its files for the Lead or an explorer; an explorer's reused
// references get a fresh sweep age since no entry lists them. Otherwise the
// send's new files are removed.
func (d *Daemon) settleAttachments(st *messageFiles, committed, routed bool, now time.Time) {
	if st == nil || st.settled {
		return
	}
	st.settled = true
	pins := d.attachPins[st.dir]
	for _, name := range st.pinned {
		if pins[name]--; pins[name] <= 0 {
			delete(pins, name)
		}
	}
	if pins != nil && len(pins) == 0 {
		delete(d.attachPins, st.dir)
	}
	if !committed {
		st.removeWritten()
		return
	}
	if routed {
		attachDir := wsinbox.AttachmentsDir(st.dir)
		for _, ref := range st.refs {
			_ = os.Chtimes(filepath.Join(attachDir, ref), now, now)
		}
	}
}

// stageRouterCandidate checks and stages a pre-router candidate before
// classification, holding d.inboxMu only while its files are resolved and
// written. A nonzero status answers the request.
func (d *Daemon) stageRouterCandidate(dir, replyID string, req *messageRequest, local bool, now time.Time, candidate *pageMessageRoute) (int, any) {
	in, status, answer := d.checkMessage(dir, replyID, req, local, now)
	if status != 0 {
		return status, answer
	}
	d.inboxMu.Lock()
	st, status, msg := d.stageMessageFiles(dir, replyID, *req, in, now)
	if status == http.StatusOK {
		d.pinAttachments(st)
	}
	d.inboxMu.Unlock()
	if status != http.StatusOK {
		return status, msg
	}
	candidate.files = st
	staged, err := wsinbox.StageMessage(st.entry(*req, local), now, hasBoardAnswer(*req))
	if err != nil {
		return d.messageSendError(err)
	}
	candidate.staged = staged
	return 0, nil
}

// releaseStaged rolls back a candidate whose commit never ran.
func (d *Daemon) releaseStaged(candidate *pageMessageRoute) {
	if candidate.files == nil {
		return
	}
	d.inboxMu.Lock()
	d.settleAttachments(candidate.files, false, false, time.Time{})
	d.inboxMu.Unlock()
}
