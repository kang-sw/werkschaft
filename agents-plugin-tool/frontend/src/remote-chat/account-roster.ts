import {
  ZERO_HASH, accountID, canonical, canonicalEnrollment, canonicalEntry, decode64, entryHash, fail, fields,
  hex, integer, parseJSON, recordID, sign, validateSigned, verifySignature,
} from "./account-records.ts";
import type { Certificate, Enrollment, Revocation, RosterEntry, RosterHead } from "./account-records.ts";

export interface Subject {
  kind: "host" | "device"; subject_id: string; label: string; x25519_pub: string;
  ed25519_pub: string; token_hash: string; approver: boolean; active: boolean;
  revoked: boolean; certs: string[]; latest_seq: number;
}
type CertEntry = RosterEntry & { record: Certificate };
interface Evaluation {
  certs: Map<string, CertEntry>; chain: Map<string, boolean>;
  rev: Map<string, { first: number; since: number }>; subjects: Map<string, Subject>;
}
export interface CertificateValidity { chain_ok: boolean; valid: boolean }
export interface SubjectChange { before: Subject | undefined; after: Subject | undefined }
const copy = <T>(value: T): T => structuredClone(value);

// A roster owns its verified history. Callers serialize mutations; async crypto
// never exposes a partially verified suffix. Persist entries and head together.
export class Roster {
  #root = "";
  #account = "";
  #log: RosterEntry[] = [];
  #hashes: string[] = [];
  #ids: string[] = [];
  #evaluation?: Evaluation;
  private constructor() {}

  static async create(rootPub: string): Promise<Roster> {
    const roster = new Roster();
    roster.#account = await accountID(decode64(rootPub, 32));
    roster.#root = rootPub;
    return roster;
  }
  // Reverify persisted history before trusting a pin or issuing a signed read.
  static async restore(rootPub: string, entries: unknown[], pinnedHead: RosterHead): Promise<Roster> {
    const roster = await Roster.create(rootPub);
    await roster.extend(entries, pinnedHead);
    return roster;
  }
  get rootPub(): string { return this.#root; }
  get accountID(): string { return this.#account; }
  clone(): Roster {
    const next = new Roster();
    next.#root = this.#root; next.#account = this.#account;
    next.#log = this.#log.slice(); next.#hashes = this.#hashes.slice(); next.#ids = this.#ids.slice();
    next.#evaluation = this.#evaluation;
    return next;
  }
  head(): RosterHead { return { seq: this.#log.length, hash: this.hashAt(this.#log.length) }; }
  #requireHead(head: RosterHead): void {
    if (head.seq !== this.head().seq || head.hash !== this.head().hash) fail("head_mismatch");
  }
  hashAt(seq: number): string {
    if (!integer(seq)) return "";
    return seq === 0 ? ZERO_HASH : this.#hashes[seq - 1] ?? "";
  }
  entries(after = 0): RosterEntry[] { return this.#log.filter(e => e.seq > after).map(copy); }
  #issuerOK(ev: Evaluation, issuer: string, seq: number): boolean {
    if (issuer.startsWith("root:")) return issuer === "root:" + this.#root;
    const id = issuer.slice(5), entry = ev.certs.get(id);
    if (!entry || entry.seq >= seq || !entry.record.approver || !ev.chain.get(id)) return false;
    const rev = ev.rev.get(entry.record.ed25519_pub);
    return !rev || (seq < rev.first && seq <= rev.since);
  }
  #eval(): Evaluation {
    if (this.#evaluation) return this.#evaluation;
    const ev: Evaluation = { certs: new Map(), chain: new Map(), rev: new Map(), subjects: new Map() };
    // Once accepted, a revocation is permanent even if its signer is revoked later.
    for (const e of this.#log) {
      const r = e.record;
      if (r.type !== "revoke") continue;
      const bounds = ev.rev.get(r.subject_ed25519_pub) ?? { first: e.seq, since: Infinity };
      bounds.first = Math.min(bounds.first, e.seq);
      if (r.mode === "compromised") bounds.since = Math.min(bounds.since, r.since_log_seq);
      ev.rev.set(r.subject_ed25519_pub, bounds);
    }
    const validLatest = new Set<string>();
    for (let i = 0; i < this.#log.length; i++) {
      const e = this.#log[i]!, c = e.record, id = this.#ids[i]!;
      if (c.type !== "cert") continue;
      const chain = this.#issuerOK(ev, c.issuer, e.seq);
      ev.chain.set(id, chain); ev.certs.set(id, e as CertEntry);
      const key = c.ed25519_pub;
      const s: Subject = ev.subjects.get(key) ?? {
        kind: c.kind, subject_id: c.subject_id, label: c.label, x25519_pub: c.x25519_pub,
        ed25519_pub: key, token_hash: c.token_hash, approver: false, active: false,
        revoked: false, certs: [], latest_seq: e.seq,
      };
      s.certs.push(id); s.latest_seq = e.seq;
      const valid = chain && !ev.rev.has(key);
      if (valid || !validLatest.has(key)) {
        s.kind = c.kind; s.subject_id = c.subject_id; s.label = c.label;
        s.x25519_pub = c.x25519_pub; s.ed25519_pub = key; s.token_hash = c.token_hash;
      }
      if (valid) { s.active = true; s.approver ||= c.approver; validLatest.add(key); }
      s.revoked = ev.rev.has(key);
      if (s.revoked) s.token_hash = "";
      ev.subjects.set(key, s);
    }
    this.#evaluation = ev;
    return ev;
  }
  revFirst(key: string): number { return this.#eval().rev.get(key)?.first ?? Infinity; }
  revSince(key: string): number { return this.#eval().rev.get(key)?.since ?? Infinity; }
  issuerOK(issuer: string, seq: number): boolean { return integer(seq) && this.#issuerOK(this.#eval(), issuer, seq); }
  validity(id: string): CertificateValidity | undefined {
    const ev = this.#eval(), c = ev.certs.get(id);
    if (!c) return undefined;
    const chain_ok = ev.chain.get(id) === true;
    return { chain_ok, valid: chain_ok && !ev.rev.has(c.record.ed25519_pub) };
  }
  subjects(): Subject[] { return [...this.#eval().subjects.keys()].sort().map(key => this.subject(key)!); }
  subject(key: string): Subject | undefined { return copy(this.#eval().subjects.get(key)); }
  hostByID(id: string): Subject | undefined {
    let found: Subject | undefined;
    for (const s of this.#eval().subjects.values()) {
      if (s.kind !== "host" || s.subject_id !== id) continue;
      if (!found || (found.revoked && !s.revoked) || (found.revoked === s.revoked && s.latest_seq > found.latest_seq)) found = s;
    }
    return copy(found);
  }
  newestValidCertificate(key: string): { record_id: string; record: Certificate } | undefined {
    const ev = this.#eval();
    for (const id of [...(ev.subjects.get(key)?.certs ?? [])].reverse()) {
      if (this.validity(id)?.valid) return { record_id: id, record: copy(ev.certs.get(id)!.record) };
    }
    return undefined;
  }
  lastAppendedSeq(key: string): number {
    const ev = this.#eval();
    for (const e of [...this.#log].reverse()) {
      const issuer = e.record.issuer;
      if ((issuer === "root:" + key && key === this.#root) || ev.certs.get(issuer.slice(5))?.record.ed25519_pub === key) return e.seq;
    }
    return 0;
  }
  async append(signed: unknown): Promise<{ entry: RosterEntry; existed: boolean }> {
    const s = await validateSigned(signed), r = s.record;
    if (r.type === "cert" && r.ed25519_pub === this.#root) fail("invalid_record");
    if (r.account_id !== this.#account) fail("account_mismatch");
    const ev = this.#eval(), pinnedHead = this.head();
    let signer: string;
    if (r.issuer.startsWith("root:")) signer = r.issuer.slice(5);
    else {
      const cert = ev.certs.get(r.issuer.slice(5));
      if (!cert) fail("unknown_issuer");
      signer = cert.record.ed25519_pub;
    }
    await verifySignature(signer, s);
    if (r.type === "cert" && ev.rev.has(r.ed25519_pub)) fail("revoked_subject");
    const id = await recordID(r), existing = this.#ids.indexOf(id);
    this.#requireHead(pinnedHead);
    if (existing !== -1) {
      if (r.type === "cert" && !ev.chain.get(id)) fail("issuer_invalid");
      return { entry: copy(this.#log[existing]!), existed: true };
    }
    const seq = this.#log.length + 1;
    if (!integer(seq)) fail("invalid_record");
    if (!this.#issuerOK(ev, r.issuer, seq)) fail("issuer_invalid");
    if (r.type === "cert") {
      for (const e of this.#log) {
        const old = e.record;
        if (old.type !== "cert") continue;
        if (old.ed25519_pub === r.ed25519_pub && (old.kind !== r.kind || old.subject_id !== r.subject_id)) fail("subject_conflict");
        if (old.ed25519_pub !== r.ed25519_pub && old.subject_id === r.subject_id && !ev.rev.has(old.ed25519_pub)) fail("subject_conflict");
      }
      if (r.kind === "host") {
        for (const e of this.#log) {
          const old = e.record;
          if (old.type === "cert" && old.kind === "host" && old.ed25519_pub !== r.ed25519_pub && old.token_hash === r.token_hash && !ev.rev.has(old.ed25519_pub)) fail("token_conflict");
        }
      }
    } else {
      if (!ev.subjects.has(r.subject_ed25519_pub)) fail("unknown_subject");
      if (r.since_log_seq > this.#log.length) fail("invalid_record");
      if (r.since_hash !== this.hashAt(r.since_log_seq)) fail("head_mismatch");
    }
    const entry = { seq, prev_hash: this.head().hash, record: r, sig: s.sig };
    const nextHash = await entryHash(seq, entry.prev_hash, id);
    this.#requireHead(pinnedHead);
    this.#log.push(entry); this.#ids.push(id); this.#hashes.push(nextHash); this.#evaluation = undefined;
    return { entry: copy(entry), existed: false };
  }
  async extend(entries: unknown[], expectedHead?: RosterHead): Promise<void> {
    const pinnedHead = this.head(), next = this.clone();
    for (const value of entries) {
      const e = JSON.parse(await canonicalEntry(value)) as RosterEntry;
      if (e.seq !== next.head().seq + 1 || e.prev_hash !== next.head().hash) fail("head_mismatch");
      if ((await next.append({ record: e.record, sig: e.sig })).existed) fail("invalid_record");
    }
    if (expectedHead) {
      fields(expectedHead, { seq: "number", hash: "string" });
      if (!hex(expectedHead.hash, 64) || expectedHead.seq !== next.head().seq || expectedHead.hash !== next.head().hash) fail("head_mismatch");
    }
    this.#requireHead(pinnedHead);
    this.#log = next.#log; this.#hashes = next.#hashes; this.#ids = next.#ids; this.#evaluation = next.#evaluation;
  }
  async verifyResponse(response: unknown): Promise<void> {
    if (typeof response === "string") response = parseJSON(response);
    fields(response, { account_id: "string", root_pub: "string", head: "object", entries: "object" });
    if (response.account_id !== this.#account || response.root_pub !== this.#root) fail("account_mismatch");
    if (!Array.isArray(response.entries)) fail("invalid_record");
    fields(response.head, { seq: "number", hash: "string" });
    await this.extend(response.entries, response.head as unknown as RosterHead);
  }
  async affected(key: string, mode: Revocation["mode"], sinceLogSeq: number): Promise<Subject[]> {
    const record: Revocation = { v: 1, type: "revoke", account_id: this.#account, subject_ed25519_pub: key,
      mode, since_log_seq: sinceLogSeq, since_hash: this.hashAt(sinceLogSeq), issuer: "root:" + this.#root };
    try { await canonical(record); } catch { return []; }
    if (!this.subject(key) || sinceLogSeq > this.head().seq) return [];
    const next = this.clone();
    next.#log.push({ seq: this.head().seq + 1, prev_hash: this.head().hash, record, sig: "" });
    next.#evaluation = undefined;
    return this.subjects().filter(s => s.active && !next.subject(s.ed25519_pub)!.active);
  }
  approverIssuer(key: string): string {
    const own = this.subject(key), cert = this.newestValidCertificate(key);
    if (!own?.active || !own.approver || !cert) fail("not_approver");
    // Authority belongs to the referenced certificate, even when a newer valid
    // non-approver certificate supplies the subject's display fields.
    for (const id of [...own.certs].reverse()) {
      const c = this.#eval().certs.get(id)!;
      if (c.record.approver && this.validity(id)?.valid) return "cert:" + id;
    }
    fail("not_approver");
  }
  async buildApproval(enrollment: Enrollment, approver: boolean, signerKey: string): Promise<Certificate> {
    await canonicalEnrollment(enrollment);
    if (enrollment.account_id !== this.#account) fail("account_mismatch");
    return this.#checkedCert({ v: 1, type: "cert", account_id: this.#account, kind: "host",
      subject_id: enrollment.host_id, label: enrollment.host_label, x25519_pub: enrollment.x25519_pub,
      ed25519_pub: enrollment.ed25519_pub, approver, token_hash: enrollment.token_hash, issuer: this.approverIssuer(signerKey) });
  }
  async #checkedCert(record: Certificate): Promise<Certificate> { await canonical(record); return record; }
  async buildRecertification(key: string, signerKey: string): Promise<Certificate> {
    const subject = this.subject(key);
    if (!subject) fail("unknown_subject");
    if (subject.revoked) fail("revoked_subject");
    if (subject.active) fail("subject_active");
    const latest = this.#eval().certs.get(subject.certs.at(-1)!)!.record;
    return this.#checkedCert({ ...latest, issuer: this.approverIssuer(signerKey) });
  }
  async buildRevocation(key: string, mode: Revocation["mode"], signerKey: string, sinceLogSeq = this.lastAppendedSeq(key)): Promise<Revocation> {
    if (!this.subject(key)) fail("unknown_subject");
    const seq = mode === "retire" ? 0 : sinceLogSeq;
    const record: Revocation = { v: 1, type: "revoke", account_id: this.#account, subject_ed25519_pub: key,
      mode, since_log_seq: seq, since_hash: this.hashAt(seq), issuer: this.approverIssuer(signerKey) };
    await canonical(record);
    return record;
  }
}

// Signing has no network side effects. append/extend still verify acceptance.
export { sign };
export function activeDiff(beforeSubjects: Subject[], afterSubjects: Subject[]): SubjectChange[] {
  const before = new Map(beforeSubjects.map(s => [s.ed25519_pub, s]));
  const after = new Map(afterSubjects.map(s => [s.ed25519_pub, s]));
  const result: SubjectChange[] = [];
  for (const key of [...new Set([...before.keys(), ...after.keys()])].sort()) {
    const b = before.get(key), a = after.get(key);
    if (a && b && a.active === b.active && a.revoked === b.revoked && a.token_hash === b.token_hash && a.approver === b.approver) continue;
    result.push({ before: copy(b), after: copy(a) });
  }
  return result;
}
