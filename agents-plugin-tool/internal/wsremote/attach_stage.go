package wsremote

import (
	"context"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"time"

	"github.com/kang-sw/devenv/internal/wsattach"
	"github.com/kang-sw/devenv/internal/wsblob"
	"github.com/kang-sw/devenv/internal/wsinbox"
)

// One bridge-owned goroutine processes one job at a time (concurrency <= 2).
// No file or network work runs under Store.mu or on either receive loop.
func (b *Bridge) attachmentJobWorker(s *Store) {
	timer := time.NewTimer(0)
	defer timer.Stop()
	for {
		select {
		case <-b.ctx.Done():
			return
		case <-s.attachWake:
		case <-timer.C:
		}
		if b.ctx.Err() != nil {
			return
		}
		j, due, wait := s.nextAttachJob()
		if due {
			err := b.processAttachmentJob(s, j)
			if b.ctx.Err() != nil {
				return
			}
			if err != nil {
				// A failed persistence operation retains the previous RAM/disk state.
				// Avoid spinning when even retry bookkeeping cannot be committed.
				wait = b.opts.RetryInitial
			} else {
				wait = 0
			}
		}
		if !timer.Stop() {
			select {
			case <-timer.C:
			default:
			}
		}
		timer.Reset(wait)
	}
}

func (b *Bridge) processAttachmentJob(s *Store, j attachJob) error {
	if j.Source == attachJobRoom {
		return b.processRoomAttachmentJob(s, j)
	}
	if !j.Request.Ready {
		c := s.attachmentContext()
		session := j.Request.Device.SessionReplyID
		if j.Source == attachJobMesh {
			session = j.Request.Mesh.ToSession
		}
		inbox, ok := "", false
		if c.SessionInbox != nil {
			inbox, ok = c.SessionInbox(session)
		}
		if !ok || inbox == "" {
			// A target can disappear after queueing. Mesh must still produce its
			// ordinary refusal; device admission likewise supplies its normal gate.
			text := j.Request.Device.Text
			if j.Source == attachJobMesh {
				text = j.Request.Mesh.Text
			}
			results := make([]string, len(j.Request.Attachments))
			for i, d := range j.Request.Attachments {
				results[i] = "[attachment unavailable: " + wsattach.SanitizeName(d.Name) + "]"
			}
			j.Request.Text = rewriteAttachments(text, j.Request.Attachments, results)
			j.Request.Ready = true
		} else {
			if len(j.Request.Results) != len(j.Request.Attachments) {
				j.Request.Results = make([]string, len(j.Request.Attachments))
			}
			retry := false
			for i, d := range j.Request.Attachments {
				if j.Request.Results[i] != "" {
					continue
				}
				result, err := stageAttachment(b.ctx, c.BlobStore, inbox, j.ID, i+1, d)
				if b.ctx.Err() != nil {
					return b.ctx.Err()
				}
				if err != nil {
					if s.opts.Now().Before(j.CreatedAt.Add(attachJobLifetime)) {
						retry = true
						continue
					}
					result = "[attachment unavailable: " + wsattach.SanitizeName(d.Name) + "]"
				}
				j.Request.Results[i] = result
			}
			// Retention is scoped to this inbox, including partial attempts.
			wsinbox.SweepStagedAttachments(inbox, s.opts.Now(), wsinbox.StagedAttachmentMaxAge)
			if retry {
				return s.retryAttachJob(j, b.opts.RetryInitial, b.opts.RetryMax)
			}
			text := j.Request.Device.Text
			if j.Source == attachJobMesh {
				text = j.Request.Mesh.Text
			}
			j.Request.Text = rewriteAttachments(text, j.Request.Attachments, j.Request.Results)
			j.Request.Ready = true
		}
		// Freeze text before admission: existing ingress rejects a retry that
		// changes the body of an already prepared event.
		if err := s.saveAttachJob(j); err != nil {
			return err
		}
	}
	if err := b.deliverAttachmentJob(s, j); err != nil {
		if b.ctx.Err() != nil {
			return b.ctx.Err()
		}
		return s.retryAttachJob(j, b.opts.RetryInitial, b.opts.RetryMax)
	}
	return s.deleteAttachJob(j.ID)
}

func rewriteAttachments(text string, descriptors []wsattach.Descriptor, results []string) string {
	byID := make(map[string]int, len(descriptors))
	seen := make([]bool, len(descriptors))
	for i, d := range descriptors {
		byID[d.AttachID] = i
	}
	text = wsattach.Rewrite(text, func(t wsattach.Tag) string {
		if i, ok := byID[t.ID]; ok {
			seen[i] = true
			return results[i]
		}
		return text[t.Start:t.End]
	})
	for i, result := range results {
		if !seen[i] {
			if text != "" {
				text += "\n"
			}
			text += result
		}
	}
	return text
}

// Open's framing error deliberately hides the source error. Keep a read witness
// so actual network interruptions retry, while EOF/truncation fails closed.
type attachReadWitness struct {
	io.Reader
	err error
}

func (r *attachReadWitness) Read(p []byte) (int, error) {
	n, err := r.Reader.Read(p)
	if err != nil && err != io.EOF && err != io.ErrUnexpectedEOF {
		r.err = err
	}
	return n, err
}

func stageAttachment(ctx context.Context, store AttachmentBlobStore, inbox, jobID string, idx int, d wsattach.Descriptor) (string, error) {
	name := wsattach.SanitizeName(d.Name)
	rejected := "[attachment rejected: " + name + " (integrity check failed)]"
	if store == nil {
		return "", errors.New("wsremote: blob storage unavailable")
	}
	body, err := store.Get(ctx, d.BlobID, wsblob.SealedSize(d.Size))
	if err != nil {
		if errors.Is(err, wsblob.ErrBlobNotFound) {
			return "[attachment expired: " + name + "]", nil
		}
		if errors.Is(err, wsblob.ErrLength) || errors.Is(err, wsblob.ErrTooLarge) {
			return rejected, nil
		}
		return "", err
	}
	defer body.Close()
	// A failed Open can have emitted authenticated prefix chunks. This temp
	// file is always discarded; Stage sees it only after full verification.
	tmp, err := os.CreateTemp("", "ws-attach-*")
	if err != nil {
		return "", err
	}
	defer func() { _ = tmp.Close(); _ = os.Remove(tmp.Name()) }()
	cek, err := wsblob.DecodeCEK(d.CEK)
	if err != nil {
		return rejected, nil
	}
	nonce, err := wsblob.DecodeNonce(d.Nonce)
	if err != nil {
		return rejected, nil
	}
	reader := &attachReadWitness{Reader: body}
	hash, err := wsblob.Open(tmp, reader, wsblob.Key{CEK: cek, Nonce: nonce}, d.Size)
	if reader.err != nil && !errors.Is(reader.err, wsblob.ErrLength) {
		return "", reader.err
	}
	if err != nil {
		var fileErr *os.PathError
		if errors.As(err, &fileErr) {
			return "", err
		}
		return rejected, nil
	}
	if hex.EncodeToString(hash[:]) != d.SHA256 {
		return rejected, nil
	}
	var first [512]byte
	n, err := tmp.ReadAt(first[:], 0)
	if err != nil && err != io.EOF {
		return "", err
	}
	mime := wsattach.Sniff(first[:n])
	if wsattach.Kind(mime) == "image" && (d.Kind != "image" || d.Mime != mime) {
		mime = "application/octet-stream"
	}
	path, err := wsattach.Stage(inbox, jobID, idx, name, mime, io.NewSectionReader(tmp, 0, d.Size))
	if err != nil {
		return "", err
	}
	return wsattach.ReceiverTag(path, name, mime, d.Size), nil
}
