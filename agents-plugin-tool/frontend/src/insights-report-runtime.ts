// Self-contained report runtime: no imports, fetches, storage, or dashboard APIs.
export type ReportVariant = "full" | "shareable";

export function applyReportVariant(root: Pick<Document, "querySelectorAll">, variant: ReportVariant): void {
  for (const node of root.querySelectorAll<HTMLElement>('[data-variant="full-only"]')) {
    node.hidden = variant === "shareable";
  }
}

export async function copyReportText(
  text: string,
  write: ((text: string) => Promise<void>) | undefined,
  select: () => void,
): Promise<"copied" | "manual"> {
  if (write) {
    try { await write(text); return "copied"; } catch { /* Sandboxed/file reports require manual copy. */ }
  }
  select();
  return "manual";
}

// Browsers hide nonce attributes in outerHTML. Preserve them on a detached
// clone so a saved standalone report retains its own CSP-authorized runtime.
export function serializeFullReport(doc: Document): string {
  const clone = doc.documentElement.cloneNode(true) as HTMLElement;
  const originals = doc.querySelectorAll<HTMLElement>("[nonce]");
  const copies = clone.querySelectorAll<HTMLElement>("[nonce]");
  originals.forEach((node, i) => copies[i]?.setAttribute("nonce", node.nonce));
  clone.querySelector("#d-report-shareable")?.removeAttribute("checked");
  return "<!doctype html>\n" + clone.outerHTML;
}

export function mountReport(doc: Document, win: Window): void {
  const embedded = !!win.parent && win.parent !== win;
  const standalone = doc.body.dataset.reportStandalone ?? "";
  const toggle = doc.querySelector<HTMLInputElement>("#d-report-shareable");
  const save = doc.querySelector<HTMLButtonElement>("[data-report-save]");
  const apply = (variant: ReportVariant) => {
    if (toggle) toggle.checked = variant === "shareable";
    applyReportVariant(doc, variant);
    // Shareable files require the server masking pass; the viewer supplies
    // that download. A local DOM save is available only for Personal Full.
    if (save) {
      save.disabled = embedded || variant === "shareable";
      save.title = embedded ? standalone : variant === "shareable" ? doc.body.dataset.reportSaveShareable ?? "" : "";
    }
  };
  toggle?.addEventListener("change", () => apply(toggle.checked ? "shareable" : "full"));
  apply(toggle?.checked ? "shareable" : "full");
  win.addEventListener("message", (event: MessageEvent<unknown>) => {
    if (!embedded || event.source !== win.parent) return;
    const data = event.data as { type?: string; variant?: string } | null;
    if (data?.type === "insights-variant" && (data.variant === "full" || data.variant === "shareable")) apply(data.variant);
  });
  for (const button of doc.querySelectorAll<HTMLButtonElement>("[data-report-print]")) {
    // The viewer's sandbox deliberately grants neither modals nor downloads.
    button.disabled = embedded;
    if (embedded) button.title = standalone;
    button.addEventListener("click", () => { if (!embedded) win.print(); });
  }
  save?.addEventListener("click", () => {
    if (embedded || toggle?.checked) return;
    const url = URL.createObjectURL(new Blob([serializeFullReport(doc)], { type: "text/html" }));
    const link = doc.createElement("a");
    link.href = url;
    link.download = "insights-full.html";
    link.click();
    URL.revokeObjectURL(url);
  });
  for (const button of doc.querySelectorAll<HTMLButtonElement>("[data-report-copy]")) {
    button.addEventListener("click", async () => {
      const block = doc.getElementById(button.dataset.reportCopy ?? "");
      if (!block) return;
      const result = await copyReportText(block.textContent ?? "",
        win.navigator.clipboard?.writeText?.bind(win.navigator.clipboard),
        () => {
          const range = doc.createRange();
          range.selectNodeContents(block);
          const selection = win.getSelection();
          selection?.removeAllRanges();
          selection?.addRange(range);
        });
      const status = button.parentElement?.querySelector<HTMLElement>("[data-copy-status]");
      if (status) status.textContent = result === "copied" ? button.dataset.copied ?? doc.body.dataset.reportCopied ?? "" : button.dataset.manual ?? doc.body.dataset.reportManual ?? "";
    });
  }
}

if (typeof document !== "undefined") mountReport(document, window);
