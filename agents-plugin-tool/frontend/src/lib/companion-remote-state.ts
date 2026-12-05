export type CompanionRemoteBindingMode = "unbound" | "local_only" | "remote_bound";

export interface CompanionRemoteSnapshot {
  replyId: string;
  enabled: boolean;
}

export interface CompanionRemotePassiveSources {
  messengerReplyId?: string;
  unreadReplyId?: string;
  initReplyId?: string;
  initEnabled?: boolean;
}

export function companionRemoteHydrate(
  current: CompanionRemoteSnapshot,
  sources: CompanionRemotePassiveSources,
  getBinding: (id: string) => CompanionRemoteBindingMode | undefined,
): CompanionRemoteSnapshot {
  const replyId =
    current.replyId ||
    sources.messengerReplyId ||
    sources.unreadReplyId ||
    sources.initReplyId ||
    "";
  const authoritative = replyId ? getBinding(replyId) : undefined;
  let enabled = current.enabled;
  if (authoritative) {
    enabled = authoritative === "remote_bound";
  } else if (!current.replyId && !current.enabled && typeof sources.initEnabled === "boolean") {
    enabled = sources.initEnabled;
  }
  return { replyId, enabled };
}

export function companionRemoteSyncBinding(
  current: CompanionRemoteSnapshot,
  getBinding: (id: string) => CompanionRemoteBindingMode | undefined,
): CompanionRemoteSnapshot {
  const authoritative = current.replyId ? getBinding(current.replyId) : undefined;
  if (!authoritative) return current;
  return { replyId: current.replyId, enabled: authoritative === "remote_bound" };
}

export function companionRemoteApplyReplyId(
  current: CompanionRemoteSnapshot,
  nextReplyId: string,
  getBinding: (id: string) => CompanionRemoteBindingMode | undefined,
): CompanionRemoteSnapshot {
  // Missing directory entries can mean Companion is off or between Brains; keep
  // the last state until an authoritative entry or mutation arrives.
  return companionRemoteSyncBinding({ replyId: nextReplyId, enabled: current.enabled }, getBinding);
}

export function companionRemotePlanAction(
  current: CompanionRemoteSnapshot,
  getBinding: (id: string) => CompanionRemoteBindingMode | undefined,
): { state: CompanionRemoteSnapshot; desired: "unbound" | "remote_bound" } {
  const state = companionRemoteSyncBinding(current, getBinding);
  return { state, desired: state.enabled ? "unbound" : "remote_bound" };
}
