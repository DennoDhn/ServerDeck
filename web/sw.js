// Service worker: keeps the interface shell available and nothing else.
// API answers are never cached, so no server data ends up on the device.
const CACHE = 'serverdeck-__BUILD__';
const ASSETS = ["__ASSETS__"];

self.addEventListener('install', (e) => {
  // "reload" bypasses the HTTP cache: a version is complete or not installed.
  e.waitUntil(caches.open(CACHE).then((c) => c.addAll(ASSETS.map((u) => new Request(u, { cache: 'reload' })))));
});

self.addEventListener('activate', (e) => {
  e.waitUntil((async () => {
    for (const k of await caches.keys()) if (k.startsWith('serverdeck-') && k !== CACHE) await caches.delete(k);
    await self.clients.claim();
  })());
});

// The page asks before switching, so that no open form is lost.
self.addEventListener('message', (e) => { if (e.data === 'activate') self.skipWaiting(); });

self.addEventListener('fetch', (e) => {
  const u = new URL(e.request.url);
  if (e.request.method !== 'GET' || u.origin !== location.origin || !ASSETS.includes(u.pathname)) return;
  e.respondWith(caches.open(CACHE).then((c) => c.match(u.pathname)).then((r) => r || fetch(e.request)));
});
