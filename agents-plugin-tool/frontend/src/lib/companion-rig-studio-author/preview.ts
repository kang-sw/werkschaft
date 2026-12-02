// Live preview commands an agent sends through the daemon's Studio event
// stream. The page applies a fresh command for its own pack, then reports
// its context with preview_ack so the agent's bounded wait returns.

export type StudioPreviewAction = "select" | "play" | "pause" | "seek" | "reload";
export interface StudioPreviewCommand {
  readonly id: string;
  readonly action: StudioPreviewAction;
  readonly clipKey?: string;
  readonly stdRef?: string;
  readonly timeSec?: number;
}
export interface StudioPreviewHandlers {
  selectClip(key: string): Promise<void>;
  selectStd(ref: string): Promise<void>;
  setPlaying(value: boolean): void;
  seek(at: number): void;
  reload(): Promise<void>;
}

/** Commands older than this are stale replays (a reconnect) and are dropped. */
export const STUDIO_PREVIEW_MAX_AGE_MS = 15_000;
const ACTIONS: readonly string[] = ["select", "play", "pause", "seek", "reload"];

/** Parses one studio-preview event; undefined for another pack, a stale or a malformed command. */
export function parseStudioPreview(raw: string, packId: string, now: number): StudioPreviewCommand | undefined {
  let data: Record<string, unknown>;
  try { data = JSON.parse(raw) as Record<string, unknown>; } catch { return undefined; }
  if (!data || typeof data !== "object" || data.pack_id !== packId) return undefined;
  const id = data.id, action = data.action, issued = data.issued_ms;
  if (typeof id !== "string" || !/^[A-Za-z0-9_-]{1,64}$/.test(id) || typeof action !== "string" || !ACTIONS.includes(action)) return undefined;
  if (typeof issued !== "number" || !Number.isFinite(issued) || Math.abs(now - issued) > STUDIO_PREVIEW_MAX_AGE_MS) return undefined;
  const command: { -readonly [K in keyof StudioPreviewCommand]: StudioPreviewCommand[K] } = { id, action: action as StudioPreviewAction };
  if (typeof data.clip_key === "string" && data.clip_key) command.clipKey = data.clip_key;
  if (typeof data.std_ref === "string" && data.std_ref) command.stdRef = data.std_ref;
  if (typeof data.time_sec === "number" && Number.isFinite(data.time_sec)) command.timeSec = data.time_sec;
  return command;
}

/** Applies a parsed command; a missing operand or an unknown clip is an error. */
export async function applyStudioPreview(command: StudioPreviewCommand, handlers: StudioPreviewHandlers, known: {
  clip(key: string): boolean; std(ref: string): boolean; duration(): number;
}): Promise<void> {
  switch (command.action) {
    case "select":
      if (command.stdRef) {
        if (!known.std(command.stdRef)) throw new Error("Unknown std clip " + command.stdRef);
        return handlers.selectStd(command.stdRef);
      }
      if (!command.clipKey) throw new Error("select needs clip_key or std_ref");
      if (!known.clip(command.clipKey)) {
        await handlers.reload();
        if (!known.clip(command.clipKey)) throw new Error("Unknown clip " + command.clipKey);
      }
      return handlers.selectClip(command.clipKey);
    case "play": handlers.setPlaying(true); return;
    case "pause": handlers.setPlaying(false); return;
    case "seek": {
      if (command.timeSec === undefined) throw new Error("seek needs time_sec");
      handlers.setPlaying(false);
      handlers.seek(Math.max(0, Math.min(command.timeSec, known.duration())));
      return;
    }
    case "reload": return handlers.reload();
  }
}
