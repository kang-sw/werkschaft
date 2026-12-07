import { rasterMimes } from "./attachments-model.ts";
import type { AttachmentValidationError } from "./attachments-model.ts";
import { AttachmentInputError } from "./attachments-transfer.ts";
import type { AttachmentUploads, PreparedAttachments } from "./attachments-transfer.ts";
import type { ConversationRecord, HostRecord } from "./types.ts";
import { fileInfo } from "./ui-attachments.ts";
import { el, reconcileKeyedChildren, setText } from "./ui-dom.ts";
import { icon, iconButton } from "./ui-icons.ts";
import type { Translate } from "./ui-strings.ts";

export type ComposerUploads = Pick<AttachmentUploads, "canUpload" | "validate" | "prepare" | "send">;
export interface ComposerAttachmentOptions { uploads: ComposerUploads; hosts(): HostRecord[]; }
export type ComposerAttachments = ReturnType<typeof createComposerAttachments>;
interface Draft { files: File[]; prepared?: PreparedAttachments; }
interface Chip { node: HTMLElement; url?: string; remove: HTMLButtonElement; }
const railType = "application/x-ws-drag";

/** Only an OS file drag counts; the session rail's DragPayload type never becomes an attachment. */
export function fileDrag(transfer: DataTransfer | null | undefined): boolean {
  if (!transfer) return false;
  const types = Array.from(transfer.types ?? []);
  if (types.includes(railType)) return false;
  return types.includes("Files") || Array.from(transfer.items ?? []).some((item) => item.kind === "file");
}
function transferFiles(items: DataTransferItemList | undefined, fallback?: FileList | null): File[] {
  const files = Array.from(items ?? []).filter((item) => item.kind === "file").map((item) => item.getAsFile()).filter((file): file is File => !!file);
  return files.length ? files : Array.from(fallback ?? []);
}

export function createComposerAttachments(doc: Document, t: Translate, options: ComposerAttachmentOptions) {
  const drafts = new Map<string, Draft>();
  const tray = el(doc, "div", "rc-att-tray"); tray.hidden = true;
  const chips = el(doc, "div", "rc-att-chips");
  const progress = el(doc, "span", "rc-att-progress", t("업로드 중…")); progress.setAttribute("role", "status"); progress.hidden = true;
  const error = el(doc, "p", "rc-att-error"); error.setAttribute("role", "alert"); error.hidden = true;
  tray.append(chips, progress, error);
  const picker = el(doc, "input", "rc-att-picker"); picker.type = "file"; picker.multiple = true; picker.hidden = true;
  picker.tabIndex = -1; picker.setAttribute("aria-hidden", "true");
  const attach = iconButton(doc, "attach", t("파일 첨부"), () => { if (!attach.disabled) picker.click(); }, "rc-ibtn rc-att-button");
  picker.addEventListener("change", () => { add(Array.from(picker.files ?? [])); picker.value = ""; });
  const listeners = new AbortController();
  const views = new Map<File, Chip>(); const ids = new WeakMap<File, string>(); let nextId = 0;
  let room: ConversationRecord | undefined; let reason = ""; let readOnly = false; let busy: { id: string; controller: AbortController } | undefined;

  function fileId(file: File) { let id = ids.get(file); if (!id) { id = String(++nextId); ids.set(file, id); } return id; }
  function showErrors(messages: string[]) { setText(error, messages.join("\n")); error.hidden = !messages.length; paint(); }
  function message(issue: AttachmentValidationError): string {
    if (issue.code === "too_many") return t("첨부 파일은 최대 {0}개까지 보낼 수 있습니다").replace("{0}", String(issue.limit));
    return t(issue.code === "too_large" ? "{0}: 파일이 너무 큽니다 (최대 25 MiB)" : "{0}: 파일 크기를 확인할 수 없습니다").replace("{0}", issue.name ?? "");
  }
  function add(files: File[]) {
    if (!files.length) return;
    if (!room || readOnly || reason || busy?.id === room.conv_id) { if (room && reason) showErrors([t(reason)]); return; }
    const draft = drafts.get(room.conv_id) ?? { files: [] };
    const messages: string[] = [];
    const issues = options.uploads.validate(files);
    const bad = new Set(issues.flatMap((issue) => issue.index === undefined ? [] : [issue.index]));
    messages.push(...issues.filter((issue) => issue.index !== undefined).map(message));
    let accepted = files.filter((file, index) => {
      if (bad.has(index)) return false;
      if (file.size === 0) { messages.push(t("{0}: 빈 파일은 첨부할 수 없습니다").replace("{0}", file.name)); return false; }
      return !draft.files.includes(file);
    });
    const many = options.uploads.validate([...draft.files, ...accepted]).find((issue) => issue.code === "too_many");
    if (many) { messages.push(message(many)); accepted = accepted.slice(0, Math.max(0, many.limit - draft.files.length)); }
    if (accepted.length) { draft.files = [...draft.files, ...accepted]; delete draft.prepared; drafts.set(room.conv_id, draft); }
    showErrors(messages);
  }
  function remove(file: File) {
    const id = room?.conv_id; const draft = id ? drafts.get(id) : undefined;
    if (!id || !draft || busy?.id === id) return;
    draft.files = draft.files.filter((f) => f !== file); delete draft.prepared;
    if (!draft.files.length) drafts.delete(id);
    showErrors([]);
  }
  function release(file: File) {
    const view = views.get(file);
    if (view?.url) URL.revokeObjectURL(view.url);
    views.delete(file);
  }
  function paint() {
    const files = room ? drafts.get(room.conv_id)?.files ?? [] : [];
    const uploading = !!room && busy?.id === room.conv_id;
    reconcileKeyedChildren(chips, files, fileId, (file) => {
      const node = el(doc, "span", "rc-att-chip"); let url: string | undefined;
      // Local previews only for raster types; SVG and everything else show a file glyph.
      if (rasterMimes.has(file.type)) { url = URL.createObjectURL(file); const img = el(doc, "img", "rc-att-chip-thumb"); img.src = url; img.alt = ""; node.append(img); }
      else node.append(icon(doc, "file"));
      const remover = iconButton(doc, "close", t("첨부 파일 제거: {0}").replace("{0}", file.name), () => remove(file), "rc-ibtn rc-att-remove");
      node.append(fileInfo(doc, { name: file.name, size: file.size, mime: file.type || "application/octet-stream" }), remover);
      views.set(file, { node, url, remove: remover }); return node;
    }, () => {});
    for (const file of [...views.keys()]) if (!files.includes(file)) release(file);
    for (const view of views.values()) view.remove.disabled = uploading;
    progress.hidden = !uploading;
    tray.hidden = !files.length && error.hidden && !uploading;
    attach.disabled = !room || readOnly || !!reason || uploading;
    attach.title = reason ? t(reason) : t("파일 첨부");
    if (reason) attach.setAttribute("aria-description", t(reason)); else attach.removeAttribute("aria-description");
  }
  return {
    tray, button: attach, picker,
    count(id: string) { return drafts.get(id)?.files.length ?? 0; },
    busy(id: string) { return busy?.id === id; },
    add,
    /** Paste and drop handlers; text pastes and rail drags keep their existing behavior. */
    bind(zone: HTMLElement, input: HTMLElement) {
      const signal = listeners.signal;
      input.addEventListener("paste", (event) => {
        const data = (event as ClipboardEvent).clipboardData;
        const files = transferFiles(data?.items);
        if (!files.length || data?.getData("text/plain")?.trim()) return;
        event.preventDefault(); add(files);
      }, { signal });
      zone.addEventListener("dragover", (event) => {
        const transfer = (event as DragEvent).dataTransfer;
        if (!fileDrag(transfer)) return;
        event.preventDefault(); if (transfer) transfer.dropEffect = room && !readOnly && !reason ? "copy" : "none";
        zone.classList.add("rc-file-drop");
      }, { signal });
      zone.addEventListener("dragleave", (event) => {
        const related = (event as DragEvent).relatedTarget as Node | null;
        if (!related || !zone.contains(related)) zone.classList.remove("rc-file-drop");
      }, { signal });
      zone.addEventListener("drop", (event) => {
        zone.classList.remove("rc-file-drop");
        const transfer = (event as DragEvent).dataTransfer;
        if (!fileDrag(transfer)) return;
        event.preventDefault(); add(transferFiles(transfer?.items, transfer?.files));
      }, { signal });
    },
    update(next: ConversationRecord | undefined, stopped: boolean) {
      // Switching away aborts an in-flight upload; the files stay drafted for that conversation.
      if (busy && busy.id !== next?.conv_id) busy.controller.abort();
      if (room?.conv_id !== next?.conv_id) { setText(error, ""); error.hidden = true; }
      room = next; readOnly = stopped;
      const local = !!next?.members.some((m) => options.hosts().find((h) => h.host_id === m.host_id)?.is_local);
      reason = !next || stopped ? "" : local ? "로컬 PC 대화에서는 파일을 첨부할 수 없습니다"
        : options.uploads.canUpload(next) ? "" : "이 대화의 모든 PC가 연결되어 있고 첨부 파일을 지원해야 합니다";
      paint();
    },
    /** Upload once, keep the prepared result for a retry, then send through the broker's message path. */
    async send(id: string, text: string): Promise<boolean> {
      const draft = drafts.get(id);
      if (!draft?.files.length || room?.conv_id !== id || busy) return false;
      if (reason) { showErrors([t(reason)]); return false; }
      const conversation = room, controller = new AbortController();
      busy = { id, controller }; showErrors([]);
      try {
        draft.prepared ??= await options.uploads.prepare(conversation, draft.files, controller.signal);
        // An upload that finished after a conversation switch stays drafted instead of sending.
        controller.signal.throwIfAborted();
        await options.uploads.send(id, text, draft.prepared, controller.signal);
        if (drafts.get(id) === draft) drafts.delete(id);
        return true;
      } catch (cause) {
        if (controller.signal.aborted) return false;
        if (cause instanceof AttachmentInputError) showErrors(cause.errors.map(message));
        else if (cause instanceof Error && cause.message === "attachment_targets_changed") {
          delete draft.prepared; showErrors([t("대화 참여 PC가 바뀌었습니다. 첨부 파일을 다시 업로드합니다")]);
        } else showErrors([t("첨부 파일을 보내지 못했습니다. 다시 시도하세요")]);
        return false;
      } finally { if (busy?.controller === controller) busy = undefined; paint(); }
    },
    destroy() {
      busy?.controller.abort(); busy = undefined; listeners.abort();
      for (const file of [...views.keys()]) release(file);
      drafts.clear();
    },
  };
}
