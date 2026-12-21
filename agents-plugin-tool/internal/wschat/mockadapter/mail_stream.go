package mockadapter

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"

	"github.com/kang-sw/devenv/internal/wsext"
)

// Oversized regular mail payloads travel only through the scoped
// mail-archive staging pair (prepare/write/commit), never inside RPC
// frames and never through the capped legacy blob path. Payload bytes are
// produced and hashed incrementally in bounded chunks; the staging path
// handed back by the host is used only for the duration of one transfer
// and is never stored in demo state or emitted in any record.

const largeMailAttachmentSize int64 = 25<<20 + 8191

const mailStreamChunk = 32 * 1024

var errMailStreamUpgrade = &wsext.RPCError{
	Code:    wsext.JSONRPCMethodNotFound,
	Message: "oversized mail attachment requires a mail_archive_stream host",
}

// writeLargeMailPattern writes total deterministic bytes to w in bounded
// chunks, returning the SHA-256 hex digest and byte count of what was
// written. The byte at absolute offset n depends only on n and the seed,
// so the payload is reproducible without being held in memory.
func writeLargeMailPattern(w io.Writer, seed int64, total int64) (string, int64, error) {
	h := sha256.New()
	mw := io.MultiWriter(w, h)
	buf := make([]byte, mailStreamChunk)
	var written int64
	for written < total {
		end := written + mailStreamChunk
		if end > total {
			end = total
		}
		chunk := end - written
		for i := written; i < end; i++ {
			buf[i-written] = byte((i*131 + (i >> 3) + seed) & 0xff)
		}
		n, err := mw.Write(buf[:chunk])
		written += int64(n)
		if err != nil {
			return "", written, err
		}
		if n != int(chunk) {
			return "", written, io.ErrShortWrite
		}
	}
	return hex.EncodeToString(h.Sum(nil)), written, nil
}

func isLowerSHA256Hex(s string) bool {
	if len(s) != 64 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}

// stageLargeMailAttachment commits one oversized regular payload through
// the scoped archive staging path. No expected size or hash is supplied
// at prepare (or commit): the host computes the authoritative values and
// the adapter adopts them from the commit result. Already-committed
// attachments are never re-staged.
func (p *peer) stageLargeMailAttachment(msgID string, att *mailAttachmentState) error {
	if att.SHA256 != "" {
		return nil
	}
	if !p.hostHasStream() {
		return errMailStreamUpgrade
	}
	var prepared wsext.MailArchiveBlobPrepareResult
	params := wsext.MailArchiveBlobPrepareParams{
		WorkspaceExtID: WorkspaceID,
		ExtMsgID:       msgID,
		MIME:           att.MIME,
		Filename:       att.Filename,
	}
	if err := p.call(wsext.MethodMailArchiveBlobPrepare, params, &prepared); err != nil {
		return err
	}
	committed := false
	defer func() {
		if !committed {
			_ = p.call(wsext.MethodMailArchiveBlobAbort, wsext.MailArchiveBlobAbortParams{BlobToken: prepared.BlobToken}, nil)
		}
	}()
	file, err := os.OpenFile(prepared.Path, os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	_, written, werr := writeLargeMailPattern(file, p.opts.Seed, att.SizeBytes)
	cerr := file.Close()
	if werr != nil {
		return werr
	}
	if cerr != nil {
		return cerr
	}
	if written != att.SizeBytes {
		return errors.New("large mail attachment short write")
	}
	var result wsext.MailArchiveBlobCommitResult
	if err := p.call(wsext.MethodMailArchiveBlobCommit, wsext.MailArchiveBlobCommitParams{BlobToken: prepared.BlobToken}, &result); err != nil {
		return err
	}
	committed = true
	if result.SizeBytes != att.SizeBytes || !isLowerSHA256Hex(result.SHA256) {
		return errors.New("mail archive commit result mismatch")
	}
	att.SHA256 = result.SHA256
	att.SizeBytes = result.SizeBytes
	if result.MIME != "" {
		att.MIME = result.MIME
	}
	return nil
}

// consumeStreamedAttachment streams one host-staged outbound attachment
// file through a hash without loading it into memory and without keeping
// its path. The declared SHA-256 and size (when supplied) are verified
// against the bytes actually read; the returned identity is the verified
// SHA-256 the adapter may echo as mailarchive:<sha256>.
func consumeStreamedAttachment(path, expectedSHA string, expectedSize int64) (string, int64, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", 0, err
	}
	defer file.Close()
	h := sha256.New()
	var reader io.Reader = file
	if expectedSize > 0 {
		reader = io.LimitReader(file, expectedSize+1)
	}
	n, err := io.Copy(h, reader)
	if err != nil {
		return "", 0, err
	}
	sum := hex.EncodeToString(h.Sum(nil))
	if expectedSHA != "" && !equalFoldASCII(sum, expectedSHA) {
		return "", 0, &wsext.RPCError{Code: -32602, Message: "streamed attachment sha256 mismatch"}
	}
	if expectedSize > 0 && n != expectedSize {
		return "", 0, &wsext.RPCError{Code: -32602, Message: "streamed attachment size mismatch"}
	}
	return sum, n, nil
}

// stageRegularMailAttachments stages the regular (legacy-sized) mail
// payloads through the capped legacy blob path before the first record
// referencing them is upserted to an archive-enabled host. The host
// mail archive import fails on uncached ext_ref-only attachments, so a
// lazy mock:mail-* ref is not representable there once the host
// negotiated mail_archive_stream; the returned BlobID is exposed on the
// record instead (ext_ref blob:<id>). Legacy hosts (no stream
// capability) keep the lazy refs and receive no staging calls, and a
// payload that already carries a BlobID (staged earlier or echoed by a
// host blob/fetch) is never re-staged on triage.
func (p *peer) stageRegularMailAttachments(msgs ...*mailMessageState) error {
	if !p.hostHasStream() {
		return nil
	}
	for _, m := range msgs {
		for i := range m.Attachments {
			att := &m.Attachments[i]
			if att.BlobID != "" || att.SHA256 != "" || att.ExternalLink || att.RequiresStream {
				continue
			}
			if att.ExtRef != smallReportRef && att.ExtRef != smallOlderRef {
				continue
			}
			id, err := p.blob(att.ExtRef, "full")
			if err != nil {
				return err
			}
			att.BlobID = id
		}
	}
	return nil
}

// streamedSendAttachments reports whether any outbound attachment is a
// streamed mail attachment (SHA-256 + host-staged Path, no BlobID). When
// one is present every streamed byte stream is consumed and verified
// incrementally; descriptors keep only the verified SHA-256/size, never
// the staging path. Non-streamed attachments in the same send keep their
// legacy blob descriptor.
func (p *peer) streamedSendAttachments(attachments []any) ([]mailAttachmentState, bool, error) {
	streamed := false
	for _, a := range attachments {
		v, _ := a.(map[string]any)
		if str(v, "sha256") != "" && str(v, "path") != "" && str(v, "blob_id") == "" {
			streamed = true
			break
		}
	}
	if !streamed {
		return nil, false, nil
	}
	out := make([]mailAttachmentState, 0, len(attachments))
	for _, a := range attachments {
		v, _ := a.(map[string]any)
		sizeF, _ := v["size_bytes"].(float64)
		att := mailAttachmentState{Filename: str(v, "filename"), MIME: str(v, "mime"), SizeBytes: int64(sizeF)}
		if str(v, "sha256") != "" && str(v, "path") != "" && str(v, "blob_id") == "" {
			sum, n, err := consumeStreamedAttachment(str(v, "path"), str(v, "sha256"), att.SizeBytes)
			if err != nil {
				return nil, true, err
			}
			att.SHA256 = sum
			att.SizeBytes = n
		} else {
			att.BlobID = str(v, "blob_id")
			if att.BlobID != "" {
				att.ExtRef = "blob:" + att.BlobID
			}
		}
		out = append(out, att)
	}
	return out, true, nil
}

// commitSentMailMessage commits a sent message in demo mail state so
// later triage and history observe it like any seeded record. Streamed
// sends stay PendingEcho until a later history page or triage delta
// echoes them with the scoped mailarchive:<sha256> descriptor; ordinary
// (non-streamed) sends are marked Delivered by the caller once their
// immediate upsert was acknowledged.
func (p *peer) commitSentMailMessage(msg *mailMessageState) {
	if p.mail == nil {
		p.mail = newMailState(p.timestamp(), p.opts.Seed)
	}
	if p.mail.folder(msg.FolderID) == nil {
		folder := &mailFolderState{ID: msg.FolderID, Role: "", Name: msg.FolderID}
		p.mail.folders = append(p.mail.folders, folder)
		p.mail.folderByID[folder.ID] = folder
	}
	p.mail.msgs = append(p.mail.msgs, msg)
	p.mail.byID[msg.ID] = msg
}

func equalFoldASCII(a, b string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := 0; i < len(a); i++ {
		ca, cb := a[i], b[i]
		if 'A' <= ca && ca <= 'Z' {
			ca += 'a' - 'A'
		}
		if 'A' <= cb && cb <= 'Z' {
			cb += 'a' - 'A'
		}
		if ca != cb {
			return false
		}
	}
	return true
}
