// Halaman diary sengaja TIDAK pernah di-cache: isinya pribadi dan bisa tertinggal di
// perangkat setelah logout. Yang disimpan hanya aset dan halaman "tidak ada koneksi".
const CACHE = 'diary-__VERSION__';
const ASSETS = [
  '/offline',
  ...['app.css', 'dark.css', 'app.js', 'gantari.woff2', 'icons.svg', 'art-wait.svg'].map((f) => `/static/${f}?v=__VERSION__`),
];

self.addEventListener('install', (event) => {
  event.waitUntil(caches.open(CACHE).then((c) => c.addAll(ASSETS)).then(() => self.skipWaiting()));
});

self.addEventListener('activate', (event) => {
  event.waitUntil(
    caches.keys()
      .then((keys) => Promise.all(keys.filter((k) => k !== CACHE).map((k) => caches.delete(k))))
      .then(() => self.clients.claim()),
  );
});

self.addEventListener('fetch', (event) => {
  const { request } = event;
  if (request.method !== 'GET') return;
  if (request.mode === 'navigate') {
    event.respondWith(fetch(request).catch(() => caches.match('/offline')));
  } else if (new URL(request.url).pathname.startsWith('/static/')) {
    event.respondWith(caches.match(request).then((hit) => hit ?? fetch(request)));
  }
});

// Push datang tanpa isi; teksnya tetap supaya tidak ada data diary yang lewat layanan push.
self.addEventListener('push', (event) => {
  event.waitUntil(self.registration.showNotification('Sudah catat pengeluaran hari ini?', {
    body: 'Mumpung masih ingat, catat sebentar.',
    icon: '/static/icon-192.png',
    badge: '/static/badge-96.png',
    tag: 'reminder',
    renotify: true,
    lang: 'id',
  }));
});

self.addEventListener('notificationclick', (event) => {
  event.notification.close();
  event.waitUntil((async () => {
    const url = '/?add=expenses';
    const [open] = await self.clients.matchAll({ type: 'window' });
    if (!open) return self.clients.openWindow(url);
    try {
      await open.focus();
      return await open.navigate(url);
    } catch {
      return self.clients.openWindow(url);
    }
  })());
});
