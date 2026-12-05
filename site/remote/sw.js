const CACHE = 'ws-remote-shell-v2';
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
self.addEventListener('push', (event) => {
  try { event.data?.json(); } catch { /* Notifications remain neutral for every payload. */ }
  event.waitUntil(self.registration.showNotification('Werkschaft Remote', {
    body: 'New remote activity. Open Werkschaft to view it.',
    icon: './icon-192.png', badge: './icon-192.png', tag: 'ws-remote-activity', renotify: true,
    data: { url: './?focus=latest' },
  }));
});
self.addEventListener('notificationclick', (event) => {
  event.notification.close();
  event.waitUntil((async () => {
    const windows = await self.clients.matchAll({ type: 'window', includeUncontrolled: true });
    const client = windows.find((candidate) => candidate.url.startsWith(self.registration.scope));
    if (client) {
      await client.focus();
      client.postMessage({ type: 'remote_focus_latest' });
    } else await self.clients.openWindow(new URL('./?focus=latest', self.registration.scope).href);
  })());
});
