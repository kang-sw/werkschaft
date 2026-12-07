const CACHE = 'ws-remote-shell-v5';
const SHELL = ['./', './index.html', './manifest.webmanifest', './app.mjs', './icon.svg', './icon-192.png', './icon-512.png'];
self.addEventListener('install', (event) => {
  event.waitUntil((async () => {
    await (await caches.open(CACHE)).addAll(SHELL);
    await self.skipWaiting();
  })());
});
self.addEventListener('activate', (event) => {
  event.waitUntil((async () => {
    await Promise.all((await caches.keys()).filter((key) => key.startsWith('ws-remote-shell-') && key !== CACHE).map((key) => caches.delete(key)));
    await self.clients.claim();
  })());
});
self.addEventListener('fetch', (event) => {
  const url = new URL(event.request.url);
  const scope = new URL(self.registration.scope);
  if (event.request.method !== 'GET' || url.origin !== scope.origin || !url.pathname.startsWith(scope.pathname) || url.pathname.split('/').includes('api')) return;
  event.respondWith((async () => {
    const cache = await caches.open(CACHE);
    try {
      const response = await fetch(event.request);
      if (response.status === 200) await cache.put(event.request, response.clone());
      return response;
    } catch {
      const cached = await cache.match(event.request);
      if (cached) return cached;
      if (event.request.mode === 'navigate') {
        const shell = await cache.match(new URL('./index.html', scope).href);
        if (shell) return shell;
      }
      return Response.error();
    }
  })());
});

const PUSH_COPY = {
  en: ['New remote activity. Open Werkschaft to view it.', 'Finished without a reply', 'New message', 'File transfer awaiting your approval'],
  ko: ['새 원격 활동이 있습니다. Werkschaft를 열어 확인하세요.', '답장 없이 완료됨', '새 메시지', '파일 전송 승인 대기 중'],
  de: ['Neue Remote-Aktivität. Öffne Werkschaft, um sie anzusehen.', 'Ohne Antwort abgeschlossen', 'Neue Nachricht', 'Dateiübertragung wartet auf deine Genehmigung'],
  es: ['Nueva actividad remota. Abre Werkschaft para verla.', 'Finalizado sin respuesta', 'Nuevo mensaje', 'Transferencia de archivos pendiente de tu aprobación'],
  fr: ['Nouvelle activité à distance. Ouvrez Werkschaft pour la consulter.', 'Terminé sans réponse', 'Nouveau message', 'Transfert de fichiers en attente de votre approbation'],
  it: ['Nuova attività remota. Apri Werkschaft per visualizzarla.', 'Completato senza risposta', 'Nuovo messaggio', 'Trasferimento di file in attesa della tua approvazione'],
  ja: ['新しいリモートアクティビティがあります。Werkschaftを開いて確認してください。', '返信なしで完了', '新しいメッセージ', 'ファイル転送の承認待ち'],
  'pt-br': ['Nova atividade remota. Abra o Werkschaft para conferir.', 'Concluído sem resposta', 'Nova mensagem', 'Transferência de arquivos aguardando sua aprovação'],
  ru: ['Новая удалённая активность. Откройте Werkschaft для просмотра.', 'Завершено без ответа', 'Новое сообщение', 'Передача файлов ожидает вашего одобрения'],
  'zh-hans': ['有新的远程动态。打开 Werkschaft 查看。', '已完成，未回复', '新消息', '文件传输等待您的批准'],
  'zh-hant': ['有新的遠端動態。開啟 Werkschaft 查看。', '已完成，未回覆', '新訊息', '檔案傳輸等待您的核准'],
};
self.addEventListener('push', (event) => {
  let payload = {};
  try {
    const value = event.data?.json();
    if (value && typeof value === 'object' && !Array.isArray(value)) payload = value;
  } catch { /* Malformed payloads still display a generic alert. */ }
  const string = (key) => typeof payload[key] === 'string' ? payload[key] : '';
  const conv_id = string('conv_id');
  const room = string('room_title'), sender = string('sender_label'), host = string('host_label');
  const preview = string('preview');
  const language = (self.navigator?.language || 'en').toLowerCase();
  const locale = language.startsWith('zh') ? (/^zh-(tw|hk|hant)(-|$)/.test(language) ? 'zh-hant' : 'zh-hans')
    : language.startsWith('pt') ? 'pt-br' : language.split('-')[0];
  const copy = Object.hasOwn(PUSH_COPY, locale) ? PUSH_COPY[locale] : PUSH_COPY.en;
  const approvals = string('kind') === 'transfer_approval_request';
  const body = approvals ? (!room && !sender ? copy[0] : copy[3] + (preview ? ': ' + preview : ''))
    : preview ? (room && sender && room !== sender ? sender + ': ' : '') + preview
    : !room && !sender ? copy[0] : string('kind') === 'turn_ended_no_reply' ? copy[1] : copy[2];
  const url = approvals ? (conv_id ? './?conv=' + encodeURIComponent(conv_id) + '&approvals=1' : './?approvals=1')
    : conv_id ? './?conv=' + encodeURIComponent(conv_id) : './?focus=latest';
  event.waitUntil((async () => {
    await self.registration.showNotification([room || sender, host].filter(Boolean).join(' · ') || 'Werkschaft Remote', {
      body, icon: './icon-192.png', badge: './icon-192.png',
      tag: approvals ? 'ws-approval:' + conv_id : conv_id ? 'ws-conv:' + conv_id : 'ws-remote-activity',
      renotify: payload.quiet !== true,
      ...(payload.quiet === true ? { silent: true } : {}),
      data: { conv_id, url, ...(approvals ? { approvals: true } : {}) },
    });
    await refreshBadge();
  })());
});
async function refreshBadge() {
  try {
    const navigator = self.navigator;
    const count = (await self.registration.getNotifications()).filter((notice) =>
      typeof notice.tag === 'string' && (notice.tag.startsWith('ws-conv:') || notice.tag.startsWith('ws-approval:'))).length;
    if (count) await navigator?.setAppBadge?.(count);
    else if (navigator?.clearAppBadge) await navigator.clearAppBadge();
    else await navigator?.setAppBadge?.(0);
  } catch { /* Badging is optional. */ }
}
self.addEventListener('notificationclose', (event) => { event.waitUntil(refreshBadge()); });
self.addEventListener('notificationclick', (event) => {
  event.notification.close();
  const data = event.notification.data || {};
  const conv_id = typeof data.conv_id === 'string' ? data.conv_id : '';
  event.waitUntil((async () => {
    await refreshBadge();
    const windows = await self.clients.matchAll({ type: 'window', includeUncontrolled: true });
    const client = windows.find((candidate) => candidate.url.startsWith(self.registration.scope));
    if (client) {
      await client.focus();
      client.postMessage({ type: 'remote_focus_latest', ...(conv_id ? { conv_id } : {}), ...(data.approvals === true ? { approvals: true } : {}) });
    } else await self.clients.openWindow(new URL(typeof data.url === 'string' && data.url ? data.url : './?focus=latest', self.registration.scope).href);
  })());
});
