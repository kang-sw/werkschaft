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

export function mountReport(doc: Document, win: Window): void {
  const toggle = doc.querySelector<HTMLInputElement>("#d-report-shareable");
  const apply = (variant: ReportVariant) => {
    if (toggle) toggle.checked = variant === "shareable";
    applyReportVariant(doc, variant);
  };
  toggle?.addEventListener("change", () => apply(toggle.checked ? "shareable" : "full"));
  apply(toggle?.checked ? "shareable" : "full");
  win.addEventListener("message", (event: MessageEvent<unknown>) => {
    const data = event.data as { type?: string; variant?: string } | null;
    if (data?.type === "insights-variant" && (data.variant === "full" || data.variant === "shareable")) apply(data.variant);
  });
  doc.querySelector("[data-report-print]")?.addEventListener("click", () => win.print());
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
