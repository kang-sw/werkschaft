package wsagent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wsstate"
)

// Immutable once published on a record. These prefix counts distinguish the
// source snapshot from new mail/input addressed directly to the staged target.
type companionHandoffAccepted struct {
	Queued  int    `json:"queued,omitempty"`
	Mail    int    `json:"mail,omitempty"`
	Reports int    `json:"reports,omitempty"`
	Sends   uint64 `json:"sends,omitempty"`
}

// CommitCompanionHandoff accepts source input durably on an unactivated target,
// calls bind, flushes mail once more, and publishes exactly once before closing
// the source and transferring its mailbox tail, then releasing the target.
// Call off-actor, under the caller's launch/close fence. bind must
// recheck caller cancellation/disable immediately before its irreversible work;
// publish must not call back into actor operations. It may veto publication by
// canceling ctx before returning; activation requires that intent to survive.
// The caller serializes publication with immediate disable. The optional
// remote enqueue fence spans staging through activation and is independent of
// the binding mutex and remote submission hooks.
//
// Any error retains the source hold and the staged target. Reuse the target
// returned by CompanionHandoffDestination on retry, including after restart:
// bind may already have succeeded. Source.Target is the durable commit witness;
// a restart may finish publication/activation from it without folding again.
func (r *Runner) CommitCompanionHandoff(ctx context.Context, prevID, nextID string, bind func() error, publish func()) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if prevID == nextID || publish == nil {
		return badRequest("companion handoff requires a distinct staged recipient and publication callback")
	}
	if fence, ok := r.opts.RemoteMail.(interface{ FenceCompanionEnqueue(string) func() }); ok {
		if release := fence.FenceCompanionEnqueue(prevID); release != nil {
			defer release()
		}
	}
	// Admission is acquired off-actor: an in-flight Send may itself need the
	// actor, so waiting for it inside c.do would invert the admission order.
	_, releaseInput := r.lockMigrationInputAdmission(prevID)
	defer releaseInput()
	_, releaseTargetInput := r.lockMigrationInputAdmission(nextID)
	defer releaseTargetInput()
	r.resumeMu.Lock()
	defer r.resumeMu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	if r.stopping.Load() {
		return errClosed
	}
	dst := r.resident(nextID)
	if dst == nil {
		return errClosed
	}
	prior, ok := r.recordOf(prevID)
	if !ok || prior.CompanionRole == "" || prior.handedOff() ||
		prior.CompanionHandoffTarget != "" && prior.CompanionHandoffTarget != nextID {
		return errClosed
	}
	target := dst.record()
	if dst.closedMirror.Load() || target.CompanionRole != prior.CompanionRole {
		return errClosed
	}
	if prior.CompanionHandoffTarget == nextID && prior.ClosedAt != "" {
		if target.CompanionHandoffSource == "" {
			return nil // This runtime has already finished publication and activation.
		}
		if target.CompanionHandoffSource != prevID {
			return errClosed
		}
		// The target already accepted this transaction. Nothing from the old
		// queue may be copied again after its close dropped those inputs.
		if !dst.companionPublished {
			if bind != nil {
				if err := bind(); err != nil {
					return err
				}
			}
			if err := ctx.Err(); err != nil {
				return err
			}
			publish()
			if err := ctx.Err(); err != nil {
				return err
			}
			dst.companionPublished = true
		}
		if src := r.resident(prevID); src != nil && !src.closedMirror.Load() {
			var err error
			if !src.do(func() { err = src.close() }) {
				return errClosed
			}
			if err != nil {
				return err
			}
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := r.transferCompanionHandoffMail(prevID, nextID); err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		return dst.activateCompanionHandoff(prevID)
	}
	if prior.ClosedAt != "" || !prior.CompanionHandoffHeld {
		return errClosed
	}
	src := r.resident(prevID)
	if src == nil {
		return errClosed
	}
	var commitErr error
	copiedAttachments := make(map[string]bool)
	if !src.do(func() {
		if src.closedMirror.Load() || src.quitting || src.proc != nil || src.record().HolderID != "" {
			commitErr = errClosed
			return
		}
		check := func() error {
			if err := ctx.Err(); err != nil {
				return err
			}
			if r.stopping.Load() {
				return errClosed
			}
			if control := src.companionFold.Load(); control != nil {
				return control.ctx.Err()
			}
			return nil
		}
		stage := func() error {
			// A stopped companion still claims mail into rec.Mail, never steers
			// it. Flush retries an earlier failed record write before copying.
			src.mailChanged()
			if err := src.update(func(*Record) {}); err != nil {
				return err
			}
			snapshot := cloneMigrationRecord(src.record())
			var err error
			if !dst.do(func() { err = dst.acceptCompanionHandoff(src, snapshot, copiedAttachments) }) {
				return errClosed
			}
			return err
		}
		if commitErr = check(); commitErr != nil {
			return
		}
		if commitErr = stage(); commitErr != nil {
			return
		}
		if commitErr = check(); commitErr != nil {
			return
		}
		if !dst.companionPublished && bind != nil {
			if commitErr = bind(); commitErr != nil {
				return
			}
		}
		if commitErr = check(); commitErr != nil {
			return
		}
		// The remote fence now excludes an already-prepared Enqueue too.
		// A generic mailbox claim that arrived during binding is included.
		if commitErr = stage(); commitErr != nil {
			return
		}
		// Retain the irreversible binding and durable recipient even when
		// publication loses to disable. If the source stays open, retries must
		// stage it again: old-address input can arrive after this receipt.
		if commitErr = src.persistCompanionHandoffTarget(nextID); commitErr != nil {
			return
		}
		if commitErr = check(); commitErr != nil {
			return
		}
		if !dst.companionPublished {
			publish()
			if commitErr = ctx.Err(); commitErr != nil {
				return
			}
			dst.companionPublished = true
		}
		// Closing drops the old queue only after the destination accepted it.
		// Target remains staged even if retirement cannot finish immediately.
		if commitErr = src.close(); commitErr != nil {
			return
		}
		if commitErr = ctx.Err(); commitErr != nil {
			return
		}
		if commitErr = r.transferCompanionHandoffMail(prevID, nextID); commitErr != nil {
			return
		}
		if commitErr = ctx.Err(); commitErr != nil {
			return
		}
		commitErr = dst.activateCompanionHandoff(prevID)
	}) {
		return errClosed
	}
	return commitErr
}

// Raw mailbox posts bypass runner admission and the remote enqueue fence. Once
// close has barred source claims (including its close hooks), atomically move
// the remaining store queues before releasing the staged target. An empty
// operation is an immediate transfer, not a lifetime redirect or escrow. Retry
// moves only what remains: never reconstruct already accepted record.Mail.
func (r *Runner) transferCompanionHandoffMail(source, target string) error {
	if mail, ok := r.opts.Mail.(interface {
		TransferMail(string, string, string, []string) error
	}); ok {
		if err := mail.TransferMail("", source, target, nil); err != nil {
			return fmt.Errorf("transfer companion handoff mail: %w", err)
		}
	}
	return nil
}

// Publish the witness in memory only after its durable write succeeds. A failed
// write after binding must retry acceptance, rather than skip to publication.
func (c *conv) persistCompanionHandoffTarget(target string) error {
	c.wmu.Lock()
	defer c.wmu.Unlock()
	rec := c.record()
	rec.CompanionHandoffTarget = target
	if err := c.writeRecord(rec); err != nil {
		return err
	}
	c.mu.Lock()
	c.rec = rec
	c.syncStateLocked()
	c.mu.Unlock()
	return nil
}

func (c *conv) activateCompanionHandoff(source string) error {
	var err error
	if !c.do(func() {
		rec := c.record()
		if c.closedMirror.Load() || rec.CompanionHandoffSource != source && rec.CompanionHandoffSource != "" {
			err = errClosed
			return
		}
		c.wmu.Lock()
		rec.CompanionHandoffSource = ""
		rec.CompanionHandoffAccepted = nil
		err = c.writeRecord(rec)
		if err == nil {
			c.mu.Lock()
			c.rec = rec
			c.syncStateLocked()
			c.mu.Unlock()
		}
		c.wmu.Unlock()
		if err != nil {
			return
		}
		c.companionHold.Store(false)
		c.signalMail()
		c.signalInbox()
	}) {
		return errClosed
	}
	return err
}

// acceptCompanionHandoff runs on the target actor while both input admissions
// are fenced and the source actor is quiescent. Source bytes are copied, never
// drained or cleared. Repeated staging replaces only its own saved prefixes.
func (c *conv) acceptCompanionHandoff(src *conv, source Record, copiedAttachments map[string]bool) error {
	current := c.record()
	if c.closedMirror.Load() || c.quitting || !c.companionHold.Load() ||
		current.CompanionHandoffSource != source.ReplyID || current.CompanionRole != source.CompanionRole {
		return errClosed
	}
	accepted := companionHandoffAccepted{}
	if current.CompanionHandoffAccepted != nil {
		accepted = *current.CompanionHandoffAccepted
	}
	if accepted.Queued < 0 || accepted.Mail < 0 || accepted.Reports < 0 ||
		accepted.Queued > len(current.Queued) || accepted.Mail > len(current.Mail) || accepted.Reports > len(current.Reports) ||
		accepted.Sends > current.Sends || accepted.Sends > source.Sends {
		return errors.New("staged companion handoff input changed before publication")
	}
	queued := cloneMigrationQueued(source.Queued)
	oldAttach, newAttach := wsinbox.AttachmentsDir(src.inbox), wsinbox.AttachmentsDir(c.inbox)
	attachments := make(map[string]bool)
	for i := range queued {
		queued[i].Text = rewriteCompanionAttachmentText(queued[i].Text, oldAttach, newAttach, attachments, true)
	}
	if err := copyCompanionInbox(src.inbox, c.inbox, source.DurableInboxClaims, attachments, copiedAttachments); err != nil {
		return err
	}
	c.wmu.Lock()
	defer c.wmu.Unlock()
	next := cloneMigrationRecord(c.record())
	ownQueue := next.Queued[accepted.Queued:]
	for i := range ownQueue {
		ownQueue[i].After += source.Sends - accepted.Sends
	}
	next.Queued = append(queued, ownQueue...)
	next.Mail = append(slices.Clone(source.Mail), next.Mail[accepted.Mail:]...)
	next.Reports = append(slices.Clone(source.Reports), next.Reports[accepted.Reports:]...)
	next.stagedReports = cloneStagedReports(source.stagedReports)
	next.DurableInboxClaims = slices.Clone(source.DurableInboxClaims)
	next.Sends, next.Drained, next.Voided = next.Sends-accepted.Sends+source.Sends, source.Drained, source.Voided
	next.CompanionHandoffAccepted = &companionHandoffAccepted{
		Queued: len(source.Queued), Mail: len(source.Mail), Reports: len(source.Reports), Sends: source.Sends,
	}
	if err := c.writeRecord(next); err != nil {
		return err
	}
	c.mu.Lock()
	c.rec = next
	c.sends, c.drained, c.voided = next.Sends, next.Drained, next.Voided
	c.syncStateLocked()
	c.mu.Unlock()
	c.recordDirty = false
	c.checkedOrphanClaims = false
	c.refreshHeld()
	return nil
}

// Rewrite only recognized attachment fields and tags. A literal source path in
// prose, a textref body or a textfile preview is user content and stays intact.
func rewriteCompanionAttachmentText(text, from, to string, attachments map[string]bool, imageLines bool) string {
	var out strings.Builder
	for _, part := range wsinbox.ParseTextBlocks(text) {
		old := ""
		valid := false
		if part.TextFile != nil {
			old = part.TextFile.Path
			_, valid = wsinbox.TextAttachmentName(from, old)
		} else if part.BinFile != nil {
			old = part.BinFile.Path
			_, valid = wsinbox.BinAttachmentName(from, old)
		}
		if valid && old == filepath.Join(from, filepath.Base(old)) {
			name := filepath.Base(old)
			attachments[name] = true
			// The first path attribute belongs to the parsed header; preview
			// bytes are length-framed and must never be searched/replaced.
			part.Text = strings.Replace(part.Text, ` path="`+old+`"`, ` path="`+filepath.Join(to, name)+`"`, 1)
		} else if imageLines && part.TextFile == nil && part.BinFile == nil && part.TextRef == nil {
			lines := strings.Split(part.Text, "\n")
			for i, line := range lines {
				_, path, ok := wsinbox.ParseImageLine(line)
				if name, valid := wsinbox.AttachmentName(from, path); ok && valid && path == filepath.Join(from, name) {
					attachments[name] = true
					lines[i] = strings.Replace(line, path, filepath.Join(to, name), 1)
				}
			}
			part.Text = strings.Join(lines, "\n")
		}
		out.WriteString(part.Text)
	}
	return out.String()
}

func rewriteCompanionInboxEntry(raw []byte, from, to string, attachments map[string]bool) ([]byte, error) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		return nil, err
	}
	for _, key := range []string{"images", "parts"} {
		if len(fields[key]) == 0 {
			continue
		}
		var values []string
		if err := json.Unmarshal(fields[key], &values); err != nil {
			return nil, err
		}
		changed := false
		for i, old := range values {
			if key == "images" {
				if name, ok := wsinbox.AttachmentName(from, old); ok && old == filepath.Join(from, name) {
					attachments[name] = true
					values[i] = filepath.Join(to, name)
				}
			} else {
				values[i] = rewriteCompanionAttachmentText(old, from, to, attachments, false)
			}
			changed = changed || values[i] != old
		}
		if changed {
			value, err := json.Marshal(values)
			if err != nil {
				return nil, err
			}
			fields[key] = value
		}
	}
	return json.Marshal(fields)
}

func copyCompanionInbox(from, to string, committed []string, attachments, copied map[string]bool) error {
	held, complete, err := wsinbox.HeldComplete(from)
	if err != nil || !complete {
		return errors.Join(errors.New("read companion handoff inbox"), err)
	}
	claims, complete, err := wsinbox.PendingClaimsWithinComplete(from, 0, committed)
	if err != nil || !complete {
		return errors.Join(errors.New("read companion handoff claims"), err)
	}
	type entryCopy struct {
		path string
		raw  []byte
	}
	var entries []entryCopy
	oldAttach, newAttach := wsinbox.AttachmentsDir(from), wsinbox.AttachmentsDir(to)
	for _, bucket := range []struct {
		from, to string
		records  []wsinbox.Record
	}{{from, to, held}, {wsinbox.ClaimDir(from), wsinbox.ClaimDir(to), claims}} {
		for _, rec := range bucket.records {
			raw, err := os.ReadFile(filepath.Join(bucket.from, rec.Name))
			if err != nil {
				return err
			}
			// Preserve unknown entry metadata, IDs, commands and steer flags.
			raw, err = rewriteCompanionInboxEntry(raw, oldAttach, newAttach, attachments)
			if err != nil {
				return err
			}
			entries = append(entries, entryCopy{filepath.Join(bucket.to, rec.Name), raw})
		}
	}
	if len(attachments) > 0 {
		info, err := os.Lstat(oldAttach)
		if err != nil {
			return err
		}
		if !info.IsDir() {
			return errors.New("companion handoff attachments directory is not a directory")
		}
	}
	for name := range attachments {
		if copied[name] {
			continue // The final mail sweep never recopies immutable upload bytes.
		}
		path := filepath.Join(oldAttach, name)
		info, err := os.Lstat(path)
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return errors.New("companion handoff attachment is not a regular file")
		}
		file, err := os.Open(path)
		if err != nil {
			return err
		}
		opened, err := file.Stat()
		if err == nil && (!opened.Mode().IsRegular() || !os.SameFile(info, opened)) {
			err = errors.New("companion handoff attachment changed while opening")
		}
		if err == nil {
			err = writeCompanionHandoffFile(filepath.Join(newAttach, name), file)
		}
		closeErr := file.Close()
		if err != nil || closeErr != nil {
			return errors.Join(err, closeErr)
		}
		copied[name] = true
	}
	for _, entry := range entries {
		if err := writeCompanionHandoffFile(entry.path, bytes.NewReader(entry.raw)); err != nil {
			return err
		}
	}
	wsinbox.InvalidateNames(to)
	wsinbox.InvalidateNames(wsinbox.ClaimDir(to))
	return nil
}

func writeCompanionHandoffFile(path string, input io.Reader) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	file, err := wsstate.CreateTemp(filepath.Dir(path), ".companion-handoff-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	_, err = io.Copy(file, input)
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	if info, err := os.Lstat(path); err == nil {
		if !info.Mode().IsRegular() {
			return errors.New("companion handoff destination is not a regular file")
		}
		same, err := sameCompanionHandoffFile(file.Name(), path)
		if err != nil {
			return err
		}
		if !same {
			return errors.New("companion handoff destination already contains different input")
		}
		return nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := wsstate.AtomicReplaceFile(file.Name(), path); err != nil {
		return fmt.Errorf("accept companion handoff file: %w", err)
	}
	return nil
}

func sameCompanionHandoffFile(from, to string) (bool, error) {
	left, err := os.Open(from)
	if err != nil {
		return false, err
	}
	defer left.Close()
	right, err := os.Open(to)
	if err != nil {
		return false, err
	}
	defer right.Close()
	var a, b [32 << 10]byte
	for {
		n, x := io.ReadFull(left, a[:])
		m, y := io.ReadFull(right, b[:])
		if x != nil && !errors.Is(x, io.EOF) && !errors.Is(x, io.ErrUnexpectedEOF) {
			return false, x
		}
		if y != nil && !errors.Is(y, io.EOF) && !errors.Is(y, io.ErrUnexpectedEOF) {
			return false, y
		}
		if n != m || !bytes.Equal(a[:n], b[:m]) {
			return false, nil
		}
		if x != nil || y != nil {
			return x == y, nil
		}
	}
}
