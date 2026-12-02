import { redeemPairingURI, RemoteRelayHostAdapter } from "./adapters.ts";
import { decodeQRFromImageBlob, startCameraQRScanner } from "./qr.ts";
import { exportZeroSecretBackup, importZeroSecretBackup } from "./storage.ts";
import { button, el, field, setText } from "./ui-dom.ts";
import { memberKey, metadata, stopped } from "./ui-strings.ts";
import type { Translate } from "./ui-strings.ts";
import type { MemberRef, MountOptions, ZeroSecretBackupV1 } from "./types.ts";

export function createModals(root: HTMLElement, options: MountOptions, mode: "desktop" | "mobile", t: Translate, select: (id: string) => void) {
  const doc = root.ownerDocument; const broker = options.broker;
  let dispose: (() => void) | undefined;
  function close() { dispose?.(); dispose = undefined; }
  function modal(title: string) {
    close();
    const previous = doc.activeElement;
    const controller = new AbortController();
    const backdrop = el(doc, "div", "rc-modal-backdrop");
    const card = el(doc, "section", "rc-modal-card");
    card.setAttribute("role", "dialog"); card.setAttribute("aria-modal", "true"); card.setAttribute("aria-label", title); card.tabIndex = -1;
    const heading = el(doc, "div", "rc-modal-head");
    heading.append(el(doc, "h3", "rc-modal-title", title), button(doc, t("닫기"), close));
    const error = el(doc, "p", "rc-modal-error"); error.setAttribute("role", "alert");
    card.append(heading, error); backdrop.append(card); root.append(backdrop);
    const cleanups: (() => void)[] = [];
    dispose = () => {
      controller.abort(); cleanups.forEach((fn) => fn()); backdrop.remove();
      if (previous instanceof HTMLElement && previous.isConnected) previous.focus();
    };
    backdrop.addEventListener("click", (event) => { if (event.target === backdrop) close(); });
    card.addEventListener("keydown", (event) => {
      if (event.key === "Escape") { event.stopPropagation(); close(); }
      if (event.key === "Tab") {
        const nodes = [...card.querySelectorAll<HTMLElement>("button:not(:disabled),input:not(:disabled),textarea:not(:disabled),a[href],video[controls]")].filter((n) => !n.hidden);
        const first = nodes[0]; const last = nodes.at(-1);
        if (!first) { event.preventDefault(); card.focus(); }
        else if (event.shiftKey && (doc.activeElement === first || doc.activeElement === card)) { event.preventDefault(); last?.focus(); }
        else if (!event.shiftKey && doc.activeElement === last) { event.preventDefault(); first.focus(); }
      }
    });
    card.focus();
    async function run(action: () => Promise<unknown>) {
      setText(error, "");
      try { await action(); } catch (cause) { if (!controller.signal.aborted) setText(error, cause instanceof Error ? cause.message : String(cause)); }
    }
    function action(text: string, task: () => Promise<unknown>, className = "rc-chip-btn") {
      const btn = button(doc, text, () => {
        if (btn.disabled) return; btn.disabled = true;
        void run(task).finally(() => { btn.disabled = false; });
      }, className);
      return btn;
    }
    return { card, signal: controller.signal, cleanups, run, action, error };
  }
  return {
    close,
    pair() {
      const view = modal(t("PC 추가"));
      const uri = field(doc, "ws-pair://v1 URI", true);
      const label = field(doc, t("기기 이름 (선택)"));
      const video = el(doc, "video"); video.hidden = true;
      let stopCamera: (() => void) | undefined;
      view.cleanups.push(() => stopCamera?.());
      const scan = view.action(t("카메라 QR 스캔"), async () => {
        stopCamera?.(); video.hidden = false;
        stopCamera = await startCameraQRScanner(video, (value) => { uri.value = value; video.hidden = true; }, { signal: view.signal,
          onError: (cause) => { video.hidden = true; setText(view.error, cause instanceof Error ? cause.message : String(cause)); } });
      });
      const file = el(doc, "input", "rc-input"); file.type = "file"; file.accept = "image/*"; file.setAttribute("aria-label", t("QR 이미지 업로드"));
      file.addEventListener("change", () => { void view.run(async () => {
        const blob = file.files?.[0]; if (!blob) return;
        try {
          const value = await decodeQRFromImageBlob(blob); view.signal.throwIfAborted();
          if (!value) throw new Error(t("QR 코드를 찾을 수 없습니다")); uri.value = value;
        } finally { file.value = ""; }
      }); });
      const connect = view.action(t("페어링 연결"), async () => {
        const host = await redeemPairingURI(uri.value.trim(), { deviceLabel: label.value.trim(), deviceKind: mode === "mobile" ? "pwa" : "desktop", signal: view.signal });
        view.signal.throwIfAborted();
        const adapter = new RemoteRelayHostAdapter(host, { persistHost: (record) => broker.store.putHost(record) });
        await broker.registerPairedHost(host, adapter);
        options.onPairSuccess?.(host); close();
      }, "rc-primary");
      view.card.append(el(doc, "p", "rc-modal-notice", t("원격 PC의 Serve에서 발급한 일회용 QR 또는 URI로 연결하세요")), uri, label, video, scan, file, connect);
      uri.focus();
    },
    picker(convId?: string) {
      const view = modal(t(convId ? "+ 멤버 추가" : "+ 새 단톡방"));
      const title = field(doc, t("단톡방 이름")); if (!convId) view.card.append(title);
      const existing = new Set((convId ? broker.getConversation(convId)?.members ?? [] : []).map(memberKey));
      const picks: { input: HTMLInputElement; member: MemberRef }[] = [];
      const list = el(doc, "div", "rc-stack");
      for (const host of broker.listHosts()) {
        if (!host.is_local && host.status !== "paired") continue;
        const entries = broker.listContacts().filter((c) => c.host_id === host.host_id && !stopped(c) && c.delivery_mode !== "ineligible"
          && !existing.has(memberKey(c)) && (host.is_local || c.binding_mode === "remote_bound"));
        if (!entries.length) continue;
        const group = el(doc, "fieldset", "rc-serve-card"); group.style.border = "0";
        group.append(el(doc, "legend", "rc-section-label", host.is_local ? t("이 PC") : host.host_name));
        for (const contact of entries) {
          const row = el(doc, "label", "rc-modal-pick");
          const input = el(doc, "input"); input.type = "checkbox";
          const info = el(doc, "span", "rc-stack"); info.append(el(doc, "strong", "rc-ab-label", contact.session_label), el(doc, "span", "rc-serve-meta", metadata(contact)));
          row.append(input, info); group.append(row); picks.push({ input, member: { host_id: contact.host_id, session_reply_id: contact.session_reply_id } });
        }
        list.append(group);
      }
      view.card.append(list, view.action(t(convId ? "+ 멤버 추가" : "단톡방 생성"), async () => {
        const members = picks.filter((p) => p.input.checked).map((p) => p.member);
        if (!members.length) throw new Error(t("참여 멤버를 선택하세요"));
        const room = convId ? await broker.addMembersToConversation(convId, members) : await broker.createConversation(members, title.value.trim(), true);
        close(); select(room.conv_id);
      }, "rc-primary"));
    },
    backup() {
      const view = modal(t("백업/가져오기"));
      const output = field(doc, t("백업 JSON"), true); output.readOnly = true;
      const input = field(doc, t("가져올 JSON"), true);
      let downloadURL: string | undefined;
      view.cleanups.push(() => { if (downloadURL) URL.revokeObjectURL(downloadURL); });
      const download = el(doc, "a", "rc-modal-download", t("JSON 다운로드")); download.download = "remote-chat-backup.json"; download.hidden = true;
      const file = el(doc, "input", "rc-input"); file.type = "file"; file.accept = "application/json,.json"; file.setAttribute("aria-label", t("백업 파일 가져오기"));
      file.addEventListener("change", () => { void view.run(async () => {
        const selected = file.files?.[0]; if (!selected) return;
        try { input.value = await selected.text(); } finally { file.value = ""; }
      }); });
      const summary = el(doc, "p", "rc-modal-notice"); summary.setAttribute("role", "status");
      view.card.append(el(doc, "p", "rc-modal-notice", t("비밀키와 토큰은 백업에 포함되지 않습니다. 새 기기에서는 PC를 다시 페어링하세요.")), output,
        view.action(t("텍스트 복사"), () => doc.defaultView!.navigator.clipboard.writeText(output.value)), download, input, file,
        view.action(t("가져오기"), async () => {
          const raw: unknown = JSON.parse(input.value);
          if (!raw || typeof raw !== "object" || Array.isArray(raw)) throw new Error(t("잘못된 백업 형식"));
          const before = await exportZeroSecretBackup(broker.store);
          await importZeroSecretBackup(broker.store, raw as ZeroSecretBackupV1);
          await broker.reloadFromStore();
          const after = await exportZeroSecretBackup(broker.store);
          setText(summary, `${t("추가됨")}: PC ${after.hosts.length - before.hosts.length} · ${t("주소록")} ${after.contacts.length - before.contacts.length} · ${t("채팅")} ${after.conversations.length - before.conversations.length} · ${t("메시지")} ${after.messages.length - before.messages.length}`);
        }, "rc-primary"), summary);
      void view.run(async () => {
        const backup = await exportZeroSecretBackup(broker.store); view.signal.throwIfAborted();
        output.value = JSON.stringify(backup, null, 2);
        downloadURL = URL.createObjectURL(new Blob([output.value], { type: "application/json" })); download.href = downloadURL; download.hidden = false;
      });
    },
  };
}
