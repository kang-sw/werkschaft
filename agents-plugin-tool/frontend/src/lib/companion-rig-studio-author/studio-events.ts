import { parseStudioPreview } from "./preview.ts";
import type { StudioPreviewCommand } from "./preview.ts";

type EventData = Record<string, unknown>;

export interface StudioEventRoutes {
  /** Runs before any route is bound (e.g. capture listeners). */
  attach?(events: EventSource): void;
  /** Serialize work behind earlier events; the host drops it once the pack generation moved on. */
  queue(work: () => Promise<void>): void;
  /** False once a newer pack generation replaced this stream. */
  live(): boolean;
  /** A server etag (raw, possibly quoted) advanced the pack revision. */
  revision(etag: string): void;
  reconcile(): Promise<void>;
  clip(data: EventData, failed: boolean): Promise<void>;
  stateMachine(data: EventData, failed: boolean): void;
  preview(command: StudioPreviewCommand): Promise<void>;
}

/** Open the Studio SSE stream for one pack and route its events; every handler
 * ignores payloads for other packs or a superseded generation. */
export function openStudioEvents(packId: string, routes: StudioEventRoutes): EventSource {
  const events = new EventSource("/api/companion/studio/events?pack_id=" + encodeURIComponent(packId));
  routes.attach?.(events);
  const read = (event: Event) => {
    const data = JSON.parse((event as MessageEvent<string>).data) as EventData;
    if (!routes.live() || data.pack_id !== packId) return undefined;
    if (typeof data.etag === "string") routes.revision(data.etag);
    return data;
  };
  events.addEventListener("open", () => routes.queue(routes.reconcile));
  for (const type of ["clip-v2-updated", "clip-v2-error"]) events.addEventListener(type, event => {
    const data = read(event);
    if (data) routes.queue(() => routes.clip(data, type === "clip-v2-error"));
  });
  for (const type of ["state-machine-updated", "state-machine-error"]) events.addEventListener(type, event => {
    const data = read(event);
    if (data) routes.stateMachine(data, type === "state-machine-error");
  });
  events.addEventListener("studio-preview", event => {
    const command = parseStudioPreview((event as MessageEvent<string>).data, packId, Date.now());
    if (command && routes.live()) routes.queue(() => routes.preview(command));
  });
  return events;
}
