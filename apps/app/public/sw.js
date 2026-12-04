// The old web app installed a service worker at this address. This one replaces it and removes
// itself with its caches, so no browser keeps serving the old app's files or its notifications.
// The new app registers no worker; a browser that never had one never fetches this file.
self.addEventListener("install", () => self.skipWaiting());
self.addEventListener("activate", (event) => {
  event.waitUntil(
    (async () => {
      for (const key of await caches.keys()) await caches.delete(key);
      await self.registration.unregister();
    })(),
  );
});
