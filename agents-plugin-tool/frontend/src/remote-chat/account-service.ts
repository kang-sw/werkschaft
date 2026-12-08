import { decodeBase64URL, encodeBase64URL, sha256Hex, validateRelayURL } from "./crypto.ts";
import { accountSlotID, deviceID, enrollmentID, fail, parseJSON, recordID, sas, sign, signRequest } from "./account-records.ts";
import type { AccountRecord, Enrollment, Revocation, RosterHead } from "./account-records.ts";
import { openSlotGrant, parsePairingAccount } from "./account-grant.ts";
import type { PairingAccountCandidate } from "./account-grant.ts";
import { Roster } from "./account-roster.ts";
import type { Subject } from "./account-roster.ts";
import { defaultAccountStore } from "./account-storage.ts";
import type { AccountIdentity, AccountStore, StoredAccount } from "./account-storage.ts";
import type { RemoteChatStore } from "./storage.ts";
import type { HostRecord } from "./types.ts";
import { AccountMeshPause } from "./account-mesh-service.ts";
import type { SignedMeshPause } from "./mesh-pause.ts";

export class AccountServiceError extends Error {
  readonly code: string;
  readonly status: number;
  constructor(code: string, status = 0) {
    const safe = /^[a-z][a-z0-9_]{0,63}$/.test(code) ? code : "request_failed";
    super(safe); this.name = "AccountServiceError"; this.code = safe; this.status = status;
  }
}
export interface AccountStatus {
  account_id: string; relay_url: string; own: Subject | undefined; subjects: Subject[]; head: RosterHead;
}
export interface PendingEnrollment {
  enrollment_id: string; expires_at: string; enrollment: Enrollment; sas: string;
}
interface Grant { grant_id: string; host_id: string; device_id: string; slot_id: string; nonce: string; sealed: string }
interface State { stored: StoredAccount; roster: Roster }
export interface AccountServiceOptions {
  hosts: RemoteChatStore;
  accounts?: AccountStore;
  fetch?: typeof globalThis.fetch;
  now?: () => number;
  onHostChanged?: (host: HostRecord) => Promise<void>;
}
// No DOM: the shell owns lifecycle events and the broker owns connections.
export class AccountService {
  readonly storage: AccountStore;
  private readonly options: AccountServiceOptions;
  private states = new Map<string, State>();
  private loaded?: Promise<void>;
  private identityPromise?: Promise<AccountIdentity>;
  private tails = new Map<string, Promise<unknown>>();
  private mesh = new AccountMeshPause({
    identity: () => this.identity(), roster: id => this.state(id).roster,
    request: (id, path, method, body) => this.request(this.state(id).stored.relay_url, path, method, body),
    syncRoster: async id => {
      const state = this.state(id), roster = await this.fetchRoster(state.stored, state.roster);
      const stored = { ...state.stored, head: roster.head(), entries: roster.entries(), synced_at: new Date(this.now()).toISOString() };
      if (stored.head.hash !== state.stored.head.hash) await this.storage.putAccount(stored);
      this.states.set(id, { stored, roster });
    },
  });
  constructor(options: AccountServiceOptions) { this.options = options; this.storage = options.accounts ?? defaultAccountStore(); }
  identity(): Promise<AccountIdentity> { return this.identityPromise ??= this.storage.identity(); }
  private now(): number { return this.options.now?.() ?? Date.now(); }
  private async load(): Promise<void> {
    return this.loaded ??= (async () => {
      const states = new Map<string, State>();
      for (const stored of await this.storage.listAccounts()) {
        const roster = await Roster.restore(stored.root_pub, stored.entries, stored.head);
        if (roster.accountID !== stored.account_id) fail("account_mismatch");
        states.set(stored.account_id, { stored, roster });
      }
      this.states = states;
    })().catch(error => { this.loaded = undefined; throw error; });
  }
  private async serial<T>(id: string, run: () => Promise<T>): Promise<T> {
    const next = (this.tails.get(id) ?? Promise.resolve()).then(run).catch((error: unknown) => {
      if (error instanceof AccountServiceError) throw error;
      const code = (error as { code?: unknown })?.code;
      if (typeof code === "string") throw new AccountServiceError(code);
      throw error;
    });
    const tail = next.catch(() => undefined);
    this.tails.set(id, tail);
    try { return await next; } finally { if (this.tails.get(id) === tail) this.tails.delete(id); }
  }
  private state(id: string): State {
    const state = this.states.get(id);
    if (!state) throw new AccountServiceError("unknown_account");
    return state;
  }
  private async request(relay: string, path: string, method = "GET", record?: unknown, signal?: AbortSignal): Promise<unknown> {
    const url = new URL(validateRelayURL(relay));
    url.protocol = ["https:", "wss:"].includes(url.protocol) ? "https:" : "http:";
    // Account endpoints are absolute, including the path signed below.
    url.pathname = path.split("?")[0]!;
    url.search = path.includes("?") ? path.slice(path.indexOf("?")) : "";
    const body = record === undefined ? "" : JSON.stringify(record);
    const headers: Record<string, string> = {};
    if (method === "GET") {
      const identity = await this.identity();
      Object.assign(headers, await signRequest(decodeBase64URL(identity.ed25519_private_key, 32), method,
        url.pathname + url.search, await sha256Hex(body), Math.floor(this.now() / 1000),
        encodeBase64URL(crypto.getRandomValues(new Uint8Array(16)))));
    } else headers["Content-Type"] = "application/json";
    const response = await (this.options.fetch ?? globalThis.fetch)(url.href, {
      method, mode: "cors", credentials: "omit", cache: "no-store", redirect: "error", headers, signal,
      ...(body ? { body } : {}),
    });
    const text = await response.text();
    if (!response.ok) {
      let code = "request_failed";
      try {
        const value = JSON.parse(text) as { error?: string | { code?: string } };
        code = typeof value.error === "string" ? value.error : value.error?.code ?? code;
      } catch { /* Never reflect relay text or credentials. */ }
      throw new AccountServiceError(code, response.status);
    }
    return parseJSON(text);
  }
  private async fetchRoster(stored: Pick<StoredAccount, "relay_url">, roster: Roster, signal?: AbortSignal): Promise<Roster> {
    const next = roster.clone();
    await next.verifyResponse(await this.request(stored.relay_url, "/v1/account/roster?after_seq=" + roster.head().seq, "GET", undefined, signal));
    return next;
  }
  async acceptPairing(candidate: PairingAccountCandidate, signal?: AbortSignal): Promise<string> {
    return this.serial(candidate.account_id, async () => {
      await this.load();
      const identity = await this.identity();
      const checked = await parsePairingAccount(candidate, decodeBase64URL(identity.ed25519_public_key, 32), decodeBase64URL(identity.x25519_public_key, 32));
      const old = this.states.get(checked.account_id);
      if (old && old.stored.root_pub !== checked.root_pub) fail("account_mismatch");
      const roster = await this.fetchRoster(checked, old?.roster ?? await Roster.create(checked.root_pub), signal);
      const id = await recordID(checked.device_cert.record);
      const entry = roster.entries().find(e => e.sig === checked.device_cert.sig && e.record.type === "cert"
        && e.record.ed25519_pub === identity.ed25519_public_key && JSON.stringify(e.record) === JSON.stringify(checked.device_cert.record));
      if (!entry || !roster.validity(id)?.valid) fail("invalid_signature");
      const stored: StoredAccount = { ...checked, head: roster.head(), entries: roster.entries(), synced_at: new Date(this.now()).toISOString() };
      await this.storage.putAccount(stored);
      this.states.set(checked.account_id, { stored, roster });
      return checked.account_id;
    });
  }
  async sync(accountId?: string): Promise<void> {
    await this.load();
    if (accountId !== undefined) return this.serial(accountId, () => this.syncOne(accountId));
    // A failed account must not prevent discovery for the other pinned accounts.
    const results = await Promise.allSettled([...this.states.keys()].map(id => this.serial(id, () => this.syncOne(id))));
    const failure = results.find(r => r.status === "rejected");
    if (failure?.status === "rejected") throw failure.reason;
  }
  private async syncOne(id: string): Promise<void> {
    const state = this.state(id), roster = await this.fetchRoster(state.stored, state.roster);
    const stored = { ...state.stored, head: roster.head(), entries: roster.entries(), synced_at: new Date(this.now()).toISOString() };
    if (stored.head.hash !== state.stored.head.hash) await this.storage.putAccount(stored);
    this.states.set(id, { stored, roster });
    // Apply verified revocations even when the grants endpoint is unavailable.
    for (const host of await this.options.hosts.listHosts()) {
      if (host.account_id !== id) continue;
      const subject = roster.hostByID(host.host_id);
      if (subject && (!subject.active || subject.revoked) && host.status !== "revoked") {
        await this.changed({ ...host, status: "revoked", updated_at: stored.synced_at });
      }
    }
    const own = roster.subject((await this.identity()).ed25519_public_key);
    if (!own?.active || own.revoked) return;
    const response = await this.request(stored.relay_url, "/v1/account/grants") as { grants?: Grant[] };
    if (!Array.isArray(response.grants)) fail("invalid_record");
    for (const grant of response.grants) await this.applyGrant(stored, roster, grant);
  }
  private async changed(host: HostRecord): Promise<void> {
    await this.options.hosts.putHost(host);
    await this.options.onHostChanged?.(host);
  }
  private async applyGrant(account: StoredAccount, roster: Roster, grant: Grant): Promise<void> {
    const subject = roster.hostByID(grant.host_id);
    if (!subject?.active || subject.revoked) return;
    const cert = roster.newestValidCertificate(subject.ed25519_pub);
    if (!cert) return;
    const identity = await this.identity();
    if (grant.device_id !== await deviceID(decodeBase64URL(identity.ed25519_public_key, 32)) ||
        grant.slot_id !== await accountSlotID(decodeBase64URL(identity.ed25519_public_key, 32))) fail("invalid_record");
    const existing = await this.options.hosts.getHost(grant.host_id);
    if (existing?.is_local) return;
    if (existing?.status === "paired" && ((!!existing.account_id && existing.account_id !== account.account_id) ||
        (existing.account_id === account.account_id && existing.grant_id === grant.grant_id))) return;
    const reply = await openSlotGrant(decodeBase64URL(identity.x25519_private_key, 32), decodeBase64URL(cert.record.x25519_pub, 32),
      grant.host_id, grant.grant_id, grant.nonce, grant.sealed);
    if (reply.slotID !== grant.slot_id) fail("invalid_record");
    const now = new Date(this.now()).toISOString();
    const host: HostRecord = { ...existing, host_id: grant.host_id, host_name: existing?.host_name ?? reply.hostName, relay_url: account.relay_url,
      host_public_key: cert.record.x25519_pub, device_private_key: identity.x25519_private_key, device_public_key: identity.x25519_public_key,
      slot_id: reply.slotID, slot_token: reply.slotToken, last_seq: 0, status: "paired", is_local: false,
      account_id: account.account_id, grant_id: grant.grant_id, updated_at: now, paired_at: now };
    // Save credentials before the applied marker: interrupted discovery can retry.
    await this.changed(host);
    await this.storage.putGrant({ account_id: account.account_id, host_id: host.host_id, grant_id: grant.grant_id, slot_id: reply.slotID, applied_at: now });
  }
  async status(id: string): Promise<AccountStatus> {
    await this.load();
    const { stored, roster } = this.state(id);
    return { account_id: id, relay_url: stored.relay_url, own: roster.subject((await this.identity()).ed25519_public_key), subjects: roster.subjects(), head: roster.head() };
  }
  /** Pinned account IDs, sorted; the approver UI lists one panel per account. */
  async accountIds(): Promise<string[]> { await this.load(); return [...this.states.keys()].sort(); }
  /** The log seq a compromised revoke defaults to: the key's last appended entry. */
  async lastAppendedSeq(id: string, key: string): Promise<number> { await this.load(); return this.state(id).roster.lastAppendedSeq(key); }
  async isApprover(id: string): Promise<boolean> {
    const status = await this.status(id);
    return !!status.own?.active && status.own.approver && !status.own.revoked;
  }
  async canPauseMesh(id: string): Promise<boolean> {
    await this.load(); return this.serial(id, () => this.mesh.canPause(id));
  }
  async canResumeMesh(id: string): Promise<boolean> {
    await this.load(); return this.serial(id, () => this.mesh.canResume(id));
  }
  async meshPauseState(id: string): Promise<SignedMeshPause | null> {
    await this.load(); return this.serial(id, () => this.mesh.state(id));
  }
  async pauseMesh(id: string): Promise<SignedMeshPause> {
    await this.load(); return this.serial(id, () => this.mesh.setPaused(id, true));
  }
  async resumeMesh(id: string): Promise<SignedMeshPause> {
    await this.load(); return this.serial(id, () => this.mesh.setPaused(id, false));
  }
  private async approver(id: string): Promise<{ state: State; identity: AccountIdentity }> {
    const identity = await this.identity(), state = this.state(id);
    state.roster.approverIssuer(identity.ed25519_public_key);
    return { state, identity };
  }
  private async enrollments(id: string): Promise<PendingEnrollment[]> {
    const { state } = await this.approver(id);
    const response = await this.request(state.stored.relay_url, "/v1/account/enrollments") as { enrollments?: Array<Omit<Enrollment, "v" | "type" | "account_id"> & { enrollment_id: string; expires_at: string }> };
    if (!Array.isArray(response.enrollments)) fail("invalid_record");
    return Promise.all(response.enrollments.map(async e => {
      const enrollment: Enrollment = { v: 1, type: "enroll", account_id: id, host_id: e.host_id, host_label: e.host_label,
        x25519_pub: e.x25519_pub, ed25519_pub: e.ed25519_pub, token_hash: e.token_hash };
      if (await enrollmentID(enrollment) !== e.enrollment_id) fail("invalid_record");
      return { enrollment_id: e.enrollment_id, expires_at: e.expires_at, enrollment, sas: await sas(enrollment) };
    }));
  }
  async pendingEnrollments(id: string): Promise<PendingEnrollment[]> {
    await this.load(); return this.serial(id, () => this.enrollments(id));
  }
  private async post(id: string, record: AccountRecord): Promise<void> {
    const { state, identity } = await this.approver(id);
    const signed = await sign(decodeBase64URL(identity.ed25519_private_key, 32), record);
    await this.request(state.stored.relay_url, "/v1/account/" + (record.type === "cert" ? "certs" : "revocations"), "POST", signed);
    await this.syncOne(id);
  }
  async approve(id: string, enrollmentId: string, typedSas: string, approver: boolean): Promise<void> {
    await this.load();
    return this.serial(id, async () => {
      const { state, identity } = await this.approver(id);
      const pending = (await this.enrollments(id)).find(e => e.enrollment_id === enrollmentId);
      if (!pending) fail("unknown_enrollment");
      if (!/^\d{6}$/.test(typedSas) || typedSas !== pending.sas) fail("sas_mismatch");
      await this.post(id, await state.roster.buildApproval(pending.enrollment, approver, identity.ed25519_public_key));
    });
  }
  async previewAffected(id: string, key: string, mode: Revocation["mode"], sinceLogSeq?: number): Promise<Subject[]> {
    await this.load();
    return this.serial(id, async () => {
      const { state, identity } = await this.approver(id);
      const record = await state.roster.buildRevocation(key, mode, identity.ed25519_public_key, sinceLogSeq);
      return state.roster.affected(key, mode, record.since_log_seq);
    });
  }
  async revoke(id: string, key: string, mode: Revocation["mode"], sinceLogSeq?: number): Promise<void> {
    await this.load();
    return this.serial(id, async () => {
      const { state, identity } = await this.approver(id);
      await this.post(id, await state.roster.buildRevocation(key, mode, identity.ed25519_public_key, sinceLogSeq));
    });
  }
  async recertify(id: string, key: string): Promise<void> {
    await this.load();
    return this.serial(id, async () => {
      const { state, identity } = await this.approver(id);
      await this.post(id, await state.roster.buildRecertification(key, identity.ed25519_public_key));
    });
  }
}
