// Halaman diary sengaja TIDAK pernah di-cache: isinya pribadi dan bisa tertinggal di
// perangkat setelah logout. Yang disimpan hanya aset dan halaman "tidak ada koneksi".
const CACHE = 'diary-__VERSION__';
const ASSETS = [
  '/offline',
  ...['app.css', 'app.js', 'gantari.woff2', 'icons.svg', 'art-wait.svg'].map((f) => `/static/${f}?v=__VERSION__`),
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
