export interface MeshNotice {
  kind: "loop_breaker"; local_session: string; peer: string; until: string;
}

/** Additive notices are advisory: malformed data must not reject a host delta. */
export function parseMeshNotice(value: unknown): MeshNotice | undefined {
  if (!value || typeof value !== "object" || Array.isArray(value)) return;
  const n = value as Record<string, unknown>;
  if (n.kind !== "loop_breaker" || typeof n.local_session !== "string" || !n.local_session.trim() ||
      typeof n.peer !== "string" || !n.peer.trim() || typeof n.until !== "string" ||
      !/^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d(?:\.\d+)?Z$/.test(n.until)) return;
  const date = new Date(n.until);
  if (!Number.isFinite(date.getTime()) || date.toISOString().slice(0, 19) !== n.until.slice(0, 19)) return;
  return { kind: "loop_breaker", local_session: n.local_session, peer: n.peer, until: n.until };
}
