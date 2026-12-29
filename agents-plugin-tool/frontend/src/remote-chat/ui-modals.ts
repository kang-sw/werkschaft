import type { OverlayHistory, OverlayOptions } from "./ui-overlay-history.ts";
import { parsePairURI } from "./crypto.ts";
import { setConversationPushMuted } from "./push-prefs.ts";
import { attachHoldConfirm } from "./ui-hold.ts";
import { redeemPairingURI, RemoteRelayHostAdapter } from "./adapters.ts";
import { decodeQRFromImageBlob, startCameraQRScanner } from "./qr.ts";
import { exportZeroSecretBackup, importZeroSecretBackup } from "./storage.ts";
import { button, el, field, setText } from "./ui-dom.ts";
import { memberKey, metadata, stopped } from "./ui-strings.ts";
import type { Translate } from "./ui-strings.ts";
import type { MemberRef, MountOptions, ZeroSecretBackupV1 } from "./types.ts";

export function createModals(root: HTMLElement, options: MountOptions, mode: "desktop" | "mobile", t: Translate, select: (id: string) => void, history?: OverlayHistory) {
  const doc = root.ownerDocument; const broker = options.broker;
  let dispose: ((navigate?: boolean) => void) | undefined;
  function close(navigate = true) { const finish = dispose; dispose = undefined; finish?.(navigate); }
  function modal(title: string, settings?: OverlayOptions) {
    close();
    const previous = doc.activeElement as HTMLElement | null;
    const controller = new AbortController();
    const backdrop = el(doc, "div", "rc-modal-backdrop");
    const card = el(doc, "section", "rc-modal-card");
    card.setAttribute("role", "dialog"); card.setAttribute("aria-modal", "true"); card.setAttribute("aria-label", title); card.tabIndex = -1;
    const heading = el(doc, "div", "rc-modal-head");
    heading.append(el(doc, "h3", "rc-modal-title", title), button(doc, t("닫기"), () => finish()));
    const error = el(doc, "p", "rc-modal-error"); error.setAttribute("role", "alert");
    card.append(heading, error); backdrop.append(card); root.append(backdrop);
    const cleanups: (() => void)[] = [];
    let release: ((navigate?: boolean) => void) | undefined;
    const finish = (navigate = true) => {
      if (controller.signal.aborted) return;
      if (dispose === finish) dispose = undefined;
      release?.(navigate);
      controller.abort(); cleanups.forEach((fn) => fn()); backdrop.remove();
      if (previous?.isConnected && typeof previous.focus === "function") previous.focus();
    };
    dispose = finish;
    release = history?.register(() => finish(), settings);
    backdrop.addEventListener("click", (event) => { if (event.target === backdrop) finish(); }, { signal: controller.signal });
    card.addEventListener("keydown", (event) => {
      if (event.key === "Escape") { event.stopPropagation(); finish(); }
      if (event.key === "Tab") {
        const nodes = [...card.querySelectorAll<HTMLElement>("button:not(:disabled),input:not(:disabled),textarea:not(:disabled),a[href],video[controls]")].filter((n) => !n.hidden);
        const first = nodes[0]; const last = nodes.at(-1);
        if (!first) { event.preventDefault(); card.focus(); }
        else if (event.shiftKey && (doc.activeElement === first || doc.activeElement === card)) { event.preventDefault(); last?.focus(); }
        else if (!event.shiftKey && doc.activeElement === last) { event.preventDefault(); first.focus(); }
      }
    }, { signal: controller.signal });
    card.focus();
    async function run(action: () => Promise<unknown>) {
      if (controller.signal.aborted) return;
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
    return { card, close: () => finish(), signal: controller.signal, cleanups, run, action, error };
  }
  /** A pairing link for this daemon itself keeps the local connection; say so instead of closing silently. */
  function selfPaired(title: string, view: ReturnType<typeof modal>) {
    if (view.signal.aborted) return;
    view.close(); result.notice(title, t("이 링크는 지금 사용 중인 이 PC 자신을 가리킵니다. 로컬 연결을 그대로 유지했습니다."));
  }
  const result = {
    close,
    destroy() { close(false); },
    pair() {
      const view = modal(t("PC 추가"));
      const uri = field(doc, t("페어링 링크 또는 URI"), true);
      uri.placeholder = "https://…/#pair=… / ws-pair://v1?…";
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
        const host = await redeemPairingURI(uri.value.trim(), { accountService: broker.accounts, deviceLabel: label.value.trim(), deviceKind: options.capabilities?.deviceKind ?? (mode === "mobile" ? "pwa" : "desktop"), signal: view.signal });
        view.signal.throwIfAborted();
        const adapter = new RemoteRelayHostAdapter(host, { persistHost: (record, expected, current) => broker.store.putHostProgress(record, expected, current) });
        if ((await broker.registerPairedHost(host, adapter)).keptLocal) { selfPaired(t("PC 추가"), view); return; }
        options.onPairSuccess?.(host); view.close();
      }, "rc-primary");
      view.card.append(el(doc, "p", "rc-modal-notice", t("Serve에서 발급한 HTTPS 페어링 링크 또는 ws-pair://v1 URI를 붙여넣으세요. 루프백 HTTP 링크도 지원합니다.")), uri, label, video, scan, file, connect);
      uri.focus();
    },
    confirmPair(payload: string) {
      let pair: ReturnType<typeof parsePairURI>;
      try { pair = parsePairURI(payload); }
      catch { const view = modal(t("PC 페어링 확인")); setText(view.error, t("페어링 링크가 올바르지 않습니다. PC의 Serve에서 새 링크를 발급하세요.")); return; }
      const view = modal(t("PC 페어링 확인"));
      const host = el(doc, "strong", "rc-pair-host", pair.hostName || pair.hostID);
      const relay = el(doc, "p", "rc-modal-notice", new URL(pair.relayURL).origin);
      view.card.append(host, relay, el(doc, "p", "rc-modal-notice", t("이 PC에 연결할까요? 승인하기 전에는 연결되지 않습니다.")));
      const win = doc.defaultView;
      const standalone = !!win?.matchMedia?.("(display-mode: standalone)").matches || !!(win?.navigator as (Navigator & { standalone?: boolean }) | undefined)?.standalone;
      if (!standalone) {
        const guidance = el(doc, "div", "rc-guidance");
        guidance.append(el(doc, "p", "", t("여기서 페어링하거나, 설치된 홈 화면 앱의 PC 추가에 링크를 붙여넣으세요. iOS에서는 앱과 브라우저의 저장소가 분리되며 Web Push는 설치된 앱에서 지원됩니다.")),
          view.action(t("설치된 앱용 페어링 링크 복사"), () => doc.defaultView!.navigator.clipboard.writeText(payload)));
        view.card.append(guidance);
      }
      const actions = el(doc, "div", "rc-modal-actions");
      actions.append(view.action(t("승인"), async () => {
        const record = await redeemPairingURI(payload, { accountService: broker.accounts, deviceLabel: "", deviceKind: options.capabilities?.deviceKind ?? (mode === "mobile" ? "pwa" : "desktop"), signal: view.signal });
        view.signal.throwIfAborted();
        const adapter = new RemoteRelayHostAdapter(record, { persistHost: (value, expected, current) => broker.store.putHostProgress(value, expected, current) });
        if ((await broker.registerPairedHost(record, adapter)).keptLocal) { selfPaired(t("PC 페어링 확인"), view); return; }
        options.onPairSuccess?.(record); view.close();
      }, "rc-primary"), button(doc, t("취소"), view.close));
      view.card.append(actions);
    },
    notice(title: string, text: string) {
      const view = modal(title); view.card.append(el(doc, "p", "rc-sw-notice", text));
    },
    /** Host a self-contained panel; `onClose` runs when the modal closes for any reason. */
    panel(title: string, content: HTMLElement, onClose: () => void, settings?: OverlayOptions) {
      const view = modal(title, settings); view.card.append(content); view.cleanups.push(onClose);
    },
    chatOptions(convId: string, roomInfo?: () => void) {
      const room = broker.getConversation(convId); if (!room) return;
      const view = modal(t("대화 옵션"));
      if (roomInfo) view.card.append(button(doc, t("대화 정보"), () => { view.close(); roomInfo(); }));
      const add = button(doc, t("+ 멤버 추가"), () => { view.close(); result.picker(convId); }, "rc-primary");
      add.disabled = broker.listConversations().find((c) => c.conv_id === convId)?.read_only ?? true;
      const hold = view.action(t("응답 보류"), async () => {
        const current = broker.getConversation(convId); if (!current) return;
        await broker.setAutoFlush(convId, !current.auto_flush);
        hold.setAttribute("aria-checked", String(!broker.getConversation(convId)?.auto_flush));
      });
      hold.setAttribute("role", "switch"); hold.setAttribute("aria-checked", String(!room.auto_flush)); hold.hidden = room.conv_kind !== "group" || room.fanout_mode === "daemon"; hold.disabled = !!room.hop_unlimited;
      const forward = view.action(t("전달하기"), () => broker.flushPendingGroupReplies(convId));
      forward.disabled = !room.pending_flush_event_ids.length; forward.hidden = room.fanout_mode === "daemon";
      const mute = view.action(t(room.muted ? "음소거 해제" : "음소거"), async () => {
        const current = broker.getConversation(convId); if (!current) return;
        await broker.setMuted(convId, !current.muted);
        const muted = broker.getConversation(convId)?.muted ?? false;
        setText(mute, t(muted ? "음소거 해제" : "음소거"));
        mute.setAttribute("aria-pressed", String(muted));
      });
      mute.setAttribute("aria-pressed", String(room.muted));
      const pushMute = view.action(t(room.push_muted ? "알림 음소거 해제" : "알림 음소거"), async () => {
        const current = broker.getConversation(convId); if (!current) return;
        await setConversationPushMuted(broker, convId, !current.push_muted);
        const muted = broker.getConversation(convId)?.push_muted ?? false;
        setText(pushMute, t(muted ? "알림 음소거 해제" : "알림 음소거"));
        pushMute.setAttribute("aria-pressed", String(muted));
      });
      pushMute.setAttribute("aria-pressed", String(!!room.push_muted));
      view.card.append(add, mute, pushMute, hold, forward);
      const remoteHosts = () => [...new Set((broker.getConversation(convId)?.members ?? []).map((m) => m.host_id))]
        .filter((id) => broker.listHosts().some((h) => h.host_id === id && !h.is_local && h.status !== "revoked"));
      if (remoteHosts().length) view.card.append(button(doc, t("재연결"), () => {
        view.close();
        for (const id of remoteHosts()) broker.getAdapter(id)?.reconnectNow?.();
      }));
      async function clear(removeRoom: boolean) {
        // Settle forwarding before deleting records so an outstanding wave cannot
        // resurrect a cleared message. Reload publishes the store snapshot.
        const current = broker.getConversation(convId); if (!current) return;
        await broker.setMuted(convId, true);
        await broker.skipPendingGroupReplies(convId);
        await broker.idle();
        for (const message of await broker.store.listMessages(convId)) await broker.store.deleteMessage(message.event_id);
        if (removeRoom) await broker.store.deleteConversation(convId);
        else await broker.setMuted(convId, current.muted);
        await broker.reloadFromStore();
        view.close();
      }
      for (const [label, remove] of [[t("길게 눌러 대화 비우기 (1.5s)"), false], [t("길게 눌러 채팅방 삭제 (1.5s)"), true]] as const) {
        const btn = button(doc, label, () => {}, "rc-hold-btn");
        view.cleanups.push(attachHoldConfirm(btn, () => { void view.run(() => clear(remove)); }));
        view.card.append(btn);
      }
    },
    picker(convId?: string) {
      const view = modal(t(convId ? "+ 멤버 추가" : "+ 새 단톡방"));
      const title = field(doc, t("단톡방 이름")); if (!convId) view.card.append(title);
      const existing = new Set((convId ? broker.getConversation(convId)?.members ?? [] : []).map(memberKey));
      const picks: { input: HTMLInputElement; member: MemberRef }[] = [];
      const list = el(doc, "div", "rc-stack");
      for (const host of broker.listHosts()) {
        if (!host.is_local && host.status !== "paired") continue;
        const entries = broker.listContacts().filter((c) => c.host_id === host.host_id && (!stopped(c) || c.remote_wakeable === true) && c.delivery_mode !== "ineligible"
          && !existing.has(memberKey(c)) && (host.is_local || c.binding_mode === "remote_bound"));
        if (!entries.length) continue;
        const group = el(doc, "fieldset", "rc-serve-card");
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
        view.signal.throwIfAborted();
        view.close(); select(room.conv_id);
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
  return result;
}
