// Shows offline.html when the server can't be reached. The browser keeps this
// script and the page from the first visit. It fetches the page again only when
// this file changes, so raise the number when you change offline.html.
const CACHE = 'offline-1';

self.addEventListener('install', (event) => {
    event.waitUntil(caches.open(CACHE).then((cache) => cache.add('/offline.html')));
});

self.addEventListener('activate', (event) => {
    event.waitUntil(caches.keys().then((names) =>
        Promise.all(names.filter((name) => name !== CACHE).map((name) => caches.delete(name)))));
});

self.addEventListener('fetch', (event) => {
    if (event.request.mode === 'navigate') event.respondWith(openPage(event.request));
});

async function openPage(request) {
    try {
        const response = await fetch(request);
        // Caddy answers with one of these while the game restarts behind it.
        if (![502, 503, 504].includes(response.status)) return response;
    } catch {
        // no server at all
    }
    return caches.match('/offline.html');
}
