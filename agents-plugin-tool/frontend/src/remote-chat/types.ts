import type { AttachmentDescriptor, TransferApprovalRequestEnvelope, TransferApprovalDecisionEnvelope, TransferApprovalStatusEnvelope } from "./attachments-types.ts";
export type { AttachmentDescriptor, ApprovalAttachment, TransferRecipient, TransferStatus, TransferApprovalRecord, TransferApprovalRequestEnvelope, TransferApprovalDecisionEnvelope, TransferApprovalStatusEnvelope } from "./attachments-types.ts";
import type { LocalDaemonHostAdapter } from "./adapters.ts";
import type { RemoteChatBroker } from "./broker.ts";

export type BindingMode = "unbound" | "local_only" | "remote_bound";
export type DeliveryMode = "auto-wake" | "manual-poll" | "stopped" | "ineligible";
export type FanoutMode = "pwa" | "daemon";
export type RoomStopReason = "" | "paused" | "hop_limit" | "loop_breaker" | "peer_unsupported" | "mesh_unavailable";
export type ConversationKind = "dm" | "group";
export type TurnState = "idle" | "busy" | "stopped";
export type TransportKind = "local_only" | "cf_oauth" | "direct_relay_ws";
export type ConnectionState = "disconnected" | "connecting" | "connected" | "error";

export interface SessionDirectoryEntry {
  session_reply_id: string;
  session_label: string;
  workspace_key?: string;
  workspace_name?: string;
  worktree_key?: string;
  is_root?: boolean;
  is_plain_folder?: boolean;
  dir_name: string;
  branch_name: string;
  harness: string;
  hosted: boolean;
  remote_wakeable?: boolean;
  binding_mode: BindingMode;
  delivery_mode: DeliveryMode;
  turn_state: TurnState;
  status: string;
  subagent_count?: number;
  background_task_count?: number;
  updated_at: string;
}

export interface MessageEnvelope {
  attachments?: AttachmentDescriptor[];
  v: 1;
  type: "message";
  event_id: string;
  conv_id: string;
  conv_kind: ConversationKind;
  session_reply_id: string;
  room_title: string;
  sender: string;
  members: string;
  text: string;
  ts: string;
}

export interface RoomMember {
  host_id: string;
  session_reply_id: string;
  label: string;
  muted: boolean;
}
export interface RoomManifest {
  conv_id: string;
  manifest_rev: number;
  updated_by_device: string;
  title: string;
  fanout_mode: FanoutMode;
  members: RoomMember[];
  hop_budget: number;
  paused: boolean;
}
export interface DeviceCapabilitiesEnvelope {
  v: 1;
  type: "device_capabilities";
  features: string[];
  ts?: string;
}
export interface RoomManifestUpsertEnvelope {
  v: 1;
  type: "room_manifest_upsert";
  manifest: RoomManifest;
  ts: string;
}
export interface RoomControlEnvelope {
  v: 1;
  type: "room_control";
  conv_id: string;
  action: "pause" | "resume" | "reset_hops";
  control_id: string;
  manifest?: RoomManifest;
  ts: string;
}
export interface RoomSyncManifestEnvelope {
  v: 1;
  type: "room_sync_manifest";
  event_id: string;
  manifest: RoomManifest;
  ts: string;
}
export interface RoomSyncEventEnvelope {
  attachments?: AttachmentDescriptor[];
  v: 1;
  type: "room_sync_event";
  event_id: string;
  origin_event_id: string;
  conv_id: string;
  display_only: true;
  role: "agent" | "human";
  origin_host_id: string;
  session_reply_id: string;
  sender_label: string;
  text: string;
  hop: number;
  manifest_rev: number;
  forwarding_stopped: boolean;
  stop_reason: RoomStopReason;
  skipped_hosts: string[];
  ts: string;
}

export interface VapidPrivateJWK {
  kty: "EC";
  crv: "P-256";
  x: string;
  y: string;
  d: string;
}

export interface PushCredentials {
  endpoint: string;
  p256dh: string;
  auth: string;
  vapid_public_key: string;
  vapid_private_jwk: VapidPrivateJWK;
}

export type PushPreviewMode = "full" | "sender_only" | "generic";
export interface DevicePushPrefs { preview_mode: PushPreviewMode }
export interface PushPrefsUpsertEnvelope {
  v: 1;
  type: "push_prefs_upsert";
  preview_mode: PushPreviewMode;
  muted_conv_ids: string[];
  ts: string;
}

export interface PushSubscribeEnvelope {
  v: 1;
  type: "push_subscribe";
  push: PushCredentials;
  ts: string;
}

export interface PushUnsubscribeEnvelope {
  v: 1;
  type: "push_unsubscribe";
  ts: string;
}

interface ConversationEnvelope {
  v: 1;
  event_id: string;
  conv_id: string;
  session_reply_id: string;
  ts: string;
  seq?: number;
}

export interface ReplyEnvelope extends ConversationEnvelope {
  attachments?: AttachmentDescriptor[];
  type: "reply";
  handle: string;
  text: string;
}

export type ReceiptStatus = "queued" | "delivered_to_mailbox" | "consumed_by_cli" | "rejected";

export interface ReceiptEnvelope extends ConversationEnvelope {
  type: "receipt";
  orig_event_id: string;
  status: Exclude<ReceiptStatus, "queued">;
  reason: string;
}

export interface TurnStatusEnvelope extends ConversationEnvelope {
  type: "turn_status";
  status: "turn_busy" | "turn_idle" | "turn_ended_no_reply";
  subagent_count?: number;
  background_task_count?: number;
}

export interface SystemNoticeEnvelope extends ConversationEnvelope {
  type: "system_notice";
  text: string;
}

export interface DirectorySnapshotEnvelope {
  attachments?: boolean;
  v: 1;
  type: "directory_snapshot";
  daemon_room_fanout?: boolean;
  entries: SessionDirectoryEntry[];
  ts: string;
}

export interface DirectoryDeltaEnvelope {
  attachments?: boolean;
  v: 1;
  type: "directory_delta";
  daemon_room_fanout?: boolean;
  upsert: SessionDirectoryEntry[];
  remove: string[];
  relay_moved?: { relay_url: string };
  mesh_notice?: import("./mesh-notice.ts").MeshNotice;
  ts: string;
}

export type RoomTrafficEnvelope = RoomManifestUpsertEnvelope | RoomControlEnvelope;
export interface PendingRoomSync {
  id: string;
  hosts: string[];
  account_id?: string;
  slot_id?: string;
  envelope: RoomTrafficEnvelope;
}
export type HostEnvelope = TransferApprovalRequestEnvelope | TransferApprovalStatusEnvelope | RoomSyncManifestEnvelope | RoomSyncEventEnvelope | DirectorySnapshotEnvelope | DirectoryDeltaEnvelope | ReplyEnvelope | ReceiptEnvelope | TurnStatusEnvelope | SystemNoticeEnvelope;
export type DeviceEnvelope = TransferApprovalDecisionEnvelope | PushPrefsUpsertEnvelope | DeviceCapabilitiesEnvelope | RoomManifestUpsertEnvelope | RoomControlEnvelope | MessageEnvelope | PushSubscribeEnvelope | PushUnsubscribeEnvelope;

export interface RemoteAPIError {
  code: string;
  message: string;
  detail?: Record<string, unknown>;
}

export interface ServeStatusView {
  pwa_origin?: string;
  pwa_origin_override?: string;
  transport_kind: TransportKind;
  host_id: string;
  host_name: string;
  relay_url: string;
  has_host_token: boolean;
  connection_state: ConnectionState;
  last_error: string;
  paired_count: number;
  worker_name?: string;
  has_staged_cf_worker?: boolean;
  can_verify_only?: boolean;
}

export interface ServeConfigInput {
  transport_kind: TransportKind;
  relay_url: string;
  host_token: string;
  host_name: string;
}

export interface ServeHealthResult {
  health_ok: boolean;
  auth_ok: boolean;
  protocol: string;
  error?: RemoteAPIError;
}

export type CFDeployStep = "preflight" | "oauth" | "deploy" | "secret" | "verify" | "connect" | "";
export interface CFDeployStatus {
  job_id: string;
  state: "idle" | "running" | "succeeded" | "failed" | "cancelled";
  step: CFDeployStep;
  worker_name?: string;
  oauth_url?: string;
  worker_url?: string;
  can_verify_only?: boolean;
  last_probe_detail?: string;
  error?: {
    step: CFDeployStep;
    code: "missing_node_toolchain" | "multiple_accounts_select" | "subdomain_required" | "oauth_timeout" | "cancelled" | "deploy_failed" | "no_pending_deploy" | "auth_required" | "teardown_failed";
    message: string;
    accounts?: { id: string; name: string }[];
  };
}

export interface PairCreateResult {
  pwa_pair_url?: string;
  pwa_origin?: string;
  pairing_code: string;
  pair_uri: string;
  qr_svg: string;
  expires_at: string;
  /** Effective account pairing options; present only on account member hosts. */
  account_pairing?: { scope: "account" | "host"; approver: boolean };
}

export interface PairedDeviceView {
  device_id: string;
  label: string;
  kind: string;
  online: boolean;
  push_enabled: boolean;
  paired_at: string;
  last_seen_at: string;
}

export interface HostRecord {
  attachments?: boolean;
  host_id: string;
  host_name: string;
  relay_url: string;
  account_id?: string;
  grant_id?: string;
  host_public_key?: string;
  device_private_key?: string;
  device_public_key?: string;
  slot_id?: string;
  slot_token?: string;
  last_seq: number;
  status: "local" | "paired" | "unpaired" | "revoked";
  is_local: boolean;
  updated_at: string;
  paired_at?: string;
}

export interface MemberRef {
  label?: string;
  host_id: string;
  session_reply_id: string;
  muted?: boolean;
}

export interface ContactSession extends SessionDirectoryEntry {
  host_id: string;
}

export interface ConversationRecord {
  push_muted?: boolean;
  fanout_mode?: FanoutMode;
  manifest_rev?: number;
  updated_by_device?: string;
  daemon_account_id?: string;
  daemon_hop_event_ts?: string;
  daemon_hop_origin_ts?: Record<string, string>;
  daemon_hop_reset_id?: string;
  daemon_hop_reset_seq?: number;
  daemon_hop_reset_parents?: string[];
  daemon_hop_retired_resets?: string[];
  pending_room_sync?: PendingRoomSync[];
  conv_id: string;
  conv_kind: ConversationKind;
  room_title: string;
  members: MemberRef[];
  hop_unlimited?: boolean;
  forwarding_stopped?: boolean;
  forward_pending_event_ids?: string[];
  hop_count: number;
  hop_budget: number;
  hop_paused: boolean;
  muted: boolean;
  auto_flush: boolean;
  auto_flush_preference?: boolean;
  pending_flush_event_ids: string[];
  created_at: string;
  updated_at: string;
}

export interface MemberReceipt extends MemberRef {
  status: ReceiptStatus;
  reason?: string;
  updated_at: string;
}

export interface ChatMessage {
  attachments?: AttachmentDescriptor[];
  hop_reset_id?: string;
  hop_reset_seq?: number;
  hop_reset_prev?: string;
  origin_event_id?: string;
  display_only?: boolean;
  sender_label?: string;
  forwarding_stopped?: boolean;
  stop_reason?: RoomStopReason;
  skipped_hosts?: string[];
  marker?: "gap";
  event_id: string;
  conv_id: string;
  role: "human" | "agent" | "divider" | "system" | "forward";
  text: string;
  ts: string;
  updated_at: string;
  host_id?: string;
  session_reply_id?: string;
  receipts: MemberReceipt[];
  fromFlush?: boolean;
  forwarded_event_ids?: string[];
}

export interface DragPayload {
  kind: "workspace" | "branch" | "session";
  sessionIds: string[];
  label?: string;
}

export interface VapidKeyRecord {
  id: "device";
  vapid_public_key: string;
  vapid_private_jwk: VapidPrivateJWK;
  created_at: string;
}

export type BackupHost = Pick<HostRecord, "host_id" | "host_name" | "relay_url" | "is_local" | "updated_at" | "account_id" | "grant_id">;

export interface ZeroSecretBackupV1 {
  v: 1;
  exported_at: string;
  host_colors?: Record<string, string>;
  hosts: BackupHost[];
  contacts: ContactSession[];
  conversations: ConversationRecord[];
  messages: ChatMessage[];
  seen_events: string[];
}

export interface PushController {
  isEnabled(): boolean | Promise<boolean>;
  enable(): Promise<void>;
  disable(): Promise<void>;
  sync?(): Promise<void>;
}

export interface MountOptions {
  capabilities?: Partial<RemoteHostCapabilities>;
  layout?: RemoteLayoutMode;
  initialPairPayload?: string | null;
  swRegistrationError?: string | null;
  broker: RemoteChatBroker;
  localAdapter?: LocalDaemonHostAdapter;
  onClose?: () => void;
  onUnreadChange?: (count: number) => void;
  onLocalDirectoryChange?: (entries: SessionDirectoryEntry[]) => void;
  onPairSuccess?: (host: HostRecord) => void;
  locale?: string;
  strings?: Record<string, string>;
  pushController?: PushController;
}

export interface MountedRemoteChat {
  readonly mode: "desktop" | "mobile";
  readonly layout?: RemoteLayoutMode;
  readonly element: HTMLElement;
  readonly broker: RemoteChatBroker;
  setRailDragState(payload: DragPayload | null): void;
  moveRailPointer(x: number, y: number): boolean;
  dropRailPointer(x: number, y: number): boolean;
  setVisible(visible: boolean): void;
  focusLatestUnread(): void;
  focusConversation(convId: string): boolean;
  openApprovals(): void;
  openTab(tab: "chats" | "addressbook" | "serve" | "settings"): void;
  refreshServe(): Promise<void>;
  destroy(): void;
}


export type RemoteLayoutMode = "tablet" | "mobile";
export type BootstrapErrorKind = "storage" | "network" | "init";
export interface RemoteHostCapabilities {
  serve: boolean;
  railDragDrop: boolean;
  closeDrawer: boolean;
  pwaOriginOverride: boolean;
  pushNotifications: boolean;
  themeToggle: boolean;
  localDaemon: boolean;
  deviceKind: "desktop" | "pwa";
}
