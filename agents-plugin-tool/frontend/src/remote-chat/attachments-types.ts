/** Opaque blob metadata travels only inside the existing encrypted envelopes. */
export interface AttachmentDescriptor {
  attach_id: string;
  blob_id: string;
  cek: string;
  nonce: string;
  sha256: string;
  mime: string;
  name: string;
  size: number;
  kind: "image" | "file";
  thumb_b64?: string;
}
export type ApprovalAttachment = Omit<AttachmentDescriptor, "blob_id" | "cek" | "nonce">;
export interface TransferRecipient {
  host_id: string;
  host_label: string;
  session_reply_id: string;
  session_label: string;
}
export type TransferStatus = "pending_approval" | "approved" | "denied" | "expired" | "delivered" | "failed";
export interface TransferApprovalRequestEnvelope {
  v: 1;
  type: "transfer_approval_request";
  event_id: string;
  transfer_id: string;
  sender_host_id: string;
  sender_host_label: string;
  sender_session_reply_id: string;
  sender_label: string;
  conv_id: string;
  room_title: string;
  recipients: TransferRecipient[];
  text_preview: string;
  attachments: ApprovalAttachment[];
  created_at: string;
  expires_at: string;
  ts: string;
}
export interface TransferApprovalDecisionEnvelope {
  v: 1;
  type: "transfer_approval_decision";
  transfer_id: string;
  decision: "approve" | "deny";
  sha256: string[];
  recipients: Pick<TransferRecipient, "host_id" | "session_reply_id">[];
  ts: string;
}
export interface TransferApprovalStatusEnvelope {
  v: 1;
  type: "transfer_approval_status";
  event_id: string;
  transfer_id: string;
  status: TransferStatus;
  decided_by: string;
  reason: string;
  skipped: Omit<TransferRecipient, "session_label">[];
  ts: string;
}
/** Type 2 metadata in the existing id-keyed vapid store; no decrypted blobs. */
export interface TransferApprovalRecord {
  id: string;
  host_id: string;
  transfer_id: string;
  request?: TransferApprovalRequestEnvelope;
  status: TransferStatus;
  decided_by: string;
  reason: string;
  skipped: TransferApprovalStatusEnvelope["skipped"];
  updated_at: string;
  deciding?: boolean;
}
