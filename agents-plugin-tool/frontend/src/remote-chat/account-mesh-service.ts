import { decodeBase64URL } from "./crypto.ts";
import { fail, fields } from "./account-records.ts";
import { acceptMeshPause, signMeshPause } from "./mesh-pause.ts";
import type { SignedMeshPause } from "./mesh-pause.ts";
import type { AccountIdentity } from "./account-storage.ts";
import type { Roster } from "./account-roster.ts";

export interface AccountMeshDependencies {
  identity(): Promise<AccountIdentity>;
  roster(id: string): Roster;
  syncRoster(id: string): Promise<void>;
  request(id: string, path: string, method?: string, body?: unknown): Promise<unknown>;
}
/** AccountService serializes these operations with every other roster mutation. */
export class AccountMeshPause {
  private readonly deps: AccountMeshDependencies;
  private held = new Map<string, SignedMeshPause>();
  constructor(deps: AccountMeshDependencies) { this.deps = deps; }
  async canPause(id: string): Promise<boolean> {
    const own = this.deps.roster(id).subject((await this.deps.identity()).ed25519_public_key);
    return own?.kind === "device" && own.active && !own.revoked;
  }
  async canResume(id: string): Promise<boolean> {
    if (!await this.canPause(id)) return false;
    try { this.deps.roster(id).approverIssuer((await this.deps.identity()).ed25519_public_key); return true; }
    catch { return false; }
  }
  async state(id: string): Promise<SignedMeshPause | null> {
    const response = await this.deps.request(id, "/v1/account/mesh-pause");
    fields(response, { pause: "object" });
    if (response.pause !== null) {
      const highest = this.held.get(id)?.record.pause_seq ?? 0;
      let result = await acceptMeshPause(this.deps.roster(id), response.pause, highest);
      if (!result.accepted && result.code === "unknown_issuer") {
        await this.deps.syncRoster(id);
        result = await acceptMeshPause(this.deps.roster(id), response.pause, highest);
      }
      if (result.accepted) this.held.set(id, result.pause);
    }
    return structuredClone(this.held.get(id) ?? null);
  }
  async setPaused(id: string, paused: boolean): Promise<SignedMeshPause> {
    // Refuse locally before issuing reads, especially for a non-approver resume.
    if (!paused && !await this.canResume(id)) fail("not_approver");
    if (!await this.canPause(id)) fail("not_member");
    for (let attempt = 0; ; attempt++) {
      const current = await this.state(id), identity = await this.deps.identity(), roster = this.deps.roster(id);
      if (!paused && !await this.canResume(id)) fail("not_approver");
      if (!await this.canPause(id)) fail("not_member");
      const issuer = paused ? "cert:" + roster.newestValidCertificate(identity.ed25519_public_key)!.record_id
        : roster.approverIssuer(identity.ed25519_public_key);
      const signed = signMeshPause(decodeBase64URL(identity.ed25519_private_key, 32), {
        v: 1, type: "mesh_pause", account_id: id, pause_seq: (current?.record.pause_seq ?? 0) + 1, paused, issuer,
      });
      try { await this.deps.request(id, "/v1/account/mesh-pause", "POST", signed); }
      catch (error) {
        if (attempt === 0 && (error as { code?: string }).code === "stale_pause") continue;
        throw error;
      }
      this.held.set(id, signed);
      return structuredClone(signed);
    }
  }
}
