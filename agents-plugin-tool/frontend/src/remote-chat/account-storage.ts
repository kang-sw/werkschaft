import { ed25519 } from "@noble/curves/ed25519.js";
import { encodeBase64URL, generateX25519KeyPair } from "./crypto.ts";
import type { SignedRecord, RosterEntry, RosterHead } from "./account-records.ts";

export interface AccountIdentity {
  id: "device";
  ed25519_private_key: string;
  ed25519_public_key: string;
  x25519_private_key: string;
  x25519_public_key: string;
  created_at: string;
}
export interface StoredAccount {
  account_id: string; root_pub: string; relay_url: string; device_cert: SignedRecord;
  head: RosterHead; entries: RosterEntry[]; synced_at: string;
}
export interface AppliedGrant {
  account_id: string; host_id: string; grant_id: string; slot_id: string; applied_at: string;
}
export interface AccountStore {
  identity(): Promise<AccountIdentity>;
  listAccounts(): Promise<StoredAccount[]>;
  putAccount(account: StoredAccount): Promise<void>;
  getGrant(accountID: string, hostID: string): Promise<AppliedGrant | undefined>;
  putGrant(grant: AppliedGrant): Promise<void>;
  close(): void;
}
function newIdentity(): AccountIdentity {
  const seed = crypto.getRandomValues(new Uint8Array(32)), x = generateX25519KeyPair();
  return { id: "device", ed25519_private_key: encodeBase64URL(seed), ed25519_public_key: encodeBase64URL(ed25519.getPublicKey(seed)),
    x25519_private_key: encodeBase64URL(x.privateKey), x25519_public_key: encodeBase64URL(x.publicKey), created_at: new Date().toISOString() };
}
const copy = <T>(value: T): T => structuredClone(value);

export class MemoryAccountStore implements AccountStore {
  private device?: AccountIdentity;
  private accounts = new Map<string, StoredAccount>();
  private grants = new Map<string, AppliedGrant>();
  async identity(): Promise<AccountIdentity> { this.device ??= newIdentity(); return copy(this.device); }
  async listAccounts(): Promise<StoredAccount[]> { return copy([...this.accounts.values()]); }
  async putAccount(account: StoredAccount): Promise<void> { this.accounts.set(account.account_id, copy(account)); }
  async getGrant(accountID: string, hostID: string): Promise<AppliedGrant | undefined> { return copy(this.grants.get(JSON.stringify([accountID, hostID]))); }
  async putGrant(grant: AppliedGrant): Promise<void> { this.grants.set(JSON.stringify([grant.account_id, grant.host_id]), copy(grant)); }
  close(): void {}
}

// Small mutable state uses keyed IndexedDB rows, with one held connection.
// Opening is lazy, so merely mounting chat never generates a device identity.
// This database is separate: cached v1 chat clients must still open version 1.
export class IndexedDBAccountStore implements AccountStore {
  private database?: Promise<IDBDatabase>;
  private device?: Promise<AccountIdentity>;
  private readonly factory: () => IDBFactory;
  constructor(factory: () => IDBFactory = () => indexedDB) { this.factory = factory; }
  private db(): Promise<IDBDatabase> {
    return this.database ??= new Promise((resolve, reject) => {
      const request = this.factory().open("ws-remote-account", 1);
      request.onupgradeneeded = () => {
        const db = request.result;
        db.createObjectStore("identity", { keyPath: "id" });
        db.createObjectStore("accounts", { keyPath: "account_id" });
        db.createObjectStore("grants", { keyPath: ["account_id", "host_id"] });
      };
      request.onsuccess = () => {
        request.result.onversionchange = () => request.result.close();
        resolve(request.result);
      };
      request.onerror = () => reject(request.error);
    });
  }
  private async transaction<T>(table: string, mode: IDBTransactionMode, run: (store: IDBObjectStore, result: (value: T) => void) => void): Promise<T> {
    const db = await this.db();
    return new Promise((resolve, reject) => {
      const tx = db.transaction(table, mode);
      let value: T;
      tx.oncomplete = () => resolve(value);
      tx.onabort = () => reject(tx.error ?? new Error("Account storage aborted"));
      tx.onerror = () => reject(tx.error);
      run(tx.objectStore(table), result => { value = result; });
    });
  }
  identity(): Promise<AccountIdentity> {
    // Read+create in one write transaction also serializes first pairing in two tabs.
    return this.device ??= this.transaction<AccountIdentity>("identity", "readwrite", (store, result) => {
      const req = store.get("device");
      req.onsuccess = () => {
        const identity = req.result as AccountIdentity | undefined;
        if (identity) result(identity);
        else { const created = newIdentity(); store.put(created); result(created); }
      };
    }).catch(error => { this.device = undefined; throw error; });
  }
  listAccounts(): Promise<StoredAccount[]> {
    return this.transaction("accounts", "readonly", (s, result) => { const req = s.getAll(); req.onsuccess = () => result(req.result as StoredAccount[]); });
  }
  putAccount(account: StoredAccount): Promise<void> {
    return this.transaction("accounts", "readwrite", s => { s.put(account); });
  }
  getGrant(accountID: string, hostID: string): Promise<AppliedGrant | undefined> {
    return this.transaction("grants", "readonly", (s, result) => { const req = s.get([accountID, hostID]); req.onsuccess = () => result(req.result as AppliedGrant | undefined); });
  }
  putGrant(grant: AppliedGrant): Promise<void> { return this.transaction("grants", "readwrite", s => { s.put(grant); }); }
  close(): void { void this.database?.then(db => db.close()); }
}
let shared: AccountStore | undefined;
export function defaultAccountStore(): AccountStore { return shared ??= new IndexedDBAccountStore(); }
