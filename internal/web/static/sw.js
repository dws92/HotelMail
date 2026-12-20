// HotelMail – Service Worker nur für Benachrichtigungen. Er speichert nichts
// zwischen und lädt nichts nach; ein Klick auf eine Benachrichtigung holt das
// HotelMail-Fenster nach vorn und öffnet die Mail.
"use strict";

self.addEventListener("install", () => self.skipWaiting());
self.addEventListener("activate", (e) => e.waitUntil(self.clients.claim()));

self.addEventListener("notificationclick", (e) => {
  e.notification.close();
  const data = e.notification.data || {};
  e.waitUntil((async () => {
    const wins = await self.clients.matchAll({ type: "window", includeUncontrolled: true });
    const win = wins.find((w) => new URL(w.url).origin === self.location.origin);
    if (win) {
      await win.focus();
      win.postMessage({ hmOpen: data });
      return;
    }
    await self.clients.openWindow(data.id ? `/#mail=${data.accountId}.${data.folderId}.${data.id}` : "/");
  })());
});
