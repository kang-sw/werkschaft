// Only the Studio's current chat frame may open its top-level viewer.
export function studioImageViewer(event: MessageEvent, frame: Window | null | undefined, origin: string, viewer: { open(image: unknown): boolean } | undefined): boolean {
  if (!frame || event.origin !== origin || event.source !== frame) return false;
  const data = event.data;
  if (!data || data.wsImageViewer !== "open") return false;
  if (viewer?.open(data.image)) frame.postMessage({ wsImageViewer: "ack", requestId: data.requestId }, origin);
  return true;
}
