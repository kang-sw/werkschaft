(() => {
  type Binding = "unbound" | "local_only" | "remote_bound";
  type Bridge = { get(id: string): Binding | undefined; observe(fn: () => void, signal?: AbortSignal): () => void; set(id: string, mode: Binding): Promise<void> };
  const w = window as unknown as {
    wsRemoteBinding?: Bridge;
    wsT(key: string): string;
    wsConfirm(message: string, options: { tone: string; accept: string; cancel: string; opener: HTMLElement }): Promise<boolean>;
    WsCompanionMessenger?: { getState(): { brainInfo?: { replyId?: string } } };
    wsCompanionRemote?: { mount(host: HTMLElement, className: string, signal?: AbortSignal, hidden?: boolean): { dispose(): void } };
  };
  let replyId = "", enabled = false, busy = false;
  const views = new Set<() => void>();
  const keys = {"on": "js.companion.remote.on", "off": "js.companion.remote.off", "confirm": "js.companion.remote.confirm", "accept": "js.companion.remote.accept", "cancel": "js.companion.remote.cancel", "hint": "js.companion.remote.hint", "error": "js.companion.remote.error", "dismiss": "js.companion.remote.dismiss"};
  const t = (key: keyof typeof keys) => w.wsT(keys[key]);
  const render = () => views.forEach(fn => fn());
  const sync = () => {
    const mode = replyId && w.wsRemoteBinding?.get(replyId);
    if (mode) enabled = mode === "remote_bound";
    render();
  };
  // Missing directory entries can mean Companion is off or between Brains.
  // Keep the last state until an authoritative entry or mutation arrives.
  let observing = false;
  document.addEventListener("ws-companion-brain-state", event => {
    const detail = (event as CustomEvent<{ replyId?: string }>).detail;
    if (typeof detail?.replyId === "string") { replyId = detail.replyId; sync(); }
  });
  const json = async (path: string) => {
    const response = await fetch(path, { credentials: "same-origin", cache: "no-store" });
    if (!response.ok) throw new Error("Request refused");
    return response.json();
  };
  const note = (message: string) => {
    const status = document.createElement("div");
    status.className = "ws-companion-remote-note";
    status.setAttribute("role", "status");
    status.textContent = message;
    const close = document.createElement("button");
    close.textContent = "×"; close.setAttribute("aria-label", t("dismiss"));
    close.onclick = () => status.remove(); status.append(close);
    document.querySelector(".ws-companion-remote-note")?.remove();
    document.body.append(status);
  };
  async function toggle(opener: HTMLElement) {
    if (busy || !w.wsRemoteBinding) return;
    busy = true; render();
    const desired: Binding = enabled ? "unbound" : "remote_bound";
    try {
      if (!replyId) {
        const info = await json("/api/companion/brain");
        if (!info.replyId) throw new Error("Brain unavailable");
        replyId = info.replyId;
      }
      if (desired === "remote_bound" && !await w.wsConfirm(t("confirm"), { tone: "primary", accept: t("accept"), cancel: t("cancel"), opener })) return;
      // Read the current target after confirmation: a handoff may replace it.
      if (!replyId) replyId = (await json("/api/companion/brain")).replyId;
      if (!replyId) throw new Error("Brain unavailable");
      await w.wsRemoteBinding.set(replyId, desired);
      enabled = desired === "remote_bound"; sync();
      if (enabled) {
        try {
          const status = await json("/api/remote/serve/status");
          if (status.connection_state !== "connected" || !status.paired_count) note(t("hint"));
        } catch { note(t("hint")); }
      }
    } catch { note(t("error")); }
    finally { busy = false; render(); }
  }
  w.wsCompanionRemote = {
    mount(host, className, signal, hidden) {
      if (!observing && w.wsRemoteBinding) { w.wsRemoteBinding.observe(sync); observing = true; }
      const button = document.createElement("button");
      button.type = "button"; button.className = className + " ws-companion-remote";
      button.hidden = !!hidden;
      button.innerHTML = '<svg viewBox="0 0 24 24" aria-hidden="true" fill="none" stroke="currentColor" stroke-width="2"><rect x="7" y="2" width="10" height="20" rx="2"/><path d="M10 18h4"/></svg>';
      if (!replyId) replyId = w.WsCompanionMessenger?.getState().brainInfo?.replyId || "";
      const update = () => { button.setAttribute("aria-pressed", String(enabled)); button.title = t(enabled ? "on" : "off"); button.setAttribute("aria-label", button.title); button.disabled = busy; };
      views.add(update); sync();
      button.addEventListener("click", event => { event.stopPropagation(); void toggle(button); }, signal ? { signal } : undefined);
      host.append(button);
      const dispose = () => { views.delete(update); button.remove(); };
      signal?.addEventListener("abort", dispose, { once: true });
      return { dispose };
    }
  };
})();
