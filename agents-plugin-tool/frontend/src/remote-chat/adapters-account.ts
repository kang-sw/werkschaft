/** Account-shared relay routes under /api/remote/serve/account/ (snake_case daemon wire contract). */
export type AccountState = "none" | "unclaimed" | "enrolling" | "member";

export interface AccountSubject {
  subject_id: string;
  ed25519_pub: string;
  label: string;
  kind: "host" | "device";
  approver: boolean;
  status: "active" | "inactive" | "revoked";
  /** Newest roster log seq this key appended; absent on older daemons. */
  last_appended_seq?: number;
}

export interface MigrationDevice { device_id: string; label: string; slot_id: string; }
/** Present only while a per-host relay is kept alongside the account relay. */
export interface AccountMigration { legacy_relay_url: string; unmoved: MigrationDevice[]; window_open: boolean; }
export interface LegacyRelayDeleteResult { deleted: boolean; removed_devices: MigrationDevice[]; }

export interface SharedDeployView {
  job_id: string;
  state: "idle" | "running" | "succeeded" | "failed" | "cancelled";
  step: string;
  worker_name?: string;
  oauth_url?: string;
  worker_url?: string;
  can_verify_only?: boolean;
  last_probe_detail?: string;
  error?: { step: string; code: string; message: string; accounts?: { id: string; name: string }[] };
}

export interface AccountStatusView {
  state: AccountState;
  account_id: string;
  relay_url: string;
  enrollment_id?: string;
  sas?: string;
  expires_at?: string;
  subjects: AccountSubject[];
  auth_lost: boolean;
  last_error: string;
  head_seq?: number;
  migration?: AccountMigration;
}

export interface AccountStatusResponse extends AccountStatusView { shared_deploy: SharedDeployView; }

export interface AccountEnrollmentView {
  enrollment_id: string;
  expires_at: string;
  account_id: string;
  host_id: string;
  host_label: string;
  x25519_pub: string;
  ed25519_pub: string;
  sas: string;
}

export type RevokeModeWire = "retire" | "compromised";
/** `pair/create` options; sent only on member hosts (an empty body keeps the host-scoped default). */
export interface PairingScopeInput { scope: "account" | "host"; approver: boolean; }
export interface AccountLeaveResult { remote_revoked: boolean; still_active?: AccountSubject; }
export interface AccountDeployInput { account_id?: string; host_label?: string; }

export type AccountRequest = <T>(path: string, method: string, body?: unknown, signal?: AbortSignal) => Promise<T>;

export class LocalAccountAPI {
  private readonly request: AccountRequest;
  constructor(request: AccountRequest) { this.request = request; }
  status(signal?: AbortSignal): Promise<AccountStatusResponse> { return this.request("serve/account/status", "GET", undefined, signal); }
  startDeploy(input: AccountDeployInput = {}, signal?: AbortSignal): Promise<{ job_id: string; state: string }> {
    return this.request("serve/account/deploy", "POST", input, signal);
  }
  finishSetup(input: AccountDeployInput = {}, signal?: AbortSignal): Promise<{ job_id: string; state: string }> {
    return this.request("serve/account/finish-setup", "POST", input, signal);
  }
  /** The bootstrap token is a one-way secret: it is sent once and never kept by callers. */
  join(relay_url: string, bootstrap_token = "", signal?: AbortSignal): Promise<AccountStatusView> {
    return this.request("serve/account/join", "POST", { relay_url, ...(bootstrap_token ? { bootstrap_token } : {}) }, signal);
  }
  enrollments(signal?: AbortSignal): Promise<{ enrollments: AccountEnrollmentView[] }> {
    return this.request("serve/account/enrollments", "GET", undefined, signal);
  }
  approve(enrollment_id: string, sas: string, approver: boolean, signal?: AbortSignal): Promise<AccountStatusView> {
    return this.request("serve/account/approve", "POST", { enrollment_id, sas, approver }, signal);
  }
  /** Preview only: the subjects a revoke at this point would deactivate. */
  affected(ed25519_pub: string, mode: RevokeModeWire, since_log_seq: number, signal?: AbortSignal): Promise<{ subjects: AccountSubject[] }> {
    return this.request("serve/account/affected", "POST", { ed25519_pub, mode, since_log_seq }, signal);
  }
  revoke(ed25519_pub: string, mode: RevokeModeWire, since_log_seq: number, signal?: AbortSignal): Promise<AccountStatusView> {
    return this.request("serve/account/revoke", "POST", { ed25519_pub, mode, since_log_seq }, signal);
  }
  recertify(ed25519_pub: string, signal?: AbortSignal): Promise<AccountStatusView> {
    return this.request("serve/account/recertify", "POST", { ed25519_pub }, signal);
  }
  sync(signal?: AbortSignal): Promise<AccountStatusView> { return this.request("serve/account/sync", "POST", {}, signal); }
  leave(force: boolean, signal?: AbortSignal): Promise<AccountLeaveResult> { return this.request("serve/account/leave", "POST", { force }, signal); }
  /** Upgrade from a per-host relay: starts the normal enrollment on the account relay. */
  move(relay_url: string, host_label = "", signal?: AbortSignal): Promise<AccountStatusView> {
    return this.request("serve/account/move", "POST", { relay_url, ...(host_label ? { host_label } : {}) }, signal);
  }
  deleteLegacyRelay(signal?: AbortSignal): Promise<LegacyRelayDeleteResult> {
    return this.request("serve/account/legacy-relay/delete", "POST", { confirm: true }, signal);
  }
  deleteSharedWorker(confirm: string, signal?: AbortSignal): Promise<{ deleted: boolean }> {
    return this.request("serve/account/delete-shared-worker", "POST", { confirm }, signal);
  }
}
