export interface BeforeSendWindow {
  readonly location: { readonly origin: string; readonly search: string };
  readonly parent: { postMessage(message: unknown, targetOrigin: string): void };
  addEventListener(type: "message", listener: (event: MessageEvent) => void): void;
  removeEventListener(type: "message", listener: (event: MessageEvent) => void): void;
}
export interface BeforeSendScheduler {
  setTimeout(callback: () => void, delayMs: number): unknown;
  clearTimeout(handle: unknown): void;
}
export interface BeforeSendOptions {
  readonly window?: BeforeSendWindow;
  readonly scheduler?: BeforeSendScheduler;
}

let requestSequence = 0;
const requestPrefix = Math.random().toString(36).slice(2);
const timeoutMs = 5000;

/** Await before ANY composer mutation. Non-Studio frames return without messaging or timers. */
export function requestStudioBeforeSend(options: BeforeSendOptions = {}): Promise<void> {
  const frame: BeforeSendWindow | undefined = options.window ?? (typeof window === "undefined" ? undefined : window);
  if (!frame || new URLSearchParams(frame.location.search).get("studio") !== "1") return Promise.resolve();
  const scheduler = options.scheduler ?? {
    setTimeout: (callback: () => void, delay: number) => globalThis.setTimeout(callback, delay),
    clearTimeout: (handle: unknown) => globalThis.clearTimeout(handle as number),
  };
  const reqId = "studio-" + requestPrefix + "-" + (++requestSequence);
  return new Promise<void>((resolve, reject) => {
    let timer: unknown;
    let timerSet = false;
    let settled = false;
    function done(error?: Error): void {
      if (settled) return;
      settled = true;
      frame!.removeEventListener("message", receive);
      if (timerSet) scheduler.clearTimeout(timer);
      if (error) reject(error);
      else resolve();
    }
    function receive(event: MessageEvent): void {
      if (event.origin !== frame!.location.origin || event.source !== frame!.parent) return;
      const data = event.data as Record<string, unknown> | null;
      if (!data || data.wsCompanionCompact !== "before-send-ack" || data.reqId !== reqId) return;
      if (data.ok === true) done();
      else done(new Error(typeof data.error === "string" && data.error ? data.error : "Studio save failed"));
    }
    try {
      frame.addEventListener("message", receive);
      timer = scheduler.setTimeout(() => done(new Error("Studio save timed out after 5 seconds")), timeoutMs);
      timerSet = true;
      frame.parent.postMessage({ wsCompanionCompact: "before-send", reqId }, frame.location.origin);
    } catch (error) {
      done(error instanceof Error ? error : new Error(String(error)));
    }
  });
}
