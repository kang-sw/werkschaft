package wsdashboard

import (
	"bytes"
	"io"
	"mime"
	"net/http"

	"github.com/google/uuid"
	"github.com/kang-sw/devenv/internal/wschat"
	"github.com/kang-sw/devenv/internal/wsext"
)

// Upload bodies stay bounded in RAM, with no multipart spill files. Type 5
// bytes are staged only after the complete request passes capability/size and
// field checks. Filenames are metadata, never a path supplied to the adapter.
const extChatUploadLimit int64 = 128 << 20

type extChatUpload struct {
	filename, mime string
	data           []byte
}

func extChatSendPaths(p wschat.SendParams) error {
	for _, a := range p.Attachments {
		if a.Path != "" || wsext.ValidateBlobID(a.BlobID) != nil {
			return extChatInvalid("attachments must reference committed blob_id values, never paths")
		}
	}
	return nil
}
func (d *Daemon) extChatSendRequest(w http.ResponseWriter, r *http.Request, plugin string) (wschat.SendParams, error) {
	var req wschat.SendParams
	media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil && r.Header.Get("Content-Type") != "" {
		return req, extChatInvalid("invalid content type")
	}
	if media != "multipart/form-data" {
		if media != "" && media != "application/json" {
			return req, extChatInvalid("expected JSON or multipart/form-data")
		}
		if !extChatDecode(w, r, &req) {
			return req, errExtChatAnswered
		}
		return req, extChatSendPaths(req)
	}
	snap, ok := d.extChat.RuntimeSnapshot(plugin)
	if !ok || !snap.Enabled {
		return req, wsext.ErrPluginDisabled
	}
	caps, err := wschat.ParseCapabilities(snap.Capabilities, snap.Limits)
	if err != nil {
		return req, err
	}
	if err := caps.Require("send", "attachments_out"); err != nil {
		return req, err
	}
	if d.extBlobs == nil {
		return req, wsext.ErrCacheDisabled
	}
	r.Body = http.MaxBytesReader(w, r.Body, extChatUploadLimit)
	reader, err := r.MultipartReader()
	if err != nil {
		return req, extChatInvalid("invalid multipart body")
	}
	var files []extChatUpload
	payload := false
	maxFile := wsext.DefaultBlobMaxSizeBytes
	if snap.Limits.MaxAttachmentBytes > 0 {
		maxFile = min(maxFile, snap.Limits.MaxAttachmentBytes)
	}
	maxFiles := 32 // transport resource bound; zero adapter limits mean no adapter cap
	if snap.Limits.MaxAttachmentsPerMsg > 0 {
		maxFiles = min(maxFiles, snap.Limits.MaxAttachmentsPerMsg)
	}
	for {
		part, err := reader.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			return req, extChatInvalid("invalid or oversized multipart body")
		}
		if part.FormName() == "payload" && part.FileName() == "" && !payload {
			raw, err := io.ReadAll(io.LimitReader(part, extChatJSONLimit+1))
			_ = part.Close()
			if err != nil || len(raw) > extChatJSONLimit {
				return req, extChatInvalid("payload too large")
			}
			inner := r.Clone(r.Context())
			inner.Body = io.NopCloser(bytes.NewReader(raw))
			if !extChatDecode(w, inner, &req) {
				return req, errExtChatAnswered
			}
			payload = true
		} else if part.FormName() == "files" && part.FileName() != "" {
			if len(files) >= maxFiles {
				_ = part.Close()
				return req, extChatInvalid("too many attachments")
			}
			data, err := io.ReadAll(io.LimitReader(part, maxFile+1))
			_ = part.Close()
			if err != nil {
				return req, extChatInvalid("cannot read attachment")
			}
			if int64(len(data)) > maxFile {
				return req, extChatInvalid("attachment exceeds max_attachment_bytes")
			}
			files = append(files, extChatUpload{filename: part.FileName(), mime: part.Header.Get("Content-Type"), data: data})
		} else {
			_ = part.Close()
			return req, extChatInvalid("expected one payload and repeated files parts")
		}
	}
	if !payload {
		return req, extChatInvalid("multipart payload is required")
	}
	if err := extChatSendPaths(req); err != nil {
		return req, err
	}
	if len(files)+len(req.Attachments) > maxFiles {
		return req, extChatInvalid("too many attachments")
	}
	// Resolve previously staged attachments before writing any new files.
	for i, a := range req.Attachments {
		meta, path, err := d.extBlobs.OpenBlob(r.Context(), plugin, a.BlobID)
		if err != nil {
			return req, err
		}
		req.Attachments[i] = wschat.OutboundAttachment{BlobID: meta.BlobID, Path: path, Filename: meta.Filename, MIME: meta.Mime, SizeBytes: meta.SizeBytes}
	}
	// Validate composer fields with opaque placeholders before any file writes.
	candidate := req
	candidate.ConversationExtID = r.PathValue("conv_id")
	candidate.Attachments = append([]wschat.OutboundAttachment(nil), req.Attachments...)
	for _, file := range files {
		candidate.Attachments = append(candidate.Attachments, wschat.OutboundAttachment{BlobID: "blob_00000000000000000000000000000000", Filename: file.filename, MIME: file.mime, SizeBytes: int64(len(file.data))})
	}
	if err := d.extChat.ValidateSend(r.Context(), plugin, candidate); err != nil {
		return req, err
	}
	for _, file := range files {
		meta, err := d.extBlobs.StageDirect(r.Context(), plugin, "", file.mime, file.filename, wsext.BlobPurposeFull, file.data)
		if err != nil {
			return req, err
		}
		req.Attachments = append(req.Attachments, wschat.OutboundAttachment{BlobID: meta.BlobID})
	}
	return req, nil
}

// The decoder already wrote the bounded JSON error response.
var errExtChatAnswered = &extChatAnswered{}

type extChatAnswered struct{}

func (*extChatAnswered) Error() string { return "response already written" }

func (d *Daemon) handleExtChatSend(w http.ResponseWriter, r *http.Request) {
	plugin := r.PathValue("plugin_id")
	req, err := d.extChatSendRequest(w, r, plugin)
	if err == errExtChatAnswered {
		return
	}
	if err != nil {
		extChatError(w, err)
		return
	}
	req.ConversationExtID = r.PathValue("conv_id")
	if req.MailMeta != nil {
		req.ConversationTarget, err = d.extChat.ComposeTarget(r.Context(), plugin, req.ConversationTarget)
		if err != nil {
			extChatError(w, err)
			return
		}
	}
	if req.ClientMsgID == "" {
		req.ClientMsgID = "cmsg_" + uuid.NewString()
	}
	result, err := d.extChat.Send(r.Context(), plugin, req)
	if err != nil {
		extChatError(w, err, map[string]any{"client_msg_id": req.ClientMsgID, "workspace_id": req.WorkspaceID, "conversation_ext_id": req.ConversationExtID})
		return
	}
	// Echo-first may use a different server id than the RPC response. Read the
	// committed row by the idempotency key so both orderings return the same view.
	message, found, err := d.extChat.CommittedMessage(r.Context(), plugin, req.WorkspaceID, req.ConversationExtID, req.ClientMsgID)
	if err != nil {
		extChatError(w, err)
		return
	}
	if !found {
		message, found, err = d.extChat.Message(r.Context(), plugin, req.WorkspaceID, req.ConversationExtID, result.ExtMsgID)
		if err != nil || !found {
			extChatError(w, sqlErrExtChatMessage)
			return
		}
	}
	writeJSON(w, 200, map[string]any{"message": message})
}

// Keep unexpected post-send lookup failures generic rather than exposing SQL.
var sqlErrExtChatMessage = &wsext.ExtError{Code: wsext.ErrCodeNetworkTransient, Message: "committed message unavailable"}
