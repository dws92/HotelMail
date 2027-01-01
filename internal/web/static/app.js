// HotelMail – Oberfläche ohne externe Bibliotheken.
// Sicherheitsregel: Inhalte aus Mails werden NIE per innerHTML eingefügt,
// sondern nur als Text (textContent). Mail-HTML läuft im <iframe sandbox>.
"use strict";

const $ = (sel) => document.querySelector(sel);

// Kleiner DOM-Helfer: h("div", {class: "x", onclick: fn}, "Text", kind)
function h(tag, attrs, ...kids) {
  const el = document.createElement(tag);
  for (const [k, v] of Object.entries(attrs || {})) {
    if (v === null || v === undefined || v === false) continue;
    if (k.startsWith("on")) el.addEventListener(k.slice(2), v);
    else if (k === "class") el.className = v;
    else el.setAttribute(k, v === true ? "" : v);
  }
  for (const kid of kids.flat()) {
    if (kid === null || kid === undefined || kid === false) continue;
    el.append(kid instanceof Node ? kid : document.createTextNode(String(kid)));
  }
  return el;
}

// Schlichte Strich-Icons statt Emojis (SVG, keine externen Dateien)
const iconPaths = {
  clip: "M21.4 11.1l-9.2 9.2a6 6 0 0 1-8.5-8.5l9.2-9.2a4 4 0 0 1 5.7 5.7l-9.2 9.2a2 2 0 0 1-2.8-2.8l8.5-8.5",
  flag: "M4 15s1-1 4-1 5 2 8 2 4-1 4-1V3s-1 1-4 1-5-2-8-2-4 1-4 1z M4 22v-7",
  reply: "M9 17l-5-5 5-5 M20 18v-2a4 4 0 0 0-4-4H4",
  chev: "M6 9l6 6 6-6",
  user: "M20 21v-2a4 4 0 0 0-4-4H8a4 4 0 0 0-4 4v2 M12 11a4 4 0 1 0 0-8 4 4 0 0 0 0 8z",
  note: "M21 15a2 2 0 0 1-2 2H7l-4 4V5a2 2 0 0 1 2-2h14a2 2 0 0 1 2 2z",
  check: "M20 6L9 17l-5-5",
  arrowDown: "M12 5v14 M6 13l6 6 6-6",
  arrowUp: "M12 19V5 M6 11l6-6 6 6",
  trash: "M3 6h18 M8 6V4h8v2 M19 6l-1 14H6L5 6 M10 11v6 M14 11v6",
  spam: "M12 22a10 10 0 1 0 0-20 10 10 0 0 0 0 20z M4.9 4.9l14.2 14.2",
  inbox: "M22 12h-6l-2 3h-4l-2-3H2 M5.5 5h13L22 12v6a2 2 0 0 1-2 2H4a2 2 0 0 1-2-2v-6z",
};
function icon(name, cls) {
  const ns = "http://www.w3.org/2000/svg";
  const svg = document.createElementNS(ns, "svg");
  svg.setAttribute("viewBox", "0 0 24 24");
  svg.setAttribute("class", "i" + (cls ? " " + cls : ""));
  svg.setAttribute("aria-hidden", "true");
  const p = document.createElementNS(ns, "path");
  p.setAttribute("d", iconPaths[name]);
  svg.append(p);
  return svg;
}

// --- API --------------------------------------------------------------------------
class ApiError extends Error {}

// Alle Anfragen gelten für den Server als „Hintergrund“ und verlängern die
// Anmeldung nicht – sonst würde das automatische Aktualisieren alle 15 s die
// automatische Abmeldung aushebeln. Echte Aktivität (Maus, Tastatur) meldet
// der Abmelde-Timer über /api/ping (siehe unten, „Automatische Abmeldung“).
async function api(method, path, body, active) {
  const opts = { method, headers: { "X-Requested-With": "hotelmail" }, credentials: "same-origin" };
  if (!active) opts.headers["X-HM-Background"] = "1";
  if (body !== undefined) {
    opts.headers["Content-Type"] = "application/json";
    opts.body = JSON.stringify(body);
  }
  const res = await fetch(path, opts);
  if (res.status === 401 && path !== "/api/login" && path !== "/api/login/pin") {
    // Abgelaufen, während die Oberfläche offen war: neu laden, damit keine
    // Mailinhalte versteckt im Fenster zurückbleiben
    if (!$("#app-view").hidden) {
      location.replace(location.pathname + "#anmeldung=sitzung");
      location.reload();
    } else showLogin();
    throw new ApiError("Bitte erneut anmelden");
  }
  const data = await res.json().catch(() => ({}));
  if (!res.ok) throw new ApiError(data.error || `Fehler ${res.status}`);
  return data;
}

// --- Zustand ------------------------------------------------------------------------
let changeSeen = null; // Änderungszähler des Postfachs beim letzten Laden (siehe checkChanges)
const state = {
  me: null, accounts: [], accountId: 0, folders: [], folderId: 0,
  query: "", messages: [], more: false, selectedId: 0, current: null, identities: [],
  view: "folder", // "folder" | "forme"
  users: [], templates: [], notes: {}, team: null, counts: { unread: 0, open: 0 },
};

function status(msg, isError) {
  const el = $("#status");
  el.textContent = msg || "";
  el.classList.toggle("error", !!isError);
}

// --- Anmeldung ----------------------------------------------------------------------
async function showLogin() {
  $("#app-view").hidden = true;
  $("#login-view").hidden = false;
  const info = await fetch("/api/info").then((r) => r.json()).catch(() => ({}));
  let stored = null;
  try { stored = localStorage.getItem("hm-theme"); } catch (_) { /* egal */ }
  const houseTheme = parseTheme(info.theme);
  if (houseTheme && !stored) applyTheme(houseTheme);
  applyBrand(info.brand);
  $("#setup-form").hidden = !info.setup;
  $("#login-form").hidden = !!info.setup;
  const login = info.login || { password: true };
  loginInfo = login;
  $("#sso-login").textContent = login.oidcButton || "Mit Authelia anmelden";
  let pinUsers = [];
  if (login.pin && !info.setup) pinUsers = await fetch("/api/login/users").then((r) => (r.ok ? r.json() : [])).catch(() => []);
  fillPinUsers(pinUsers);
  showLoginMode(pinUsers.length > 0);
  const failed = location.hash.match(/^#anmeldung=([\w-]+)/);
  if (failed) {
    $("#login-error").textContent = ssoErrors[failed[1]] || ssoErrors.fehler;
    $("#login-error").hidden = false;
    history.replaceState(null, "", location.pathname);
  }
  // Secure-Cookies funktionieren nur über HTTPS (oder localhost)
  const local = ["localhost", "127.0.0.1", "[::1]"].includes(location.hostname);
  if (info.secureCookies && location.protocol === "http:" && !local) {
    $("#login-warning").textContent = "Achtung: Über http:// im Netzwerk kann sich niemand anmelden – dafür wird HTTPS benötigt " +
      "(Reverse-Proxy, siehe Anleitung). Am HotelMail-Rechner selbst funktioniert http://127.0.0.1.";
    $("#login-warning").hidden = false;
  }
  if (info.setup) $("#setup-form").code.focus();
  else focusLogin();
}

// --- Anmeldung mit PIN (nur im Hotelnetz) ---
let loginInfo = { password: true };

function fillPinUsers(users) {
  const sel = $("#login-form").pinUser;
  let last = "";
  try { last = localStorage.getItem("hm-pin-user") || ""; } catch (_) { /* egal */ }
  sel.replaceChildren(h("option", { value: "" }, "Bitte Namen wählen …"),
    ...users.map((u) => h("option", { value: u.id }, u.position ? `${u.name} · ${u.position}` : u.name)));
  if (users.some((u) => String(u.id) === last)) sel.value = last;
}

// pin=true: Namensliste und PIN; sonst Authelia und/oder Passwort
function showLoginMode(pin) {
  const login = loginInfo;
  $("#pin-fields").hidden = $("#pin-fields").disabled = !pin;
  $("#sso-login").hidden = pin || !login.oidc;
  $("#sso-or").hidden = pin || !(login.oidc && login.password);
  $("#pw-fields").hidden = $("#pw-fields").disabled = pin || !login.password;
}

function focusLogin() {
  const f = $("#login-form");
  if (!$("#pin-fields").disabled) (f.pinUser.value ? f.pin : f.pinUser).focus();
  else if (loginInfo.password) f.username.focus();
  else $("#sso-login").focus();
}

$("#pin-other").addEventListener("click", () => {
  showLoginMode(false);
  $("#login-error").hidden = true;
  focusLogin();
});
$("#login-form").pinUser.addEventListener("change", () => $("#login-form").pin.focus());

// Kürzel aus /api/oidc/callback – feste Texte, nichts aus der Adresse wird angezeigt
const ssoErrors = {
  aus: "Die Anmeldung über Authelia ist nicht eingerichtet.",
  "nicht-erreichbar": "Authelia ist im Moment nicht erreichbar. Bitte später noch einmal versuchen oder die IT fragen.",
  abgelaufen: "Die Anmeldung hat zu lange gedauert oder wurde in einem anderen Fenster begonnen. Bitte noch einmal anmelden.",
  abgelehnt: "Die Anmeldung wurde bei Authelia abgebrochen.",
  gruppe: "Ihr Authelia-Konto ist für HotelMail nicht freigeschaltet (fehlende Gruppe). Bitte an die Verwaltung wenden.",
  unbekannt: "Zu Ihrem Authelia-Konto gibt es keinen HotelMail-Benutzer mit gleichem Namen. Bitte an die Verwaltung wenden.",
  konflikt: "Der HotelMail-Benutzer mit Ihrem Namen ist bereits mit einem anderen Authelia-Konto verknüpft. Bitte an die Verwaltung wenden.",
  gesperrt: "Ihr HotelMail-Zugang ist gesperrt.",
  sitzung: "Ihre Anmeldung ist abgelaufen. Bitte melden Sie sich erneut an.",
  zeit: "Sie wurden automatisch abgemeldet, weil Sie eine Weile nichts getan haben.",
  fehler: "Die Anmeldung über Authelia ist fehlgeschlagen. Bitte noch einmal versuchen – die Verwaltung findet Details im Protokoll.",
};

$("#setup-form").addEventListener("submit", async (e) => {
  e.preventDefault();
  const f = e.target;
  $("#setup-error").hidden = true;
  try {
    if (f.password.value !== f.password2.value) throw new Error("Die Passwörter stimmen nicht überein");
    await api("POST", "/api/setup", { code: f.code.value, username: f.username.value, displayName: f.displayName.value, password: f.password.value });
    f.reset();
    $("#setup-form").hidden = true;
    await start();
  } catch (err) {
    $("#setup-error").textContent = err.message;
    $("#setup-error").hidden = false;
  }
});

$("#login-form").addEventListener("submit", async (e) => {
  e.preventDefault();
  const f = e.target;
  $("#login-error").hidden = true;
  try {
    if (!$("#pin-fields").disabled) {
      await api("POST", "/api/login/pin", { userId: +f.pinUser.value, pin: f.pin.value });
      try { localStorage.setItem("hm-pin-user", f.pinUser.value); } catch (_) { /* egal */ }
    } else {
      await api("POST", "/api/login", { username: f.username.value, password: f.password.value });
    }
    f.password.value = "";
    f.pin.value = "";
    await start();
  } catch (err) {
    f.pin.value = "";
    $("#login-error").textContent = err.message;
    $("#login-error").hidden = false;
  }
});

$("#logout-btn").addEventListener("click", async () => {
  await api("POST", "/api/logout").catch(() => {});
  location.reload();
});
// Am gemeinsamen Rechner: abmelden, die Anmeldeseite zeigt gleich wieder die Namensliste
$("#switch-user-btn").addEventListener("click", () => $("#logout-btn").click());

// --- Automatische Abmeldung -------------------------------------------------------
// Der Server misst die Zeit seit der letzten *echten* Aktivität. Anfragen, die die
// Oberfläche von selbst stellt (Aktualisieren), zählen nicht – Maus und Tastatur
// melden wir gebündelt über /api/ping. Vor dem Abmelden wird beim Server
// nachgefragt, damit Arbeit in einem anderen Browser-Tab mitzählt.
const idle = { info: null, lastPing: 0, deadline: 0, timer: 0, checking: false };

function setupIdle(info) {
  if (!info || !info.minutes) return;
  idle.info = info;
  idle.lastPing = Date.now();
  idle.deadline = Date.now() + info.minutes * 60000;
  hideIdleWarning();
  if (!idle.timer) idle.timer = setInterval(idleTick, 5000);
}

// Warnung je nach eingestellter Zeit 15–60 s vorher
const idleWarnMs = () => Math.min(60, idle.info.minutes * 15) * 1000;

function idleActivity() {
  if (!idle.info || $("#app-view").hidden) return;
  const throttle = Math.min(60, Math.max(10, idle.info.minutes * 10)) * 1000;
  if (!$("#idle-warning").hidden || Date.now() - idle.lastPing >= throttle) idlePing();
}

async function idlePing() {
  idle.lastPing = Date.now();
  idle.deadline = Date.now() + idle.info.minutes * 60000;
  hideIdleWarning();
  await api("POST", "/api/ping", undefined, true).catch(() => {});
}

for (const ev of ["mousedown", "keydown", "wheel", "touchstart", "mousemove", "scroll"]) {
  addEventListener(ev, idleActivity, { passive: true, capture: true });
}
$("#idle-stay").addEventListener("click", idlePing);

async function idleTick() {
  if (!idle.info || $("#app-view").hidden || idle.checking) return;
  if (idle.deadline - Date.now() > idleWarnMs()) return;
  idle.checking = true;
  try {
    const r = await api("GET", "/api/session"); // zählt nicht als Aktivität
    idle.deadline = Date.now() + r.remaining * 1000;
    if (r.remaining <= 2) return idleLogout();
    if (r.remaining * 1000 > idleWarnMs()) return hideIdleWarning(); // in einem anderen Tab gearbeitet
    showIdleWarning();
  } catch (_) { /* abgelaufen → api() zeigt die Anmeldung */ }
  finally { idle.checking = false; }
}

function showIdleWarning() {
  const sec = Math.max(0, Math.round((idle.deadline - Date.now()) / 1000));
  $("#idle-warning-text").textContent = `Sie werden in ${sec} Sekunden automatisch abgemeldet, weil Sie nichts getan haben.`;
  $("#idle-warning").hidden = false;
  clearTimeout(idle.countdown);
  idle.countdown = setTimeout(() => !$("#idle-warning").hidden && showIdleWarning(), 1000);
}

function hideIdleWarning() {
  clearTimeout(idle.countdown);
  $("#idle-warning").hidden = true;
}

async function idleLogout() {
  hideIdleWarning();
  clearInterval(idle.timer);
  idle.timer = 0;
  await api("POST", "/api/logout", undefined, true).catch(() => {});
  // Neu laden, damit keine Mailinhalte im Speicher der Seite bleiben
  location.replace(location.pathname + "#anmeldung=zeit");
  location.reload();
}

// --- Start ------------------------------------------------------------------------
async function start() {
  const me = await api("GET", "/api/me");
  state.me = me.user;
  state.localSession = !!me.localSession;
  state.ai = !!me.ai;
  state.accounts = me.accounts || [];
  $("#switch-user-btn").hidden = !state.localSession;
  $("#login-view").hidden = true;
  $("#app-view").hidden = false;
  setUserBtn();
  document.documentElement.classList.toggle("is-admin", state.me.role === "admin");
  state.defaultTheme = me.defaultTheme || "";
  applyTheme(effectiveTheme());
  applyBrand(me.brand);
  setupIdle(me.idle);
  await initAccounts();
  if (state.me.role === "admin") {
    api("GET", "/api/admin/update").then((u) => {
      if (u.available && !u.installed) status(`Neue HotelMail-Version ${u.latest.tag} verfügbar – Einstellungen → System & Port`);
    }).catch(() => {});
  }
  const tab = location.hash.match(/^#einstellungen(?:\/(\w+))?/);
  const mail = location.hash.match(/^#mail=(\d+)\.(\d+)\.(\d+)$/); // aus einer Benachrichtigung
  if (tab) openSettings(tab[1] || "");
  else if (!state.accounts.length && state.me.role === "admin") openSettings("postfaecher");
  else if (mail) {
    history.replaceState(null, "", location.pathname);
    openFromNotice({ accountId: +mail[1], folderId: +mail[2], id: +mail[3] }).catch(() => {});
  }
  checkNotify();
}

// --- Name & Logo des Hauses -------------------------------------------------------
let brand = { name: "HotelMail", logo: "", showName: false };

function applyBrand(b) {
  if (b && b.name) brand = b;
  document.title = brand.name;
  // Name unter dem Symbol, wenn man die Seite auf dem iPhone zum Home-Bildschirm hinzufügt
  // (kurz halten, wie im Manifest)
  const appName = [...brand.name].length > 12 ? "HotelMail" : brand.name;
  document.querySelector('meta[name="apple-mobile-web-app-title"]')?.setAttribute("content", appName);
  const parts = () => [
    brand.logo ? h("img", { class: "brand-logo", src: brand.logo, alt: brand.name }) : null,
    !brand.logo || brand.showName ? h("span", { class: "brand-name" }, brand.name) : null,
  ].filter(Boolean);
  $("#brand").replaceChildren(...parts());
  $("#login-brand").replaceChildren(...parts());
}

function fillBrandForm() {
  const f = $("#brand-form");
  f.name.value = brand.name === "HotelMail" ? "" : brand.name;
  f.showName.checked = brand.showName;
  $("#brand-preview").replaceChildren(brand.logo
    ? h("img", { src: brand.logo, alt: "Logo" })
    : h("span", { class: "hint" }, "kein Logo"));
  $("#brand-remove").hidden = !brand.logo;
  showErr("#brand-error", null);
}

$("#brand-form").addEventListener("submit", async (e) => {
  e.preventDefault();
  const f = e.target;
  try {
    applyBrand(await api("POST", "/api/admin/brand", { name: f.name.value, showName: f.showName.checked }));
    fillBrandForm();
    status("Name gespeichert");
  } catch (err) { showErr("#brand-error", err); }
});

$("#brand-file").addEventListener("change", async (e) => {
  const file = e.target.files[0];
  e.target.value = "";
  if (!file) return;
  if (file.size > 512 * 1024) { showErr("#brand-error", "Das Logo darf höchstens 512 KB groß sein."); return; }
  try {
    const res = await fetch("/api/admin/brand/logo", {
      method: "POST", credentials: "same-origin", body: file,
      headers: { "X-Requested-With": "hotelmail", "Content-Type": file.type || "application/octet-stream" },
    });
    const data = await res.json().catch(() => ({}));
    if (!res.ok) throw new Error(data.error || `Fehler ${res.status}`);
    applyBrand(data);
    fillBrandForm();
    status("Logo übernommen");
  } catch (err) { showErr("#brand-error", err); }
});

$("#brand-remove").addEventListener("click", async () => {
  if (!confirm("Logo entfernen? Danach wird wieder der Name angezeigt.")) return;
  try {
    applyBrand(await api("DELETE", "/api/admin/brand/logo"));
    fillBrandForm();
    status("Logo entfernt");
  } catch (err) { showErr("#brand-error", err); }
});

// mePic zeigt das Profilbild (oder die Initialen) des angemeldeten Benutzers.
function mePic(big) {
  const me = state.me;
  const el = h("span", { class: "me-pic" + (big ? " big" : ""), "aria-hidden": "true" });
  if (me.avatar) el.append(h("img", { src: `/api/users/${me.id}/avatar?v=${me.avatar}`, alt: "" }));
  else el.textContent = (me.displayName || "?").split(/\s+/).filter(Boolean).slice(0, 2).map((w) => w[0].toUpperCase()).join("");
  return el;
}

function setUserBtn() {
  $("#user-btn").replaceChildren(state.me.avatar ? mePic() : icon("user", "only-narrow"),
    h("span", { class: "lbl" }, state.me.displayName), icon("chev"));
  $("#user-btn").title = state.me.displayName;
}

// initAccounts lädt Postfächer und alles, was davon abhängt (auch nach Änderungen
// in den Einstellungen).
async function initAccounts() {
  const me = await api("GET", "/api/me");
  state.accounts = me.accounts || [];
  state.ownAccounts = !!me.ownAccounts;
  const sel = $("#account-select");
  sel.replaceChildren(...state.accounts.map((a) => h("option", { value: a.id }, a.personal ? `${a.name} (eigenes)` : a.name)));
  sel.hidden = state.accounts.length < 2;
  if (!state.accounts.length) {
    state.accountId = 0;
    state.messages = [];
    $("#folders").replaceChildren();
    $("#reader").replaceChildren();
    const admin = state.me.role === "admin";
    $("#msg-list").replaceChildren(h("div", { class: "empty-access" },
      h("p", {}, h("b", {}, admin ? "Noch kein Postfach eingerichtet." : "Noch kein Postfach freigeschaltet.")),
      h("p", {}, admin ? "Legen Sie unter Einstellungen → Postfächer das erste Postfach an."
        : "Ein Administrator muss Ihnen unter Einstellungen → Benutzer die Postfächer zuweisen, mit denen Sie arbeiten sollen."),
      admin ? h("button", { class: "primary", onclick: () => openSettings("postfaecher") }, "Postfach anlegen")
        : state.ownAccounts ? h("p", {}, "Sie können auch ein eigenes Postfach hinterlegen: ",
          h("button", { class: "linkish", onclick: () => openSettings("meinepostfaecher") }, "Meine Postfächer")) : null));
    status("");
    return;
  }
  if (!state.accounts.some((a) => a.id === state.accountId)) state.accountId = state.accounts[0].id;
  sel.value = state.accountId;
  [state.identities, state.users, state.templates] = await Promise.all([
    api("GET", "/api/identities"), api("GET", "/api/users"), api("GET", "/api/templates")]);
  await refreshMyCounts();
  await loadFolders(true);
}

// --- Ordner -------------------------------------------------------------------------
const specialNames = {
  "\\Sent": ["Gesendet"], "\\Trash": ["Papierkorb"], "\\Drafts": ["Entwürfe"],
  "\\Junk": ["Spam"], "\\Archive": ["Archiv"],
};
const specialOrder = ["", "\\Drafts", "\\Sent", "\\Archive", "\\Junk", "\\Trash"];

// Plesk/Dovecot legt Ordner oft als "INBOX.Gesendet" an – für die Anzeige
// wird das "INBOX."-Präfix entfernt, damit alle Ordner oben stehen.
function pathParts(f) {
  const p = f.name.split(f.delim || "/");
  return p.length > 1 && p[0].toUpperCase() === "INBOX" ? p.slice(1) : p;
}

function folderLabel(f) {
  if (f.name.toUpperCase() === "INBOX") return ["Posteingang"];
  const parts = pathParts(f);
  if (f.specialUse && specialNames[f.specialUse] && parts.length === 1) return specialNames[f.specialUse];
  return [parts[parts.length - 1]];
}

// sortFolders liefert die Ordner in Baumreihenfolge (Eltern vor Kindern) und
// setzt f.depth für die Einrückung.
function sortFolders(list) {
  const key = (f) => f.name.toUpperCase() === "INBOX" ? "" : pathParts(f).join("\u0000");
  const byKey = new Map(list.map((f) => [key(f), f]));
  const children = new Map();
  const roots = [];
  for (const f of list) {
    const parts = pathParts(f);
    const parentKey = parts.slice(0, -1).join("\u0000");
    if (f.name.toUpperCase() !== "INBOX" && parts.length > 1 && byKey.has(parentKey)) {
      if (!children.has(parentKey)) children.set(parentKey, []);
      children.get(parentKey).push(f);
    } else {
      roots.push(f);
    }
  }
  const rank = (f) => {
    if (f.name.toUpperCase() === "INBOX") return 0;
    const sp = specialOrder.indexOf(f.specialUse);
    return sp > 0 && pathParts(f).length === 1 ? sp : 10;
  };
  const cmp = (a, b) => rank(a) - rank(b) || a.name.localeCompare(b.name, "de", { sensitivity: "base" });
  const out = [];
  const walk = (arr, depth) => {
    arr.sort(cmp);
    for (const f of arr) {
      f.depth = depth;
      out.push(f);
      walk(children.get(key(f)) || [], depth + 1);
    }
  };
  walk(roots, 0);
  return out;
}

async function loadFolders(selectInbox) {
  // Ausgangsstand für „Änderungen von außen“ vor dem Laden merken – sonst ginge eine
  // Änderung genau in diesem Moment verloren
  const accId = state.accountId;
  await api("GET", `/api/accounts/${accId}/changes`).then((c) => { changeSeen = { acc: accId, gen: c.gen }; }).catch(() => {});
  state.folders = await api("GET", `/api/accounts/${state.accountId}/folders`);
  refreshAutoBanner();
  if (selectInbox || !state.folders.find((f) => f.id === state.folderId)) {
    const inbox = state.folders.find((f) => f.name.toUpperCase() === "INBOX") || state.folders[0];
    if (inbox) {
      state.folderId = inbox.id;
      if (!state.query) await loadList();
    } else {
      status("Postfach wird gerade zum ersten Mal abgeglichen …");
    }
  }
  renderFolders();
  const acc = state.accounts.find((a) => a.id === state.accountId);
  if (acc && acc.lastError) status("Abgleich-Fehler: " + acc.lastError, true);
}

function renderFolders() {
  const nav = $("#folders");
  const items = sortFolders(state.folders).map((f) => {
    const [label] = folderLabel(f);
    const depth = f.depth || 0;
    const el = h("div", {
      class: "folder" + (f.id === state.folderId && !state.query ? " active" : "") + (f.noSelect ? " noselect" : ""),
      title: f.name, role: "button", tabindex: f.noSelect ? null : "0",
      onclick: () => !f.noSelect && openFolder(f.id),
      onkeydown: (e) => e.key === "Enter" && !f.noSelect && openFolder(f.id),
    }, h("span", { class: "name" }, label),
      f.unread > 0 && f.specialUse !== "\\Trash" && f.specialUse !== "\\Junk" ? h("span", { class: "count" }, f.unread) : null);
    el.style.paddingLeft = 8 + depth * 14 + "px";
    if (!f.noSelect) dropTarget(el, f);
    folderContext(el, f);
    return el;
  });
  const c = state.counts.unread + state.counts.open;
  const forMe = h("div", {
    class: "folder forme" + (state.view === "forme" && !state.query ? " active" : ""), role: "button", tabindex: "0",
    title: "Mir zugewiesene Mails und Erwähnungen", onclick: openForMe, onkeydown: (e) => e.key === "Enter" && openForMe(),
  }, h("span", { class: "name" }, "Für mich"), c > 0 ? h("span", { class: "count hot" }, c) : null);
  const imp = state.counts.important || 0;
  const important = h("div", {
    class: "folder forme" + (state.view === "important" && !state.query ? " active" : ""), role: "button", tabindex: "0",
    title: "Mails mit Priorität dringend oder hoch, die noch nicht erledigt sind", onclick: openImportant,
    onkeydown: (e) => e.key === "Enter" && openImportant(),
  }, h("span", { class: "name" }, "Wichtig"), imp > 0 ? h("span", { class: "count" }, imp) : null);
  const arch = h("div", {
    class: "folder forme" + (state.view === "archive" ? " active" : ""), role: "button", tabindex: "0",
    title: "Alle Mails dieses Postfachs – auch gelöschte. Nichts geht verloren.", onclick: openArchive,
    onkeydown: (e) => e.key === "Enter" && openArchive(),
  }, h("span", { class: "name" }, "Mail-Archiv"));
  nav.replaceChildren(forMe, important, arch, h("div", { class: "folder-sep" }), ...items);
}

// --- Ordner: Kontextmenü (rechte Maustaste, auf dem Handy lange drücken) ----------------
const canManageFolders = (accId) => state.me.role === "admin" || !!state.accounts.find((a) => a.id === accId)?.personal;

// onContext: rechte Maustaste, auf Touch-Geräten langes Drücken
// Nach langem Drücken bis kurz nach dem Loslassen: Klicks im Menü ignorieren
// (sonst löst das Loslassen über dem Menü gleich den ersten Eintrag aus).
let ctxTouchGuard = 0;

function onContext(el, fn) {
  let t = 0, fired = false, touching = false;
  el.addEventListener("contextmenu", (e) => {
    e.preventDefault();
    // Handy: der Browser meldet langes Drücken auch selbst – Menü nur einmal öffnen
    if (touching && (fired || t)) {
      if (t) { clearTimeout(t); t = 0; fired = true; fn(e.clientX, e.clientY); }
      return;
    }
    fn(e.clientX, e.clientY);
  });
  el.addEventListener("touchstart", (e) => {
    const p = e.touches[0];
    fired = false;
    touching = true;
    t = setTimeout(() => { t = 0; fired = true; fn(p.clientX, p.clientY); }, 550);
  }, { passive: true });
  for (const ev of ["touchmove", "touchcancel"]) el.addEventListener(ev, () => { if (t) clearTimeout(t); t = 0; touching = false; }, { passive: true });
  el.addEventListener("touchend", (e) => {
    if (t) clearTimeout(t);
    t = 0;
    touching = false;
    if (fired) {
      e.preventDefault(); // kein Klick nach dem Loslassen
      ctxTouchGuard = performance.now() + 450;
    }
  });
  // der Klick nach langem Drücken soll die Mail nicht zusätzlich öffnen
  el.addEventListener("click", (e) => { if (fired) { fired = false; e.preventDefault(); e.stopImmediatePropagation(); } }, true);
}

// ctxItem: Eintrag im Kontextmenü; sub = Untermenü (Liste von Einträgen)
const ctxItem = (label, fn, opt = {}) => ({ label, fn, ...opt });
const ctxSep = { sep: true };

function showCtxMenu(items, x, y, title, keepFocus) {
  hideFolderMenu();
  items = items.filter(Boolean);
  if (!items.some((i) => !i.sep)) return;
  const m = h("div", { id: "folder-menu", class: "menu-pop ctx-menu", role: "menu" });
  // Klicks im Menü nehmen dem Editor nicht den Fokus (Markierung bleibt erhalten)
  m.addEventListener("mousedown", (e) => e.preventDefault());
  const render = (list, head, back) => {
    const els = [];
    if (head) els.push(h("div", { class: "ctx-head" }, head));
    if (back) els.push(h("button", { type: "button", class: "ctx-back", onclick: (e) => { e.stopPropagation(); render(...back); } }, "‹ Zurück"));
    let lastSep = true;
    for (const it of list) {
      if (it.head) { els.push(h("div", { class: "ctx-group" }, it.head)); lastSep = true; continue; }
      if (it.sep) { if (!lastSep) els.push(h("div", { class: "menu-sep" })); lastSep = true; continue; }
      lastSep = false;
      els.push(h("button", {
        type: "button", role: "menuitem", class: (it.cls || "") + (it.checked ? " checked" : ""), title: it.title || null,
        onclick: (e) => {
          e.stopPropagation();
          if (performance.now() < ctxTouchGuard) return;
          if (it.sub) render(it.sub.filter(Boolean), it.label.replace(/ …$|\s*›$/, ""), [list, head, back]);
          else { hideFolderMenu(); it.fn(); }
        },
      }, it.label, it.sub ? h("span", { class: "ctx-arrow" }, "›") : null));
    }
    m.replaceChildren(...els);
    place();
    if (!keepFocus) m.querySelector("button")?.focus();
  };
  const place = () => {
    const r = m.getBoundingClientRect();
    m.style.left = Math.max(4, Math.min(x, innerWidth - r.width - 4)) + "px";
    m.style.top = Math.max(4, Math.min(y, innerHeight - r.height - 4)) + "px";
  };
  // in einem offenen Dialog (z. B. Schreibfenster) muss das Menü in dessen oberer Ebene liegen
  const modal = [...document.querySelectorAll("dialog[open]")].filter((d) => d.matches(":modal")).pop();
  (modal || document.body).append(m);
  render(items, title || "", null);
}

function folderContext(el, f) {
  onContext(el, (x, y) => showFolderMenu(f, x, y));
}

function showFolderMenu(f, x, y) {
  const manage = canManageFolders(f.accountId);
  const fixed = f.name.toUpperCase() === "INBOX" || !!f.specialUse;
  showCtxMenu([
    !f.noSelect && f.unread ? ctxItem("Alle als gelesen markieren", () => folderReadAll(f)) : null,
    !f.noSelect ? ctxItem("Öffnen", () => openFolder(f.id)) : null,
    ctxSep,
    manage ? ctxItem("Neuer Unterordner …", () => folderCreate(f.accountId, f)) : null,
    manage ? ctxItem("Neuer Ordner …", () => folderCreate(f.accountId, null)) : null,
    manage && !fixed ? ctxItem("Umbenennen …", () => folderRename(f)) : null,
    manage && !fixed ? ctxItem("Löschen", () => folderDelete(f), { cls: "danger" }) : null,
  ], x, y);
}

// --- Mails: Kontextmenü in der Liste -----------------------------------------------------
function msgContext(el, m) {
  onContext(el, (x, y) => showMsgMenu(m, x, y));
}

function showMsgMenu(m, x, y) {
  const folder = state.folders.find((f) => f.id === m.folderId);
  const accId = folder?.accountId ?? state.accountId;
  const personal = !!state.accounts.find((a) => a.id === accId)?.personal;
  const isDraft = folder?.specialUse === "\\Drafts";
  const inTrash = folder?.specialUse === "\\Trash";
  const spam = specialFolder("\\Junk", "spam", "junk", "junk-e-mail");
  const inbox = state.folders.find((f) => f.name.toUpperCase() === "INBOX");
  const here = state.folders.some((f) => f.id === m.folderId); // Ordner des angezeigten Postfachs
  const prio = (lvl, label) => ctxItem(label, () => setPriority(m, lvl), { checked: (m.priority || 0) === lvl });
  const users = (state.users || []).filter((u) => !u.disabled);
  const items = [
    ...(isDraft ? [ctxItem("Entwurf bearbeiten", () => openDraft(m.id))] : [
      ctxItem("Antworten", () => composeFor(m, "reply")),
      ctxItem("Allen antworten", () => composeFor(m, "replyAll")),
      ctxItem("Weiterleiten", () => composeFor(m, "forward")),
    ]),
    ctxItem("Drucken …", null, { sub: printItems(m) }),
    ctxSep,
    ctxItem(m.seen ? "Als ungelesen markieren" : "Als gelesen markieren", () => setMsgFlag(m, "seen", !m.seen)),
    ctxItem(m.flagged ? "Fähnchen entfernen" : "Mit Fähnchen markieren", () => setMsgFlag(m, "flagged", !m.flagged)),
    ctxItem("Priorität / Wichtig …", null, { sub: [
      prio(1, "Dringend"), prio(2, "Hoch (erscheint unter „Wichtig“)"), prio(0, "Normal"), prio(4, "Niedrig")] }),
    !personal && users.length ? ctxItem("Zuweisen an …", null, { sub: [
      ...users.map((u) => ctxItem(u.id === state.me.id ? `${u.displayName} (ich)` : u.displayName,
        () => assignFromList(m, u.id, "offen"), { checked: m.assigneeId === u.id && m.status !== "erledigt" })),
      ctxSep,
      m.assignee ? ctxItem("Zuweisung entfernen", () => assignFromList(m, 0, "offen")) : null] }) : null,
    !personal && m.assignee ? ctxItem(m.status === "erledigt" ? "Wieder offen" : "Als erledigt markieren",
      () => assignFromList(m, m.assigneeId || 0, m.status === "erledigt" ? "offen" : "erledigt")) : null,
    !personal ? ctxItem("Interne Notiz …", () => noteFor(m)) : null,
    ctxSep,
    here ? ctxItem("Verschieben nach …", null, { sub: sortFolders(state.folders).filter((f) => !f.noSelect && f.id !== m.folderId)
      .map((f) => ctxItem("\u00a0\u00a0".repeat(f.depth || 0) + folderLabel(f)[0], () => moveMessage(m.id, f.id))) }) : null,
    here && spam && !inTrash && spam.id !== m.folderId ? ctxItem("Spam", () => moveMessage(m.id, spam.id)) : null,
    here && spam && spam.id === m.folderId && inbox ? ctxItem("Kein Spam", () => moveMessage(m.id, inbox.id)) : null,
    (m.phish || 0) < RISK_SUSPICIOUS ? ctxItem("Absender als sicher markieren …", null, {
      sub: trustItems(m, () => { if (state.current?.message?.id === m.id) openMessage(m.id); }) }) : null,
    ctxItem("Regel erstellen …", () => openRuleDialog(ruleFromMail(m))),
    ctxItem("Weitere Mails dieses Absenders", () => searchFor(`von:${m.fromAddr}`)),
    ctxSep,
    ctxItem(inTrash ? "Aus dem Postfach löschen" : "Löschen", () => deleteMessage(m.id), { cls: "danger" }),
  ];
  showCtxMenu(items, x, y, m.subject || "(kein Betreff)");
}

// Mail öffnen und dann das Antwortfenster (Antworten braucht den Inhalt der Mail)
async function composeFor(m, mode) {
  if (state.current?.message.id !== m.id) await openMessage(m.id);
  if (state.current?.message.id === m.id) openCompose(mode);
}

async function noteFor(m) {
  if (state.current?.message.id !== m.id) await openMessage(m.id);
  toggleTeam(true);
  $("#team-input")?.focus();
}

async function setMsgFlag(m, flag, value) {
  try {
    await api("POST", `/api/messages/${m.id}/flag`, { flag, value }, true);
    m[flag] = value;
    if (state.current?.message.id === m.id) {
      state.current.message[flag] = value;
      renderReader(state.current, false);
    }
    renderList();
    refreshCounts();
  } catch (err) { status(err.message, true); }
}

async function assignFromList(m, userId, statusValue) {
  try {
    const t = await api("POST", `/api/messages/${m.id}/assign`, { userId, status: statusValue }, true);
    t.msgId = m.id;
    if (state.selectedId === m.id) { state.team = t; renderTeam(t); }
    bumpListTeam(m.id, t);
    const u = (state.users || []).find((x) => x.id === userId);
    status(statusValue === "erledigt" ? "Als erledigt markiert" : u ? `Zugewiesen an ${u.displayName}` : "Zuweisung entfernt");
    refreshMyCounts().then(renderFolders);
  } catch (err) { status(err.message, true); }
}

function searchFor(q) {
  $("#search").value = q;
  $("#search").dispatchEvent(new Event("input"));
}
function hideFolderMenu() { document.getElementById("folder-menu")?.remove(); }
document.addEventListener("click", (e) => {
  if (!e.target.closest("#folder-menu") && performance.now() >= ctxTouchGuard) hideFolderMenu();
});
// Escape schließt nur das Menü – nicht zusätzlich ein offenes Fenster (z. B. Neue E-Mail)
window.addEventListener("keydown", (e) => {
  if (e.key !== "Escape" || !document.getElementById("folder-menu")) return;
  e.preventDefault();
  e.stopPropagation();
  hideFolderMenu();
}, true);
window.addEventListener("blur", hideFolderMenu);

async function foldersChanged(accId) {
  if (accId === state.accountId) await loadFolders(false);
  await refreshCounts();
  if (!$("#settings-view").hidden && $("#folder-admin")) await openFolderAdmin();
}

async function folderReadAll(f) {
  try {
    await api("POST", `/api/folders/${f.id}/read-all`, {}, true);
    await foldersChanged(f.accountId);
    if (state.view === "folder" && state.folderId === f.id) await reloadListKeep();
    status(`„${folderLabel(f)[0]}“: alle Mails als gelesen markiert`);
  } catch (err) { status(err.message, true); }
}

async function folderCreate(accId, parent) {
  const name = prompt(parent ? `Neuer Unterordner in „${folderLabel(parent)[0]}“:` : "Name des neuen Ordners:");
  if (name === null) return;
  try {
    const r = await api("POST", `/api/accounts/${accId}/folders`, { name, parentId: parent?.id || 0 }, true);
    await foldersChanged(accId);
    status(`Ordner „${r.name}“ angelegt`);
  } catch (err) { alert(err.message); }
}

async function folderRename(f) {
  const old = folderLabel(f)[0];
  const name = prompt(`Neuer Name für „${old}“:`, old);
  if (name === null || name.trim() === old) return;
  try {
    await api("POST", `/api/folders/${f.id}/rename`, { name }, true);
    await foldersChanged(f.accountId);
    status(`Ordner umbenannt in „${name.trim()}“`);
  } catch (err) { alert(err.message); }
}

async function folderDelete(f) {
  if (!confirm(`Ordner „${folderLabel(f)[0]}“ auf dem Mailserver löschen? Das geht nur, wenn er leer ist.`)) return;
  try {
    await api("POST", `/api/folders/${f.id}/delete`, {}, true);
    if (state.folderId === f.id) state.folderId = 0;
    await foldersChanged(f.accountId);
    status("Ordner gelöscht");
  } catch (err) { alert(err.message); }
}

// --- Einstellungen → Ordner -------------------------------------------------------------
let folderAdminAcc = 0;
async function openFolderAdmin() {
  const box = $("#folder-admin");
  if (!state.accounts.length) { box.replaceChildren(h("p", { class: "hint" }, "Noch kein Postfach.")); return; }
  if (!state.accounts.find((a) => a.id === folderAdminAcc)) folderAdminAcc = state.accountId || state.accounts[0].id;
  const accId = folderAdminAcc;
  const fs = sortFolders(await api("GET", `/api/accounts/${accId}/folders`));
  const manage = canManageFolders(accId);
  const sel = h("select", { onchange: (e) => { folderAdminAcc = +e.target.value; openFolderAdmin(); } },
    state.accounts.map((a) => h("option", { value: a.id, selected: a.id === accId }, a.personal ? `${a.name} (eigenes)` : a.name)));
  const rows = fs.map((f) => {
    const fixed = f.name.toUpperCase() === "INBOX" || !!f.specialUse;
    const label = h("span", { class: "fa-name" }, folderLabel(f)[0], h("small", {}, f.noSelect ? "" : ` ${f.total} ${f.total === 1 ? "Mail" : "Mails"}${f.unread ? `, ${f.unread} ungelesen` : ""}`));
    label.style.paddingLeft = (f.depth || 0) * 16 + "px";
    return h("li", {}, label, h("span", { class: "fa-actions" },
      !f.noSelect && f.unread ? h("button", { type: "button", class: "ghost", onclick: () => folderReadAll(f) }, "Alle gelesen") : null,
      manage ? h("button", { type: "button", class: "ghost", onclick: () => folderCreate(accId, f) }, "Unterordner") : null,
      manage && !fixed ? h("button", { type: "button", class: "ghost", onclick: () => folderRename(f) }, "Umbenennen") : null,
      manage && !fixed ? h("button", { type: "button", class: "ghost danger", onclick: () => folderDelete(f) }, "Löschen") : null));
  });
  box.replaceChildren(
    state.accounts.length > 1 ? h("label", {}, "Postfach", sel) : "",
    manage ? h("div", { class: "actions left" }, h("button", { type: "button", class: "primary", onclick: () => folderCreate(accId, null) }, "Neuer Ordner")) :
      h("p", { class: "hint" }, "Ordner in Firmenpostfächern legt die Verwaltung an. „Alle gelesen“ geht für jeden."),
    h("ul", { class: "folder-admin-list" }, rows));
}

async function openImportant() {
  setSide(false);
  state.view = "important";
  state.query = "";
  $("#search").value = "";
  renderFolders();
  await loadList();
}

async function openForMe() {
  setSide(false);
  state.view = "forme";
  state.query = "";
  $("#search").value = "";
  renderFolders();
  await loadList();
}

async function openArchive() {
  setSide(false);
  state.view = "archive";
  state.query = "";
  $("#search").value = "";
  renderFolders();
  await loadList();
}

async function openFolder(id) {
  setSide(false);
  state.view = "folder";
  state.folderId = id;
  state.query = "";
  $("#search").value = "";
  renderFolders();
  await loadList();
}

// --- Nachrichtenliste ----------------------------------------------------------------
function fmtDate(ts, long) {
  const d = new Date(ts * 1000), now = new Date();
  if (long) return d.toLocaleString("de-DE", { dateStyle: "full", timeStyle: "short" });
  if (d.toDateString() === now.toDateString()) return d.toLocaleTimeString("de-DE", { hour: "2-digit", minute: "2-digit" });
  if (d.getFullYear() === now.getFullYear()) return d.toLocaleDateString("de-DE", { day: "2-digit", month: "2-digit" });
  return d.toLocaleDateString("de-DE", { day: "2-digit", month: "2-digit", year: "2-digit" });
}

// "14:05" (heute), "gestern 14:05" oder "08.12. 14:05"
function fmtStamp(ts) {
  const d = new Date(ts * 1000), now = new Date();
  const time = d.toLocaleTimeString("de-DE", { hour: "2-digit", minute: "2-digit" });
  if (d.toDateString() === now.toDateString()) return time;
  const y = new Date(now); y.setDate(now.getDate() - 1);
  if (d.toDateString() === y.toDateString()) return "gestern " + time;
  return d.toLocaleDateString("de-DE", { day: "2-digit", month: "2-digit" }) + " " + time;
}

// --- Sortierung ------------------------------------------------------------------
// Pro Ordner gemerkt (z. B. „Gesendet“ nach Empfänger), die Suche hat eine eigene.
const sortKeys = { eingang: "Eingang", prio: "Priorität", absender: "Absender", empfaenger: "Empfänger" };
const sortDefaults = { eingang: "ab", prio: "auf", absender: "auf", empfaenger: "auf" };
const sortDirNames = {
  eingang: { ab: "neueste zuerst", auf: "älteste zuerst" },
  prio: { auf: "wichtigste zuerst", ab: "unwichtigste zuerst" },
  absender: { auf: "A–Z", ab: "Z–A" },
  empfaenger: { auf: "A–Z", ab: "Z–A" },
};
let sortPrefs = {};
try { sortPrefs = JSON.parse(localStorage.getItem("hm-sort") || "{}") || {}; } catch (_) { sortPrefs = {}; }

function sortSlot() { return state.query ? "suche" : "f" + state.folderId; }
function currentSort() {
  const p = sortPrefs[sortSlot()];
  if (p && sortKeys[p.key] && (p.dir === "auf" || p.dir === "ab")) return p;
  return { key: "eingang", dir: "ab" };
}
function setSort(key, dir) {
  sortPrefs[sortSlot()] = { key, dir: dir || sortDefaults[key] };
  try { localStorage.setItem("hm-sort", JSON.stringify(sortPrefs)); } catch (_) { /* privat */ }
  $("#msg-list").scrollTop = 0;
  loadList();
}

function sortControls() {
  const so = currentSort();
  const sel = h("select", { class: "sort-select", title: "Sortieren nach", "aria-label": "Sortieren nach", onchange: (e) => setSort(e.target.value) },
    ...Object.entries(sortKeys).map(([k, label]) => h("option", { value: k, selected: k === so.key }, label)));
  const dirBtn = h("button", { class: "sort-dir", type: "button", title: "Reihenfolge umkehren",
    onclick: () => setSort(so.key, so.dir === "auf" ? "ab" : "auf") },
  icon(so.dir === "auf" ? "arrowUp" : "arrowDown"), sortDirNames[so.key][so.dir]);
  return h("span", { class: "sort" }, sel, dirBtn);
}

async function loadList(append) {
  const after = append ? state.next || "" : "";
  const so = currentSort();
  let data;
  try {
    if (state.view === "archive") {
      const params = new URLSearchParams({ q: state.query, after });
      data = await api("GET", `/api/accounts/${state.accountId}/archive?` + params);
      data.messages = data.entries;
    } else if (state.query) {
      const params = new URLSearchParams({ q: state.query, account: state.accountId, after, sort: so.key, dir: so.dir });
      if ($("#search-scope").value === "folder") params.set("folder", state.folderId);
      data = await api("GET", "/api/search?" + params);
    } else if (state.view === "forme") {
      data = await api("GET", "/api/forme");
      state.notes = data.notes || {};
    } else if (state.view === "important") {
      data = await api("GET", "/api/important");
    } else {
      const params = new URLSearchParams({ after, sort: so.key, dir: so.dir });
      data = await api("GET", `/api/folders/${state.folderId}/messages?` + params);
    }
  } catch (err) {
    status(err.message, true);
    return;
  }
  // Mails, die gerade gelöscht/verschoben werden, nicht wieder auftauchen lassen
  const fresh = data.messages.filter((m) => !pendingMail.has(m.id));
  state.messages = append ? state.messages.concat(fresh) : fresh;
  state.more = data.more;
  state.next = data.next || "";
  renderList();
  if (state.view === "archive") {
    const left = data.total - data.done;
    status((state.query ? `${state.messages.length}${state.more ? "+" : ""} Treffer im Archiv` : "Mail-Archiv: alle Mails bleiben hier dauerhaft erhalten")
      + (left > 0 ? ` · ${left} Mails werden noch heruntergeladen` : ""));
  } else if (state.view === "forme" && !state.query) {
    status(`${state.counts.open} offen zugewiesen, ${state.counts.unread} ungelesene Hinweise`);
  } else if (state.view === "important" && !state.query) {
    status(`${state.messages.length} wichtige Mails, die noch nicht erledigt sind`);
  } else if (state.query) {
    status(`${state.messages.length}${state.more ? "+" : ""} Treffer` + (data.ms !== undefined ? ` in ${data.ms} ms` : ""));
  } else {
    const f = state.folders.find((x) => x.id === state.folderId);
    status(f ? `${f.total} Nachrichten, ${f.unread} ungelesen` : "");
  }
}

function folderName(id) {
  const f = state.folders.find((x) => x.id === id);
  return f ? folderLabel(f)[0] : "";
}

function folderPath(id) {
  const f = state.folders.find((x) => x.id === id);
  if (!f) return "";
  if (f.name.toUpperCase() === "INBOX") return "Posteingang";
  const parts = pathParts(f);
  parts[parts.length - 1] = folderLabel(f)[0];
  return parts.join(" / ");
}

function renderList() {
  if (state.view === "archive") return renderArchiveList();
  const forMe = (state.view === "forme" || state.view === "important") && !state.query;
  const title = state.query ? `Suche: ${state.query}`
    : state.view === "forme" ? "Für mich – zugewiesen & erwähnt"
      : state.view === "important" ? "Wichtig – dringend und hoch, nicht erledigt"
        : folderName(state.folderId);
  $("#list-head").replaceChildren(h("span", { class: "list-title" }, title), forMe ? null : sortControls());
  const so = currentSort();
  const items = [];
  let lastGroup = null;
  const dayGroups = so.key === "eingang" && !forMe;
  for (const m of state.messages) {
    // Zwischenüberschriften wie in Outlook: nach Priorität bzw. nach Datum (Heute, Gestern …)
    const g = so.key === "prio" && !forMe ? { 1: "Dringend", 2: "Hoch", 3: "Normal", 4: "Niedrig" }[m.priority || 3]
      : dayGroups ? dateGroup(m.received || m.date) : null;
    if (g && g !== lastGroup) {
      items.push(h("li", { class: "group-head" }, g));
      lastGroup = g;
    }
    items.push(msgItem(m, forMe));
  }
  if (!items.length) items.push(h("li", { class: "msg" }, h("div", { class: "snippet" },
    state.query ? "Keine Treffer" : forMe ? "Nichts zu tun – keine Zuweisungen oder Erwähnungen." : "Keine Nachrichten")));
  $("#msg-list").replaceChildren(...items);
  $("#more-btn").hidden = !state.more;
}

// Gruppe für die Liste: Heute, Gestern, Diese Woche, Letzte Woche, danach Monat und Jahr
function dateGroup(ts) {
  const d = new Date(ts * 1000);
  const day = (x) => new Date(x.getFullYear(), x.getMonth(), x.getDate());
  const today = day(new Date());
  const diff = Math.round((today - day(d)) / 86400000);
  const weekStart = new Date(today); weekStart.setDate(today.getDate() - ((today.getDay() + 6) % 7)); // Montag
  if (diff <= 0) return "Heute";
  if (diff === 1) return "Gestern";
  if (d >= weekStart) return "Diese Woche";
  const lastWeek = new Date(weekStart); lastWeek.setDate(weekStart.getDate() - 7);
  if (d >= lastWeek) return "Letzte Woche";
  return d.toLocaleDateString("de-DE", { month: "long", year: "numeric" });
}

// Initialen-Kreis: Name „Max Muster“ → MM; ohne Namen zählt die Domain (no-reply@dirs21.de → DI).
// Jeder Absender behält seine Farbe.
function avatar(name, addr) {
  addr = (addr || "").toLowerCase();
  const n = (name || "").replace(/["'<>]/g, "").trim();
  let ini;
  if (n && !n.includes("@")) {
    const words = n.split(/[\s,_/]+/).filter((w) => /\p{L}|\d/u.test(w));
    ini = words.length > 1 ? words[0][0] + words[words.length - 1][0] : (words[0] || "?").slice(0, 2);
  } else {
    const dom = (addr.split("@")[1] || addr).split(".");
    ini = (dom.length > 2 ? dom[dom.length - 2] : dom[0] || "?").slice(0, 2);
  }
  // gleicher Name bzw. gleiche Domain = gleiche Farbe (Booking.com schreibt von mehreren Adressen)
  const key = n && !n.includes("@") ? n.toLowerCase() : addr.split("@")[1] || addr;
  let hash = 0;
  for (const c of key) hash = (hash * 31 + c.codePointAt(0)) >>> 0;
  const el = h("span", { class: "avatar", "aria-hidden": "true" }, ini.toUpperCase());
  el.style.background = `hsl(${hash % 360} 42% 42%)`;
  return el;
}

function specialFolder(use, ...names) {
  return state.folders.find((f) => f.specialUse === use)
    || state.folders.find((f) => names.includes(f.name.replace(/^INBOX[./]/i, "").toLowerCase()));
}

// Schnellaktionen beim Überfahren: rot = Papierkorb, orange = Spam
function quickActions(m) {
  const here = state.folders.find((f) => f.id === m.folderId);
  const inTrash = here?.specialUse === "\\Trash";
  const spam = specialFolder("\\Junk", "spam", "junk", "junk-e-mail");
  const inSpam = spam && spam.id === m.folderId;
  const inbox = state.folders.find((f) => f.name.toUpperCase() === "INBOX");
  const btn = (cls, ic, label, fn) => h("button", {
    type: "button", class: "qa " + cls, title: label, "aria-label": label,
    onclick: (e) => { e.stopPropagation(); fn(); },
  }, icon(ic));
  return h("div", { class: "quick-actions" },
    btn("qa-trash", "trash", inTrash ? "Aus dem Postfach löschen (bleibt im Archiv)" : "In den Papierkorb", () => deleteMessage(m.id)),
    inSpam
      ? (inbox ? btn("qa-spam", "inbox", "Kein Spam – zurück in den Posteingang", () => moveMessage(m.id, inbox.id)) : null)
      : (spam && !inTrash ? btn("qa-spam", "spam", "In den Spam-Ordner", () => moveMessage(m.id, spam.id)) : null));
}

function msgItem(m, forMe) {
  const el = msgItemEl(m, forMe);
  msgContext(el, m);
  msgSwipe(el, m);
  return el;
}

// Handy: Wischen statt Knöpfe – nach links in den Papierkorb (bzw. im Papierkorb
// löschen), nach rechts in den Spam-Ordner (im Spam-Ordner: zurück in den Posteingang).
function swipeTargets(m) {
  const here = state.folders.find((f) => f.id === m.folderId);
  const inTrash = here?.specialUse === "\\Trash";
  const spam = specialFolder("\\Junk", "spam", "junk", "junk-e-mail");
  const inSpam = spam && spam.id === m.folderId;
  const inbox = state.folders.find((f) => f.name.toUpperCase() === "INBOX");
  return {
    left: { cls: "swipe-trash", ic: "trash", label: inTrash ? "Löschen" : "Papierkorb", fn: () => deleteMessage(m.id) },
    right: inSpam
      ? (inbox ? { cls: "swipe-inbox", ic: "inbox", label: "Kein Spam", fn: () => moveMessage(m.id, inbox.id) } : null)
      : (spam && !inTrash ? { cls: "swipe-spam", ic: "spam", label: "Spam", fn: () => moveMessage(m.id, spam.id) } : null),
  };
}

function msgSwipe(el, m) {
  let x0 = 0, y0 = 0, dx = 0, mode = "", under = null, act = null, swiped = false;
  const reset = (animate) => {
    el.style.transition = animate ? "transform .2s ease" : "";
    el.style.transform = "";
    const u = under;
    under = null;
    setTimeout(() => { u?.remove(); el.classList.remove("swiping"); el.style.transition = ""; }, animate ? 200 : 0);
  };
  el.addEventListener("touchstart", (e) => {
    if (e.touches.length !== 1) return;
    x0 = e.touches[0].clientX; y0 = e.touches[0].clientY; dx = 0; mode = ""; swiped = false;
  }, { passive: true });
  el.addEventListener("touchmove", (e) => {
    if (e.touches.length !== 1 || mode === "scroll") return;
    const mx = e.touches[0].clientX - x0, my = e.touches[0].clientY - y0;
    if (!mode) {
      if (Math.abs(mx) < 12 && Math.abs(my) < 12) return;
      mode = Math.abs(mx) > Math.abs(my) * 1.5 ? "swipe" : "scroll";
      if (mode === "scroll") return;
      el.classList.add("swiping");
    }
    const t = swipeTargets(m);
    act = mx < 0 ? t.left : t.right;
    dx = act ? mx : mx / 6; // ohne Aktion in diese Richtung: nur leicht nachgeben
    const w = el.offsetWidth, far = Math.abs(dx) > Math.min(140, w * 0.35);
    if (!under) {
      under = h("div", { class: "swipe-under", "aria-hidden": "true" });
      under.style.top = el.offsetTop + "px";
      under.style.height = el.offsetHeight + "px";
      el.parentElement.append(under);
    }
    under.className = "swipe-under " + (act ? act.cls : "") + (dx < 0 ? " to-left" : " to-right") + (far && act ? " armed" : "");
    under.replaceChildren(...(act ? [icon(act.ic), h("span", {}, act.label)] : []));
    el.style.transform = `translateX(${dx}px)`;
  }, { passive: true });
  const end = async () => {
    if (mode !== "swipe") { mode = ""; return; }
    mode = "";
    swiped = true; // der Klick danach öffnet die Mail nicht
    const w = el.offsetWidth;
    if (!act || Math.abs(dx) <= Math.min(140, w * 0.35)) { reset(true); return; }
    el.style.transition = "transform .18s ease";
    el.style.transform = `translateX(${dx < 0 ? -w : w}px)`;
    const run = act.fn;
    await new Promise((r) => setTimeout(r, 180));
    await run();
    if (el.isConnected) reset(true); // abgebrochen oder fehlgeschlagen: zurück
    else under?.remove();
  };
  el.addEventListener("touchend", end);
  el.addEventListener("touchcancel", () => { mode = ""; reset(true); });
  el.addEventListener("click", (e) => { if (swiped) { swiped = false; e.preventDefault(); e.stopImmediatePropagation(); } }, true);
}

function msgItemEl(m, forMe) {
  const sent = state.folders.find((f) => f.id === m.folderId && f.specialUse === "\\Sent");
  const who = sent ? "An: " + (m.to || "") : (m.fromName || m.fromAddr);
  const toAddr = sent ? ((m.to || "").match(/[^\s<>,"]+@[^\s<>,"]+/) || [""])[0] : "";
  const note = forMe && state.notes[m.id]?.text ? state.notes[m.id] : null;
  const showFolder = state.query || forMe;
  return h("li", {
    class: "msg" + (m.seen ? "" : " unread") + (m.id === state.selectedId ? " selected" : ""),
    "data-id": m.id,
    onclick: (e) => {
      // Firefox meldet den Klick auf einen Schnellknopf in der ziehbaren Zeile teils
      // an die Zeile selbst – dann den Knopf auslösen und die Mail nicht öffnen
      // (sonst würde sie gelesen und Zählpixel geladen).
      const q = e.target.closest?.(".quick-actions") || (e.detail ? document.elementFromPoint(e.clientX, e.clientY)?.closest(".qa") : null);
      if (q) { if (q.matches(".qa") && e.currentTarget.contains(q)) q.click(); return; }
      openMessage(m.id);
    },
    // Ziehen auf einen Ordner links verschiebt die Mail (nur Ordner des angezeigten Postfachs)
    draggable: state.folders.some((f) => f.id === m.folderId) ? "true" : null,
    ondragstart: (e) => dragMail(e, m),
    ondragend: dragMailEnd,
  },
  quickActions(m),
  sent ? avatar((m.to || "").replace(/<.*?>/g, "").split(",")[0], toAddr) : avatar(m.fromName, m.fromAddr),
  h("div", { class: "msg-main" },
    h("div", { class: "row1" },
      m.seen ? null : h("span", { class: "unread-dot", title: "Ungelesen" }),
      h("span", { class: "from" }, who),
      h("span", { class: "badges" },
        m.answered ? h("span", { title: "Beantwortet" }, icon("reply")) : null,
        m.hasAttach ? h("span", { title: "Anhang" }, icon("clip")) : null,
        m.flagged ? h("span", { class: "flag", title: "Markiert" }, icon("flag")) : null),
      h("span", { class: "date", title: "Eingang: " + new Date((m.received || m.date) * 1000).toLocaleString("de-DE") }, fmtDate(m.received || m.date))),
    h("div", { class: "subject" }, prioTag(m.priority), riskTag(m), m.subject || "(kein Betreff)"),
    note
      ? h("div", { class: "snippet note" + (note.read ? "" : " fresh") }, `${noteLabel(note.kind)}${note.from ? note.from + ": " : ""}${note.text}`)
      : h("div", { class: "snippet" }, m.snippet),
    showFolder || m.comments || m.assignee || m.threadSize > 1 ? h("div", { class: "teamline" },
      showFolder ? h("span", { class: "folderchip", title: "Ordner" }, folderPath(m.folderId)) : null,
      m.assignee ? h("span", { class: "chip" + (m.status === "erledigt" ? " done" : "") },
        m.status === "erledigt" ? "Erledigt: " : "Zuständig: ", h("b", {}, m.assignee)) : null,
      m.comments ? h("span", { class: "chip" }, m.comments === 1 ? "1 interne Notiz" : `${m.comments} interne Notizen`) : null,
      m.threadSize > 1 ? h("span", { class: "chip" }, `${m.threadSize} Mails im Verlauf`) : null) : null));
}

$("#more-btn").addEventListener("click", () => loadList(true));

// --- Mail-Archiv --------------------------------------------------------------------
// Jede Mail liegt vollständig auf dem HotelMail-Server – auch wenn sie im Postfach
// längst gelöscht ist. Hier nur lesen, herunterladen oder zurücklegen; ändern oder
// löschen lässt sich im Archiv nichts.
const archiveSources = { abgleich: "beim Abgleich", versand: "beim Versenden", geoeffnet: "beim Öffnen", loeschen: "vor dem Löschen" };

function archiveFolderLabel(name) {
  const f = state.folders.find((x) => x.name === name);
  return f ? folderPath(f.id) : name;
}

function archiveItem(e) {
  const sent = e.source === "versand" || state.folders.some((f) => f.name === e.folder && f.specialUse === "\\Sent");
  const toAddr = ((e.to || "").match(/[^\s<>,"]+@[^\s<>,"]+/) || [""])[0];
  return h("li", {
    class: "msg arch" + (e.id === state.selectedId ? " selected" : ""), "data-id": e.id,
    tabindex: "0", onclick: () => openArchived(e.id), onkeydown: (ev) => ev.key === "Enter" && openArchived(e.id),
  },
  sent ? avatar((e.to || "").replace(/<.*?>/g, "").split(",")[0], toAddr) : avatar(e.fromName, e.fromAddr),
  h("div", { class: "msg-main" },
    h("div", { class: "row1" },
      h("span", { class: "from" }, sent ? "An: " + (e.to || "") : (e.fromName || e.fromAddr)),
      h("span", { class: "badges" }, e.hasAttach ? h("span", { title: "Anhang" }, icon("clip")) : null),
      h("span", { class: "date", title: "Eingang: " + new Date((e.received || e.date) * 1000).toLocaleString("de-DE") }, fmtDate(e.received || e.date))),
    h("div", { class: "subject" }, e.subject || "(kein Betreff)"),
    h("div", { class: "teamline" },
      e.messageRef ? h("span", { class: "folderchip", title: "Liegt noch im Postfach" }, archiveFolderLabel(e.inFolder))
        : h("span", { class: "chip gone", title: "Im Postfach gelöscht – nur noch im Archiv" }, "nur noch im Archiv"))));
}

function renderArchiveList() {
  $("#list-head").replaceChildren(h("span", { class: "list-title" }, state.query ? `Archiv: ${state.query}` : "Mail-Archiv"));
  const items = [];
  let lastGroup = null;
  for (const e of state.messages) {
    const g = dateGroup(e.received || e.date);
    if (g !== lastGroup) {
      items.push(h("li", { class: "group-head" }, g));
      lastGroup = g;
    }
    items.push(archiveItem(e));
  }
  if (!items.length) items.push(h("li", { class: "msg" }, h("div", { class: "snippet" },
    state.query ? "Keine Treffer im Archiv" : "Noch nichts archiviert – die Mails werden gerade heruntergeladen.")));
  $("#msg-list").replaceChildren(...items);
  $("#more-btn").hidden = !state.more;
}

async function openArchived(id, keepView) {
  state.selectedId = id;
  state.current = null;
  state.archiveCurrent = null;
  for (const li of document.querySelectorAll(".msg")) li.classList.toggle("selected", li.dataset.id == id);
  if (!keepView) setReading(true);
  updateReaderBar();
  const reader = $("#reader");
  reader.replaceChildren(h("div", { class: "empty" }, "Wird geladen …"));
  let data;
  try {
    data = await api("GET", `/api/archive/${id}`);
  } catch (err) {
    reader.replaceChildren(h("div", { class: "empty error" }, err.message));
    return;
  }
  if (state.selectedId !== id) return;
  state.archiveCurrent = data;
  renderArchived(data, false);
}

function renderArchived(data, images) {
  const e = data.entry;
  const base = `/api/archive/${e.id}`;
  const meta = h("dl", { class: "rd-meta" },
    h("dt", {}, "Von"), h("dd", {}, e.fromName ? `${e.fromName} <${e.fromAddr}>` : e.fromAddr),
    h("dt", {}, "An"), h("dd", {}, e.to || "–"),
    e.cc ? [h("dt", {}, "CC"), h("dd", {}, e.cc)] : null,
    h("dt", {}, "Datum"), h("dd", {}, fmtDate(e.date || e.received, true)),
    h("dt", {}, "Archiviert"), h("dd", {}, `${fmtDate(e.archivedAt, true)} (${archiveSources[e.source] || e.source}, Ordner ${archiveFolderLabel(e.folder)})`),
    h("dt", {}, "Prüfsumme"), h("dd", { class: "mono", title: "SHA-256 der Originalmail" }, e.sha256));
  const restore = h("button", {
    onclick: async () => {
      if (!confirm("Diese Mail wieder in den Posteingang legen?")) return;
      try {
        await api("POST", `${base}/restore`);
        status("In den Posteingang zurückgelegt – erscheint gleich in der Liste");
      } catch (err) { status(err.message, true); }
    },
  }, "In den Posteingang zurücklegen");
  const actions = h("div", { class: "rd-actions" },
    h("a", { class: "button primary", href: `${base}/eml`, download: data.filename || "mail.eml" }, "Original herunterladen (.eml)"),
    e.messageRef ? h("button", { onclick: () => showInMailbox(e) }, "Im Postfach anzeigen") : restore);
  const parts = [h("div", { class: "rd-head" }, h("h2", {}, e.subject || "(kein Betreff)"), meta, actions),
    h("div", { class: "rd-notice ok" }, e.messageRef
      ? `Archivkopie – unveränderbar. Die Mail liegt außerdem noch im Postfach (${archiveFolderLabel(e.inFolder)}).`
      : "Archivkopie – unveränderbar. Im Postfach wurde diese Mail gelöscht; hier bleibt sie erhalten.")];
  const phish = (data.phish || 0) >= RISK_LIKELY;
  if (phish) {
    parts.push(h("div", { class: "risk-banner high", role: "note" }, h("strong", {}, "Vorsicht: wahrscheinlich Phishing."),
      " Diese Mail wird nur als Text angezeigt, Links sind nicht anklickbar."));
  }
  if (data.attachments.length) parts.push(attachBar(e, data.attachments, base));
  if (data.hasHtml && !images && !phish) {
    parts.push(h("div", { class: "rd-notice" }, h("span", {}, "Externe Bilder wurden zum Schutz vor Tracking blockiert."),
      h("button", { class: "ghost", onclick: () => renderArchived(data, true) }, "Bilder laden")));
  }
  parts.push(h("iframe", {
    class: "rd-body", title: "Nachricht", sandbox: "allow-popups allow-popups-to-escape-sandbox",
    src: `${base}/body${images ? "?images=1" : ""}`,
  }));
  $("#reader").replaceChildren(...parts);
}

async function showInMailbox(e) {
  const f = state.folders.find((x) => x.name === e.inFolder);
  if (!f) return;
  await openFolder(f.id);
  openMessage(e.messageRef);
}

// --- Priorität ---------------------------------------------------------------------
const prioNames = { 1: "Dringend", 2: "Hoch", 4: "Niedrig" };
function prioTag(level) {
  return prioNames[level] ? h("span", { class: "prio prio-" + level }, prioNames[level]) : null;
}

async function setPriority(m, level) {
  try {
    await api("POST", `/api/messages/${m.id}/priority`, { level });
    m.priority = level;
    for (const x of state.messages) if (x.id === m.id || (m.messageId && x.messageId === m.messageId)) x.priority = level;
    if (state.view === "important" && !state.query) await loadList();
    else renderList();
    refreshMyCounts().then(renderFolders);
    status(level ? `Priorität: ${prioNames[level]}` : "Priorität: normal");
  } catch (err) { status(err.message, true); }
}

// --- Suche --------------------------------------------------------------------------
let searchTimer;
$("#search").addEventListener("input", (e) => {
  clearTimeout(searchTimer);
  searchTimer = setTimeout(() => {
    state.query = e.target.value.trim();
    renderFolders();
    loadList();
  }, 250);
});
$("#search-scope").addEventListener("change", () => state.query && loadList());
$("#search-help-btn").addEventListener("click", () => $("#search-help").showModal());

// --- Nachricht anzeigen -------------------------------------------------------------
// keepView: Ansicht nicht wechseln (auf dem Handy bleibt die Liste stehen, wenn sie gerade zu sehen ist)
async function openMessage(id, keepView) {
  state.selectedId = id;
  state.archiveCurrent = null;
  for (const li of document.querySelectorAll(".msg")) li.classList.toggle("selected", li.dataset.id == id);
  if (!keepView) setReading(true);
  updateReaderBar();
  const reader = $("#reader");
  reader.replaceChildren(h("div", { class: "empty" }, "Wird geladen …"));
  let data;
  try {
    data = await api("GET", `/api/messages/${id}`);
  } catch (err) {
    reader.replaceChildren(h("div", { class: "empty error" }, err.message));
    return;
  }
  if (state.selectedId !== id) return;
  // Bei starkem Phishing-Verdacht zuerst nur als Text (ohne anklickbare Links)
  if ((data.risk?.phish || 0) >= RISK_LIKELY) data.textMode = true;
  const listed = state.messages.find((x) => x.id === id);
  if (listed && (listed.phish !== data.message.phish || listed.spam !== data.message.spam)) {
    listed.phish = data.message.phish; listed.spam = data.message.spam;
    renderList();
  }
  state.current = data;
  state.team = null;
  renderReader(data, false);
  if (!data.personal) loadTeam(id);
  const m = state.messages.find((x) => x.id === id);
  if (m && !m.seen) {
    m.seen = true;
    renderList();
    api("POST", `/api/messages/${id}/flag`, { flag: "seen", value: true }).then(refreshCounts).catch(() => {});
  }
}

function renderReader(data, images) {
  state.readerImages = !!images; // fürs Weiterleiten: externe Bilder nur, wenn sie gerade geladen sind
  const m = data.message;
  const textMode = !!data.textMode;
  const q = new URLSearchParams();
  if (images) q.set("images", "1");
  if (textMode) q.set("mode", "text");
  const iframe = h("iframe", {
    class: "rd-body", title: "Nachricht",
    sandbox: "allow-popups allow-popups-to-escape-sandbox",
    src: `/api/messages/${m.id}/body${q.toString() ? "?" + q : ""}`,
  });
  const meta = h("dl", { class: "rd-meta" },
    h("dt", {}, "Von"), h("dd", {}, m.fromName ? `${m.fromName} <${m.fromAddr}>` : m.fromAddr),
    (data.replyTo || []).length ? [h("dt", {}, "Antwort an"), h("dd", { class: data.replyTo.some((a) => a.foreign) ? "warn-text" : "" },
      data.replyTo.map(fmtAddr).join(", "),
      data.replyTo.some((a) => a.foreign) ? h("small", {}, " – andere Adresse als der Absender") : "")] : null,
    h("dt", {}, "An"), h("dd", {}, m.to || "–"),
    m.cc ? [h("dt", {}, "CC"), h("dd", {}, m.cc)] : null,
    h("dt", {}, "Datum"), h("dd", {}, fmtDate(m.date, true)),
    // Eingang nur zeigen, wenn er deutlich abweicht (verzögerte oder rückdatierte Mails)
    m.received && Math.abs(m.received - m.date) > 3600 ? [h("dt", {}, "Eingang"), h("dd", {}, fmtDate(m.received, true))] : null);

  const moveSel = h("select", { title: "Verschieben nach", onchange: (e) => e.target.value && moveMessage(m.id, +e.target.value) },
    h("option", { value: "" }, "Verschieben nach …"),
    sortFolders(state.folders).filter((f) => !f.noSelect && f.id !== m.folderId)
      .map((f) => h("option", { value: f.id }, "\u00a0\u00a0".repeat(f.depth) + folderLabel(f)[0])));

  const isDraft = state.folders.some((f) => f.id === m.folderId && f.specialUse === "\\Drafts");
  const actions = h("div", { class: "rd-actions" },
    ...(isDraft ? [h("button", { class: "primary", onclick: () => openDraft(m.id) }, "Bearbeiten")] : [
      h("button", { class: "primary", onclick: () => openCompose("reply") }, "Antworten"),
      h("button", { onclick: () => openCompose("replyAll") }, "Allen antworten"),
      h("button", { onclick: () => openCompose("forward") }, "Weiterleiten")]),
    h("button", { title: "Drucken (Strg+P)", onclick: (e) => {
      e.stopPropagation();
      const r = e.currentTarget.getBoundingClientRect();
      showCtxMenu(printItems(m), r.left, r.bottom + 4, "Drucken");
    } }, "Drucken …"),
    h("button", { onclick: () => toggleFlag(m, "seen") }, m.seen ? "Als ungelesen" : "Als gelesen"),
    h("button", { onclick: () => toggleFlag(m, "flagged") }, m.flagged ? "Markierung entfernen" : "Markieren"),
    moveSel,
    prioSelect(m),
    h("button", { title: "Mails wie diese künftig automatisch einsortieren", onclick: () => openRuleDialog(ruleFromMail(m)) }, "Regel …"),
    h("button", { class: "danger", onclick: () => deleteMessage(m.id) }, "Löschen"));

  const parts = [h("div", { class: "rd-head" }, h("h2", {}, prioTag(m.priority), m.subject || "(kein Betreff)"), meta, actions),
    h("div", { id: "collision", class: "rd-collision", hidden: true })];
  const rb = riskBanner(data);
  if (rb) parts.push(rb);
  if (m.importance > 0 && !m.priority) {
    parts.push(h("div", { class: "rd-notice" }, "Der Absender hat diese Mail als wichtig gekennzeichnet.",
      h("button", { onclick: () => setPriority(m, 2).then(() => renderReader(data, images)) }, "Priorität „Hoch“ setzen")));
  }
  if (data.attachments.length) parts.push(attachBar(m, data.attachments));
  // Bildleiste wie in Outlook
  if (data.hasHtml) {
    const domain = "@" + (m.fromAddr.split("@")[1] || "");
    const viewBtn = h("button", { class: "ghost", onclick: () => { data.textMode = !textMode; renderReader(data, images); } },
      textMode ? "Als HTML anzeigen" : "Als Text anzeigen");
    if (textMode) {
      parts.push(h("div", { class: "rd-notice" }, "Nur-Text-Ansicht.", viewBtn));
    } else if (data.trusted && (m.phish || 0) < RISK_SUSPICIOUS) {
      parts.push(h("div", { class: "rd-notice ok" }, "Sicherer Absender – Bilder werden angezeigt.", viewBtn));
    } else if ((m.phish || 0) >= RISK_SUSPICIOUS && !images) {
      // kein „Absender vertrauen“ anbieten – der Name kann gefälscht sein
      parts.push(h("div", { class: "rd-notice" }, h("span", {}, "Externe Bilder wurden blockiert."),
        h("button", { class: "ghost", onclick: () => renderReader(data, true) }, "Bilder trotzdem laden"), viewBtn));
    } else if (!images) {
      parts.push(h("div", { class: "rd-notice" },
        h("span", {}, "Externe Bilder wurden zum Schutz vor Tracking blockiert."),
        h("button", { class: "ghost", onclick: () => renderReader(data, true) }, "Bilder laden"),
        h("button", { class: "ghost", onclick: () => trustSender(data, m.fromAddr) }, "Absender immer vertrauen"),
        domain.length > 3 ? h("button", { class: "ghost", onclick: () => trustSender(data, domain) }, `${domain} immer vertrauen`) : null,
        viewBtn));
    } else {
      parts.push(h("div", { class: "rd-notice" }, "Bilder geladen.",
        h("button", { class: "ghost", onclick: () => trustSender(data, m.fromAddr) }, "Absender immer vertrauen"), viewBtn));
    }
  }
  // beim Neuzeichnen (z. B. „Bilder laden“) bleibt das Notiz-Feld so offen/zu wie es war
  const old = $("#team-panel");
  const wasOpen = old && teamShownFor === m.id ? !old.classList.contains("collapsed") : null;
  const aiBox = state.ai && m.messageId && (m.phish || 0) < RISK_LIKELY ? h("section", { id: "ai-box", class: "ai-box", hidden: true }) : null;
  parts.push(aiBox, iframe, threadPanel(m), data.personal ? null : teamPanel(m));
  $("#reader").replaceChildren(...parts.filter(Boolean));
  if (aiBox) loadAI(m);
  if (state.team && state.team.msgId === m.id) renderTeam(state.team);
  if (wasOpen !== null) toggleTeam(wasOpen);
  loadThread(m);
}

function prioSelect(m) {
  const sel = h("select", { title: "Priorität", class: "prio-select", onchange: async (e) => {
    await setPriority(m, +e.target.value);
    if (state.current?.message.id === m.id) renderReader(state.current, false);
  } },
  h("option", { value: "0" }, "Priorität: normal"),
  h("option", { value: "1" }, "Priorität: dringend"),
  h("option", { value: "2" }, "Priorität: hoch"),
  h("option", { value: "4" }, "Priorität: niedrig"));
  sel.value = String(m.priority || 0);
  return sel;
}

// --- Gesprächsverlauf: alle Mails des Gesprächs, egal in welchem Ordner ----------------
function threadPanel(m) {
  return h("section", { class: "thread", id: "thread-panel", hidden: true },
    h("div", {
      class: "team-head", role: "button", tabindex: "0", title: "Ein-/ausklappen",
      onclick: () => $("#thread-panel").classList.toggle("collapsed"),
      onkeydown: (e) => (e.key === "Enter" || e.key === " ") && (e.preventDefault(), $("#thread-panel").classList.toggle("collapsed")),
    }, icon("chev", "chev"), h("span", { class: "team-title" }, "Gesprächsverlauf"), h("span", { id: "thread-sum", class: "team-sum" })),
    h("ol", { id: "thread-list", class: "thread-list" }));
}

let threadOpen = localStorage.getItem("hm-verlauf-offen") === "1"; // standardmäßig eingeklappt; Wahl wird gemerkt
async function loadThread(m) {
  let data;
  try { data = await api("GET", `/api/messages/${m.id}/thread`); } catch (_) { return; }
  const panel = $("#thread-panel");
  if (!panel || state.current?.message.id !== m.id) return;
  const list = data.messages || [];
  if (list.length < 2) return; // keine Vorgeschichte
  const folders = new Set(list.filter((x) => x.id !== m.id).map((x) => folderPath(x.folderId) || "anderes Postfach"));
  $("#thread-sum").textContent = `· ${list.length} Mails · ${[...folders].join(", ")}`;
  $("#thread-list").replaceChildren(...list.map((x) => {
    const sent = state.folders.find((f) => f.id === x.folderId && f.specialUse === "\\Sent");
    const cur = x.id === m.id;
    return h("li", {
      class: "thread-item" + (cur ? " current" : ""), tabindex: cur ? null : "0", role: cur ? null : "button",
      onclick: () => !cur && openMessage(x.id), onkeydown: (e) => !cur && e.key === "Enter" && openMessage(x.id),
    },
    h("div", { class: "row1" },
      h("span", { class: "from" }, sent ? "Wir an " + (x.to || "") : (x.fromName || x.fromAddr)),
      h("span", { class: "folderchip" }, folderPath(x.folderId) || "anderes Postfach"),
      x.comments ? h("span", { class: "chip" }, x.comments === 1 ? "1 Notiz" : `${x.comments} Notizen`) : null,
      prioTag(x.priority),
      h("span", { class: "date" }, fmtDate(x.date, false) + (cur ? " · diese Mail" : ""))),
    h("div", { class: "snippet" }, x.snippet || x.subject));
  }));
  panel.classList.toggle("collapsed", !threadOpen);
  panel.hidden = false;
  panel.querySelector(".team-head").addEventListener("click", () => {
    threadOpen = !panel.classList.contains("collapsed");
    localStorage.setItem("hm-verlauf-offen", threadOpen ? "1" : "0");
  });
}

async function trustSender(data, pattern) {
  if (!(await addSafeSender(pattern))) return;
  data.trusted = true;
  if ((data.risk?.phish || 0) < RISK_SUSPICIOUS && data.risk) data.risk.spam = 0;
  if ((data.message.phish || 0) < RISK_SUSPICIOUS) data.message.spam = 0;
  renderReader(data, true);
}

// addSafeSender trägt eine Adresse oder @domain als sicher ein: Bilder werden
// angezeigt und die Mails nicht mehr als Spam markiert (Phishing-Warnung bleibt).
async function addSafeSender(pattern) {
  try {
    await api("POST", "/api/safesenders", { pattern });
  } catch (err) { status(err.message, true); return false; }
  const p = pattern.toLowerCase();
  const hit = (a) => { a = (a || "").toLowerCase(); return p.startsWith("@") ? a.endsWith(p) : a === p; };
  let changed = false;
  for (const x of state.messages) {
    if (hit(x.fromAddr) && (x.phish || 0) < RISK_SUSPICIOUS && x.spam) { x.spam = 0; changed = true; }
  }
  if (changed) renderList();
  status(`${pattern} ist jetzt ein sicherer Absender – wird nicht mehr als Spam markiert`);
  return true;
}

// Einträge „Absender als sicher markieren“: einzelne Adresse oder ganze Domain.
function trustItems(m, done) {
  const addr = (m.fromAddr || "").toLowerCase();
  const dom = addr.includes("@") ? "@" + addr.split("@")[1] : "";
  const run = async (pattern) => { if (await addSafeSender(pattern) && done) done(); };
  return [
    ctxItem(`Nur diese Adresse (${addr})`, () => run(addr)),
    dom.length > 3 ? ctxItem(`Ganze Domain (${dom})`, () => run(dom), { title: "Alle Absender dieser Firma" }) : null,
  ];
}

function fmtSize(n) {
  if (n < 1024) return n + " B";
  if (n < 1024 * 1024) return Math.round(n / 1024) + " KB";
  return (n / 1024 / 1024).toFixed(1) + " MB";
}

async function toggleFlag(m, flag) {
  const value = !m[flag];
  try {
    await api("POST", `/api/messages/${m.id}/flag`, { flag, value });
    m[flag] = value;
    const lm = state.messages.find((x) => x.id === m.id);
    if (lm) lm[flag] = value;
    renderList();
    renderReader(state.current, false);
    refreshCounts();
  } catch (err) { status(err.message, true); }
}

function removeFromList(id) {
  const idx = state.messages.findIndex((x) => x.id === id);
  state.messages = state.messages.filter((x) => x.id !== id);
  renderList();
  // nur wenn genau diese Mail offen war, die nächste öffnen – sonst (Kontextmenü,
  // Wischen auf dem Handy) bleibt alles, wie es ist, und nichts wird als gelesen markiert
  if (state.selectedId !== id) return;
  const next = state.messages[Math.min(idx, state.messages.length - 1)];
  if (next) openMessage(next.id, true);
  else {
    $("#reader").replaceChildren(h("div", { class: "empty" }, "Keine Nachricht ausgewählt"));
    setReading(false);
  }
}

// --- Ziehen und Ablegen: Mail aus der Liste auf einen Ordner ---------------------------
const MAIL_DRAG = "application/x-hotelmail-mail";
let dragging = null; // die gezogene Mail

function dragMail(e, m) {
  dragging = m;
  e.dataTransfer.effectAllowed = "move";
  e.dataTransfer.setData(MAIL_DRAG, String(m.id));
  e.dataTransfer.setData("text/plain", m.subject || "(kein Betreff)");
  // kleines Schild statt der ganzen Zeile
  const tag = h("div", { class: "drag-tag" }, icon("inbox"), " ", m.subject || "(kein Betreff)");
  document.body.append(tag);
  e.dataTransfer.setDragImage(tag, 12, 12);
  setTimeout(() => tag.remove(), 0);
  e.currentTarget.classList.add("dragging");
  document.body.classList.add("drag-mail");
}

function dragMailEnd(e) {
  dragging = null;
  e.currentTarget.classList.remove("dragging");
  document.body.classList.remove("drag-mail");
  for (const el of document.querySelectorAll(".folder.drop-over")) el.classList.remove("drop-over");
}

function dropTarget(el, f) {
  const ok = (e) => dragging && dragging.folderId !== f.id && e.dataTransfer.types.includes(MAIL_DRAG);
  el.addEventListener("dragenter", (e) => { if (ok(e)) { e.preventDefault(); el.classList.add("drop-over"); } });
  el.addEventListener("dragover", (e) => { if (ok(e)) { e.preventDefault(); e.dataTransfer.dropEffect = "move"; } });
  el.addEventListener("dragleave", (e) => { if (!el.contains(e.relatedTarget)) el.classList.remove("drop-over"); });
  el.addEventListener("drop", (e) => {
    el.classList.remove("drop-over");
    if (!ok(e)) return;
    e.preventDefault();
    const id = +e.dataTransfer.getData(MAIL_DRAG);
    // Papierkorb wie „Löschen“ (gleiche Regeln und Meldungen)
    if (f.specialUse === "\\Trash") deleteMessage(id);
    else moveMessage(id, f.id);
  });
}

// Löschen und Verschieben wirken sofort in der Liste; der Server (IMAP) arbeitet im
// Hintergrund. Doppelte Klicks auf dieselbe Mail werden ignoriert. Schlägt es fehl,
// kommt die Mail mit der Fehlermeldung zurück in die Liste.
const pendingMail = new Set();

async function mailAction(id, run, done) {
  if (pendingMail.has(id)) return;
  pendingMail.add(id);
  removeFromList(id);
  try {
    status(done(await run()));
  } catch (err) {
    pendingMail.delete(id);
    await loadList(); // Mail zurück in die Liste
    status(err.message, true);
  } finally {
    pendingMail.delete(id);
    refreshCounts();
  }
}

async function moveMessage(id, folderId) {
  await mailAction(id, () => api("POST", `/api/messages/${id}/move`, { folderId }), () => "Verschoben nach " + folderName(folderId));
}

async function deleteMessage(id) {
  if (pendingMail.has(id)) return;
  const m = state.messages.find((x) => x.id === id) || state.current?.message;
  const f = state.folders.find((x) => x.id === m?.folderId);
  const final = f && f.specialUse === "\\Trash";
  if (final && !confirm("Aus dem Postfach löschen?\n\nDie Mail bleibt vollständig im Mail-Archiv erhalten.")) return;
  await mailAction(id, () => api("POST", `/api/messages/${id}/delete`),
    () => (final ? "Aus dem Postfach gelöscht – im Mail-Archiv aufbewahrt" : "In den Papierkorb verschoben"));
}

async function refreshCounts() {
  try {
    state.folders = await api("GET", `/api/accounts/${state.accountId}/folders`);
    await refreshMyCounts();
    renderFolders();
  } catch (_) { /* ignorieren */ }
}

function escapeHTML(s) {
  return String(s).replace(/[&<>"']/g, (c) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" }[c]));
}

// --- HTML-Editor (Squire) ----------------------------------------------------------
// Squire (MIT, von Fastmail für E-Mail entwickelt) übernimmt die Bearbeitung,
// DOMPurify bereinigt alles, was eingefügt wird. Der Server bereinigt beim Senden
// noch einmal streng und bereitet das HTML für Outlook auf (Inline-Styles).
const RTE_TAGS = ["div", "p", "br", "span", "b", "strong", "i", "em", "u", "s", "strike", "del", "sub", "sup",
  "ul", "ol", "li", "blockquote", "h1", "h2", "h3", "h4", "h5", "h6", "pre", "code", "hr", "a", "img",
  "table", "thead", "tbody", "tfoot", "tr", "td", "th", "caption", "font", "small", "big", "center"];
const RTE_ATTRS = ["style", "class", "href", "src", "alt", "title", "width", "height", "align", "valign", "dir",
  "colspan", "rowspan", "border", "cellpadding", "cellspacing", "bgcolor", "color", "face", "size", "start", "type"];
const RTE_COLORS = [
  "#000000", "#444444", "#666666", "#999999", "#cccccc", "#eeeeee", "#f3f3f3", "#ffffff",
  "#c00000", "#ff0000", "#ffc000", "#ffff00", "#92d050", "#00b050", "#00b0f0", "#0070c0",
  "#002060", "#7030a0", "#1f3864", "#833c0b", "#385723", "#12294a", "#bf9000", "#7f6000",
];
const RTE_MAX_IMAGE = 5 * 1024 * 1024;

function rtePurify(html) {
  const frag = DOMPurify.sanitize(html, {
    ALLOWED_TAGS: RTE_TAGS, ALLOWED_ATTR: RTE_ATTRS, ALLOW_DATA_ATTR: false,
    ALLOWED_URI_REGEXP: /^(?:https?:|mailto:|tel:|data:image\/(?:png|jpe?g|gif|webp);base64,|#)/i,
    RETURN_DOM_FRAGMENT: true,
  });
  return frag ? document.importNode(frag, true) : document.createDocumentFragment();
}

// Große Fotos (Handy: 4000 px, 5 MB) auf eine mailtaugliche Größe bringen.
async function rteImageURL(file) {
  if (!/^image\/(png|jpeg|gif|webp)$/.test(file.type)) throw new Error("Nur PNG-, JPEG-, GIF- oder WebP-Bilder.");
  const read = (blob) => new Promise((ok, fail) => {
    const r = new FileReader();
    r.onload = () => ok(r.result);
    r.onerror = () => fail(new Error("Bild konnte nicht gelesen werden."));
    r.readAsDataURL(blob);
  });
  if (file.type === "image/gif") { // Animation erhalten
    if (file.size > RTE_MAX_IMAGE) throw new Error("Das GIF ist zu groß (max. 5 MB).");
    return read(file);
  }
  const bmp = await createImageBitmap(file).catch(() => null);
  if (!bmp) { // Browser kann es nicht verkleinern: kleine Dateien unverändert übernehmen
    if (file.size <= 1.5 * 1024 * 1024) return read(file);
    throw new Error("Bild konnte nicht gelesen werden.");
  }
  const MAX = 1600;
  if (bmp.width <= MAX && bmp.height <= MAX && file.size <= 1.5 * 1024 * 1024) { bmp.close(); return read(file); }
  const scale = Math.min(1, MAX / Math.max(bmp.width, bmp.height));
  const c = document.createElement("canvas");
  c.width = Math.round(bmp.width * scale);
  c.height = Math.round(bmp.height * scale);
  const g = c.getContext("2d");
  const jpeg = file.type === "image/jpeg" || file.size > 1.5 * 1024 * 1024;
  if (jpeg) { g.fillStyle = "#fff"; g.fillRect(0, 0, c.width, c.height); }
  g.drawImage(bmp, 0, 0, c.width, c.height);
  bmp.close();
  const url = c.toDataURL(jpeg ? "image/jpeg" : "image/png", 0.85);
  if (url.length * 0.75 > RTE_MAX_IMAGE) throw new Error("Das Bild ist zu groß (max. 5 MB).");
  return url;
}

function rteNormalizeURL(raw) {
  const u = raw.trim();
  if (!u) return "";
  if (/^(https?:|mailto:|tel:)/i.test(u)) return u;
  if (/^[^\s@]+@[^\s@]+\.[^\s@]+$/.test(u)) return "mailto:" + u;
  if (/^\+?[0-9][0-9 ()/-]{4,}$/.test(u)) return "tel:" + u.replace(/[^0-9+]/g, "");
  if (/^[\w-]+(\.[\w-]+)+([/?#].*)?$/.test(u)) return "https://" + u;
  return null;
}

function makeRichEditor(wrap) {
  const area = wrap.querySelector(".rte-area");
  const bar = wrap.querySelector(".rte-toolbar");
  const fileInput = bar.querySelector("[data-rte=file]");
  const pops = Object.fromEntries([...wrap.querySelectorAll(".rte-pop")].map((p) => [p.dataset.pop, p]));
  const ed = new Squire(area, { blockTag: "DIV", sanitizeToDOMFragment: rtePurify });
  const isMac = /Mac|iPhone|iPad/.test(navigator.platform);
  const lastColor = { color: "#c00000", highlight: "#ffff00" };
  const path = () => ed.getPath() || "";
  const inPath = (re) => re.test(path());
  const blockTags = "div,p,h1,h2,h3,h4,h5,h6";

  const closePops = () => { for (const p of Object.values(pops)) p.hidden = true; };
  const openPop = (name, btn) => {
    const p = pops[name];
    const wasOpen = !p.hidden;
    closePops();
    if (wasOpen) return null;
    // Lage aus dem Bildschirm berechnen: die Leiste kann auf dem Handy seitlich gescrollt sein
    const wr = wrap.getBoundingClientRect(), br = btn.getBoundingClientRect();
    p.style.top = br.bottom - wr.top + 2 + "px";
    p.style.left = Math.max(0, br.left - wr.left) + "px";
    p.hidden = false;
    // nach dem Füllen (Farben, Tabellenraster) nicht über den rechten Rand ragen lassen
    queueMicrotask(() => {
      const maxLeft = Math.max(0, wrap.clientWidth - p.offsetWidth);
      if (parseFloat(p.style.left) > maxLeft) p.style.left = maxLeft + "px";
    });
    return p;
  };
  bar.addEventListener("scroll", closePops, { passive: true });

  function setBlock(tag) {
    if (tag === "PRE") { if (!inPath(/PRE/)) ed.code(); return; }
    if (inPath(/PRE/)) ed.removeCode();
    ed.modifyBlocks((frag) => {
      const leaves = [...frag.querySelectorAll(blockTags)].filter((b) => !b.querySelector(blockTags + ",ul,ol,blockquote,table,pre"));
      for (const b of leaves) {
        if (b.tagName === tag) continue;
        const n = document.createElement(tag);
        for (const a of ["style", "dir", "class"]) if (b.hasAttribute(a)) n.setAttribute(a, b.getAttribute(a));
        while (b.firstChild) n.append(b.firstChild);
        b.replaceWith(n);
      }
      return frag;
    });
    ed.focus();
  }

  function shiftMargin(delta) {
    ed.forEachBlock((b) => {
      const cur = parseInt(b.style.marginLeft, 10) || 0;
      const next = Math.max(0, cur + delta);
      b.style.marginLeft = next ? next + "px" : "";
    }, true);
    ed.focus();
  }

  async function insertFiles(files) {
    for (const f of files) {
      try {
        ed.insertImage(await rteImageURL(f), { alt: "" });
      } catch (err) { alert(err.message); }
    }
  }

  function insertLink() {
    const range = ed.getSelection();
    const a = (range.startContainer.nodeType === 1 ? range.startContainer : range.startContainer.parentElement)?.closest("a");
    const raw = prompt("Link-Adresse (Webseite, E-Mail-Adresse oder Telefonnummer):", a ? a.getAttribute("href") : "https://");
    if (raw === null) return;
    const url = rteNormalizeURL(raw);
    if (url === null) { alert("Das sieht nicht nach einer gültigen Adresse aus."); return; }
    if (!url) { ed.removeLink(); return; }
    if (range.collapsed && !a) {
      const label = url.replace(/^(mailto:|tel:)/, "");
      ed.insertHTML(`<a href="${escapeHTML(url)}">${escapeHTML(label)}</a>`);
    } else {
      ed.makeLink(url);
    }
  }

  function tablePicker(btn) {
    const p = openPop("table", btn);
    if (!p) return;
    const R = 8, C = 8;
    const label = h("div", { class: "rte-grid-label" }, "Tabelle einfügen");
    const grid = h("div", { class: "rte-grid" });
    for (let r = 1; r <= R; r++) {
      for (let c = 1; c <= C; c++) {
        grid.append(h("button", { type: "button", "data-r": r, "data-c": c, "aria-label": `${r} × ${c}` }));
      }
    }
    grid.addEventListener("mouseover", (e) => {
      const b = e.target.closest("button");
      if (!b) return;
      for (const x of grid.children) x.classList.toggle("on", +x.dataset.r <= +b.dataset.r && +x.dataset.c <= +b.dataset.c);
      label.textContent = `${b.dataset.r} × ${b.dataset.c} Tabelle`;
    });
    grid.addEventListener("click", (e) => {
      const b = e.target.closest("button");
      if (!b) return;
      closePops();
      const cell = '<td style="border:1px solid #999999;padding:4px;vertical-align:top"><br></td>';
      const row = "<tr>" + cell.repeat(+b.dataset.c) + "</tr>";
      const before = new Set(area.querySelectorAll("table"));
      ed.insertHTML('<table border="1" cellpadding="4" cellspacing="0" width="100%" style="border-collapse:collapse;width:100%"><tbody>' +
        row.repeat(+b.dataset.r) + "</tbody></table><div><br></div>");
      const t = [...area.querySelectorAll("table")].find((x) => !before.has(x));
      const first = t?.querySelector("td");
      const toFirst = () => {
        const r = document.createRange();
        r.setStart(first, 0);
        r.collapse(true);
        ed.setSelection(r);
      };
      if (first) toFirst();
    });
    p.replaceChildren(label, grid);
  }

  function currentCell() {
    const n = ed.getSelection().startContainer;
    return (n.nodeType === 1 ? n : n.parentElement)?.closest("td,th");
  }

  function tableOp(op) {
    const td = currentCell();
    if (!td) return;
    const tr = td.parentElement;
    const table = td.closest("table");
    const col = [...tr.children].indexOf(td);
    const emptyCell = (like) => {
      const c = document.createElement(like.tagName);
      c.setAttribute("style", like.getAttribute("style") || "border:1px solid #999999;padding:4px;vertical-align:top");
      c.append(document.createElement("br"));
      return c;
    };
    ed.saveUndoState();
    ed.modifyDocument(() => {
      switch (op) {
        case "rowAbove": case "rowBelow": {
          const n = document.createElement("tr");
          for (const c of tr.children) n.append(emptyCell(c));
          op === "rowAbove" ? tr.before(n) : tr.after(n);
          break;
        }
        case "colLeft": case "colRight":
          for (const r of table.rows) {
            const ref = r.children[Math.min(col, r.children.length - 1)];
            if (ref) op === "colLeft" ? ref.before(emptyCell(ref)) : ref.after(emptyCell(ref));
          }
          break;
        case "delRow":
          if (table.rows.length > 1) tr.remove(); else table.remove();
          break;
        case "delCol":
          if (tr.children.length > 1) { for (const r of table.rows) r.children[col]?.remove(); } else table.remove();
          break;
        case "delTable":
          table.remove();
          break;
      }
    });
    ed.focus();
  }

  function colorPicker(kind, btn) {
    const p = openPop("color", btn);
    if (!p) return;
    const choose = (c) => {
      closePops();
      if (c) { lastColor[kind] = c; bar.querySelector(`[data-bar=${kind}]`).style.background = c; }
      kind === "color" ? ed.setTextColor(c) : ed.setHighlightColor(c);
      ed.focus();
    };
    const custom = h("input", { type: "color", value: lastColor[kind], title: "Weitere Farben" });
    custom.addEventListener("change", () => choose(custom.value));
    p.replaceChildren(
      h("button", { type: "button", class: "rte-nocolor", onclick: () => choose(null) },
        kind === "color" ? "Automatisch" : "Keine Hervorhebung"),
      h("div", { class: "rte-swatches" }, RTE_COLORS.map((c) =>
        h("button", { type: "button", title: c, style: `background:${c}`, onclick: () => choose(c) }))),
      h("label", { class: "rte-custom" }, "Weitere Farben: ", custom));
  }

  const actions = {
    undo: () => ed.undo(),
    redo: () => ed.redo(),
    bold: () => ed.hasFormat("B") ? ed.removeBold() : ed.bold(),
    italic: () => ed.hasFormat("I") ? ed.removeItalic() : ed.italic(),
    underline: () => ed.hasFormat("U") ? ed.removeUnderline() : ed.underline(),
    strike: () => ed.hasFormat("S") ? ed.removeStrikethrough() : ed.strikethrough(),
    sub: () => ed.hasFormat("SUB") ? ed.removeSubscript() : ed.subscript(),
    sup: () => ed.hasFormat("SUP") ? ed.removeSuperscript() : ed.superscript(),
    left: () => ed.setTextAlignment("left"),
    center: () => ed.setTextAlignment("center"),
    right: () => ed.setTextAlignment("right"),
    justify: () => ed.setTextAlignment("justify"),
    ul: () => inPath(/>UL>/) ? ed.removeList() : ed.makeUnorderedList(),
    ol: () => inPath(/>OL>/) ? ed.removeList() : ed.makeOrderedList(),
    indent: () => inPath(/>LI/) ? ed.increaseListLevel() : shiftMargin(40),
    outdent: () => inPath(/>LI/) ? ed.decreaseListLevel() : shiftMargin(-40),
    quote: () => inPath(/BLOCKQUOTE/) ? ed.decreaseQuoteLevel() : ed.increaseQuoteLevel(),
    link: insertLink,
    unlink: () => ed.removeLink(),
    image: () => fileInput.click(),
    hr: () => { ed.insertElement(document.createElement("hr")); },
    clear: () => ed.removeAllFormatting(),
  };

  bar.addEventListener("mousedown", (e) => {
    if (e.target.closest("button")) e.preventDefault(); // Markierung im Text behalten
  });
  wrap.addEventListener("mousedown", (e) => {
    if (e.target.closest(".rte-pop button")) e.preventDefault();
  });
  bar.addEventListener("click", (e) => {
    const b = e.target.closest("button[data-rte]");
    if (!b) return;
    const name = b.dataset.rte;
    if (name === "color" || name === "highlight") return colorPicker(name, b);
    if (name === "table") return currentCell() ? openPop("tablemenu", b) : tablePicker(b);
    closePops();
    actions[name]?.();
    updateState();
  });
  pops.tablemenu.addEventListener("click", (e) => {
    const b = e.target.closest("button[data-tbl]");
    if (!b) return;
    closePops();
    tableOp(b.dataset.tbl);
  });
  bar.querySelector("[data-rte=block]").addEventListener("change", (e) => setBlock(e.target.value));
  for (const [sel, fn] of [["font", (v) => ed.setFontFace(v || null)], ["size", (v) => ed.setFontSize(v || null)]]) {
    const el = bar.querySelector(`[data-rte=${sel}]`);
    el.addEventListener("change", () => { fn(el.value); el.value = ""; ed.focus(); });
  }
  fileInput.addEventListener("change", () => {
    const files = [...fileInput.files];
    fileInput.value = "";
    insertFiles(files);
  });
  ed.addEventListener("pasteImage", (e) => {
    const files = [...(e.detail.clipboardData?.items || [])].filter((i) => i.type.startsWith("image/")).map((i) => i.getAsFile()).filter(Boolean);
    insertFiles(files);
  });
  area.addEventListener("dragover", (e) => { if (e.dataTransfer?.types.includes("Files")) e.preventDefault(); });
  area.addEventListener("drop", (e) => {
    const files = [...(e.dataTransfer?.files || [])].filter((f) => f.type.startsWith("image/"));
    if (!files.length) return;
    e.preventDefault();
    insertFiles(files);
  });
  ed.setKeyHandler((isMac ? "Meta-" : "Ctrl-") + "k", (self, ev) => { ev.preventDefault(); insertLink(); });
  // Tab springt in Tabellen zur nächsten Zelle (am Ende: neue Zeile), sonst Squires Verhalten (Listen-Einzug)
  for (const key of ["Tab", "Shift-Tab"]) {
    const orig = ed._keyHandlers[key];
    ed.setKeyHandler(key, (self, ev, range) => {
      const td = currentCell();
      if (!td) return orig ? orig(self, ev, range) : undefined;
      ev.preventDefault();
      const cells = [...td.closest("table").querySelectorAll("td,th")];
      let next = cells[cells.indexOf(td) + (key === "Tab" ? 1 : -1)];
      if (!next && key === "Tab") { tableOp("rowBelow"); next = td.parentElement.nextElementSibling?.firstElementChild; }
      if (!next) return;
      const r = document.createRange();
      r.selectNodeContents(next);
      r.collapse(false);
      ed.setSelection(r);
    });
  }
  // Nach einer Überschrift mit Enter geht es im Standardformat weiter (wie in Outlook)
  area.addEventListener("keyup", (e) => {
    if (e.key !== "Enter") return;
    const n = ed.getSelection().startContainer;
    const block = (n.nodeType === 1 ? n : n.parentElement)?.closest("h1,h2,h3,h4,h5,h6");
    if (block && !block.textContent.trim()) setBlock("DIV");
  });
  document.addEventListener("mousedown", (e) => { if (!e.target.closest(".rte-pop, .rte-toolbar")) closePops(); });

  const toggles = { bold: "B", italic: "I", underline: "U", strike: "S", sub: "SUB", sup: "SUP" };
  function updateState() {
    const p = path();
    for (const [name, tag] of Object.entries(toggles)) bar.querySelector(`[data-rte=${name}]`).classList.toggle("active", ed.hasFormat(tag));
    bar.querySelector("[data-rte=ul]").classList.toggle("active", />UL>/.test(p));
    bar.querySelector("[data-rte=ol]").classList.toggle("active", />OL>/.test(p));
    bar.querySelector("[data-rte=quote]").classList.toggle("active", /BLOCKQUOTE/.test(p));
    const m = p.match(/(?:^|>)(H[1-6]|PRE)(?=[>.\[]|$)/);
    bar.querySelector("[data-rte=block]").value = m && ["H1", "H2", "H3", "PRE"].includes(m[1]) ? m[1] : "DIV";
    const align = (p.match(/\.align-(left|center|right|justify)/) || [])[1] || "left";
    for (const a of ["left", "center", "right", "justify"]) bar.querySelector(`[data-rte=${a}]`).classList.toggle("active", a === align);
  }
  ed.addEventListener("pathChange", updateState);

  // Kontextmenü im Text: Formatierung und Link (bei Markierung), Ausschneiden/Kopieren/Einfügen.
  // Mit gedrückter Umschalttaste erscheint das Menü des Browsers (z. B. für die Rechtschreibung).
  const self = {};
  area.addEventListener("contextmenu", async (e) => {
    if (e.shiftKey || area.contentEditable === "false") return;
    e.preventDefault();
    const x = e.clientX, y = e.clientY;
    const range = ed.getSelection();
    const sel = !range.collapsed;
    const node = range.startContainer.nodeType === 1 ? range.startContainer : range.startContainer.parentElement;
    const inLink = !!node?.closest("a");
    const fmt = (label, name, tag) => ctxItem(label, () => { actions[name](); updateState(); ed.focus(); }, { checked: tag && ed.hasFormat(tag) });
    const clip = navigator.clipboard;
    const items = [
      sel ? fmt("Fett", "bold", "B") : null,
      sel ? fmt("Kursiv", "italic", "I") : null,
      sel ? fmt("Unterstrichen", "underline", "U") : null,
      sel ? fmt("Durchgestrichen", "strike", "S") : null,
      sel ? ctxItem("Weitere Formatierung …", null, { sub: [
        fmt("Hochgestellt", "sup", "SUP"), fmt("Tiefgestellt", "sub", "SUB"), ctxSep,
        ctxItem("Schriftgröße: klein", () => { ed.setFontSize("10pt"); ed.focus(); }),
        ctxItem("Schriftgröße: normal", () => { ed.setFontSize(null); ed.focus(); }),
        ctxItem("Schriftgröße: groß", () => { ed.setFontSize("14pt"); ed.focus(); }),
        ctxSep,
        ctxItem("Textfarbe Rot", () => { ed.setTextColor("#c00000"); ed.focus(); }),
        ctxItem("Textfarbe Blau", () => { ed.setTextColor("#1f4e79"); ed.focus(); }),
        ctxItem("Gelb hervorheben", () => { ed.setHighlightColor("#ffff00"); ed.focus(); }),
        ctxSep,
        fmt("Aufzählung", "ul"), fmt("Nummerierung", "ol")] }) : null,
      sel || inLink ? ctxItem(inLink ? "Link bearbeiten …" : "Link setzen …", () => insertLink()) : null,
      inLink ? ctxItem("Link entfernen", () => { ed.removeLink(); ed.focus(); }) : null,
      sel ? fmt("Formatierung entfernen", "clear") : null,
      ctxSep,
      sel ? ctxItem("Ausschneiden", () => { ed.focus(); document.execCommand("cut"); }) : null,
      sel ? ctxItem("Kopieren", () => { ed.focus(); document.execCommand("copy"); }) : null,
      clip?.readText ? ctxItem("Einfügen (als Text)", async () => {
        try { const t = await clip.readText(); ed.focus(); ed.insertPlainText(t, false); }
        catch (_) { alert("Einfügen bitte mit Strg+V – der Browser erlaubt den Zugriff auf die Zwischenablage hier nicht."); }
      }) : null,
      ctxItem("Alles markieren", () => { ed.focus(); const r = document.createRange(); r.selectNodeContents(area); ed.setSelection(r); }),
      ...(self.ctxExtra ? await self.ctxExtra() : []),
      ctxSep,
      ctxItem("Rechtschreibung: Umschalt + rechte Maustaste", () => {}, { cls: "ctx-hint" }),
    ];
    showCtxMenu(items, x, y, sel ? "Markierung" : "", true);
  });

  return Object.assign(self, {
    editor: ed,
    setHTML(html) { ed.setHTML(html || "<div><br></div>"); closePops(); },
    getHTML: () => ed.getHTML(),
    insertHTML: (html) => ed.insertHTML(html),
    text: () => area.innerText.replace(/​/g, ""),
    isEmpty: () => !area.innerText.trim() && !area.querySelector("img,table,hr"),
    focus(atStart) { ed.focus(); if (atStart) ed.moveCursorToStart(); },
    root: () => area,
    toolbar: bar,
    setReadOnly(ro) { area.contentEditable = ro ? "false" : "true"; bar.hidden = ro; },
  });
}

// Klartext → Editor-HTML (eine Zeile = ein Absatz)
function textToHTML(text) {
  return text.split("\n").map((l) => `<div>${l ? escapeHTML(l) : "<br>"}</div>`).join("");
}

// --- Verfassen ----------------------------------------------------------------------
const tplRteEl = $("#compose-rte").cloneNode(true);
for (const el of tplRteEl.querySelectorAll("[id]")) el.removeAttribute("id");
tplRteEl.removeAttribute("id");
$("#tpl-rte-slot").append(tplRteEl);
const autoRteEl = $("#compose-rte").cloneNode(true);
for (const el of autoRteEl.querySelectorAll("[id]")) el.removeAttribute("id");
autoRteEl.removeAttribute("id");
$("#auto-rte-slot").append(autoRteEl);
const composeEd = makeRichEditor($("#compose-rte"));
const tplEd = makeRichEditor(tplRteEl);
const autoEd = makeRichEditor(autoRteEl);
{ // Platzhalter für automatische Antworten
  const sel = h("select", { title: "Platzhalter einfügen" }, h("option", { value: "" }, "Platzhalter …"),
    ...[["gast", "Name des Absenders"], ["betreff", "Betreff seiner Mail"], ["von", "Beginn (Zeitraum)"], ["bis", "Ende (Zeitraum)"]]
      .map(([k, n]) => h("option", { value: k }, n)));
  sel.addEventListener("change", () => {
    if (sel.value) autoEd.insertHTML(escapeHTML(`{{${sel.value}}}`));
    sel.value = "";
    autoEd.focus();
  });
  autoEd.toolbar.append(h("div", { class: "rte-group" }, sel));
}
{ // Platzhalter-Auswahl nur im Vorlagen-Editor
  const sel = h("select", { title: "Platzhalter einfügen" }, h("option", { value: "" }, "Platzhalter …"),
    ...["gast", "gast_vorname", "gast_nachname", "gast_email", "name", "position", "telefon", "datum", "betreff",
      "anreise", "abreise", "naechte", "personen", "zimmer", "zimmerkategorie", "preis", "anlass", "uhrzeit", "option_bis"]
      .map((k) => h("option", { value: k }, placeholderName(k))));
  sel.addEventListener("change", () => {
    if (sel.value) { tplEd.insertHTML(escapeHTML(`{{${sel.value}}}`)); }
    sel.value = "";
  });
  tplEd.toolbar.append(h("div", { class: "rte-group" }, sel));
}
function placeholderName(k) {
  return { gast: "Gast (Name)", gast_vorname: "Gast Vorname", gast_nachname: "Gast Nachname", gast_email: "Gast E-Mail",
    name: "Mein Name", position: "Meine Position", telefon: "Mein Telefon", datum: "Datum heute", betreff: "Betreff",
    anreise: "Anreise", abreise: "Abreise", naechte: "Nächte", personen: "Personen", zimmer: "Zimmer",
    zimmerkategorie: "Zimmerkategorie", preis: "Preis", anlass: "Anlass", uhrzeit: "Uhrzeit", option_bis: "Option bis" }[k] || k;
}

// Eigener Text der Mail ohne Zitat bzw. weitergeleitete Nachricht (für „Als Vorlage speichern“)
function composeOwnHTML() {
  const root = composeEd.root().cloneNode(true);
  root.querySelector(".squire-image-resize-container")?.remove();
  root.querySelector(".hm-sig, .hm-sig-slot")?.remove();
  const mark = root.querySelector(".hm-quote-head, .hm-fwd-head");
  if (mark) {
    let top = mark;
    while (top.parentElement && top.parentElement !== root) top = top.parentElement;
    while (top.nextSibling) top.nextSibling.remove();
    top.remove();
  }
  while (root.lastChild && root.lastChild.nodeType === 1 && !root.lastChild.textContent.trim() && !root.lastChild.querySelector("img,table,hr")) root.lastChild.remove();
  return root.innerHTML;
}
let composeReplyTo = 0;
let composeOrigId = 0; // Mail, auf die geantwortet bzw. die weitergeleitet wird

function prefixSubject(prefix, subj) {
  const s = subj || "";
  return /^(aw|re|wg|fw|fwd):/i.test(s) && prefix !== "WG: " ? s : prefix + s;
}

const fmtAddr = (a) => (a.name ? `"${a.name.replace(/"/g, "")}" <${a.address}>` : a.address);

// Hinweis im Antwortfenster, wenn die Antwort wegen „Reply-To“ nicht an den Absender geht
function replyToNote(m, list) {
  const el = $("#reply-to-note");
  if (!list.length) { el.hidden = true; return; }
  const foreign = list.some((a) => a.foreign);
  el.className = "reply-to-note" + (foreign ? " warn" : "");
  el.replaceChildren(
    `Die Antwort geht an die gewünschte Antwortadresse (Reply-To) ${list.map((a) => a.address).join(", ")}` +
      (foreign ? ` – nicht an den Absender ${m.fromAddr}. Bitte prüfen, ob das stimmt. ` : ". "),
    h("button", { type: "button", class: "linkish", onclick: () => {
      $("#compose-form").to.value = fmtAddr({ name: m.fromName, address: m.fromAddr });
      el.hidden = true;
      composeDirty = true;
    } }, "Stattdessen an den Absender"));
  el.hidden = false;
}

async function openCompose(mode, prefill) {
  const f = $("#compose-form");
  f.reset();
  composeReplyTo = 0;
  composeOrigId = 0;
  composeSigIdent = 0;
  composeSigDraft = "";
  composeFiles = [];
  composeFwd = null;
  attachHintOff = false;
  composeDraftId = 0;
  composeDraftMsg = 0;
  draftSavedLabel("");
  showCc(false);
  $("#reply-to-note").hidden = true;
  // Absender = das Postfach, in dem die Mail liegt (info@ antwortet als info@) – auch
  // in „Für mich“, „Wichtig“ oder der Suche, wo Mails aus mehreren Postfächern stehen
  const accId = (mode && state.current?.folder?.accountId) || state.accountId;
  const acc = state.accounts.find((a) => a.id === accId);
  const accMail = (acc?.email || "").toLowerCase();
  const ids = state.identities.filter((i) => i.accountId === accId);
  // Alle erlaubten Absender zur Wahl, nach Postfach gruppiert – das aktuelle zuerst
  const opt = (i) => h("option", { value: i.id }, `${i.name} <${i.email}>`);
  const byAcc = new Map();
  for (const i of state.identities) {
    if (!byAcc.has(i.accountId)) byAcc.set(i.accountId, []);
    byAcc.get(i.accountId).push(i);
  }
  const accOrder = [...byAcc.keys()].sort((a, b) => (b === accId) - (a === accId));
  f.identityId.replaceChildren(...(byAcc.size > 1
    ? accOrder.map((id) => h("optgroup", { label: "Postfach " + (state.accounts.find((a) => a.id === id)?.name || id) }, ...byAcc.get(id).map(opt)))
    : state.identities.map(opt)));
  const own = ids.find((i) => accMail && i.email.toLowerCase() === accMail) || ids.find((i) => i.isDefault) || ids[0]
    || state.identities.find((i) => accMail && i.email.toLowerCase() === accMail);
  if (own) f.identityId.value = own.id;
  if (!state.identities.length) {
    alert("Es ist noch kein Absender eingerichtet. Ein Administrator kann das unter „Absender & Signaturen“ tun.");
    return;
  }
  $("#compose-title").textContent = { reply: "Antworten", replyAll: "Allen antworten", forward: "Weiterleiten", draft: "Entwurf" }[mode] || "Neue E-Mail";
  const cur = state.current;
  let html = "";
  if (mode === "draft") {
    html = restoreDraft(prefill);
  } else if (mode && cur) {
    const m = cur.message;
    const header = `Am ${fmtDate(m.date, true)} schrieb ${m.fromName || m.fromAddr}:`;
    if (mode === "forward") {
      f.subject.value = prefixSubject("WG: ", m.subject);
      const head = ["---------- Weitergeleitete Nachricht ----------", `Von: ${m.fromName} <${m.fromAddr}>`,
        `Datum: ${fmtDate(m.date, true)}`, `Betreff: ${m.subject}`, `An: ${m.to}`].map(escapeHTML).join("<br>");
      let orig = "";
      if (cur.hasHtml) {
        // Original mit Formatierung und eingebetteten Bildern (externe Bilder wie in der Anzeige)
        const r = await api("GET", `/api/messages/${m.id}/forward${state.readerImages ? "?images=1" : ""}`).catch(() => null);
        orig = r?.html || "";
      }
      html = `<div><br></div><div><br></div>${SIG_SLOT}<div class="hm-fwd-head">${head}</div><div><br></div>` + (orig || textToHTML(cur.text));
      const atts = (cur.attachments || []).filter((a) => !a.inline);
      if (atts.length) composeFwd = { id: m.id, atts: atts.map((a) => ({ ...a, on: true })) };
      composeOrigId = m.id;
    } else {
      composeReplyTo = m.id;
      composeOrigId = m.id;
      f.subject.value = prefixSubject("AW: ", m.subject);
      // Wie in Outlook/Thunderbird: steht „Reply-To“ in der Mail, geht die Antwort dorthin
      const rt = cur.replyTo || [];
      f.to.value = rt.length ? rt.map(fmtAddr).join(", ") : fmtAddr({ name: m.fromName, address: m.fromAddr });
      replyToNote(m, rt);
      if (mode === "replyAll") {
        const own = new Set(state.identities.map((i) => i.email.toLowerCase()));
        own.add(m.fromAddr.toLowerCase());
        for (const a of rt) own.add(a.address.toLowerCase());
        const others = [m.to, m.cc].filter(Boolean).join(", ").split(/,(?![^<]*>)/).map((s) => s.trim())
          .filter((s) => s && !own.has((s.match(/<([^>]+)>/)?.[1] || s).toLowerCase()));
        f.cc.value = others.join(", ");
        if (f.cc.value) showCc(true);
      }
      html = (prefill ? textToHTML(prefill) + "<div><br></div>" : "<div><br></div><div><br></div>") + SIG_SLOT +
        `<div class="hm-quote-head">${escapeHTML(header)}</div><blockquote>${textToHTML(cur.text)}</blockquote>`;
    }
  }
  composeEd.setHTML(html || "<div><br></div><div><br></div>" + SIG_SLOT);
  await placeSignature();
  renderComposeFiles();
  fillTemplateSelect();
  $("#compose-error").hidden = true;
  $("#compose-warning").hidden = true;
  setupOrigPanel();
  $("#compose").showModal();
  if (composeReplyTo) startPresence(composeReplyTo);
  composeDirty = false;
  if (mode && mode !== "forward" && (mode !== "draft" || f.to.value)) composeEd.focus(true);
  else f.to.focus();
}

// --- Ursprüngliche Nachricht neben dem Schreibfeld (zum Abgleichen) ---------------------
// Aufgeklappt bleibt es für die nächste Antwort (Einstellung im Browser).
const ORIG_PREF = "hm-compose-orig";

function setupOrigPanel() {
  const btn = $("#orig-toggle");
  btn.hidden = !composeOrigId;
  showOrigPanel(!!composeOrigId && localStorage.getItem(ORIG_PREF) === "1", false);
}

async function showOrigPanel(on, remember = true) {
  const dlg = $("#compose"), aside = $("#compose-orig"), btn = $("#orig-toggle");
  if (remember) localStorage.setItem(ORIG_PREF, on ? "1" : "0");
  dlg.classList.toggle("with-orig", on);
  aside.hidden = !on;
  btn.setAttribute("aria-expanded", on ? "true" : "false");
  btn.textContent = on ? "Original ausblenden ‹" : "Original anzeigen ›";
  if (!on) { aside.querySelector(".orig-frame").replaceChildren(); return; }
  const id = composeOrigId;
  if (aside.dataset.id === String(id) && aside.querySelector("iframe")) return;
  aside.dataset.id = id;
  const meta = aside.querySelector(".orig-meta");
  meta.replaceChildren(h("dd", {}, "wird geladen …"));
  // Bilder wie in der Leseansicht: nur, wenn sie dort für diese Mail geladen sind
  const images = state.readerImages && state.current?.message?.id === id;
  aside.querySelector(".orig-frame").replaceChildren(h("iframe", {
    title: "Ursprüngliche Nachricht", sandbox: "allow-popups allow-popups-to-escape-sandbox",
    src: `/api/messages/${id}/body${images ? "?images=1" : ""}`,
  }));
  try {
    const d = state.current?.message?.id === id ? state.current : await api("GET", `/api/messages/${id}`);
    const m = d.message;
    if (aside.dataset.id !== String(id)) return;
    meta.replaceChildren(
      h("dt", {}, "Von"), h("dd", {}, m.fromName ? `${m.fromName} <${m.fromAddr}>` : m.fromAddr),
      h("dt", {}, "Datum"), h("dd", {}, fmtDate(m.date, true)),
      h("dt", {}, "Betreff"), h("dd", {}, m.subject || "(kein Betreff)"),
      ...((d.attachments || []).some((a) => !a.inline)
        ? [h("dt", {}, "Anhänge"), h("dd", {}, d.attachments.filter((a) => !a.inline).map((a) => a.filename).join(", "))] : []));
  } catch (err) {
    meta.replaceChildren(h("dd", { class: "error" }, err.message));
  }
}

$("#orig-toggle").addEventListener("click", () => showOrigPanel($("#compose-orig").hidden));
$("#orig-close").addEventListener("click", () => showOrigPanel(false));

// --- Entwürfe ----------------------------------------------------------------------------
// Gespeichert wird im Ordner „Entwürfe“ des Postfachs (für alle mit Zugriff sichtbar,
// auch in Outlook) und vollständig mit Anhängen in HotelMail. Während des Schreibens
// speichert HotelMail alle 30 Sekunden selbst, beim Schließen mit Esc ebenfalls.
let composeDraftId = 0; // gespeicherter Entwurf
let composeDraftMsg = 0; // Mail im Ordner „Entwürfe“, aus der dieser Entwurf stammt
let composeDirty = false;
let draftSaving = null;

function restoreDraft(d) {
  const f = $("#compose-form");
  composeDraftId = d.draftId || 0;
  composeDraftMsg = d.draftMessageId || 0;
  if (d.identityId && [...f.identityId.options].some((o) => +o.value === d.identityId)) f.identityId.value = d.identityId;
  f.to.value = d.to || "";
  f.cc.value = d.cc || "";
  f.bcc.value = d.bcc || "";
  if (d.cc || d.bcc) showCc(true);
  f.subject.value = d.subject || "";
  composeReplyTo = d.replyToId || 0;
  composeOrigId = composeReplyTo;
  composeSigIdent = d.sigIdentityId || 0;
  composeSigDraft = d.sigHtml || "";
  composeFiles = (d.attachments || []).map((a) => ({ name: a.name, size: a.size, data: a.data }));
  // Signaturstelle wiederherstellen (template: Bilder werden dabei nicht geladen)
  const t = document.createElement("template");
  t.innerHTML = d.html || "<div><br></div>";
  for (const el of t.content.querySelectorAll("div, p")) {
    if (el.textContent.trim() === d.mark && !el.querySelector("div, p")) {
      el.replaceWith(document.createRange().createContextualFragment(SIG_SLOT));
      break;
    }
  }
  return t.innerHTML;
}

function composePayload() {
  const f = $("#compose-form");
  return {
    identityId: +f.identityId.value, to: f.to.value, cc: f.cc.value, bcc: f.bcc.value,
    subject: f.subject.value, body: composeEd.text(), html: composeSendHTML(), replyToId: composeReplyTo, sigInline: true,
    sigIdentityId: composeSigIdent, sigHtml: composeSigHTML(),
    attachments: composeFiles.map((x) => ({ name: x.name, data: x.data })),
    forwardId: composeFwd?.id || 0, forwardAtts: (composeFwd?.atts || []).filter((a) => a.on).map((a) => a.index),
    draftId: composeDraftId, draftMessageId: composeDraftMsg,
  };
}

function composeHasContent() {
  const f = $("#compose-form");
  return !!(composeOwnText().trim() || f.subject.value.trim() || f.to.value.trim() || composeFiles.length);
}

function draftSavedLabel(text, isErr) {
  const el = $("#draft-saved");
  el.textContent = text;
  el.classList.toggle("error", !!isErr);
}

// saveDraft speichert den Entwurf; nach Weiterleiten gehen die Anhänge dabei in den Entwurf über.
async function saveDraft(quiet) {
  if (draftSaving) return draftSaving;
  const run = (async () => {
    composeDirty = false;
    draftSavedLabel("Wird gespeichert …");
    try {
      const res = await api("POST", "/api/drafts", composePayload());
      composeDraftId = res.draftId;
      composeDraftMsg = 0;
      draftSavedLabel(`Entwurf gespeichert ${new Date().toLocaleTimeString("de-DE", { hour: "2-digit", minute: "2-digit" })}`);
      draftsChanged();
      return true;
    } catch (err) {
      composeDirty = true;
      draftSavedLabel("Entwurf nicht gespeichert", true);
      if (!quiet) { $("#compose-error").textContent = err.message; $("#compose-error").hidden = false; }
      return false;
    }
  })();
  draftSaving = run;
  try { return await run; } finally { draftSaving = null; }
}

// Liste neu laden, wenn gerade der Ordner „Entwürfe“ offen ist (Abgleich braucht einen Moment)
function draftsChanged() {
  const f = state.folders.find((x) => x.id === state.folderId);
  if (f?.specialUse === "\\Drafts" && !state.query) setTimeout(() => loadList(), 1500);
}

async function openDraft(id) {
  try {
    const d = await api("GET", `/api/messages/${id}/draft`);
    await openCompose("draft", d);
  } catch (err) { status(err.message, true); }
}

function markComposeDirty() { composeDirty = true; }
composeEd.root().addEventListener("input", markComposeDirty);
$("#compose-form").addEventListener("input", markComposeDirty);
setInterval(() => {
  if ($("#compose").open && composeDirty && !draftSaving && composeHasContent()) saveDraft(true);
}, 30000);
$("#draft-save").addEventListener("click", async () => {
  if (!composeHasContent()) { status("Der Entwurf ist leer.", true); return; }
  if (await saveDraft(false)) {
    $("#compose").close();
    status("Als Entwurf gespeichert – zu finden im Ordner „Entwürfe“");
  }
});
// Esc schließt das Fenster – Geschriebenes bleibt als Entwurf erhalten
$("#compose").addEventListener("cancel", async (e) => {
  e.preventDefault();
  if (composeDirty && composeHasContent()) {
    if (!(await saveDraft(false))) return;
    status("Als Entwurf gespeichert – zu finden im Ordner „Entwürfe“");
  }
  $("#compose").close();
});

// --- Signatur im Text (wie Outlook) ----------------------------------------------------
// Die Signatur steht zwischen eigenem Text und Zitat und lässt sich dort ändern
// (wie in Outlook). Beim Senden prüft der Server sie und setzt sie an dieser Stelle
// ein. Eine erzwungene Firmensignatur ist im Text nicht änderbar.
const SIG_SLOT = '<div class="hm-sig-slot"><br></div>';
const sigCache = new Map();
function signatureInfo(identId) {
  if (!sigCache.has(identId)) {
    sigCache.set(identId, api("GET", `/api/identities/${identId}/signature`)
      .then((r) => ({ html: r.html || "", locked: !!r.locked })).catch(() => ({ html: "", locked: false })));
  }
  return sigCache.get(identId);
}
async function signatureHTML(identId) {
  return (await signatureInfo(identId)).html;
}

let composeSigIdent = 0; // 0 = Signatur des Absenders, sonst die eines anderen Absenders
let composeSigDraft = ""; // im Entwurf gespeicherte, geänderte Signatur

function sigBlock(html, locked) {
  const sig = h("div", locked
    ? { class: "hm-sig", contenteditable: "false", title: "Firmensignatur – wird beim Senden eingesetzt" }
    : { class: "hm-sig", title: "Signatur – im Text änderbar, Rechtsklick: andere Signatur" });
  // vom Server bereinigt (gleiche Regeln wie beim Versand)
  sig.innerHTML = html;
  return sig;
}

async function placeSignature() {
  const root = composeEd.root();
  const id = composeSigIdent || +$("#compose-form").identityId.value;
  const info = id ? await signatureInfo(id) : { html: "", locked: false };
  const html = (!info.locked && composeSigDraft) || info.html;
  composeSigDraft = "";
  const slot = root.querySelector(".hm-sig, .hm-sig-slot");
  if (!slot) return;
  if (!html) { slot.replaceWith(h("div", {}, h("br"))); return; }
  slot.replaceWith(sigBlock(html, info.locked));
}

// Geänderte Signatur zum Senden (leer = nicht änderbar). Teilt man die Signatur
// mit Enter, kann sie in mehreren Blöcken stehen.
function composeSigHTML() {
  const sigs = [...composeEd.root().querySelectorAll(".hm-sig")];
  if (!sigs.length || !sigs[0].isContentEditable) return "";
  return sigs.map((x) => x.innerHTML).join("");
}

// Klick auf eine nicht änderbare Signatur: Schreibmarke ans Ende der Zeile davor –
// sonst landen Tastendrücke im gesperrten Block und gehen verloren
composeEd.root().addEventListener("click", (e) => {
  const sig = e.target.closest?.(".hm-sig");
  if (!sig || sig.isContentEditable) return;
  let prev = sig.previousElementSibling;
  if (!prev) { prev = h("div", {}, h("br")); sig.before(prev); }
  const r = document.createRange();
  r.selectNodeContents(prev);
  r.collapse(!prev.textContent);
  composeEd.editor.setSelection(r);
  composeEd.editor.focus();
});

// HTML zum Senden: Signatur durch die Marke ersetzen (der Server setzt die echte ein)
function composeSendHTML() {
  const root = composeEd.root().cloneNode(true);
  root.querySelector(".squire-image-resize-container")?.remove();
  const sigs = [...root.querySelectorAll(".hm-sig")];
  // ganz geleert = entfernt
  const empty = sigs.length && !sigs.some((x) => x.textContent.trim() || x.querySelector("img"));
  sigs.slice(1).forEach((x) => x.remove());
  if (empty) sigs[0].replaceWith(h("div", {}, h("br")));
  else sigs[0]?.replaceWith(Object.assign(document.createElement("div"), { textContent: "[[hm-signatur]]" }));
  root.querySelector(".hm-sig-slot")?.remove();
  return root.innerHTML;
}

// --- Anhänge beim Verfassen ------------------------------------------------------------
const ATTACH_MAX = 25 * 1024 * 1024;
let composeFiles = []; // { name, size, data (Base64) }
let composeFwd = null; // Weiterleiten: { id, atts: [{ index, filename, size, on }] }
let attachHintOff = false;

function attachTotal() {
  return composeFiles.reduce((n, x) => n + x.size, 0) + (composeFwd?.atts || []).filter((a) => a.on).reduce((n, a) => n + (a.size || 0), 0);
}

function renderComposeFiles() {
  const box = $("#compose-atts");
  const chip = (name, size, remove) => h("span", { class: "att-chip" }, icon("clip"), h("span", { class: "att-name" }, name),
    h("small", {}, fmtSize(size)), h("button", { type: "button", class: "ghost", title: "Entfernen", "aria-label": `${name} entfernen`, onclick: remove }, "×"));
  const chips = [
    ...(composeFwd?.atts || []).filter((a) => a.on).map((a) => chip(a.filename, a.size, () => { a.on = false; renderComposeFiles(); })),
    ...composeFiles.map((x, i) => chip(x.name, x.size, () => { composeFiles.splice(i, 1); renderComposeFiles(); })),
  ];
  box.replaceChildren(...chips, ...(chips.length > 1 ? [h("small", { class: "hint" }, `zusammen ${fmtSize(attachTotal())}`)] : []));
  box.hidden = !chips.length;
  composeDirty = true; // beim Öffnen setzt openCompose das danach zurück
  checkAttachHint();
}

function readBase64(file) {
  return new Promise((ok, fail) => {
    const r = new FileReader();
    r.onload = () => ok(String(r.result).split(",")[1] || "");
    r.onerror = () => fail(new Error(`„${file.name}“ konnte nicht gelesen werden.`));
    r.readAsDataURL(file);
  });
}

async function addComposeFiles(list) {
  for (const file of list) {
    if (!file.size) { status(`„${file.name}“ ist leer oder ein Ordner.`, true); continue; }
    if (attachTotal() + file.size > ATTACH_MAX) { status("Anhänge zusammen höchstens 25 MB.", true); break; }
    try { composeFiles.push({ name: file.name, size: file.size, data: await readBase64(file) }); } catch (err) { status(err.message, true); }
  }
  renderComposeFiles();
}

// Hinweis wie in Thunderbird: Text erwähnt einen Anhang, es ist aber keiner dabei
const ATTACH_WORDS = /\b(anbei|im anhang|in der anlage|als anlage|angehängt|anhängend|beigefügt|beiliegend|attached|attachment|enclosed)\b/i;
function composeOwnText() {
  const d = document.createElement("div");
  d.innerHTML = composeOwnHTML();
  return d.innerText || d.textContent || "";
}
function attachWord() {
  const m = composeOwnText().match(ATTACH_WORDS);
  return m ? m[1] : "";
}
function checkAttachHint() {
  const word = !attachHintOff && !composeFiles.length && !(composeFwd?.atts || []).some((a) => a.on) ? attachWord() : "";
  $("#attach-hint").hidden = !word;
  if (word) $("#attach-hint span").textContent = `Anhang vergessen? Im Text steht „${word}“.`;
}
let attachHintTimer;
composeEd.root().addEventListener("input", () => { clearTimeout(attachHintTimer); attachHintTimer = setTimeout(checkAttachHint, 600); });
$("#attach-btn").addEventListener("click", () => $("#attach-input").click());
$("#attach-hint-btn").addEventListener("click", () => $("#attach-input").click());
$("#attach-hint-no").addEventListener("click", () => { attachHintOff = true; checkAttachHint(); });
$("#attach-input").addEventListener("change", (e) => { addComposeFiles([...e.target.files]); e.target.value = ""; });
// Dateien auf das Fenster ziehen (Bilder direkt in den Text gehen weiter in den Editor)
$("#compose").addEventListener("dragover", (e) => { if (e.dataTransfer?.types.includes("Files")) e.preventDefault(); });
$("#compose").addEventListener("drop", (e) => {
  let files = [...(e.dataTransfer?.files || [])];
  // Bilder in den Text zieht der Editor selbst ein; andere Dateien werden Anhänge
  if (e.target.closest(".rte-area")) files = files.filter((f) => !f.type.startsWith("image/"));
  if (!files.length) return;
  e.preventDefault();
  addComposeFiles(files);
});

function showCc(on) {
  $("#cc-row").hidden = !on;
  $("#bcc-row").hidden = !on;
  $("#cc-toggle").hidden = on;
}
$("#cc-toggle").addEventListener("click", (e) => { e.preventDefault(); showCc(true); $("#compose-form").cc.focus(); });

$("#compose-btn").addEventListener("click", () => openCompose(null));
$("#compose-cancel").addEventListener("click", async () => {
  const saved = composeDraftId || composeDraftMsg;
  if (saved) {
    if (!confirm("Entwurf löschen?\n\nEr wird auch aus dem Ordner „Entwürfe“ entfernt.")) return;
    await draftSaving;
    try {
      await api("POST", "/api/drafts/delete", { draftId: composeDraftId, draftMessageId: composeDraftMsg });
      if (composeDraftMsg) removeFromList(composeDraftMsg);
      draftsChanged();
      status("Entwurf gelöscht");
    } catch (err) { status(err.message, true); return; }
  } else if ((composeOwnText().trim().length > 20 || composeFiles.length) && !confirm("Entwurf verwerfen?")) return;
  $("#compose").close();
});
$("#compose-form").identityId.addEventListener("change", () => { composeSigIdent = 0; placeSignature(); });

// Signatur wechseln (Rechtsklick im Text oder auf die Signatur)
async function switchSignature(identId) {
  const root = composeEd.root();
  const info = identId === -1 ? { html: "", locked: false } : await signatureInfo(identId);
  const html = info.html;
  let el = root.querySelector(".hm-sig, .hm-sig-slot");
  if (!el) { // Signatur war entfernt: an der Schreibmarke bzw. vor dem Zitat einsetzen
    const quote = root.querySelector(".hm-quote-head, .hm-fwd-head");
    el = document.createRange().createContextualFragment(SIG_SLOT).firstChild;
    quote ? quote.before(el) : root.append(el);
  }
  if (identId === -1) { el.replaceWith(h("div", {}, h("br"))); composeDirty = true; return; }
  composeSigIdent = identId === +$("#compose-form").identityId.value ? 0 : identId;
  el.replaceWith(sigBlock(html, info.locked));
  composeDirty = true;
}

// Signaturen zur Auswahl: alle erlaubten Absender, gleiche Signaturen nur einmal
async function signatureChoices() {
  const cur = composeSigIdent || +$("#compose-form").identityId.value;
  const list = await Promise.all(state.identities.map(async (i) => ({ i, html: await signatureHTML(i.id) })));
  const seen = new Map();
  for (const x of list) {
    if (!x.html) continue;
    if (!seen.has(x.html) || x.i.id === cur) seen.set(x.html, x);
  }
  return { cur, list: [...seen.values()] };
}

async function signatureMenuItems() {
  const { cur, list } = await signatureChoices();
  const hasSig = !!composeEd.root().querySelector(".hm-sig");
  const label = (i) => `${i.name} <${i.email}>`;
  const items = list.map((x) => ctxItem(label(x.i), () => switchSignature(x.i.id),
    { checked: hasSig && list.find((y) => y.i.id === cur)?.html === x.html }));
  if (hasSig) items.push(ctxSep, ctxItem("Signatur entfernen", () => switchSignature(-1)));
  return items;
}

composeEd.root().addEventListener("contextmenu", async (e) => {
  const sig = e.target.closest?.(".hm-sig");
  if (!sig || e.shiftKey) return;
  // markierter Text in der Signatur: normales Menü (Formatierung, Link …)
  const sel = getSelection();
  if (!sel.isCollapsed && sig.contains(sel.anchorNode)) return;
  e.preventDefault();
  e.stopImmediatePropagation();
  const items = await signatureMenuItems();
  showCtxMenu(items.length ? items : [ctxItem("Keine weiteren Signaturen", () => {})], e.clientX, e.clientY, "Andere Signatur wählen");
}, true);

// Zusätzliche Einträge im Kontextmenü des Antwortfensters: Vorlagen und Signatur
composeEd.ctxExtra = async () => {
  const groups = new Map();
  for (const t of state.templates || []) {
    const c = t.category || "Allgemein";
    if (!groups.has(c)) groups.set(c, []);
    groups.get(c).push(t);
  }
  const tpl = [];
  for (const [c, ts] of groups) {
    if (groups.size > 1) tpl.push({ head: c });
    for (const t of ts) tpl.push(ctxItem(t.name + (t.shared ? "" : " (nur für mich)"), () => insertTemplate(t.id)));
  }
  const sig = await signatureMenuItems();
  return [
    ctxSep,
    tpl.length ? ctxItem("Vorlage einfügen …", null, { sub: tpl }) : null,
    sig.length ? ctxItem("Signatur …", null, { sub: sig }) : null,
  ];
};
$("#compose").addEventListener("close", stopPresence);
$("#compose-form").addEventListener("submit", async (e) => {
  e.preventDefault();
  const f = e.target;
  const btn = f.querySelector("button[type=submit]");
  const gaps = (composeEd.text().match(/\[bitte prüfen/gi) || []).length;
  if (gaps && !confirm(`Im Text ${gaps === 1 ? "steht noch eine Stelle" : `stehen noch ${gaps} Stellen`} „[bitte prüfen: …]“ aus dem KI-Vorschlag. Trotzdem senden?`)) return;
  const word = attachTotal() ? "" : attachWord();
  if (word && !attachHintOff && !confirm(`Im Text steht „${word}“, aber es ist keine Datei angehängt.\n\nTrotzdem ohne Anhang senden?`)) return;
  btn.disabled = true;
  btn.textContent = "Wird gesendet …";
  try {
    await draftSaving; // laufendes Zwischenspeichern abwarten, sonst bliebe ein Entwurf übrig
    const fromDraft = composeDraftMsg;
    const res = await api("POST", "/api/send", composePayload());
    composeDirty = false;
    $("#compose").close();
    if (fromDraft) removeFromList(fromDraft);
    draftsChanged();
    status(res.warning || "Nachricht gesendet", !!res.warning);
    if (composeReplyTo) {
      const m = state.messages.find((x) => x.id === composeReplyTo);
      if (m) { m.answered = true; renderList(); }
    }
  } catch (err) {
    $("#compose-error").textContent = err.message;
    $("#compose-error").hidden = false;
  } finally {
    btn.disabled = false;
    btn.textContent = "Senden";
  }
});

// --- Identitäten (Admin) --------------------------------------------------------------
let companySigForce = false;
async function openIdentities() {
  const [all, company, accounts] = await Promise.all([
    api("GET", "/api/identities?all=1"), api("GET", "/api/admin/signature"), api("GET", "/api/admin/accounts")]);
  fillCompanySig(company);
  const f = $("#identity-form");
  // Absender gibt es hier nur für Firmenpostfächer – eigene Postfächer verwaltet jeder selbst
  f.accountId.replaceChildren(...accounts.accounts.map((a) => h("option", { value: a.id }, a.name)));
  $("#identity-list").replaceChildren(...all.map((i) => h("li", {},
    h("span", {}, `${i.name} <${i.email}>`, i.isDefault ? " – Standard" : ""),
    h("button", { class: "ghost", onclick: () => fillIdentity(i) }, "Bearbeiten"),
    h("button", { class: "ghost danger", onclick: () => deleteIdentity(i) }, "Löschen"))));
  if (!all.length) $("#identity-list").append(h("li", {}, h("span", {}, "Noch keine Absender angelegt.")));
  fillIdentity(null);
  if (!accounts.accounts.length) $("#identity-list").replaceChildren(h("li", {}, h("span", { class: "hint" }, "Zuerst unter „Postfächer“ ein Postfach anlegen.")));
}

function fillCompanySig(c) {
  const f = $("#company-sig-form");
  companySig.set(c.html);
  f.force.checked = c.force;
  companySigForce = c.force;
  $("#sig-company-hint").textContent = c.force
    ? "Achtung: Die Firmensignatur ist erzwungen – diese Signatur wird im Moment nicht verwendet."
    : c.html ? "Leer lassen = Firmensignatur." : "";
  $("#company-sig-preview").hidden = true;
  showErr("#company-sig-error", null);
}

async function saveCompanySig() {
  showErr("#company-sig-error", null);
  try {
    const c = await api("POST", "/api/admin/signature", { html: companySig.get(), force: $("#company-sig-form").force.checked });
    fillCompanySig(c);
    return c;
  } catch (err) { showErr("#company-sig-error", err); return null; }
}
$("#company-sig-form").addEventListener("submit", async (e) => {
  e.preventDefault();
  const c = await saveCompanySig();
  if (c) status(c.html ? "Firmensignatur gespeichert" : "Firmensignatur entfernt");
});
// Die Vorschau zeigt den gespeicherten Stand – daher vorher speichern
$("#company-sig-preview-btn").addEventListener("click", async () => {
  if (!(await saveCompanySig())) return;
  const fr = $("#company-sig-preview");
  fr.hidden = false;
  fr.src = "/api/admin/signature/preview?t=" + Date.now();
});

function fillIdentity(i) {
  const f = $("#identity-form");
  f.reset();
  f.id.value = i ? i.id : "";
  if (i) {
    f.accountId.value = i.accountId;
    f.name.value = i.name;
    f.email.value = i.email;
    f.replyTo.value = i.replyTo;
    f.isDefault.checked = i.isDefault;
  }
  // Neue Absender ohne eigene Signatur – dann gilt die Firmensignatur
  setSigHTML(i ? i.signatureHtml : "");
  $("#identity-error").hidden = true;
}

async function deleteIdentity(i) {
  if (!confirm(`Absender „${i.name}“ löschen?`)) return;
  await api("DELETE", `/api/identities/${i.id}`);
  state.identities = await api("GET", "/api/identities");
  openIdentities();
}

$("#identity-new").addEventListener("click", () => fillIdentity(null));
$("#identity-form").addEventListener("submit", async (e) => {
  e.preventDefault();
  const f = e.target;
  try {
    await api("POST", "/api/identities", {
      id: +f.id.value || 0, accountId: +f.accountId.value, name: f.name.value, email: f.email.value,
      replyTo: f.replyTo.value, signatureHtml: getSigHTML(), isDefault: f.isDefault.checked,
    });
    state.identities = await api("GET", "/api/identities");
    openIdentities();
    status("Absender gespeichert");
  } catch (err) {
    $("#identity-error").textContent = err.message;
    $("#identity-error").hidden = false;
  }
});


// --- Interne Kommunikation (Team-Chat pro Mail) --------------------------------------------
// Kommentare sind nur für Kollegen sichtbar und werden NIE an den Gast gesendet.

function noteLabel(kind) {
  return { mention: "Erwähnt – ", assign: "Zugewiesen – " }[kind] || "";
}

async function refreshMyCounts() {
  try { state.counts = await api("GET", "/api/counts"); } catch (_) { /* egal */ }
}

function teamPanel(m) {
  const input = h("textarea", {
    id: "team-input", rows: "2", maxlength: "5000",
    placeholder: "Interne Notiz an Kollegen … (@name erwähnt jemanden · Enter = senden, Umschalt+Enter = neue Zeile)",
    onkeydown: (e) => {
      if (mentionKeys(e)) return;
      if (e.key === "Enter" && !e.shiftKey) { e.preventDefault(); sendComment(m.id); }
    },
    oninput: () => updateMentionPopup(),
  });
  const assignSel = h("select", { id: "team-assign", title: "Zuständig", onchange: (e) => assign(m.id, +e.target.value, "offen") },
    h("option", { value: "0" }, "– niemand zuständig –"),
    state.users.map((u) => h("option", { value: u.id }, u.id === state.me.id ? `${u.displayName} (ich)` : u.displayName)));
  // Eingeklappt, bis feststeht, ob es Notizen gibt (siehe renderTeam)
  return h("section", { class: "team collapsed", id: "team-panel" },
    h("div", {
      class: "team-head", role: "button", tabindex: "0", "aria-expanded": "false", title: "Ein-/ausklappen",
      onclick: () => toggleTeam(), onkeydown: (e) => (e.key === "Enter" || e.key === " ") && (e.preventDefault(), toggleTeam()),
    },
      icon("chev", "chev"),
      h("span", { class: "team-title" }, "Interne Notizen"),
      h("span", { id: "team-sum", class: "team-sum" }),
      h("span", { class: "spacer" })),
    h("div", { class: "team-tools" },
      h("label", { class: "inline" }, "Zuständig", assignSel),
      h("button", { id: "team-status", onclick: () => toggleDone(m.id) }, "Erledigt"),
      h("span", { class: "hint" }, "Nur für Mitarbeiter sichtbar – wird nie an den Gast gesendet")),
    h("ul", { id: "team-comments", class: "team-comments" }, h("li", { class: "hint" }, "Wird geladen …")),
    h("div", { class: "team-input" }, input, h("ul", { id: "mention-popup", class: "mention-popup", hidden: true }),
      h("button", { class: "primary", onclick: () => sendComment(m.id) }, "Senden")));
}

async function loadTeam(msgId) {
  try {
    const t = await api("GET", `/api/messages/${msgId}/team`);
    if (state.selectedId !== msgId || t.personal) return;
    t.msgId = msgId;
    state.team = t;
    renderTeam(t);
    refreshMyCounts().then(renderFolders);
  } catch (_) { /* Panel bleibt leer */ }
}

function toggleTeam(open) {
  const p = $("#team-panel");
  if (!p) return;
  const collapsed = open === undefined ? !p.classList.contains("collapsed") : !open;
  p.classList.toggle("collapsed", collapsed);
  p.querySelector(".team-head").setAttribute("aria-expanded", String(!collapsed));
  if (!collapsed) {
    const list = $("#team-comments");
    list.scrollTop = list.scrollHeight;
  }
}

// Aufgeklappt wird automatisch nur, wenn es zu dieser Mail Notizen gibt –
// danach entscheidet der Benutzer (auch beim Aktualisieren alle 15 s).
let teamShownFor = 0, teamShownCount = 0;

function renderTeam(t) {
  const list = $("#team-comments");
  if (!list) return;
  const older = t.threadComments || [];
  const total = t.comments.length + older.length;
  if (teamShownFor !== t.msgId) {
    teamShownFor = t.msgId;
    toggleTeam(total > 0);
  } else if (total > teamShownCount) {
    toggleTeam(true); // neue Notiz eines Kollegen
  }
  teamShownCount = total;
  const sum = [];
  if (t.comments.length) sum.push(t.comments.length === 1 ? "1 Notiz" : `${t.comments.length} Notizen`);
  if (older.length) sum.push(`${older.length} aus dem Verlauf`);
  if (t.assignment?.name) sum.push((t.assignment.status === "erledigt" ? "erledigt von " : "zuständig: ") + t.assignment.name);
  $("#team-sum").textContent = sum.length ? "· " + sum.join(" · ") : "· keine";
  const atBottom = list.scrollHeight - list.scrollTop - list.clientHeight < 40;
  const items = t.comments.map((c) => h("li", { class: "bubble" + (c.userId === state.me.id ? " mine" : "") },
    h("div", { class: "bubble-head" }, h("b", {}, c.author), " · ", fmtStamp(c.createdAt),
      c.userId === state.me.id || state.me.role === "admin"
        ? h("button", { class: "linkish", title: "Löschen", onclick: () => deleteComment(c.id) }, "×") : null),
    h("div", { class: "bubble-body" }, renderMentions(c.body))));
  // Notizen zu früheren/späteren Mails desselben Gesprächs (auch aus anderen Ordnern) oben, als Kontext
  if (older.length) {
    items.unshift(...older.map((c) => h("li", { class: "bubble older" + (c.userId === state.me.id ? " mine" : "") },
      h("div", { class: "bubble-head" }, h("b", {}, c.author), " · ", fmtStamp(c.createdAt), " · zu ",
        h("button", { class: "linkish ref", title: "Diese Mail öffnen", onclick: () => openMessage(c.messageId) },
          `„${c.subject || "(kein Betreff)"}“ vom ${fmtDate(c.mailDate, false)}`)),
      h("div", { class: "bubble-body" }, renderMentions(c.body)))),
    h("li", { class: "older-sep" }, t.comments.length ? "Zu dieser Mail" : "Zu dieser Mail noch keine Notiz"));
  }
  if (!items.length) items.push(h("li", { class: "hint" }, "Noch keine internen Notizen. Schreib z. B. „@max kannst du das Angebot übernehmen?“"));
  list.replaceChildren(...items);
  if (atBottom || t._fresh) list.scrollTop = list.scrollHeight;
  const a = t.assignment;
  $("#team-assign").value = a && a.userId ? a.userId : 0;
  const done = a && a.status === "erledigt";
  const btn = $("#team-status");
  btn.textContent = done ? "Wieder öffnen" : "Erledigt";
  btn.classList.toggle("done", !!done);
  const col = $("#collision");
  if (col) {
    col.hidden = !t.replying.length;
    col.textContent = t.replying.length ? `${t.replying.join(", ")} ${t.replying.length > 1 ? "antworten" : "antwortet"} gerade auf diese Mail` : "";
  }
}

// @erwähnungen hervorheben – ohne innerHTML
function renderMentions(text) {
  const out = [];
  let last = 0;
  for (const m of text.matchAll(/@([\p{L}0-9._-]+)/gu)) {
    out.push(text.slice(last, m.index));
    const known = state.users.some((u) => u.username === m[1].toLowerCase());
    out.push(known ? h("span", { class: "mention" }, m[0]) : m[0]);
    last = m.index + m[0].length;
  }
  out.push(text.slice(last));
  return out;
}

async function sendComment(msgId) {
  const input = $("#team-input");
  const body = input.value.trim();
  if (!body) return;
  input.disabled = true;
  try {
    const t = await api("POST", `/api/messages/${msgId}/comments`, { body });
    input.value = "";
    t.msgId = msgId;
    t._fresh = true;
    state.team = t;
    renderTeam(t);
    bumpListTeam(msgId, t);
  } catch (err) { status(err.message, true); }
  input.disabled = false;
  input.focus();
}

async function deleteComment(id) {
  if (!confirm("Notiz löschen?")) return;
  try {
    await api("DELETE", `/api/comments/${id}`);
    loadTeam(state.selectedId);
  } catch (err) { status(err.message, true); }
}

async function assign(msgId, userId, statusValue) {
  try {
    const t = await api("POST", `/api/messages/${msgId}/assign`, { userId, status: statusValue });
    t.msgId = msgId;
    state.team = t;
    renderTeam(t);
    bumpListTeam(msgId, t);
    const u = state.users.find((x) => x.id === userId);
    status(statusValue === "erledigt" ? "Als erledigt markiert" : u ? `Zugewiesen an ${u.displayName}` : "Zuweisung entfernt");
    refreshMyCounts().then(renderFolders);
  } catch (err) { status(err.message, true); }
}

function toggleDone(msgId) {
  const a = state.team?.assignment;
  const done = a && a.status === "erledigt";
  assign(msgId, a?.userId || 0, done ? "offen" : "erledigt");
}

// Liste sofort aktualisieren (Notiz-Zähler, Zuständiger)
function bumpListTeam(msgId, t) {
  const m = state.messages.find((x) => x.id === msgId);
  if (!m) return;
  m.comments = t.comments.length;
  m.assignee = t.assignment?.name || "";
  m.assigneeId = t.assignment?.userId || 0;
  m.status = t.assignment?.status || "";
  renderList();
}

// --- @-Vorschläge beim Tippen ---
let mentionIdx = 0;
function currentMention() {
  const input = $("#team-input");
  const before = input.value.slice(0, input.selectionStart);
  const m = before.match(/@([\p{L}0-9._-]*)$/u);
  return m ? m[1].toLowerCase() : null;
}

function updateMentionPopup() {
  const pop = $("#mention-popup");
  const q = currentMention();
  const hits = q === null ? [] : state.users.filter((u) => u.id !== state.me.id &&
    (u.username.startsWith(q) || u.displayName.toLowerCase().includes(q))).slice(0, 6);
  pop.hidden = !hits.length;
  mentionIdx = Math.min(mentionIdx, Math.max(0, hits.length - 1));
  pop.replaceChildren(...hits.map((u, i) => h("li", {
    class: i === mentionIdx ? "active" : "", "data-user": u.username,
    onmousedown: (e) => { e.preventDefault(); insertMention(u.username); },
  }, h("b", {}, u.displayName), ` @${u.username}`, u.position ? ` · ${u.position}` : "")));
}

function mentionKeys(e) {
  const pop = $("#mention-popup");
  if (pop.hidden) return false;
  const items = pop.querySelectorAll("li");
  if (e.key === "ArrowDown" || e.key === "ArrowUp") {
    mentionIdx = (mentionIdx + (e.key === "ArrowDown" ? 1 : items.length - 1)) % items.length;
    updateMentionPopup();
  } else if (e.key === "Enter" || e.key === "Tab") {
    insertMention(items[mentionIdx].dataset.user);
  } else if (e.key === "Escape") {
    pop.hidden = true;
  } else {
    return false;
  }
  e.preventDefault();
  return true;
}

function insertMention(username) {
  const input = $("#team-input");
  const pos = input.selectionStart;
  const before = input.value.slice(0, pos).replace(/@([\p{L}0-9._-]*)$/u, "@" + username + " ");
  input.value = before + input.value.slice(pos);
  input.setSelectionRange(before.length, before.length);
  $("#mention-popup").hidden = true;
  mentionIdx = 0;
  input.focus();
}

// --- Kollisionswarnung: „Anna antwortet gerade“ ---
let presenceTimer = null, presenceMsg = 0;
async function pingPresence() {
  try {
    const r = await api("POST", `/api/messages/${presenceMsg}/presence`, { replying: true });
    const w = $("#compose-warning");
    w.hidden = !r.replying.length;
    w.textContent = r.replying.length ? `${r.replying.join(", ")} antwortet ebenfalls gerade!` : "";
  } catch (_) { /* egal */ }
}
function startPresence(msgId) {
  stopPresence();
  presenceMsg = msgId;
  pingPresence();
  presenceTimer = setInterval(pingPresence, 60000);
}
function stopPresence() {
  if (!presenceMsg) return;
  clearInterval(presenceTimer);
  api("POST", `/api/messages/${presenceMsg}/presence`, { replying: false }).catch(() => {});
  presenceMsg = 0;
}

// --- Vorlagen --------------------------------------------------------------------------------
function fillTemplateSelect() {
  const sel = $("#tpl-select");
  const groups = new Map();
  for (const t of state.templates) {
    const c = t.category || "Allgemein";
    if (!groups.has(c)) groups.set(c, []);
    groups.get(c).push(t);
  }
  sel.replaceChildren(h("option", { value: "" }, "Vorlage einfügen …"),
    ...[...groups].map(([c, ts]) => h("optgroup", { label: c }, ts.map((t) => h("option", { value: t.id }, t.name + (t.shared ? "" : " (nur für mich)"))))));
}

function autoPlaceholders() {
  const m = state.current?.message;
  const replying = composeReplyTo && m;
  const gast = replying ? (m.fromName || "") : "";
  return {
    gast, gast_email: replying ? m.fromAddr : "",
    gast_vorname: gast.split(/\s+/)[0] || "", gast_nachname: gast.split(/\s+/).slice(1).join(" "),
    name: state.me.displayName, position: state.me.position || "", telefon: state.me.phone || "",
    datum: deDate(new Date()), betreff: replying ? m.subject : "",
  };
}

const placeholderLabels = {
  anreise: "Anreise", abreise: "Abreise", personen: "Personen", zimmer: "Zimmer", zimmerkategorie: "Zimmerkategorie",
  preis: "Preis", naechte: "Nächte", anlass: "Anlass", uhrzeit: "Uhrzeit", option_bis: "Option bis",
};

function deDate(d) {
  return d.toLocaleDateString("de-DE", { day: "2-digit", month: "2-digit", year: "numeric" });
}

function fillTemplate(text, values) {
  return text.replace(/\{\{\s*([\p{L}0-9_]+)\s*\}\}/gu, (all, k) => (k in values ? values[k] : all));
}
// wie fillTemplate, aber für HTML: eingesetzte Werte werden maskiert, Zeilenumbrüche bleiben erhalten
function fillTemplateHTML(html, values) {
  return html.replace(/\{\{\s*([\p{L}0-9_]+)\s*\}\}/gu, (all, k) => (k in values ? escapeHTML(values[k]).replace(/\n/g, "<br>") : all));
}

// Fragt alle Platzhalter ab, die nicht automatisch gefüllt werden können.
function askPlaceholders(names) {
  return new Promise((resolve) => {
    const dlg = $("#placeholders-dlg");
    const fields = $("#placeholder-fields");
    fields.replaceChildren(...names.map((n) => h("label", {}, placeholderLabels[n] || n.replace(/_/g, " "),
      h("input", { name: n, type: /datum|anreise|abreise|option_bis/.test(n) ? "date" : "text" }))));
    const form = $("#placeholders-form");
    const done = (vals) => { form.onsubmit = null; $("#placeholders-cancel").onclick = null; dlg.close(); resolve(vals); };
    form.onsubmit = (e) => {
      e.preventDefault();
      const vals = {};
      for (const n of names) {
        let v = form.elements[n].value;
        if (form.elements[n].type === "date" && v) v = deDate(new Date(v + "T00:00"));
        vals[n] = v;
      }
      done(vals);
    };
    $("#placeholders-cancel").onclick = () => done(null);
    dlg.showModal();
    fields.querySelector("input")?.focus();
  });
}

async function insertTemplate(id) {
  const t = state.templates.find((x) => x.id === id);
  if (!t) return;
  const values = autoPlaceholders();
  const missing = [...new Set([...(t.subject + " " + t.body).matchAll(/\{\{\s*([\p{L}0-9_]+)\s*\}\}/gu)].map((m) => m[1]))]
    .filter((k) => !(k in values) || values[k] === "");
  if (missing.length) {
    const extra = await askPlaceholders(missing);
    if (!extra) return;
    Object.assign(values, extra);
  }
  const f = $("#compose-form");
  composeEd.insertHTML(t.bodyHtml ? fillTemplateHTML(t.bodyHtml, values) : textToHTML(fillTemplate(t.body, values)));
  if (t.subject && (!f.subject.value || /^(AW|WG): *$/.test(f.subject.value))) f.subject.value = fillTemplate(t.subject, values);
  composeEd.focus();
  api("POST", `/api/templates/${id}/used`).catch(() => {});
}

$("#tpl-select").addEventListener("change", (e) => {
  const id = +e.target.value;
  e.target.value = "";
  if (id) insertTemplate(id);
});

$("#tpl-save-from-compose").addEventListener("click", () => {
  const f = $("#compose-form");
  const bodyHtml = composeOwnHTML();
  const body = ""; // Textfassung erzeugt der Server aus dem HTML
  // Entwurf bleibt erhalten: Dialog nur ausblenden, über „Zurück zur E-Mail“ geht es weiter
  $("#compose").close();
  state.composeSuspended = true;
  openSettings("vorlagen", { id: 0, name: "", category: "", subject: f.subject.value.replace(/^(AW|WG): */, ""), body, bodyHtml });
});

async function openTemplates(prefill) {
  state.templates = await api("GET", "/api/templates");
  renderTemplateList();
  fillTemplateForm(prefill || null);
}

function canEditTemplate(t) {
  return !t.createdBy || t.createdBy === state.me.id || state.me.role === "admin";
}

function renderTemplateList() {
  const groups = new Map();
  for (const t of state.templates) {
    const c = t.category || "Allgemein";
    if (!groups.has(c)) groups.set(c, []);
    groups.get(c).push(t);
  }
  const items = [];
  for (const [c, ts] of groups) {
    items.push(h("li", { class: "tpl-cat" }, c));
    for (const t of ts) {
      items.push(h("li", { class: "tpl-item", onclick: () => fillTemplateForm(t) },
        h("span", {}, t.name), h("small", {}, !t.shared ? "persönlich – nur für mich" : t.author ? `für alle · von ${t.author}` : "für alle")));
    }
  }
  if (!items.length) items.push(h("li", { class: "hint" }, "Noch keine Vorlagen. Rechts eine neue anlegen."));
  $("#template-list").replaceChildren(...items);
  $("#tpl-categories").replaceChildren(...[...groups.keys()].map((c) => h("option", { value: c })));
}

function fillTemplateForm(t) {
  const f = $("#template-form");
  f.reset();
  f.id.value = t?.id || "";
  if (t) {
    f.name.value = t.name;
    f.category.value = t.category;
    f.subject.value = t.subject;
  }
  f.shared.value = !t || !t.id || t.shared !== false ? "1" : "0";
  tplEd.setHTML(t ? (t.bodyHtml || textToHTML(t.body || "")) : "");
  const editable = !t || !t.id || canEditTemplate(t);
  for (const el of f.elements) if (el.name) el.readOnly = !editable;
  f.shared.disabled = !editable;
  tplEd.setReadOnly(!editable);
  f.querySelector("button[type=submit]").disabled = !editable;
  $("#template-delete").hidden = !(t && t.id && editable);
  $("#template-error").hidden = true;
}

$("#template-new").addEventListener("click", () => fillTemplateForm(null));
$("#template-delete").addEventListener("click", async () => {
  const f = $("#template-form");
  if (!confirm(`Vorlage „${f.name.value}“ löschen?`)) return;
  try {
    await api("DELETE", `/api/templates/${f.id.value}`);
    await openTemplates();
    status("Vorlage gelöscht");
  } catch (err) { status(err.message, true); }
});
$("#template-form").addEventListener("submit", async (e) => {
  e.preventDefault();
  const f = e.target;
  try {
    const t = await api("POST", "/api/templates", {
      id: +f.id.value || 0, name: f.name.value, category: f.category.value, subject: f.subject.value,
      body: tplEd.text(), bodyHtml: tplEd.getHTML(), shared: f.shared.value === "1",
    });
    await openTemplates(t);
    fillTemplateSelect();
    status("Vorlage gespeichert");
  } catch (err) {
    $("#template-error").textContent = err.message;
    $("#template-error").hidden = false;
  }
});

// --- Automatische Antworten -------------------------------------------------------------------
const DAY_NAMES = [["Mo", 1], ["Di", 2], ["Mi", 3], ["Do", 4], ["Fr", 5], ["Sa", 6], ["So", 0]];
let autoData = { accounts: [], replies: [] };

async function openAutoReplies() {
  autoData = await api("GET", "/api/autoreplies");
  $("#auto-form").hidden = true;
  const list = $("#auto-list");
  if (!autoData.accounts.length) {
    list.replaceChildren(h("p", { class: "hint" }, "Automatische Antworten für Firmenpostfächer richtet ein Administrator ein. "
      + "Für eigene Postfächer (Einstellungen → Meine Postfächer) können Sie sie hier selbst einrichten."));
    return;
  }
  list.replaceChildren(...autoData.accounts.map((acc) => {
    const reps = autoData.replies.filter((r) => r.accountId === acc.id);
    return h("section", { class: "auto-acc" },
      h("h3", {}, acc.name, h("small", {}, " " + (acc.email || "")),
        acc.active ? h("span", { class: "chip auto-on" }, `Gerade aktiv: ${acc.active}`) : null),
      reps.length ? h("ul", { class: "identity-list auto-reps" }, reps.map((r) => h("li", {},
        h("label", { class: "check", title: r.enabled ? "Ausschalten" : "Einschalten" },
          h("input", { type: "checkbox", checked: r.enabled, onchange: (e) => saveAuto({ ...autoFields(r), enabled: e.target.checked }) })),
        h("span", {}, h("b", {}, r.name), h("br"), h("small", { class: "hint" }, autoWhen(r)
          + (r.sent ? ` · ${r.sent === 1 ? "1 Absender" : r.sent + " Absender"} beantwortet` : ""))),
        h("button", { class: "ghost", onclick: () => editAuto(r) }, "Bearbeiten"),
        h("button", { class: "ghost danger", onclick: async () => {
          if (!confirm(`Automatische Antwort „${r.name}“ löschen?`)) return;
          await api("DELETE", `/api/autoreplies/${r.id}`).catch((err) => status(err.message, true));
          openAutoReplies(); refreshAutoBanner();
        } }, "Löschen")))) : h("p", { class: "hint" }, "Noch keine automatische Antwort."),
      h("div", { class: "actions left" }, h("span", { class: "hint" }, "Neu:"),
        h("button", { class: "ghost", onclick: () => editAuto(autoPreset("urlaub", acc)) }, "Urlaub"),
        h("button", { class: "ghost", onclick: () => editAuto(autoPreset("feierabend", acc)) }, "Feierabend (Mo–Fr 18–8 Uhr)"),
        h("button", { class: "ghost", onclick: () => editAuto(autoPreset("wochenende", acc)) }, "Wochenende"),
        h("button", { class: "ghost", onclick: () => editAuto(autoPreset("", acc)) }, "Leer")));
  }));
}

function autoLocal(d) { // Datum → "2027-07-01T00:00" (Ortszeit)
  const p = (n) => String(n).padStart(2, "0");
  return `${d.getFullYear()}-${p(d.getMonth() + 1)}-${p(d.getDate())}T${p(d.getHours())}:${p(d.getMinutes())}`;
}

function autoPreset(kind, acc) {
  const today = new Date(); today.setHours(0, 0, 0, 0);
  const sign = `\n\nFreundliche Grüße\n${acc.name}`;
  const base = { id: 0, accountId: acc.id, enabled: true, start: "", end: "", weekdays: 0, timeFrom: "", timeTo: "", subject: "", intervalDays: 4 };
  if (kind === "urlaub") {
    const back = new Date(today); back.setDate(back.getDate() + 14);
    return { ...base, name: "Urlaub", start: autoLocal(today), end: autoLocal(back),
      body: "Guten Tag {{gast}},\n\nvielen Dank für Ihre Nachricht. Vom {{von}} bis einschließlich {{bis}} sind wir nicht im Haus. "
        + "Ihre Mail beantworten wir danach so schnell wie möglich.\n\nIn dringenden Fällen erreichen Sie uns telefonisch unter …" + sign };
  }
  if (kind === "feierabend") {
    return { ...base, name: "Feierabend", weekdays: 0b0111110, timeFrom: "18:00", timeTo: "08:00", intervalDays: 1,
      body: "Guten Tag {{gast}},\n\nvielen Dank für Ihre Nachricht. Unser Büro ist gerade nicht besetzt – "
        + "wir melden uns am nächsten Werktag ab 8 Uhr bei Ihnen.\n\nFür Reservierungen für heute Abend rufen Sie uns gern an: …" + sign };
  }
  if (kind === "wochenende") {
    return { ...base, name: "Wochenende", weekdays: 1 | (1 << 6), intervalDays: 2,
      body: "Guten Tag {{gast}},\n\nvielen Dank für Ihre Nachricht. Am Wochenende ist unser Büro nicht besetzt – "
        + "wir melden uns am Montag bei Ihnen." + sign };
  }
  return { ...base, name: "", body: "" };
}

// autoWhen beschreibt den Zeitplan in Worten.
function autoWhen(r) {
  const parts = [];
  const fmt = (v) => {
    if (!v) return "";
    const d = new Date(v);
    const t = d.getHours() || d.getMinutes() ? `, ${v.slice(11)} Uhr` : "";
    return d.toLocaleDateString("de-DE", { day: "2-digit", month: "2-digit", year: "numeric" }) + t;
  };
  if (r.start && r.end) parts.push(`${fmt(r.start)} bis ${fmt(r.end)}`);
  else if (r.start) parts.push(`ab ${fmt(r.start)}`);
  else if (r.end) parts.push(`bis ${fmt(r.end)}`);
  if (r.weekdays) {
    const days = DAY_NAMES.filter(([, b]) => r.weekdays & (1 << b)).map(([n]) => n);
    const all = "Mo Di Mi Do Fr Sa So".split(" ");
    const idx = days.map((d) => all.indexOf(d));
    const run = idx.length > 2 && idx.every((v, i) => i === 0 || v === idx[i - 1] + 1);
    parts.push(run ? `${days[0]}–${days[days.length - 1]}` : days.join(", "));
  }
  if (r.timeFrom && r.timeTo && r.timeFrom !== r.timeTo) {
    parts.push(`${r.timeFrom}–${r.timeTo} Uhr${r.timeTo < r.timeFrom ? " (über Nacht)" : ""}`);
  } else if (r.weekdays) parts.push("ganztägig");
  if (!parts.length) return r.enabled ? "immer, bis sie ausgeschaltet wird" : "ausgeschaltet";
  return (r.enabled ? "" : "ausgeschaltet · ") + parts.join(" · ");
}

function editAuto(r) {
  const f = $("#auto-form");
  f.hidden = false;
  f.dataset.id = r.id || 0;
  $("#auto-form-title").textContent = r.id ? `„${r.name}“ bearbeiten` : "Neue automatische Antwort";
  f.accountId.replaceChildren(...autoData.accounts.map((a) => h("option", { value: a.id }, a.name)));
  f.accountId.value = r.accountId;
  f.accountId.disabled = !!r.id;
  f.name.value = r.name || "";
  f.enabled.checked = r.enabled !== false;
  f.start.value = r.start || "";
  f.end.value = r.end || "";
  f.timeFrom.value = r.timeFrom || "";
  f.timeTo.value = r.timeTo || "";
  f.subject.value = r.subject || "";
  autoEd.setHTML(r.bodyHtml || textToHTML(r.body || ""));
  f.intervalDays.value = r.intervalDays || 4;
  $("#auto-days").replaceChildren(...DAY_NAMES.map(([n, b]) => h("label", { class: "check" },
    h("input", { type: "checkbox", value: b, checked: !!(r.weekdays & (1 << b)), onchange: autoWhenPreview }), n)));
  $("#auto-error").hidden = true;
  autoWhenPreview();
  f.scrollIntoView({ behavior: "smooth", block: "start" });
  if (r.name) autoEd.focus(true); else f.name.focus({ preventScroll: true });
}

function autoFormValue() {
  const f = $("#auto-form");
  let weekdays = 0;
  for (const c of $("#auto-days").querySelectorAll("input:checked")) weekdays |= 1 << +c.value;
  let tz = "";
  try { tz = Intl.DateTimeFormat().resolvedOptions().timeZone || ""; } catch { /* alter Browser */ }
  return { id: +f.dataset.id || 0, accountId: +f.accountId.value, name: f.name.value, enabled: f.enabled.checked,
    start: f.start.value, end: f.end.value, weekdays, timeFrom: f.timeFrom.value, timeTo: f.timeTo.value, tz,
    subject: f.subject.value, body: autoEd.text(), bodyHtml: autoEd.getHTML(), intervalDays: +f.intervalDays.value || 4 };
}

function autoWhenPreview() {
  $("#auto-when").textContent = "Gilt: " + autoWhen(autoFormValue());
}

// autoFields: nur die Felder, die der Server beim Speichern annimmt
function autoFields(r) {
  const { id, accountId, name, enabled, start, end, weekdays, timeFrom, timeTo, tz, subject, body, bodyHtml, intervalDays } = r;
  return { id, accountId, name, enabled, start, end, weekdays, timeFrom, timeTo, tz, subject, body, bodyHtml, intervalDays };
}

async function saveAuto(r) {
  try {
    const res = await api("POST", "/api/autoreplies", r);
    status(r.enabled ? (res.active ? `„${r.name}“ ist jetzt aktiv` : `„${r.name}“ gespeichert – wird zum eingestellten Zeitpunkt aktiv`)
      : `„${r.name}“ ist ausgeschaltet`);
    await openAutoReplies();
    refreshAutoBanner();
    return true;
  } catch (err) {
    status(err.message, true);
    return false;
  }
}

$("#auto-form").addEventListener("input", autoWhenPreview);
$("#auto-cancel").addEventListener("click", () => { $("#auto-form").hidden = true; });
$("#auto-form").addEventListener("submit", async (e) => {
  e.preventDefault();
  $("#auto-error").hidden = true;
  const v = autoFormValue();
  try {
    const res = await api("POST", "/api/autoreplies", v);
    status(v.enabled ? (res.active ? `„${v.name}“ ist jetzt aktiv` : `„${v.name}“ gespeichert – wird zum eingestellten Zeitpunkt aktiv`)
      : `„${v.name}“ gespeichert (ausgeschaltet)`);
    await openAutoReplies();
    refreshAutoBanner();
  } catch (err) {
    $("#auto-error").textContent = err.message;
    $("#auto-error").hidden = false;
  }
});

// Hinweis über der Mailliste, solange für das Postfach eine automatische Antwort gilt
async function refreshAutoBanner() {
  const el = $("#auto-banner");
  const accId = state.accountId;
  if (!accId) { el.hidden = true; return; }
  const st = await api("GET", `/api/accounts/${accId}/autoreply`).catch(() => null);
  if (accId !== state.accountId) return;
  if (!st?.active) { el.hidden = true; return; }
  const a = st.active;
  const until = a.end ? " bis " + new Date(a.end).toLocaleString("de-DE", { day: "2-digit", month: "2-digit", hour: "2-digit", minute: "2-digit" }) : "";
  el.replaceChildren(h("span", {}, "Automatische Antwort „", h("b", {}, a.name), "“ ist aktiv" + until + "."),
    st.canEdit ? h("button", { class: "ghost", onclick: () => openSettings("autoantwort") }, "Ändern") : null);
  el.hidden = false;
}

// --- Sichere Absender ------------------------------------------------------------------------
async function openSafeSenders() {
  const list = await api("GET", "/api/safesenders");
  $("#safesender-list").replaceChildren(...list.map((x) => h("li", {},
    h("span", {}, x.pattern, h("small", {}, x.addedBy ? `  – ${x.addedBy}` : "")),
    h("button", { class: "ghost danger", onclick: async () => { await api("DELETE", `/api/safesenders/${x.id}`); openSafeSenders(); } }, "Entfernen"))));
  if (!list.length) $("#safesender-list").append(h("li", {}, h("span", { class: "hint" }, "Noch keine sicheren Absender.")));
}
$("#safesender-form").addEventListener("submit", async (e) => {
  e.preventDefault();
  $("#safesender-error").hidden = true;
  try {
    await api("POST", "/api/safesenders", { pattern: e.target.pattern.value });
    e.target.reset();
    openSafeSenders();
  } catch (err) {
    $("#safesender-error").textContent = err.message;
    $("#safesender-error").hidden = false;
  }
});

// --- Bekannte Absender (Phishing-Schutz) ----------------------------------------------------
// Die ganze Liste wird bei jeder Änderung gespeichert; der Server prüft jeden Eintrag.
const senderList = { custom: [], editing: -1 };
const splitList = (v) => v.split(/[,;\n]/).map((x) => x.trim()).filter(Boolean);

async function openSenderList() {
  const data = await api("GET", "/api/admin/senderlist");
  senderList.custom = data.custom;
  resetSenderForm();
  renderSenderList();
  $("#sender-builtin-title").textContent = `Eingebaute Liste (${data.builtin.length} Absender, nicht änderbar)`;
  $("#sender-builtin").replaceChildren(...data.builtin.map((b) => senderItem(b)));
  $("#sender-check-result").replaceChildren();
}

function senderItem(b, buttons) {
  const extra = b.keywords && b.keywords.length && !(b.keywords.length === 1 && b.keywords[0] === b.name.toLowerCase())
    ? ` · Namen: ${b.keywords.join(", ")}` : "";
  return h("li", {},
    h("span", {}, h("b", {}, b.name), h("small", {}, `  ${b.domains.join(", ")}${extra}`)),
    ...(buttons || []));
}

function renderSenderList() {
  const list = senderList.custom;
  $("#sender-list").replaceChildren(...list.map((b, i) => senderItem(b, [
    h("button", { class: "ghost", onclick: () => editSender(i) }, "Bearbeiten"),
    h("button", { class: "ghost danger", onclick: () => removeSender(i) }, "Entfernen"),
  ])));
  if (!list.length) $("#sender-list").append(h("li", {}, h("span", { class: "hint" }, "Noch keine eigenen Einträge – es gilt nur die eingebaute Liste.")));
}

function resetSenderForm() {
  senderList.editing = -1;
  $("#sender-form").reset();
  $("#sender-form-title").textContent = "Neuer Eintrag";
  $("#sender-save").textContent = "Hinzufügen";
  $("#sender-cancel").hidden = true;
  $("#sender-error").hidden = true;
}

function editSender(i) {
  const b = senderList.custom[i];
  const f = $("#sender-form");
  senderList.editing = i;
  f.name.value = b.name;
  f.domains.value = b.domains.join(", ");
  f.keywords.value = (b.keywords || []).join(", ");
  $("#sender-form-title").textContent = `„${b.name}“ bearbeiten`;
  $("#sender-save").textContent = "Speichern";
  $("#sender-cancel").hidden = false;
  $("#sender-error").hidden = true;
  f.name.focus();
}

async function saveSenderList(list, msg) {
  const data = await api("POST", "/api/admin/senderlist", { custom: list });
  senderList.custom = data.custom;
  renderSenderList();
  status(msg);
}

async function removeSender(i) {
  const b = senderList.custom[i];
  if (!confirm(`„${b.name}“ aus der Liste entfernen?`)) return;
  try {
    await saveSenderList(senderList.custom.filter((_, j) => j !== i), "Eintrag entfernt");
    resetSenderForm();
  } catch (err) { status(err.message, true); }
}

$("#sender-cancel").addEventListener("click", resetSenderForm);
$("#sender-form").addEventListener("submit", async (e) => {
  e.preventDefault();
  const f = e.target;
  const entry = { name: f.name.value.trim(), domains: splitList(f.domains.value), keywords: splitList(f.keywords.value) };
  const list = senderList.custom.slice();
  if (senderList.editing >= 0) list[senderList.editing] = entry; else list.push(entry);
  $("#sender-error").hidden = true;
  try {
    await saveSenderList(list, senderList.editing >= 0 ? "Eintrag gespeichert" : "Eintrag hinzugefügt");
    resetSenderForm();
  } catch (err) { showErr("#sender-error", err); }
});

$("#sender-check").addEventListener("submit", async (e) => {
  e.preventDefault();
  const out = $("#sender-check-result");
  try {
    const r = await api("POST", "/api/admin/senderlist/check", { from: e.target.from.value });
    const bad = r.phish >= RISK_SUSPICIOUS;
    out.replaceChildren(h("div", { class: "risk-banner " + (bad ? (r.phish >= RISK_LIKELY ? "high" : "mid") : "ok") },
      h("strong", {}, bad ? `Würde gewarnt: Phishing-Risiko ${r.phish} %` : `Unauffällig (Phishing-Risiko ${r.phish} %)`),
      (r.reasons || []).length ? h("ul", {}, r.reasons.map((x) => h("li", {}, x))) : null,
      h("p", { class: "hint" }, "Geprüft werden hier nur Name und Adresse. Bei echten Mails kommen Links, Anhänge, Text und das Urteil des Mailservers hinzu.")));
  } catch (err) {
    out.replaceChildren(h("p", { class: "error" }, err.message));
  }
});

// --- Anmeldung im Hotelnetz mit PIN ------------------------------------------------------------
const LOCAL_IDLE = [0, 5, 10, 15, 30, 60, 120];

function fillLocalForm(v) {
  const f = $("#local-form");
  const c = v.config;
  f.enabled.checked = !!c.enabled;
  f.admins.checked = !!c.admins;
  let nets = c.networks || [];
  // Vorschlag aus der eigenen Adresse (z. B. 192.168.1.40 → 192.168.1.0/24)
  const m = !nets.length && (v.clientIp || "").match(/^(192\.168\.\d+|10\.\d+\.\d+|172\.(?:1[6-9]|2\d|3[01])\.\d+)\.\d+$/);
  if (m) nets = [m[1] + ".0/24"];
  f.networks.value = nets.join("\n");
  const choices = [...new Set([...LOCAL_IDLE, c.idleMinutes || 0])].sort((a, b) => a - b);
  f.idleMinutes.replaceChildren(...choices.map((n) => h("option", { value: n }, n ? fmtMin(n) : "wie bei den übrigen Anmeldungen")));
  f.idleMinutes.value = c.enabled || c.idleMinutes ? c.idleMinutes || 0 : 15;
  $("#local-where").textContent = v.clientIp
    ? `Ihre Adresse laut HotelMail: ${v.clientIp} – ${v.isLocal ? "gehört zum Hotelnetz." : "gehört nicht zu den eingetragenen Netzen."}` +
      " Zum Prüfen einmal vom Handy ohne WLAN aufrufen: dort muss „gehört nicht dazu“ stehen."
    : "";
  showErr("#local-error", null);
}

async function openLocalLogin() {
  fillLocalForm(await api("GET", "/api/admin/locallogin"));
}

$("#local-form").addEventListener("submit", async (e) => {
  e.preventDefault();
  const f = e.target;
  const body = {
    enabled: f.enabled.checked, admins: f.admins.checked, idleMinutes: +f.idleMinutes.value,
    networks: f.networks.value.split(/[\s,;]+/).filter(Boolean),
  };
  showErr("#local-error", null);
  try {
    fillLocalForm(await api("POST", "/api/admin/locallogin", body));
    status("PIN-Anmeldung gespeichert");
  } catch (err) { showErr("#local-error", err); }
});

// --- Anmeldung über Authelia (OpenID Connect) ----------------------------------------------
async function openOIDC() {
  const v = await api("GET", "/api/admin/oidc");
  const f = $("#oidc-form");
  const c = v.config;
  for (const k of ["issuer", "publicUrl", "clientId", "button", "requiredGroup", "adminGroup"]) f[k].value = c[k] || "";
  for (const k of ["enabled", "autoCreate", "passwordLogin"]) f[k].checked = !!c[k];
  if (!f.publicUrl.value && location.protocol === "https:") f.publicUrl.value = location.origin;
  if (!f.clientId.value) f.clientId.value = "hotelmail";
  f.secret.value = "";
  $("#oidc-secret-state").textContent = v.hasSecret ? "Ein Client-Secret ist gespeichert (verschlüsselt)." : "Noch kein Client-Secret gespeichert.";
  $("#oidc-forced").textContent = v.forcedPasswordLogin ? " Im Moment ist der Notzugang aktiv: die Passwort-Anmeldung ist erlaubt." : "";
  $("#oidc-test-result").textContent = "";
  showErr("#oidc-error", null);
  oidcSnippet();
}

function oidcSnippet() {
  const f = $("#oidc-form");
  const base = (f.publicUrl.value.trim() || "https://mail.hotel.de").replace(/\/+$/, "");
  const id = f.clientId.value.trim() || "hotelmail";
  $("#oidc-snippet").textContent = [
    "identity_providers:",
    "  oidc:",
    "    clients:",
    `      - client_id: '${id}'`,
    "        client_name: 'HotelMail'",
    "        client_secret: '$pbkdf2-sha512$310000$…'   # Hash des Secrets",
    "        public: false",
    "        authorization_policy: 'two_factor'",
    "        require_pkce: true",
    "        pkce_challenge_method: 'S256'",
    "        redirect_uris:",
    `          - '${base}/api/oidc/callback'`,
    "        scopes: ['openid', 'profile', 'email', 'groups']",
    "        response_types: ['code']",
    "        grant_types: ['authorization_code']",
    "        token_endpoint_auth_method: 'client_secret_basic'",
  ].join("\n");
}
for (const n of ["publicUrl", "clientId"]) $("#oidc-form")[n].addEventListener("input", oidcSnippet);

$("#oidc-test").addEventListener("click", async () => {
  const out = $("#oidc-test-result");
  out.textContent = "Prüfe …";
  out.classList.remove("error");
  try {
    await api("POST", "/api/admin/oidc/test", { issuer: $("#oidc-form").issuer.value });
    out.textContent = "Authelia antwortet – Adresse stimmt.";
  } catch (err) {
    out.textContent = err.message;
    out.classList.add("error");
  }
});

$("#oidc-form").addEventListener("submit", async (e) => {
  e.preventDefault();
  const f = e.target;
  const body = { secret: f.secret.value };
  for (const k of ["issuer", "publicUrl", "clientId", "button", "requiredGroup", "adminGroup"]) body[k] = f[k].value;
  for (const k of ["enabled", "autoCreate", "passwordLogin"]) body[k] = f[k].checked;
  showErr("#oidc-error", null);
  try {
    await api("POST", "/api/admin/oidc", body);
    await openOIDC();
    status("Anmelde-Einstellungen gespeichert");
  } catch (err) { showErr("#oidc-error", err); }
});

// --- Mail-Archiv (Verwaltung) ------------------------------------------------------------------
let archVerifyTimer = 0;
function fmtDay(ts) { return ts ? new Date(ts * 1000).toLocaleDateString("de-DE") : "–"; }

async function openArchiveAdmin() {
  clearTimeout(archVerifyTimer);
  const d = await api("GET", "/api/admin/archive");
  if (!d.enabled) {
    $("#arch-accounts").replaceChildren(h("tr", {}, h("td", {}, "Das Archiv ist nicht eingerichtet.")));
    return;
  }
  $("#arch-dir").textContent = d.dir;
  $("#arch-progress").replaceChildren(
    h("tr", {}, h("th", {}, "Postfach"), h("th", {}, "Heruntergeladen")),
    ...(d.progress.length ? d.progress.map((p) => h("tr", {}, h("td", {}, p.name),
      h("td", {}, p.total === 0 ? "noch nicht abgeglichen" : p.done >= p.total ? `fertig (${p.total} Mails)`
        : `${p.done} von ${p.total} Mails (${Math.floor((p.done / p.total) * 100)} %)`)))
      : [h("tr", {}, h("td", { colspan: 2 }, "Keine Firmenpostfächer eingerichtet."))]));
  $("#arch-accounts").replaceChildren(
    h("tr", {}, h("th", {}, "Postfach"), h("th", {}, "Mails"), h("th", {}, "Größe"), h("th", {}, "Zeitraum")),
    ...(d.accounts.length ? d.accounts.map((a) => h("tr", {},
      h("td", {}, a.name, a.exists ? null : h("span", { class: "chip gone" }, " (in HotelMail gelöscht)")),
      h("td", { class: "num" }, a.count.toLocaleString("de-DE")), h("td", { class: "num" }, fmtSize(a.bytes)),
      h("td", {}, `${fmtDay(a.first)} – ${fmtDay(a.last)}`)))
      : [h("tr", {}, h("td", { colspan: 4 }, "Noch keine Mails archiviert."))]));
  const sel = $("#arch-export").account;
  const keep = sel.value;
  sel.replaceChildren(...d.accounts.map((a) => h("option", { value: a.accountId }, a.name + (a.exists ? "" : " (gelöscht)"))));
  if (keep) sel.value = keep;
  const v = d.verify;
  let txt = "Noch nicht geprüft (seit dem letzten Start).";
  if (v.running) txt = `Prüfung läuft … ${v.checked.toLocaleString("de-DE")} Mails geprüft.`;
  else if (v.report) {
    const n = v.report.problems.length;
    txt = `Letzte Prüfung ${fmtStamp(v.report.finished)}: ${v.report.entries.toLocaleString("de-DE")} Mails (${fmtSize(v.report.bytes)}) – `
      + (n || v.error ? `${n} Problem${n === 1 ? "" : "e"} gefunden!` : "alles in Ordnung.");
  }
  $("#arch-verify-state").textContent = txt;
  $("#arch-verify-state").className = v.report && (v.report.problems.length || v.error) ? "error" : "";
  const probs = [...(v.report?.problems || []), ...(v.error ? [v.error] : [])];
  $("#arch-problems").hidden = !probs.length;
  $("#arch-problems").textContent = probs.join("\n");
  $("#arch-verify").disabled = v.running;
  if (v.running) archVerifyTimer = setTimeout(() => !$("#settings-view").hidden && openArchiveAdmin().catch(() => {}), 1500);
}

$("#arch-verify").addEventListener("click", async () => {
  try {
    await api("POST", "/api/admin/archive/verify");
    await openArchiveAdmin();
  } catch (err) { status(err.message, true); }
});

$("#arch-export").addEventListener("submit", (e) => {
  e.preventDefault();
  const f = e.target;
  if (!f.account.value) return;
  const q = new URLSearchParams({ account: f.account.value, from: f.from.value, to: f.to.value });
  const a = h("a", { href: "/api/admin/archive/export?" + q, download: "" });
  document.body.append(a);
  a.click();
  a.remove();
  status("Export wird erstellt – der Download startet gleich");
});

// --- Mein Profil -----------------------------------------------------------------------------
function openProfile() {
  const f = $("#profile-form");
  f.displayName.value = state.me.displayName;
  f.position.value = state.me.position || "";
  f.phone.value = state.me.phone || "";
  f.email.value = state.me.email || "";
  fillAvatar();
  $("#profile-error").hidden = true;
  $("#password-form").reset();
  $("#password-error").hidden = true;
  fillPasswordForm();
  fillIdleForm();
  fillPinForm();
  fillNotifyForm();
}

function fillPinForm() {
  const f = $("#pin-own-form");
  f.reset();
  showErr("#pin-own-error", null);
  const has = !!state.me.hasPin;
  $("#pin-own-old-row").hidden = !has;
  $("#pin-own-remove").hidden = !has;
  $("#pin-own-hint").textContent = has
    ? "Sie haben eine PIN. Im Hotelnetz melden Sie sich damit an: Namen wählen, PIN eingeben. Zum Ändern oder Entfernen die bisherige PIN eingeben."
    : "Noch keine PIN. Mit einer PIN melden Sie sich im Hotelnetz schneller an (Namen wählen, PIN eingeben) – " +
      "sofern die Verwaltung die PIN-Anmeldung eingeschaltet hat. Keine einfachen Folgen wie 123456 oder 111111.";
}

async function savePin(body) {
  showErr("#pin-own-error", null);
  try {
    const r = await api("POST", "/api/pin", body, true);
    state.me.hasPin = r.hasPin;
    fillPinForm();
    status(r.hasPin ? "PIN gespeichert" : "PIN entfernt");
  } catch (err) { showErr("#pin-own-error", err); }
}

$("#pin-own-form").addEventListener("submit", (e) => {
  e.preventDefault();
  const f = e.target;
  if (!f.new.value) return showErr("#pin-own-error", "Bitte eine neue PIN eingeben.");
  if (f.new.value !== f.new2.value) return showErr("#pin-own-error", "Die neuen PINs stimmen nicht überein.");
  savePin({ old: f.old.value, new: f.new.value });
});
$("#pin-own-remove").addEventListener("click", () => {
  if (!confirm("PIN entfernen? Im Hotelnetz melden Sie sich dann wieder mit Passwort oder Authelia an.")) return;
  savePin({ old: $("#pin-own-form").old.value, new: "" });
});

// --- Automatische Abmeldung: eigene Einstellung ---
const IDLE_CHOICES = [2, 5, 10, 15, 30, 60, 120, 240, 480];
const fmtMin = (n) => (n % 60 === 0 && n >= 60 ? (n === 60 ? "1 Stunde" : `${n / 60} Stunden`) : n === 1 ? "1 Minute" : `${n} Minuten`);

function fillIdleForm() {
  const f = $("#idle-form");
  const info = idle.info;
  if (!info) return;
  const opts = [h("option", { value: "0" }, `Firmenvorgabe (${fmtMin(info.company)})`)];
  const choices = [...new Set([...IDLE_CHOICES, info.own].filter((n) => n > 0))].sort((a, b) => a - b);
  for (const n of choices) {
    const tooLong = n > info.company && !info.allowLonger;
    opts.push(h("option", { value: n, disabled: tooLong }, fmtMin(n) + (tooLong ? " – von der Firma nicht erlaubt" : "")));
  }
  f.minutes.replaceChildren(...opts);
  f.minutes.value = info.own && (info.own <= info.company || info.allowLonger) ? info.own : 0;
  $("#idle-hint").textContent = `Die Firma meldet nach ${fmtMin(info.company)} ohne Aktivität ab. ` +
    (info.allowLonger ? "Sie dürfen eine kürzere oder längere Zeit wählen." : "Sie dürfen eine kürzere Zeit wählen, aber keine längere.") +
    ` Für Sie gilt im Moment: ${fmtMin(info.minutes)}.`;
  showErr("#idle-error", null);
}

$("#idle-form").addEventListener("submit", async (e) => {
  e.preventDefault();
  showErr("#idle-error", null);
  try {
    setupIdle(await api("POST", "/api/idle", { minutes: +e.target.minutes.value }, true));
    fillIdleForm();
    status(`Automatische Abmeldung nach ${fmtMin(idle.info.minutes)}`);
  } catch (err) { showErr("#idle-error", err); }
});
// --- Profilbild ---
// Das Bild wird schon im Browser quadratisch zugeschnitten und verkleinert, damit
// keine riesigen Fotos hochgeladen werden. Der Server prüft und verkleinert erneut.
function fillAvatar() {
  $("#avatar-preview").replaceWith(Object.assign(mePic(true), { id: "avatar-preview" }));
  $("#avatar-remove").hidden = !state.me.avatar;
}

function avatarDone(r) {
  state.me.avatar = r.user.avatar;
  fillAvatar();
  setUserBtn();
}

$("#avatar-pick").addEventListener("click", () => $("#avatar-file").click());
$("#avatar-file").addEventListener("change", async (e) => {
  const file = e.target.files[0];
  e.target.value = "";
  if (!file) return;
  showErr("#profile-error", null);
  try {
    if (file.size > 20 << 20) throw new Error("Das Bild ist zu groß (höchstens 20 MB).");
    const img = await createImageBitmap(file).catch(() => { throw new Error("Das Bild kann nicht gelesen werden."); });
    const side = Math.min(img.width, img.height), size = Math.min(512, side);
    const c = document.createElement("canvas");
    c.width = c.height = size;
    const ctx = c.getContext("2d");
    ctx.fillStyle = "#fff";
    ctx.fillRect(0, 0, size, size);
    ctx.drawImage(img, (img.width - side) / 2, (img.height - side) / 2, side, side, 0, 0, size, size);
    const data = c.toDataURL("image/jpeg", 0.9).split(",")[1];
    avatarDone(await api("POST", "/api/profile/avatar", { data }, true));
    status("Profilbild gespeichert");
  } catch (err) { showErr("#profile-error", err); }
});
$("#avatar-remove").addEventListener("click", async () => {
  if (!confirm("Profilbild entfernen?")) return;
  try {
    avatarDone(await api("POST", "/api/profile/avatar/delete", {}, true));
    status("Profilbild entfernt");
  } catch (err) { showErr("#profile-error", err); }
});

$("#profile-form").addEventListener("submit", async (e) => {
  e.preventDefault();
  const f = e.target;
  try {
    const p = { displayName: f.displayName.value, position: f.position.value, phone: f.phone.value, email: f.email.value };
    await api("POST", "/api/profile", p);
    Object.assign(state.me, p);
    setUserBtn();
    status("Profil gespeichert");
  } catch (err) {
    $("#profile-error").textContent = err.message;
    $("#profile-error").hidden = false;
  }
});

// --- HTML-Signatur-Editor --------------------------------------------------------------------
// Bearbeitet wird in einem contenteditable-Bereich. Gespeichertes HTML wird vom
// Server bereinigt; Skripte sind durch die Content-Security-Policy ohnehin gesperrt.
// Derselbe Editor wird zweimal verwendet: für Absender und für die Firmensignatur.
const companySigEl = $("#identity-form .sig-editor").cloneNode(true);
for (const el of companySigEl.querySelectorAll("[id]")) el.removeAttribute("id");
companySigEl.querySelector(".sig-label").textContent =
  "Firmensignatur – Platzhalter werden beim Senden mit den Angaben des Mitarbeiters gefüllt (Mein Profil)";
$("#company-sig-slot").append(companySigEl);

function makeSigEditor(root) {
  const area = root.querySelector("div.sig-area");
  const source = root.querySelector("textarea.sig-area");
  const toolbar = root.querySelector(".toolbar");
  const sourceBtn = toolbar.querySelector("[data-sig=source]");
  const file = toolbar.querySelector("input[type=file]");

  const cmd = (name, value) => {
    area.focus();
    document.execCommand("styleWithCSS", false, name === "foreColor" || name === "fontName");
    document.execCommand(name, false, value);
  };
  const insertImage = (blob) => {
    const reader = new FileReader();
    reader.onload = () => cmd("insertImage", reader.result);
    reader.readAsDataURL(blob);
  };

  toolbar.addEventListener("mousedown", (e) => {
    if (e.target.closest("button[data-cmd]")) e.preventDefault(); // Markierung im Editor behalten
  });
  toolbar.addEventListener("click", (e) => {
    const b = e.target.closest("button[data-cmd]");
    if (!b) return;
    if (b.dataset.cmd === "createLink") {
      const url = prompt("Adresse (https://…, mailto:… oder tel:…):", "https://");
      if (url && /^(https?:|mailto:|tel:)/i.test(url)) cmd("createLink", url);
    } else if (b.dataset.cmd === "insertImage") {
      file.click();
    } else {
      cmd(b.dataset.cmd);
    }
  });
  for (const sel of toolbar.querySelectorAll("select[data-cmd]")) {
    sel.addEventListener("change", () => { if (sel.value) cmd(sel.dataset.cmd, sel.value); sel.value = ""; });
  }
  toolbar.querySelector("input[type=color]").addEventListener("input", (e) => cmd("foreColor", e.target.value));
  toolbar.querySelector("[data-sig=placeholder]").addEventListener("change", (e) => {
    if (e.target.value) cmd("insertText", e.target.value);
    e.target.value = "";
  });
  file.addEventListener("change", (e) => {
    const f = e.target.files[0];
    e.target.value = "";
    if (!f) return;
    if (f.size > 400 * 1024) {
      alert("Bild ist zu groß (max. 400 KB). Bitte vorher verkleinern – für ein Logo reichen meist 300 Pixel Breite.");
      return;
    }
    insertImage(f);
  });
  sourceBtn.addEventListener("click", () => {
    if (source.hidden) source.value = area.innerHTML;
    else area.innerHTML = source.value;
    source.hidden = !source.hidden;
    area.hidden = !area.hidden;
    sourceBtn.classList.toggle("active", !source.hidden);
  });
  // Eingefügter Text aus Word & Co.: Bilder als Datei einfügen, sonst normal
  area.addEventListener("paste", (e) => {
    const img = [...(e.clipboardData?.items || [])].find((i) => i.type.startsWith("image/"));
    if (!img) return;
    e.preventDefault();
    insertImage(img.getAsFile());
  });

  return {
    set(html) {
      area.innerHTML = html || "";
      source.value = html || "";
      source.hidden = true;
      area.hidden = false;
      sourceBtn.classList.remove("active");
    },
    get() { return source.hidden ? area.innerHTML : source.value; },
  };
}

const identitySig = makeSigEditor($("#identity-form .sig-editor"));
const companySig = makeSigEditor(companySigEl);
const setSigHTML = (html) => identitySig.set(html);
const getSigHTML = () => identitySig.get();

// Team-Panel der offenen Mail alle 15 s aktualisieren, Zähler alle 30 s
setInterval(() => {
  if (!$("#app-view").hidden && state.selectedId && document.visibilityState === "visible") loadTeam(state.selectedId);
}, 15000);
setInterval(async () => {
  if ($("#app-view").hidden || document.visibilityState !== "visible") return;
  const before = state.counts.unread + state.counts.open;
  await refreshMyCounts();
  renderFolders();
  if (state.counts.unread + state.counts.open > before) status("Neue interne Nachricht für dich – siehe „Für mich“");
}, 30000);

// --- Farben & Darstellung ---------------------------------------------------------------------
// Gespeichert pro Benutzer auf dem Server; der Admin kann einen Standard für alle festlegen.
// Aus der Akzentfarbe werden Textfarbe, helle Auswahlfarbe und Linienfarbe berechnet.
const THEME_BUILTIN = { accent: "#2f5d8a", mode: "hell", header: "neutral", size: "normal", density: "normal", avatars: "aus" };
const THEME_PRESETS = [
  ["#2f5d8a", "Blau"], ["#1f6f6b", "Petrol"], ["#2e7d4f", "Grün"], ["#8a2846", "Bordeaux"],
  ["#a3542a", "Terrakotta"], ["#8a6a2f", "Gold"], ["#5b4a9b", "Violett"], ["#3c4650", "Anthrazit"],
];

function parseTheme(str) {
  try {
    const t = JSON.parse(str);
    if (t && /^#[0-9a-f]{6}$/i.test(t.accent)) return { ...THEME_BUILTIN, ...t };
  } catch (_) { /* leer oder ungültig */ }
  return null;
}

function effectiveTheme() {
  return parseTheme(state.me?.theme) || parseTheme(state.defaultTheme) || THEME_BUILTIN;
}

function hexRGB(hex) { return [1, 3, 5].map((i) => parseInt(hex.slice(i, i + 2), 16)); }
function rgbHex(c) { return "#" + c.map((v) => Math.round(Math.max(0, Math.min(255, v))).toString(16).padStart(2, "0")).join(""); }
function mixRGB(a, b, t) { return a.map((v, i) => v + (b[i] - v) * t); }
function luminance(c) {
  const [r, g, b] = c.map((v) => { v /= 255; return v <= 0.03928 ? v / 12.92 : ((v + 0.055) / 1.055) ** 2.4; });
  return 0.2126 * r + 0.7152 * g + 0.0722 * b;
}

function applyTheme(t) {
  const root = document.documentElement;
  const dark = t.mode === "dunkel";
  root.classList.toggle("dark", dark);
  root.classList.toggle("head-color", t.header === "farbig");
  root.classList.remove("size-klein", "size-gross");
  if (t.size !== "normal") root.classList.add("size-" + t.size);
  root.classList.remove("density-kompakt", "density-geraeumig");
  if (t.density === "kompakt" || t.density === "geraeumig") root.classList.add("density-" + t.density);
  root.classList.toggle("avatars", t.avatars === "an");
  const acc = hexRGB(t.accent);
  const lum = luminance(acc);
  const base = dark ? [30, 33, 37] : [255, 255, 255];
  // Text in Akzentfarbe muss auf dem Hintergrund lesbar bleiben
  let ink = acc;
  if (!dark && lum > 0.3) ink = mixRGB(acc, [0, 0, 0], 0.45);
  if (dark && lum < 0.25) ink = mixRGB(acc, [255, 255, 255], 0.5);
  const props = {
    "--accent": t.accent,
    "--accent-fg": lum > 0.45 ? "#1d2125" : "#ffffff",
    "--accent-ink": rgbHex(ink),
    "--accent-soft": rgbHex(mixRGB(acc, base, dark ? 0.78 : 0.88)),
    "--accent-line": rgbHex(mixRGB(acc, base, dark ? 0.5 : 0.62)),
  };
  for (const [k, v] of Object.entries(props)) root.style.setProperty(k, v);
  try { localStorage.setItem("hm-theme", JSON.stringify(t)); } catch (_) { /* privat */ }
}

// Sofort beim Laden die zuletzt genutzten Farben anwenden (kein Aufblitzen)
{
  let t = null;
  try { t = parseTheme(localStorage.getItem("hm-theme")); } catch (_) { /* egal */ }
  if (t) applyTheme(t);
}

function themeFromForm() {
  const f = $("#theme-form");
  return { accent: f.accent.value, mode: f.mode.value, header: f.header.value, size: f.size.value,
    density: f.density.value, avatars: f.avatars.value };
}

function fillThemeForm(t) {
  const f = $("#theme-form");
  f.accent.value = t.accent;
  f.mode.value = t.mode;
  f.header.value = t.header;
  f.size.value = t.size;
  f.density.value = t.density || "normal";
  f.avatars.value = t.avatars || "aus";
  for (const b of document.querySelectorAll("#theme-swatches .swatch")) b.classList.toggle("active", b.dataset.color === t.accent.toLowerCase());
}

function openDarstellung() {
  const box = $("#theme-swatches");
  if (!box.querySelector(".swatch")) {
    for (const [c, name] of THEME_PRESETS) {
      const b = h("button", { type: "button", class: "swatch", title: name, "data-color": c, onclick: () => { $("#theme-form").accent.value = c; previewTheme(); } });
      b.style.background = c;
      box.insertBefore(b, box.lastElementChild);
    }
  }
  const f = $("#theme-form");
  f.forAll.checked = false;
  fillThemeForm(effectiveTheme());
  $("#theme-source").textContent = parseTheme(state.me.theme) ? "Sie verwenden eigene Farben."
    : parseTheme(state.defaultTheme) ? "Sie verwenden den Standard Ihres Hauses." : "Sie verwenden die Grundeinstellung.";
  showErr("#theme-error", null);
  if (state.me.role === "admin") fillBrandForm();
}

function previewTheme() {
  const t = themeFromForm();
  fillThemeForm(t);
  applyTheme(t);
}
$("#theme-form").addEventListener("input", previewTheme);

$("#theme-form").addEventListener("submit", async (e) => {
  e.preventDefault();
  const t = themeFromForm();
  const forAll = e.target.forAll.checked;
  try {
    await api("POST", "/api/theme", { theme: t, forAll });
    if (forAll) { state.defaultTheme = JSON.stringify(t); state.me.theme = ""; }
    else state.me.theme = JSON.stringify(t);
    applyTheme(effectiveTheme());
    openDarstellung();
    status(forAll ? "Farben als Standard für alle gespeichert" : "Farben gespeichert");
  } catch (err) { showErr("#theme-error", err); }
});

$("#theme-reset").addEventListener("click", async () => {
  const admin = state.me.role === "admin";
  const all = admin && parseTheme(state.defaultTheme) && confirm("Auch den Standard für alle Mitarbeiter entfernen?\n\nOK = ja, Abbrechen = nur meine eigenen Farben zurücksetzen");
  try {
    await api("POST", "/api/theme", { reset: true, resetDefault: !!all });
    state.me.theme = "";
    if (all) state.defaultTheme = "";
    applyTheme(effectiveTheme());
    openDarstellung();
    status("Farben zurückgesetzt");
  } catch (err) { showErr("#theme-error", err); }
});


// --- KI-Assistent: Antwortvorschlag zur geöffneten Mail -----------------------------------
// Der Vorschlag entsteht im Hintergrund (lokales Sprachmodell). Gesendet wird nie automatisch:
// „Als Antwort übernehmen“ öffnet nur das Antwortfenster mit dem Text.
let aiTimer = null;
const aiOpen = { v: localStorage.getItem("hm-ai-open") !== "0" };

async function loadAI(m, request) {
  clearTimeout(aiTimer);
  let v;
  try {
    v = await api(request ? "POST" : "GET", `/api/messages/${m.id}/ai`);
  } catch (err) {
    if (request) status(err.message, true);
    return;
  }
  if (state.current?.message.id !== m.id) return;
  renderAI(m, v);
  if (v.status === "wartet" || v.status === "arbeitet") aiTimer = setTimeout(() => loadAI(m), 3000);
}

function renderAI(m, v) {
  const box = $("#ai-box");
  if (!box || !v.enabled) return;
  box.hidden = false;
  box.classList.toggle("collapsed", !aiOpen.v);
  const ask = (label) => h("button", { onclick: () => loadAI(m, true) }, label);
  // „Für diesen Absender nie“: Adresse oder ganze Domain auf die Liste setzen
  const setBlock = async (scope, off) => {
    try {
      const r = await api("POST", `/api/messages/${m.id}/ai/block`, { scope, off });
      status(off ? "KI-Vorschläge für diesen Absender wieder erlaubt" : "Für diesen Absender werden keine KI-Vorschläge mehr erstellt");
      if (state.current?.message.id === m.id) renderAI(m, r);
    } catch (err) { status(err.message, true); }
  };
  const addr = (m.fromAddr || "").toLowerCase();
  const never = addr && !v.blocked ? h("button", { class: "ghost ai-never", title: "Keine KI-Vorschläge mehr für diesen Absender",
    onclick: (e) => {
      e.stopPropagation(); // sonst schließt der Klick das Menü gleich wieder
      const r = e.currentTarget.getBoundingClientRect();
      showCtxMenu([
        ctxItem("Nur diese Adresse: " + addr, () => setBlock("address")),
        v.domain ? ctxItem("Ganze Domain: @" + v.domain, () => setBlock("domain")) : null,
      ], r.left, r.bottom + 4, "Keine KI-Vorschläge für");
    } }, "Für diesen Absender nie …") : null;
  let sum = "", body = [];
  if (v.blocked && (v.status === "" || v.status === "uebersprungen")) {
    sum = "Absender ausgenommen";
    body = [h("p", { class: "hint" }, `Für „${v.blocked}“ werden keine KI-Vorschläge erstellt (Liste unter Einstellungen → KI-Assistent).`),
      h("div", { class: "ai-actions" },
        h("button", { onclick: () => setBlock("", true) }, "Wieder erlauben"),
        ask("Einmalig Vorschlag erstellen"))];
  } else switch (v.status) {
    case "":
      sum = "Noch kein Vorschlag";
      body = [h("p", { class: "hint" }, "Das Sprachmodell schreibt einen Antwortentwurf aus den Hotel-Infos und der Webseite. Sie prüfen und senden selbst."),
        h("div", { class: "ai-actions" }, ask("Vorschlag erstellen"), never)];
      break;
    case "wartet":
      sum = v.position > 1 ? `wartet (Platz ${v.position})` : "wartet …";
      body = [h("p", { class: "hint" }, "Der Vorschlag wird gleich erstellt. Das dauert je nach Rechner 20 Sekunden bis wenige Minuten – Sie können weiterarbeiten.")];
      break;
    case "arbeitet":
      sum = "wird geschrieben …";
      body = [h("p", { class: "hint" }, "Das Sprachmodell schreibt gerade. Sie können weiterarbeiten.")];
      break;
    case "uebersprungen":
      sum = v.categoryLabel || "kein Vorschlag";
      body = [h("p", { class: "hint" }, v.note || "Kein Vorschlag nötig."), h("div", { class: "ai-actions" }, ask("Trotzdem Vorschlag erstellen"), never)];
      break;
    case "fehler":
      sum = "Fehler";
      body = [h("p", { class: "error" }, v.note || "Unbekannter Fehler"), h("div", { class: "ai-actions" }, ask("Noch einmal versuchen"))];
      break;
    case "fertig": {
      sum = "Vorschlag bereit" + (v.gaps ? ` · ${v.gaps} ${v.gaps === 1 ? "Stelle" : "Stellen"} prüfen` : "");
      const used = [...(v.info?.hotelInfos || []).map((t) => "Hotel-Info „" + t + "“"), ...(v.info?.webseiten || []).map((u) => u.replace(/^https?:\/\//, ""))];
      body = [
        h("div", { class: "ai-draft" }, ...v.draft.split(/(\[bitte prüfen[^\]]*\])/i).map((t, i) => i % 2 ? h("mark", {}, t) : t)),
        v.gaps ? h("p", { class: "hint" }, "Gelb markierte Stellen konnte das Modell nicht sicher beantworten – bitte ergänzen.") : null,
        used.length ? h("p", { class: "hint ai-src" }, "Quellen: " + used.join(" · ")) : h("p", { class: "hint ai-src" }, "Keine passenden Hotel-Infos gefunden – Angaben bitte besonders genau prüfen."),
        h("div", { class: "ai-actions" },
          h("button", { class: "primary", onclick: () => openCompose("reply", v.draft) }, "Als Antwort übernehmen"),
          ask("Neu erstellen"),
          v.seconds ? h("span", { class: "hint" }, `${v.seconds} s`) : null,
          never),
      ];
    }
  }
  const toggle = () => { aiOpen.v = box.classList.contains("collapsed"); localStorage.setItem("hm-ai-open", aiOpen.v ? "1" : "0"); box.classList.toggle("collapsed", !aiOpen.v); };
  box.replaceChildren(
    h("div", { class: "team-head", role: "button", tabindex: "0", title: "Ein-/ausklappen", "aria-expanded": String(aiOpen.v), onclick: toggle,
      onkeydown: (e) => (e.key === "Enter" || e.key === " ") && (e.preventDefault(), toggle()) },
    icon("chev", "chev"), h("span", { class: "team-title" }, "KI-Vorschlag"),
    v.categoryLabel && v.status !== "uebersprungen" ? h("span", { class: "ai-cat" }, v.categoryLabel) : null,
    h("span", { class: "team-sum" }, sum)),
    h("div", { class: "ai-body" }, ...body));
}

// --- Einstellungen: KI-Assistent ------------------------------------------------------------
let aiSiteTimer = null;
async function openAI() {
  fillAI(await api("GET", "/api/admin/ai"));
}

let aiKinds = [], aiKeySaved = {};
function fillAI(v) {
  const f = $("#ai-form");
  const c = v.config;
  state.ai = !!c.enabled;
  aiKinds = v.kinds || [];
  aiKeySaved = v.keySaved || {};
  f.provider.replaceChildren(...aiKinds.map((k) => h("option", { value: k.id }, k.label)));
  f.provider.value = c.provider || "ollama";
  for (const k of ["url", "model", "tone", "siteUrl", "role", "greeting", "instructions", "avoid", "example"]) f[k].value = c[k] || "";
  for (const k of ["enabled", "auto", "siteDaily", "cloudConsent"]) f[k].checked = !!c[k];
  f.redact.checked = !c.noRedact;
  f.siteUse.checked = !c.siteOff;
  f.address.value = c.address === "du" ? "du" : "Sie";
  f.language.value = c.language === "de" ? "de" : "gast";
  f.length.value = c.length || "mittel";
  f.creativity.value = c.creativity || "niedrig";
  f.maxAgeDays.value = c.maxAgeDays || 3;
  f.blocked.value = (v.blocked || []).join("\n");
  f.apiKey.value = "";
  aiClearKey = false;
  const on = new Set(c.categories || []);
  $("#ai-cats").replaceChildren(...(v.categories || []).map((x) => h("label", { class: "check" },
    h("input", { type: "checkbox", name: "cat", value: x.id, checked: on.has(x.id) }), " ", x.label)));
  aiProviderChanged(false);
  const st = v.stats || {};
  $("#ai-stats").textContent = `Bisher: ${st.fertig || 0} Vorschläge, ${st.uebersprungen || 0} ohne Vorschlag, ${st.fehler || 0} Fehler` +
    (st.wartet || st.arbeitet ? `, ${(st.wartet || 0) + (st.arbeitet || 0)} in Arbeit` : "") + ".";
  const s = v.site, r = s.result || {};
  let txt;
  if (s.running) txt = "Die Webseite wird gerade eingelesen …";
  else if (r.error) txt = `Letzter Versuch ${fmtDate(r.last, true)}: ${r.error}`;
  else if (r.ok) txt = `Zuletzt eingelesen ${fmtDate(r.ok, true)}: ${s.pages} Seiten.`;
  else txt = "Noch nicht eingelesen.";
  $("#ai-site-state").textContent = txt;
  $("#ai-site-pages").replaceChildren(...(s.list || []).map((u) => h("li", {}, u)));
  $("#ai-site-list").hidden = !(s.list || []).length;
  $("#ai-site-problems").textContent = (r.problems || []).join("\n");
  $("#ai-site-problems").hidden = !(r.problems || []).length;
  clearTimeout(aiSiteTimer);
  if (s.running) aiSiteTimer = setTimeout(() => !$("#ai-form").closest(".set-panel").hidden && openAI().catch(() => {}), 4000);
  showErr("#ai-error", null);
}

let aiClearKey = false;
// Felder je nach Anbieter: Adresse nur ohne feste Adresse, Schlüssel und Datenschutz nur bei Cloud-Diensten
function aiProviderChanged(userChange) {
  const f = $("#ai-form");
  const k = aiKinds.find((x) => x.id === f.provider.value) || { local: true };
  $("#ai-url-row").hidden = !!k.url;
  f.url.placeholder = k.id === "ollama" ? "http://ollama:11434" : "https://…/v1";
  if (userChange) {
    f.url.value = k.id === "ollama" ? "http://ollama:11434" : "";
    f.model.value = "";
    $("#ai-models").replaceChildren();
    $("#ai-test-result").textContent = k.local ? "" : "Schlüssel eintragen, dann „Modelle laden“ und ein Modell wählen.";
  }
  $("#ai-kind-hint").textContent = k.hint || "";
  $("#ai-kind-hint").hidden = !k.hint;
  $("#ai-key-row").hidden = !k.needsKey;
  const saved = aiKeySaved[k.id] && !aiClearKey;
  $("#ai-key-state").textContent = saved ? "Ein Schlüssel ist gespeichert (verschlüsselt). Leer lassen, um ihn zu behalten." : "Noch kein Schlüssel gespeichert.";
  $("#ai-key-clear").hidden = !saved;
  $("#ai-cloud").hidden = !!k.local;
  f.model.placeholder = k.local ? "qwen2.5:3b" : "mit „Modelle laden“ auswählen";
}
$("#ai-provider").addEventListener("change", () => aiProviderChanged(true));
$("#ai-key-clear").addEventListener("click", () => { aiClearKey = true; aiProviderChanged(false); });

function aiBody(f) {
  return {
    enabled: f.enabled.checked, auto: f.auto.checked, provider: f.provider.value, url: f.url.value.trim(), model: f.model.value.trim(),
    apiKey: f.apiKey.value.trim(), clearKey: aiClearKey, cloudConsent: f.cloudConsent.checked, noRedact: !f.redact.checked,
    address: f.address.value, tone: f.tone.value, role: f.role.value, greeting: f.greeting.value, language: f.language.value,
    length: f.length.value, creativity: f.creativity.value, instructions: f.instructions.value, avoid: f.avoid.value, example: f.example.value,
    categories: [...f.querySelectorAll("input[name=cat]:checked")].map((x) => x.value), maxAgeDays: +f.maxAgeDays.value,
    siteUrl: f.siteUrl.value.trim(), siteDaily: f.siteDaily.checked, siteOff: !f.siteUse.checked,
    blocked: f.blocked.value.split("\n"),
  };
}

$("#ai-form").addEventListener("submit", async (e) => {
  e.preventDefault();
  showErr("#ai-error", null);
  try {
    fillAI(await api("POST", "/api/admin/ai", aiBody(e.target)));
    status("KI-Einstellungen gespeichert");
  } catch (err) { showErr("#ai-error", err); }
});

$("#ai-test").addEventListener("click", async () => {
  const f = $("#ai-form"), out = $("#ai-test-result");
  out.textContent = "Wird geprüft …";
  const model = f.model.value.trim();
  try {
    const r = await api("POST", "/api/admin/ai/test", { provider: f.provider.value, url: f.url.value.trim(), model, apiKey: f.apiKey.value.trim() });
    $("#ai-models").replaceChildren(...r.models.map((m) => h("option", { value: m })));
    const list = r.models.length > 12 ? r.models.slice(0, 12).join(", ") + ` … (${r.models.length} insgesamt)` : r.models.join(", ");
    if (!model) {
      out.textContent = r.models.length ? `Verbunden. Verfügbare Modelle (im Feld „Modell“ auswählen): ${list}` : "Verbunden, aber der Dienst meldet keine Modelle.";
    } else if (r.hasModel) {
      out.textContent = `Verbunden. Das Modell „${model}“ ist verfügbar.`;
    } else if (f.provider.value === "ollama") {
      out.textContent = `Verbunden, aber das Modell „${model}“ fehlt. Auf dem Ollama-Rechner: ollama pull ${model}` + (r.models.length ? ` (vorhanden: ${list})` : "");
    } else {
      out.textContent = `Verbunden, aber „${model}“ ist nicht in der Liste des Anbieters` + (r.models.length ? ` (verfügbar: ${list})` : "") + ".";
    }
  } catch (err) { out.textContent = err.message; }
});

$("#ai-crawl").addEventListener("click", async () => {
  showErr("#ai-error", null);
  try { fillAI(await api("POST", "/api/admin/ai/site")); } catch (err) { showErr("#ai-error", err); }
});

// --- Einstellungen: Hotel-Infos -------------------------------------------------------------
// Kurze Fakten (Ladesäule, Babybett, Frühstückszeiten …) – die wichtigste Quelle für Vorschläge.
let factsCache = [];
async function openFacts() {
  factsCache = await api("GET", "/api/facts");
  const cats = [...new Set(factsCache.map((f) => f.category).filter(Boolean))].sort((a, b) => a.localeCompare(b, "de"));
  $("#fact-cats").replaceChildren(...[...new Set([...cats, "Zimmer", "Frühstück & Restaurant", "Anreise & Parken", "Preise & Zahlung", "Kinder & Haustiere", "Tagungen", "Umgebung"])].map((c) => h("option", { value: c })));
  const groups = new Map();
  for (const f of factsCache) {
    const c = f.category || "Allgemein";
    if (!groups.has(c)) groups.set(c, []);
    groups.get(c).push(f);
  }
  const list = $("#fact-list");
  if (!factsCache.length) {
    list.replaceChildren(h("p", { class: "hint" }, "Noch keine Hotel-Infos. Beginnen Sie mit den häufigsten Fragen Ihrer Gäste."));
  } else {
    list.replaceChildren(...[...groups.keys()].sort((a, b) => a.localeCompare(b, "de")).map((c) =>
      h("section", { class: "fact-group" }, h("h3", {}, c), ...groups.get(c).map((f) =>
        h("div", { class: "fact" },
          h("div", { class: "fact-text" }, h("b", {}, f.title), h("div", {}, f.content),
            h("div", { class: "hint" }, `geändert ${fmtDate(f.updatedAt, true)}${f.updatedBy ? " von " + f.updatedBy : ""}`)),
          h("div", { class: "fact-tools" },
            h("button", { class: "ghost", onclick: () => editFact(f) }, "Bearbeiten"),
            h("button", { class: "ghost danger", onclick: () => deleteFact(f) }, "Löschen")))))));
  }
  editFact(null);
}

function editFact(fact) {
  const f = $("#fact-form");
  f.id.value = fact?.id || "";
  f.category.value = fact?.category || "";
  f.title.value = fact?.title || "";
  f.content.value = fact?.content || "";
  $("#fact-submit").textContent = fact ? "Änderung speichern" : "Hinzufügen";
  $("#fact-cancel").hidden = !fact;
  showErr("#fact-error", null);
  if (fact) { f.scrollIntoView({ block: "center" }); f.title.focus(); }
}

async function deleteFact(fact) {
  if (!confirm(`Hotel-Info „${fact.title}“ löschen?`)) return;
  try { await api("DELETE", `/api/admin/facts/${fact.id}`); await openFacts(); status("Gelöscht"); } catch (err) { status(err.message, true); }
}

$("#fact-cancel").addEventListener("click", () => editFact(null));
$("#fact-form").addEventListener("submit", async (e) => {
  e.preventDefault();
  const f = e.target;
  showErr("#fact-error", null);
  try {
    await api("POST", "/api/admin/facts", { id: +f.id.value || 0, category: f.category.value, title: f.title.value, content: f.content.value });
    await openFacts();
    status("Hotel-Info gespeichert");
    f.title.focus();
  } catch (err) { showErr("#fact-error", err); }
});

// --- Einstellungen ----------------------------------------------------------------------------
// Eigene Seite mit Reitern. Adresse #einstellungen/<reiter>, damit Neuladen und
// „Zurück“ im Browser funktionieren.
const adminTabs = ["signaturen", "benutzer", "postfaecher", "system", "absenderliste", "anmeldung", "archiv", "ki", "hotelinfos"];
const tabLoaders = {
  regeln: openRules,
  profil: openProfile,
  darstellung: openDarstellung,
  vorlagen: openTemplates,
  sicher: openSafeSenders,
  signaturen: openIdentities,
  benutzer: openUsers,
  postfaecher: openAccounts,
  meinepostfaecher: openMyAccounts,
  system: openSystem,
  absenderliste: openSenderList,
  anmeldung: () => Promise.all([openLocalLogin(), openOIDC()]),
  archiv: openArchiveAdmin,
  ki: openAI,
  hotelinfos: openFacts,
  ordner: openFolderAdmin,
  autoantwort: openAutoReplies,
  ueber: openAbout,
};

async function openAbout() {
  const a = await api("GET", "/api/about");
  $("#about-version").textContent = a.version === "dev" ? "(eigener Build)" : a.version;
  $("#about-source").href = a.source;
  $("#about-source").textContent = a.source;
}

async function openSettings(tab, arg) {
  $("#user-menu").hidden = true;
  setSide(false);
  // Handy: ohne bestimmten Bereich zuerst die Übersicht aller Einstellungen zeigen
  $("#settings-view").classList.toggle("show-nav", !tab);
  applyTheme(effectiveTheme()); // ungespeicherte Farbvorschau verwerfen
  if (!tab || !tabLoaders[tab] || (adminTabs.includes(tab) && state.me.role !== "admin")) tab = "profil";
  $(".panes").hidden = true;
  $("#settings-view").hidden = false;
  $("#settings-compose-back").hidden = !state.composeSuspended;
  for (const b of document.querySelectorAll(".set-nav [data-tab]")) b.classList.toggle("active", b.dataset.tab === tab);
  for (const p of document.querySelectorAll(".set-panel")) p.hidden = p.dataset.panel !== tab;
  if (location.hash !== "#einstellungen/" + tab) history.replaceState(null, "", "#einstellungen/" + tab);
  try { await tabLoaders[tab](arg); } catch (err) { status(err.message, true); }
}

function closeSettings() {
  if ($("#settings-view").hidden) return;
  applyTheme(effectiveTheme());
  $("#settings-view").hidden = true;
  $(".panes").hidden = false;
  history.replaceState(null, "", location.pathname);
  fillTemplateSelect();
  // Bilder sicherer Absender, geänderte Signaturen usw. sofort berücksichtigen
  if (state.current) openMessage(state.current.message.id, true);
  else if (state.archiveCurrent) renderArchived(state.archiveCurrent, false);
}

$("#settings-btn").addEventListener("click", () => ($("#settings-view").hidden ? openSettings("") : closeSettings()));
$("#settings-back").addEventListener("click", closeSettings);
$("#settings-compose-back").addEventListener("click", () => {
  state.composeSuspended = false;
  closeSettings();
  $("#compose").showModal();
});
for (const b of document.querySelectorAll(".set-nav [data-tab]")) b.addEventListener("click", () => openSettings(b.dataset.tab));
$("#set-nav-open").addEventListener("click", () => { $("#settings-view").classList.add("show-nav"); $(".set-nav").scrollTop = 0; });
for (const b of document.querySelectorAll("#user-menu [data-open]")) b.addEventListener("click", () => openSettings(b.dataset.open));

// Mitarbeiter, die nur mit PIN angelegt wurden, können hier ein Passwort festlegen
// (dann auch Anmeldung von außen möglich, sofern dort Passwörter erlaubt sind).
function fillPasswordForm() {
  const has = !state.me.localOnly;
  $("#password-old-row").hidden = !has;
  $("#password-form").old.required = has;
  $("#password-title").textContent = has ? "Passwort ändern" : "Passwort festlegen";
  $("#password-hint").textContent = has ? "Mindestens 10 Zeichen. Danach werden Sie auf allen anderen Geräten abgemeldet."
    : "Sie melden sich bisher nur mit PIN im Hotelnetz an. Mit einem Passwort (mindestens 10 Zeichen) geht es auch von außen.";
}

$("#password-form").addEventListener("submit", async (e) => {
  e.preventDefault();
  const f = e.target;
  $("#password-error").hidden = true;
  try {
    if (f.new.value !== f.new2.value) throw new Error("Die neuen Passwörter stimmen nicht überein");
    await api("POST", "/api/password", { old: f.old.value, new: f.new.value });
    f.reset();
    state.me.localOnly = false;
    fillPasswordForm();
    status("Passwort geändert – andere Geräte wurden abgemeldet");
  } catch (err) {
    $("#password-error").textContent = err.message;
    $("#password-error").hidden = false;
  }
});

function fmtAgo(ts) {
  if (!ts) return "nie";
  return fmtStamp(ts);
}

function showErr(id, err) {
  $(id).textContent = err ? err.message || err : "";
  $(id).hidden = !err;
}

// --- Benutzer (Admin) ---
// Neue Benutzer – auch automatisch über Authelia angelegte – sehen erst Postfächer,
// wenn ein Administrator sie hier oder beim Postfach freischaltet.
let adminUsers = [];
async function openUsers() {
  const [users, acc] = await Promise.all([api("GET", "/api/admin/users"), api("GET", "/api/admin/accounts")]);
  adminUsers = users;
  adminAccounts = acc.accounts;
  $("#user-rows").replaceChildren(...users.map((u) => h("tr", { class: u.disabled ? "disabled" : "" },
    h("td", {}, u.displayName, u.position ? h("small", {}, " · " + u.position) : ""),
    h("td", {}, u.username),
    h("td", {}, u.role === "admin" ? "Administrator" : "Mitarbeiter", u.disabled ? h("span", { class: "tag" }, "gesperrt") : "",
      u.oidcLinked ? h("span", { class: "tag", title: "Mit Authelia-Konto verknüpft" }, "Authelia") : "",
      u.pin ? h("span", { class: "tag", title: "Kann sich im Hotelnetz mit PIN anmelden" }, "PIN") : "",
      u.localOnly && !u.oidcLinked ? h("span", { class: "tag", title: "Ohne Passwort – Anmeldung nur mit PIN im Hotelnetz" }, "nur Hotelnetz") : "",
      u.role !== "admin" && !u.accounts && adminAccounts.length
        ? h("span", { class: "tag waiting", title: "Sieht noch kein Firmenpostfach" }, "wartet auf Freischaltung") : ""),
    h("td", {}, fmtAgo(u.lastSeen)),
    h("td", {}, h("button", { class: "ghost", onclick: () => fillUser(u) }, "Bearbeiten"),
      u.oidcLinked ? h("button", { class: "ghost", title: "Z. B. wenn das Authelia-Konto neu angelegt wurde. Beim nächsten Anmelden wird neu über den Benutzernamen verknüpft.",
        onclick: async () => {
          if (!confirm(`Verknüpfung von „${u.displayName}“ mit Authelia lösen?`)) return;
          try { await api("POST", `/api/admin/users/${u.id}/unlink`); status("Verknüpfung gelöst"); openUsers(); } catch (err) { status(err.message, true); }
        } }, "Verknüpfung lösen") : null))));
  fillUser(null);
}

// Checkbox-Liste; values = Liste der angehakten IDs
function checklist(el, items, values) {
  const on = new Set(values);
  el.replaceChildren(...items.map((x) => h("label", {},
    h("input", { type: "checkbox", value: x.id, checked: on.has(x.id) }), h("span", {}, x.label))));
  if (!items.length) el.append(h("span", { class: "hint" }, el.dataset.empty || "–"));
}
const checkedIds = (el) => [...el.querySelectorAll("input:checked")].map((c) => +c.value);

let userAccessSeq = 0;
function userAccessState() {
  const f = $("#user-form");
  const admin = f.role.value === "admin";
  for (const c of $("#user-access").querySelectorAll("input")) c.disabled = admin;
  $("#user-access-hint").textContent = admin
    ? "Administratoren sehen alle Firmenpostfächer."
    : "Nur angehakte Postfächer sind für diesen Mitarbeiter sichtbar. Eigene Postfächer kann jeder unter „Meine Postfächer“ anlegen.";
}

function fillUser(u) {
  const f = $("#user-form");
  f.reset();
  f.id.value = u ? u.id : "";
  f.username.readOnly = !!u;
  if (u) {
    for (const k of ["username", "displayName", "position", "phone", "email", "role"]) f[k].value = u[k] || "";
    f.disabled.checked = u.disabled;
  }
  const self = u && u.id === state.me.id;
  f.role.disabled = self;
  f.disabled.disabled = self;
  $("#user-form-title").textContent = u ? `Benutzer bearbeiten: ${u.displayName}` : "Neuer Benutzer";
  $("#user-pw-row").hidden = !!u;
  $("#user-pw-hint").hidden = !!u;
  $("#user-disabled-row").hidden = !u;
  $("#user-reset-form").hidden = !u;
  $("#user-reset-form").reset();
  $("#user-pin-form").hidden = !u;
  $("#user-pin-form").reset();
  $("#user-pin-remove").hidden = !(u && u.pin);
  $("#user-pin-state").textContent = u && u.pin ? "Eine PIN ist gesetzt." : "Noch keine PIN gesetzt.";
  showErr("#user-error", null);
  const items = adminAccounts.map((a) => ({ id: a.id, label: a.name }));
  $("#user-access").dataset.empty = "Noch keine Firmenpostfächer angelegt.";
  // Neu angelegte Benutzer: standardmäßig alle Firmenpostfächer
  checklist($("#user-access"), items, u ? [] : items.map((x) => x.id));
  userAccessState();
  if (u) {
    const seq = ++userAccessSeq;
    api("GET", `/api/admin/users/${u.id}/accounts`).then((r) => {
      if (seq === userAccessSeq) { checklist($("#user-access"), items, r.accountIds || []); userAccessState(); }
    }).catch(() => {});
    f.displayName.focus();
  }
}
$("#user-form").role.addEventListener("change", userAccessState);

$("#user-new").addEventListener("click", () => fillUser(null));
$("#user-form").addEventListener("submit", async (e) => {
  e.preventDefault();
  const f = e.target;
  const id = +f.id.value || 0;
  const body = {
    displayName: f.displayName.value, position: f.position.value, phone: f.phone.value, email: f.email.value,
    role: f.role.value, disabled: f.disabled.checked, accountIds: checkedIds($("#user-access")),
  };
  try {
    if (id) await api("POST", `/api/admin/users/${id}`, body);
    else {
      if (!f.password.value && !f.pin.value) throw new Error("Bitte ein Passwort oder eine PIN angeben.");
      await api("POST", "/api/admin/users", { ...body, username: f.username.value, password: f.password.value, pin: f.pin.value });
    }
    state.users = await api("GET", "/api/users");
    await openUsers();
    status(id ? "Benutzer gespeichert" : "Benutzer angelegt");
  } catch (err) { showErr("#user-error", err); }
});
$("#user-reset-form").addEventListener("submit", async (e) => {
  e.preventDefault();
  const id = +$("#user-form").id.value;
  try {
    await api("POST", `/api/admin/users/${id}/password`, { password: e.target.password.value });
    e.target.reset();
    status("Passwort gesetzt");
  } catch (err) { showErr("#user-error", err); }
});

async function setUserPin(pin) {
  const id = +$("#user-form").id.value;
  showErr("#user-error", null);
  try {
    await api("POST", `/api/admin/users/${id}/pin`, { pin });
    if (id === state.me.id) state.me.hasPin = !!pin;
    await openUsers();
    const u = adminUsers.find((x) => x.id === id);
    if (u) fillUser(u);
    status(pin ? "PIN gesetzt" : "PIN entfernt");
  } catch (err) { showErr("#user-error", err); }
}
$("#user-pin-form").addEventListener("submit", (e) => {
  e.preventDefault();
  const pin = e.target.pin.value;
  if (!pin) return showErr("#user-error", "Bitte eine PIN eingeben.");
  setUserPin(pin);
});
$("#user-pin-remove").addEventListener("click", () => {
  const u = adminUsers.find((x) => x.id === +$("#user-form").id.value);
  const msg = u && u.localOnly && !u.oidcLinked
    ? "Dieser Benutzer hat kein Passwort – ohne PIN kann er sich nicht mehr anmelden. PIN trotzdem entfernen?"
    : "PIN dieses Benutzers entfernen?";
  if (confirm(msg)) setUserPin("");
});

// --- Postfächer ---
// Dasselbe Formular dient für Firmenpostfächer (Admin) und für die eigenen
// Postfächer jedes Mitarbeiters („Meine Postfächer“). Eigene Postfächer sieht
// nur der Besitzer; der Server erlaubt dort keine unverschlüsselten Verbindungen.
let adminAccounts = [];
let accountMode = "admin"; // "admin" | "own"
let ownAllowed = true;
const accountBase = () => (accountMode === "own" ? "/api/my/accounts" : "/api/admin/accounts");

function useAccountForm(mode) {
  accountMode = mode;
  $(mode === "own" ? "#account-slot-own" : "#account-slot-admin").append($("#account-form"));
  const f = $("#account-form");
  for (const sel of [f.imapSecurity, f.smtpSecurity]) {
    const none = sel.querySelector("option[value=none]");
    none.hidden = none.disabled = mode === "own";
  }
  $("#account-access-set").hidden = mode === "own";
}

function accountItem(a) {
  return h("li", {},
    h("span", {}, h("b", {}, a.name), ` ${a.imapUser} @ ${a.imapHost}`,
      h("small", { class: a.lastError ? "error" : "" }, a.lastError ? ` – Fehler: ${a.lastError}` : ` – letzter Abgleich: ${fmtAgo(a.lastSync)}`)),
    h("button", { class: "ghost", onclick: () => fillAccount(a) }, "Bearbeiten"));
}

async function openAccounts() {
  useAccountForm("admin");
  const [data, users] = await Promise.all([api("GET", "/api/admin/accounts"), api("GET", "/api/admin/users")]);
  adminAccounts = data.accounts;
  adminUsers = users;
  $("#own-accounts-form").allowed.checked = data.ownAccounts;
  $("#account-list").replaceChildren(...adminAccounts.map(accountItem));
  if (!adminAccounts.length) {
    $("#account-list").append(h("li", {}, h("span", { class: "hint" },
      "Noch kein Postfach. Tragen Sie unten die Zugangsdaten ein – dieselben wie in Outlook oder bei Plesk unter „E-Mail-Konten“.")));
  }
  fillAccount(null);
}

async function openMyAccounts() {
  useAccountForm("own");
  const data = await api("GET", "/api/my/accounts");
  ownAllowed = data.allowed;
  $("#my-accounts-off").hidden = ownAllowed;
  $("#my-account-list").replaceChildren(...data.accounts.map(accountItem));
  if (!data.accounts.length) {
    $("#my-account-list").append(h("li", {}, h("span", { class: "hint" },
      ownAllowed ? "Noch kein eigenes Postfach. Tragen Sie unten die Zugangsdaten ein." : "Kein eigenes Postfach.")));
  }
  fillAccount(null);
}

$("#own-accounts-form").allowed.addEventListener("change", async (e) => {
  try {
    await api("POST", "/api/admin/ownaccounts", { allowed: e.target.checked });
    status(e.target.checked ? "Mitarbeiter dürfen eigene Postfächer anlegen" : "Eigene Postfächer abgeschaltet (bestehende bleiben erhalten)");
  } catch (err) { status(err.message, true); e.target.checked = !e.target.checked; }
});

function fillAccount(a) {
  const f = $("#account-form");
  f.reset();
  f.id.value = a ? a.id : "";
  if (a) {
    for (const k of ["name", "email", "imapHost", "imapPort", "imapSecurity", "imapUser", "smtpHost", "smtpPort", "smtpSecurity", "smtpUser"]) f[k].value = a[k] ?? "";
    f.smtpSamePass.checked = a.smtpSamePass;
  }
  f.imapPass.required = !a;
  f.imapPass.placeholder = a ? "unverändert lassen" : "";
  f.smtpPass.placeholder = a ? "unverändert lassen" : "";
  $("#smtp-pass-row").hidden = f.smtpSamePass.checked;
  $("#account-form-title").textContent = a ? `Postfach bearbeiten: ${a.name}` : accountMode === "own" ? "Eigenes Postfach hinzufügen" : "Neues Postfach";
  $("#account-delete").hidden = !a;
  showErr("#account-error", null);
  $("#account-result").hidden = true;
  if (accountMode === "own") {
    // Abgeschaltet: bestehende eigene Postfächer bleiben bearbeitbar, neue gibt es nicht
    f.hidden = !a && !ownAllowed;
    $("#account-new").hidden = !ownAllowed;
  } else {
    f.hidden = false;
    $("#account-new").hidden = false;
    // Neues Firmenpostfach: vorbelegt mit allen Mitarbeitern, die schon Postfächer sehen
    const staff = adminUsers.filter((u) => u.role !== "admin");
    $("#account-access").dataset.empty = "Es gibt noch keine Mitarbeiter ohne Administratorrechte.";
    checklist($("#account-access"), staff.map((u) => ({ id: u.id, label: u.displayName + (u.disabled ? " (gesperrt)" : "") })),
      a ? a.userIds || [] : staff.filter((u) => u.accounts > 0).map((u) => u.id));
  }
}

function accountBody() {
  const f = $("#account-form");
  const b = {
    id: +f.id.value || 0, name: f.name.value, email: f.email.value,
    imapHost: f.imapHost.value, imapPort: +f.imapPort.value, imapSecurity: f.imapSecurity.value, imapUser: f.imapUser.value, imapPass: f.imapPass.value,
    smtpHost: f.smtpHost.value, smtpPort: +f.smtpPort.value, smtpSecurity: f.smtpSecurity.value, smtpUser: f.smtpUser.value,
    smtpPass: f.smtpSamePass.checked ? "" : f.smtpPass.value, smtpSamePass: f.smtpSamePass.checked,
  };
  if (accountMode === "admin") b.userIds = checkedIds($("#account-access"));
  return b;
}

{
  const f = $("#account-form");
  // Standard-Ports passend zur Verschlüsselung
  const ports = { imap: { tls: 993, starttls: 143, none: 143 }, smtp: { tls: 465, starttls: 587, none: 25 } };
  for (const kind of ["imap", "smtp"]) {
    f[kind + "Security"].addEventListener("change", () => {
      const p = f[kind + "Port"];
      if (Object.values(ports[kind]).includes(+p.value)) p.value = ports[kind][f[kind + "Security"].value];
    });
  }
  // Bei Plesk sind Ein- und Ausgangsserver fast immer gleich
  f.imapHost.addEventListener("change", () => { if (!f.smtpHost.value) f.smtpHost.value = f.imapHost.value; });
  f.email.addEventListener("change", () => { if (!f.imapUser.value) f.imapUser.value = f.email.value; });
  f.smtpSamePass.addEventListener("change", () => { $("#smtp-pass-row").hidden = f.smtpSamePass.checked; });
}

const reloadAccountTab = () => (accountMode === "own" ? openMyAccounts() : openAccounts());

$("#account-new").addEventListener("click", () => fillAccount(null));
$("#account-test").addEventListener("click", async () => {
  const btn = $("#account-test");
  showErr("#account-error", null);
  $("#account-result").hidden = true;
  btn.disabled = true;
  btn.textContent = "Teste …";
  try {
    const r = await api("POST", accountBase() + "/test", accountBody());
    const lines = [r.imap ? `Posteingang: Fehler – ${r.imap}` : "Posteingang (IMAP): in Ordnung"];
    if (r.smtpConfigured) lines.push(r.smtp ? `Postausgang: Fehler – ${r.smtp}` : "Postausgang (SMTP): in Ordnung");
    $("#account-result").textContent = lines.join("  ·  ");
    $("#account-result").className = r.imap || r.smtp ? "error" : "ok";
    $("#account-result").hidden = false;
  } catch (err) { showErr("#account-error", err); }
  finally { btn.disabled = false; btn.textContent = "Verbindung testen"; }
});
$("#account-form").addEventListener("submit", async (e) => {
  e.preventDefault();
  const btn = e.target.querySelector("button[type=submit]");
  showErr("#account-error", null);
  btn.disabled = true;
  btn.textContent = "Prüfe Verbindung …";
  try {
    const r = await api("POST", accountBase(), accountBody());
    await reloadAccountTab();
    await initAccounts();
    status(r.smtp ? `Postfach gespeichert, aber Versand klappt noch nicht: ${r.smtp}` : "Postfach gespeichert – Mails werden jetzt abgerufen (beim ersten Mal kann das dauern).", !!r.smtp);
  } catch (err) { showErr("#account-error", err); }
  finally { btn.disabled = false; btn.textContent = "Speichern"; }
});
$("#account-delete").addEventListener("click", async () => {
  const f = $("#account-form");
  if (!confirm(`Postfach „${f.name.value}“ aus HotelMail entfernen?\n\nDie E-Mails auf dem Mailserver bleiben erhalten, nur der Suchindex wird gelöscht.`)) return;
  try {
    await api("DELETE", `${accountBase()}/${f.id.value}`);
    state.current = null;
    await reloadAccountTab();
    await initAccounts();
    status("Postfach entfernt");
  } catch (err) { showErr("#account-error", err); }
});

// --- System & Port (Admin) ---
let systemInfo = null;
function splitAddr(addr) {
  const i = addr.lastIndexOf(":");
  return [addr.slice(0, i).replace(/^\[|\]$/g, ""), addr.slice(i + 1)];
}

async function openSystem() {
  const [sys, idleCfg, upd, tls, dienst] = await Promise.all([api("GET", "/api/admin/system"), api("GET", "/api/admin/idle"),
    api("GET", "/api/admin/update"), api("GET", "/api/admin/tls"), api("GET", "/api/admin/dienst")]);
  fillUpdate(upd);
  fillTLS(tls);
  fillService(dienst);
  systemInfo = sys;
  const fi = $("#idle-admin-form");
  fi.minutes.value = idleCfg.minutes;
  fi.allowLonger.checked = idleCfg.allowLonger;
  showErr("#idle-admin-error", null);
  const f = $("#system-form");
  const [host, port] = splitAddr(systemInfo.listen || "127.0.0.1:8080");
  const sel = f.host;
  for (const o of [...sel.options]) if (o.dataset.custom) o.remove();
  if (![...sel.options].some((o) => o.value === host)) sel.append(h("option", { value: host, "data-custom": "1" }, host));
  sel.value = host;
  f.port.value = port;
  f.syncMinutes.value = systemInfo.syncMinutes;
  sel.disabled = f.port.disabled = systemInfo.listenLocked;
  f.syncMinutes.disabled = systemInfo.syncLocked;
  $("#system-current").textContent = "Aktuell: " + systemURLs(host, port).join("  ·  ");
  const locked = [];
  if (systemInfo.listenLocked) locked.push("Adresse/Port sind über die Umgebungsvariable HM_LISTEN fest vorgegeben.");
  if (systemInfo.syncLocked) locked.push("Das Abruf-Intervall ist über HM_SYNC_INTERVAL fest vorgegeben.");
  $("#system-locked").textContent = locked.join(" ");
  $("#system-locked").hidden = !locked.length;
  showErr("#system-error", null);
  systemWarning();
}

// Adressen, unter denen HotelMail erreichbar ist: am Rechner selbst und im Netzwerk.
function systemURLs(host, port) {
  const urls = [];
  const any = host === "0.0.0.0" || host === "" || host === "::";
  urls.push(`http://${any ? "127.0.0.1" : host}:${port}`);
  if (any) {
    const scheme = systemInfo?.scheme || "http";
    if (systemInfo?.hostname) urls.push(`${scheme}://${systemInfo.hostname}:${port}`);
    for (const ip of systemInfo?.ips || []) urls.push(`${scheme}://${ip.includes(":") ? `[${ip}]` : ip}:${port}`);
  }
  return urls;
}

function systemWarning() {
  const f = $("#system-form");
  const w = [];
  if (f.host.value !== "127.0.0.1" && f.host.value !== "localhost") {
    const https = systemInfo?.scheme === "https";
    const name = systemInfo?.hostname || "<Rechnername>";
    w.push(https
      ? `Im Netzwerk erreichbar: Kollegen tippen ${name}:${f.port.value} in den Browser – beim ersten Mal führt die Seite „Verbinden“ durch die einmalige Einrichtung des Geräts. Unter Windows den Port ${f.port.value} in der Firewall freigeben (macht der Windows-Dienst automatisch, sonst Befehl siehe Anleitung).`
      : `Im Netzwerk erreichbar: Kollegen öffnen dann http://${name}:${f.port.value}. Unter Windows den Port ${f.port.value} in der Firewall freigeben (macht der Windows-Dienst automatisch, sonst Befehl siehe Anleitung).`);
    if (!https && systemInfo?.secureCookies && !systemInfo?.trustProxy)
      w.push("HTTPS ist ausgeschaltet: Von anderen Rechnern klappt die Anmeldung so nicht. Bitte unten „Verschlüsselung (HTTPS)“ einschalten.");
  }
  if (+f.port.value > 0 && +f.port.value < 1024) w.push("Ports unter 1024 brauchen Administrator-/Root-Rechte.");
  if (systemInfo?.trustProxy) w.push("HotelMail läuft hinter einem Reverse-Proxy – nach einer Portänderung muss dessen Konfiguration angepasst werden.");
  $("#system-warning").textContent = w.join(" ");
  $("#system-warning").hidden = !w.length;
}
$("#system-form").host.addEventListener("change", systemWarning);
// --- Windows-Dienst ---
function fillService(d) {
  const f = $("#service-form");
  f.hidden = !d.available;
  if (!d.available) return;
  const box = $("#service-state");
  const btn = $("#service-install");
  btn.disabled = false;
  showErr("#service-error", d.error ? new Error(d.error) : null);
  if (d.isService) {
    box.replaceChildren(
      h("p", { class: "ok-line" }, "✓ HotelMail läuft als Windows-Dienst: startet automatisch mit dem Server – auch ohne Anmeldung – und nach einem Absturz neu."),
      h("p", { class: "hint" }, `Dienstkonto: ${d.account || "NT SERVICE\\HotelMail"} (ohne Administratorrechte). Protokoll: Datei „hotelmail.log“ im Datenordner. ` +
        "Zum Entfernen am Server eine Eingabeaufforderung als Administrator öffnen, in den HotelMail-Ordner wechseln und „hotelmail.exe dienst entfernen“ eingeben " +
        "(Dateinamen ggf. anpassen, z. B. hotelmail_windows_amd64.exe)."));
    btn.hidden = true;
    return;
  }
  btn.hidden = !d.canInstall;
  box.replaceChildren(
    h("p", {}, d.installed
      ? "Der Windows-Dienst ist eingerichtet, aber gestoppt – HotelMail läuft gerade in einem Fenster."
      : "HotelMail läuft gerade in einem Fenster. Wird es geschlossen, meldet sich jemand ab oder startet der Server neu, ist HotelMail nicht erreichbar."),
    h("p", { class: "hint" }, "Als Windows-Dienst startet HotelMail automatisch mit dem Server – auch ohne dass jemand angemeldet ist – und nach einem Absturz von selbst neu. " +
      "Er läuft mit einem eigenen Konto ohne Administratorrechte, das nur auf den HotelMail-Ordner zugreifen darf. Updates funktionieren weiter wie gewohnt."),
    h("p", { class: "hint" }, "Haben Sie HotelMail in der Aufgabenplanung eingetragen, diese Aufgabe danach bitte löschen."));
  btn.textContent = d.installed ? "Dienst neu einrichten und starten" : "Als Windows-Dienst einrichten";
}
$("#service-form").addEventListener("submit", async (e) => {
  e.preventDefault();
  showErr("#service-error", null);
  if (!confirm("Je nach Windows-Einstellung erscheint gleich AM BILDSCHIRM DES SERVERS die Abfrage „Möchten Sie zulassen, dass durch diese App Änderungen an Ihrem Gerät vorgenommen werden?“ – " +
    "dann bitte dort mit „Ja“ bestätigen. Beim Windows-Konto „Administrator“ erscheint meist keine Abfrage, dann geht es direkt weiter.\n\n" +
    "Danach schließt sich das HotelMail-Fenster und HotelMail läuft als Windows-Dienst weiter. Fortfahren?")) return;
  const btn = $("#service-install");
  btn.disabled = true;
  $("#service-state").replaceChildren(h("p", { class: "busy-line" }, "Dienst wird eingerichtet … (falls am Server eine Windows-Abfrage erscheint, dort mit „Ja“ bestätigen)"));
  try {
    await api("POST", "/api/admin/dienst/einrichten", {});
    $("#service-state").replaceChildren(h("p", { class: "busy-line" }, "Eingerichtet – HotelMail startet jetzt als Windows-Dienst neu …"));
    await waitForRestart();
    location.reload();
  } catch (err) {
    showErr("#service-error", err);
    fillService(await api("GET", "/api/admin/dienst").catch(() => ({ available: true, canInstall: true })));
  }
});

// Wartet, bis der Server weg war und wieder antwortet (höchstens 2 Minuten).
async function waitForRestart() {
  let wasDown = false;
  for (let i = 0; i < 120; i++) {
    await new Promise((r) => setTimeout(r, 1000));
    try {
      const r = await fetch("/api/info", { cache: "no-store" });
      if (r.ok && (wasDown || i > 15)) return;
      if (!r.ok) wasDown = true;
    } catch (_) { wasDown = true; }
  }
}

// --- HTTPS ---
let tlsInfo = null;
function fillTLS(t) {
  tlsInfo = t;
  const f = $("#tls-form");
  f.hidden = !t.available;
  if (!t.available) return;
  f.mode.value = t.mode || "off";
  f.mode.disabled = t.locked;
  f.certFile.value = ""; f.keyFile.value = "";
  $("#tls-locked").textContent = t.locked ? "Die HTTPS-Einstellung ist über Umgebungsvariablen (HM_TLS bzw. HM_TLS_CERT/HM_TLS_KEY) fest vorgegeben." : "";
  $("#tls-locked").hidden = !t.locked;
  $("#tls-download").hidden = !t.cert;
  const info = $("#tls-info");
  info.replaceChildren();
  if (t.cert) {
    const c = t.cert;
    const until = new Date(c.notAfter).toLocaleDateString("de-DE");
    info.append(h("dl", {},
      h("dt", {}, "Gültig für"), h("dd", {}, c.names.join(", ")),
      h("dt", {}, "Ausgestellt von"), h("dd", {}, c.selfSigned ? "HotelMail-Stammzertifikat (nur eigenes Netz)" : (c.issuer || "–")),
      h("dt", {}, "Gültig bis"), h("dd", {}, until + (c.selfSigned ? " (wird automatisch erneuert)" : "")),
      h("dt", {}, "Fingerabdruck"), h("dd", { class: "fp" }, c.fingerprint)));
    if (c.selfSigned && c.caFingerprint) {
      const port = location.port ? ":" + location.port : "";
      const host = c.names.find((n) => /^\d+\.\d+\.\d+\.\d+$/.test(n) && !n.startsWith("127.")) || c.names.find((n) => n !== "localhost" && !n.includes(":")) || location.hostname;
      const link = `http://${host}${port}/verbinden`;
      info.append(
        h("div", { class: "tls-connect" },
          h("p", {}, h("b", {}, "Weitere Geräte verbinden: "), "auf dem Gerät im Browser öffnen:"),
          h("p", { class: "tls-link" }, link),
          h("p", {}, "Die Seite führt durch die Installation (Windows, Mac, iPhone, Android). Prüfcode: ",
            h("b", { class: "fp" }, c.caFingerprint.slice(0, 23)))),
        h("p", { class: "hint" }, "Das Zertifikat muss pro Gerät nur einmal installiert werden – auch wenn HotelMail das Serverzertifikat " +
          "später erneuert. Es gilt nur für Namen und Adressen im eigenen Netz. Für viele PCs: „Zertifikat herunterladen“ und per " +
          "Gruppenrichtlinie unter „Vertrauenswürdige Stammzertifizierungsstellen“ verteilen."));
    }
  }
  info.hidden = !t.cert;
  showErr("#tls-error", t.error ? new Error(t.error) : null);
  tlsModeChanged();
}
function tlsModeChanged() {
  const f = $("#tls-form");
  $("#tls-custom").hidden = f.mode.value !== "custom" || tlsInfo?.locked;
}
$("#tls-form").mode.addEventListener("change", tlsModeChanged);
$("#tls-form").addEventListener("submit", async (e) => {
  e.preventDefault();
  const f = e.target;
  showErr("#tls-error", null);
  const body = { mode: f.mode.value };
  try {
    if (body.mode === "custom") {
      const [cf, kf] = [f.certFile.files[0], f.keyFile.files[0]];
      if (cf || kf) {
        if (!cf || !kf) throw new Error("Bitte Zertifikat und Schlüssel auswählen.");
        [body.cert, body.key] = await Promise.all([cf.text(), kf.text()]);
      } // ohne Dateien: das zuletzt hinterlegte eigene Zertifikat verwenden
    }
    if (body.mode === "off" && location.protocol === "https:" &&
      !confirm("HTTPS ausschalten? Sie selbst und alle Kollegen an anderen Rechnern können sich dann nicht mehr anmelden – nur noch direkt am HotelMail-Rechner über http://127.0.0.1.")) return;
    const t = await api("POST", "/api/admin/tls", body);
    fillTLS(t);
    systemInfo = await api("GET", "/api/admin/system");
    const [host, port] = splitAddr(systemInfo.listen);
    $("#system-current").textContent = "Aktuell: " + systemURLs(host, port).join("  ·  ");
    systemWarning();
    status(t.mode === "off" ? "HTTPS ausgeschaltet" : "HTTPS-Zertifikat übernommen – gilt ab sofort für neue Verbindungen");
  } catch (err) { showErr("#tls-error", err); }
});

// --- Updates ---
function fillUpdate(u) {
  const f = $("#update-form");
  f.mode.value = u.mode;
  f.delayDays.value = u.delayDays;
  $("#update-current").textContent = `Installiert: ${u.version === "dev" ? "eigener Build (dev)" : u.version}` +
    (u.lastCheck ? ` · zuletzt gesucht ${fmtStamp(u.lastCheck)}` : "");
  const notes = [];
  if (!u.official) notes.push("Dieses Programm wurde selbst gebaut (Version „dev“) und aktualisiert sich nicht selbst.");
  else if (!u.keys) notes.push("Im Programm ist noch kein Signaturschlüssel hinterlegt – Updates werden nur angezeigt (siehe docs/UPDATES.md).");
  else if (!u.selfUpdate) notes.push("Selbst-Update ist abgeschaltet (z. B. im Docker-Container) – bitte das Image aktualisieren.");
  if (u.error) notes.push("Suche fehlgeschlagen: " + u.error);
  if (u.bad) notes.push(`Version ${u.latest.tag} ist nach dem Start abgestürzt und wurde gesperrt – es läuft die vorherige Version.`);
  $("#update-note").textContent = notes.join(" ");
  $("#update-note").hidden = !notes.length;
  const box = $("#update-latest");
  const l = u.latest;
  if (u.installed) {
    box.replaceChildren(h("p", { class: "ok" }, `Version ${u.installed} ist heruntergeladen und geprüft` +
      (u.supervised ? " – HotelMail startet neu …" : " und wird beim nächsten Start von HotelMail aktiv.")));
  } else if (u.available) {
    box.replaceChildren(h("div", { class: "update-box" },
      h("p", {}, h("b", {}, `Neue Version ${l.tag}`), ` vom ${fmtDate(l.published, false)}`,
        !l.ready ? " – wird auf GitHub gerade noch gebaut" : u.mode === "auto" && u.dueAt ? ` · wird automatisch installiert ab ${fmtStamp(u.dueAt)} (nachts)` : "",
        " · ", h("a", { href: l.url, target: "_blank", rel: "noopener noreferrer" }, "auf GitHub ansehen")),
      l.notes ? h("pre", { class: "update-notes" }, l.notes) : null));
  } else {
    box.replaceChildren(h("p", { class: "hint" }, l ? `Aktuell – neueste Version ist ${l.tag}.` : u.mode === "off" ? "" : "Noch nicht gesucht."));
  }
  $("#update-install").hidden = !(u.available && u.canInstall && l.ready && !u.installed);
  $("#update-install").disabled = u.installing;
  showErr("#update-error", null);
}

$("#update-check").addEventListener("click", async (e) => {
  e.target.disabled = true;
  try { fillUpdate(await api("POST", "/api/admin/update/check")); } catch (err) { showErr("#update-error", err); }
  e.target.disabled = false;
});

$("#update-install").addEventListener("click", async (e) => {
  if (!confirm("Update jetzt installieren? HotelMail startet danach neu – alle Kollegen sind für wenige Sekunden nicht verbunden.")) return;
  const btn = e.target;
  btn.disabled = true;
  btn.textContent = "Lädt und prüft …";
  try {
    const before = (await api("GET", "/api/admin/update")).version;
    const r = await api("POST", "/api/admin/update/install");
    if (!r.restarting) { fillUpdate(await api("GET", "/api/admin/update")); return; }
    status("Update installiert – HotelMail startet neu …");
    // Warten, bis die neue Version antwortet, dann neu laden
    for (let i = 0; i < 90; i++) {
      await new Promise((res) => setTimeout(res, 2000));
      try {
        const u = await api("GET", "/api/admin/update");
        if (u.version !== before) { location.reload(); return; }
      } catch (_) { /* startet gerade */ }
    }
    status("HotelMail antwortet nicht mehr – bitte im Fenster bzw. Protokoll des Servers nachsehen.", true);
  } catch (err) { showErr("#update-error", err); }
  finally { btn.disabled = false; btn.textContent = "Jetzt installieren"; }
});

$("#update-form").addEventListener("submit", async (e) => {
  e.preventDefault();
  const f = e.target;
  try {
    fillUpdate(await api("POST", "/api/admin/update/settings", { mode: f.mode.value, delayDays: +f.delayDays.value }, true));
    status("Update-Einstellungen gespeichert");
  } catch (err) { showErr("#update-error", err); }
});

$("#idle-admin-form").addEventListener("submit", async (e) => {
  e.preventDefault();
  const f = e.target;
  showErr("#idle-admin-error", null);
  try {
    const r = await api("POST", "/api/admin/idle", { minutes: +f.minutes.value, allowLonger: f.allowLonger.checked }, true);
    setupIdle(r.me);
    status(`Automatische Abmeldung: ${fmtMin(r.minutes)}` + (r.allowLonger ? " (Mitarbeiter dürfen länger einstellen)" : ""));
  } catch (err) { showErr("#idle-admin-error", err); }
});
$("#system-form").port.addEventListener("input", systemWarning);

$("#system-form").addEventListener("submit", async (e) => {
  e.preventDefault();
  const f = e.target;
  showErr("#system-error", null);
  const host = f.host.value, port = f.port.value;
  const listen = (host.includes(":") ? `[${host}]` : host) + ":" + port;
  const loopback = ["localhost", "127.0.0.1", "[::1]"].includes(location.hostname);
  if (!systemInfo.listenLocked && listen !== systemInfo.listen) {
    if (host === "127.0.0.1" && !loopback &&
      !confirm("Danach ist HotelMail nur noch direkt an diesem Rechner erreichbar – auch Sie verlieren hier die Verbindung. Fortfahren?")) return;
  }
  try {
    const r = await api("POST", "/api/admin/system", {
      listen: systemInfo.listenLocked ? "" : listen,
      syncMinutes: systemInfo.syncLocked ? 0 : +f.syncMinutes.value,
    });
    if (r.moved && !systemInfo.trustProxy) {
      const url = `${location.protocol}//${location.hostname}:${r.port}/#einstellungen/system`;
      status(`HotelMail läuft jetzt auf Port ${r.port} – Sie werden weitergeleitet …`);
      // Lesezeichen anpassen! Beim nächsten Start gilt der neue Port ebenfalls.
      setTimeout(() => { location.href = url; }, 1200);
      return;
    }
    status(r.moved ? `Port geändert auf ${r.port} – bitte Reverse-Proxy anpassen.` : "Einstellungen übernommen");
    await openSystem();
  } catch (err) { showErr("#system-error", err); }
});

// --- Schmale Bildschirme (Handy, Tablet) -------------------------------------------------
// Tablet: Liste und Mail wechseln sich ab. Handy zusätzlich: Ordner und Postfach-Auswahl
// in einer Seitenleiste, die über ☰ eingeblendet wird. Funktionen bleiben dieselben.
const narrowMQ = matchMedia("(max-width: 1000px)");
const phoneMQ = matchMedia("(max-width: 700px)");

function setReading(on) {
  const app = $("#app-view");
  if (app.classList.contains("reading") === on) return;
  app.classList.toggle("reading", on);
  // Zurück-Taste des Handys schließt die Mail statt HotelMail zu verlassen
  if (on && narrowMQ.matches) history.pushState({ hmReader: 1 }, "");
  else if (!on && history.state?.hmReader) history.back();
  if (!on) document.querySelector("#msg-list .msg.selected")?.scrollIntoView({ block: "nearest" });
}
function updateReaderBar() {
  const idx = state.messages.findIndex((m) => m.id === state.selectedId);
  $("#reader-prev").disabled = idx <= 0;
  $("#reader-next").disabled = idx < 0 || idx >= state.messages.length - 1;
  $("#reader-where").textContent = $("#list-head .list-title")?.textContent || "";
}
function stepMessage(d) {
  const idx = state.messages.findIndex((m) => m.id === state.selectedId);
  const n = idx < 0 ? null : state.messages[idx + d];
  if (n) state.view === "archive" ? openArchived(n.id) : openMessage(n.id);
}
addEventListener("popstate", () => {
  const app = $("#app-view");
  if (app.classList.contains("reading") && !history.state?.hmReader) app.classList.remove("reading");
});
$("#reader-back").addEventListener("click", () => setReading(false));
$("#reader-prev").addEventListener("click", () => stepMessage(-1));
$("#reader-next").addEventListener("click", () => stepMessage(1));

function setSide(open) {
  $("#app-view").classList.toggle("side-open", open);
  $("#nav-btn").setAttribute("aria-expanded", open);
}
$("#nav-btn").addEventListener("click", () => {
  if (!$("#settings-view").hidden) closeSettings();
  setSide(!$("#app-view").classList.contains("side-open"));
});
$("#side-backdrop").addEventListener("click", () => setSide(false));
$("#account-select").addEventListener("change", () => setSide(false));

// Postfach-Auswahl: auf dem Handy in der Seitenleiste, sonst in der Kopfzeile
function placeAccountSelect() {
  const sel = $("#account-select");
  if (phoneMQ.matches) $("#side-head").append(sel);
  else $("#brand").after(sel);
  if (!phoneMQ.matches) setSide(false);
}
phoneMQ.addEventListener("change", placeAccountSelect);
placeAccountSelect();

// --- Änderungen aus anderen Programmen sofort übernehmen ---------------------------------
// Der Server zählt je Postfach mit, wenn sich etwas ändert (auch durch Outlook, Handy,
// Kollegen). Alle paar Sekunden wird nur dieser Zähler abgefragt; Liste und Ordner
// werden nur bei einer Änderung neu geladen.
let changeBusy = false;
async function checkChanges() {
  if (changeBusy || $("#app-view").hidden || !state.accountId || document.visibilityState !== "visible") return;
  changeBusy = true;
  try {
    const acc = state.accountId;
    const { gen } = await api("GET", `/api/accounts/${acc}/changes`);
    if (acc !== state.accountId) return;
    if (!changeSeen || changeSeen.acc !== acc) { changeSeen = { acc, gen }; return; }
    if (gen === changeSeen.gen) return;
    changeSeen.gen = gen;
    await refreshCounts();
    if ($("#settings-view").hidden) await reloadListKeep();
  } catch (_) { /* nächster Versuch */ } finally { changeBusy = false; }
}
setInterval(checkChanges, 5000);
document.addEventListener("visibilitychange", checkChanges);

// --- Browser-Benachrichtigungen bei neuen Mails ------------------------------------------
// Die Oberfläche fragt den Server alle 15 Sekunden nach neuen, ungelesenen Mails im
// Posteingang (auch im Hintergrund-Tab; der Browser bremst das dort auf etwa 1×/Minute).
// Gemeldet wird nur, wenn HotelMail gerade nicht im Vordergrund ist. Nichts geht an
// fremde Push-Dienste. Einstellungen je Browser und Benutzer im localStorage.
const notify = { cursor: null, busy: false, reg: null };
const notifyKey = () => `hm-notify-${state.me?.id}`;
function notifyPrefs() {
  try { return { on: false, preview: true, silent: false, accounts: null, ...JSON.parse(localStorage.getItem(notifyKey()) || "{}") }; }
  catch (_) { return { on: false, preview: true, silent: false, accounts: null }; }
}
const notifySupported = () => "Notification" in window && window.isSecureContext;

async function notifyRegister() {
  if (notify.reg || !("serviceWorker" in navigator) || !window.isSecureContext) return notify.reg;
  try {
    await navigator.serviceWorker.register("/sw.js");
    notify.reg = await navigator.serviceWorker.ready; // erst nutzbar, wenn er aktiv ist
  } catch (_) { notify.reg = null; }
  return notify.reg;
}

async function showNotice(title, opts, onclick) {
  const reg = await notifyRegister();
  if (reg) return reg.showNotification(title, opts);
  const n = new Notification(title, opts); // ohne Service Worker (z. B. ältere Browser)
  n.onclick = () => { window.focus(); n.close(); onclick?.(); };
}

function accountName(id) {
  return state.accounts.find((a) => a.id === id)?.name || "HotelMail";
}

async function checkNotify() {
  const p = notifyPrefs();
  if (notify.busy || !state.me || $("#app-view").hidden || !p.on || !notifySupported() || Notification.permission !== "granted") {
    if (!p.on) notify.cursor = null;
    return;
  }
  notify.busy = true;
  try {
    const q = new URLSearchParams({ after: notify.cursor || "0" });
    if (Array.isArray(p.accounts)) q.set("accounts", p.accounts.join(",") || "0");
    const r = await api("GET", "/api/notify?" + q);
    const first = notify.cursor === null;
    notify.cursor = r.cursor;
    if (first || !r.mails.length) return;
    if (document.visibilityState === "visible" && document.hasFocus()) return; // man sieht es ja
    const icon = "/apple-touch-icon.png";
    if (r.mails.length > 3) {
      await showNotice(`${r.mails.length} neue E-Mails`, { body: [...new Set(r.mails.map((m) => accountName(m.accountId)))].join(", "),
        tag: "hm-sammel", icon, silent: p.silent, data: {} });
      return;
    }
    for (const m of r.mails) {
      const data = { id: m.id, accountId: m.accountId, folderId: m.folderId };
      const title = p.preview ? (m.fromName || m.fromAddr) : `Neue E-Mail in ${accountName(m.accountId)}`;
      const body = p.preview ? `${m.subject || "(kein Betreff)"}\n${accountName(m.accountId)}` : "";
      await showNotice(title, { body, tag: `hm-${m.id}`, icon, silent: p.silent, data }, () => openFromNotice(data));
    }
  } catch (_) { /* nächster Versuch */ } finally { notify.busy = false; }
}
setInterval(checkNotify, 15000);

// Mail aus einer Benachrichtigung öffnen: Postfach und Posteingang wählen, dann die Mail
async function openFromNotice(d) {
  if (!d || !d.id || !state.accounts.find((a) => a.id === d.accountId)) return;
  if (!$("#settings-view").hidden) closeSettings();
  if (state.accountId !== d.accountId) {
    state.accountId = d.accountId;
    $("#account-select").value = d.accountId;
    await loadFolders(false);
  }
  if (state.view !== "folder" || state.folderId !== d.folderId) await openFolder(d.folderId);
  await openMessage(d.id);
}
if ("serviceWorker" in navigator) {
  navigator.serviceWorker.addEventListener("message", (e) => { if (e.data?.hmOpen) openFromNotice(e.data.hmOpen); });
}

function fillNotifyForm() {
  const f = $("#notify-form"), p = notifyPrefs();
  f.on.checked = p.on && notifySupported() && Notification.permission === "granted";
  f.preview.checked = p.preview;
  f.silent.checked = p.silent;
  const sel = Array.isArray(p.accounts) ? new Set(p.accounts) : null;
  $("#notify-accounts").replaceChildren(...(state.accounts.length > 1 ? [h("div", { class: "hint" }, "Für diese Postfächer:"),
    ...state.accounts.map((a) => h("label", { class: "check" },
      h("input", { type: "checkbox", value: a.id, checked: !sel || sel.has(a.id) }), a.personal ? `${a.name} (eigenes)` : a.name))] : []));
  let st;
  if (!window.isSecureContext) st = "Benachrichtigungen gehen nur, wenn HotelMail über https:// aufgerufen wird (z. B. über den Nginx Proxy Manager), nicht über http://<IP>.";
  else if (!("Notification" in window)) st = "Dieser Browser unterstützt keine Benachrichtigungen. Auf dem iPhone: HotelMail erst über „Teilen → Zum Home-Bildschirm“ hinzufügen und von dort öffnen.";
  else if (Notification.permission === "denied") st = "Der Browser hat Benachrichtigungen für HotelMail blockiert. Freigeben über das Schloss-Symbol links neben der Adresse → Benachrichtigungen → Zulassen, dann die Seite neu laden.";
  else st = "Die Benachrichtigung erscheint nur, solange HotelMail in einem Tab oder Fenster geöffnet ist (es darf im Hintergrund oder minimiert sein).";
  $("#notify-state").textContent = st;
  showErr("#notify-error", null);
}

async function askNotifyPermission() {
  if (!notifySupported()) throw new Error("Benachrichtigungen sind hier nicht möglich (siehe Hinweis).");
  if (Notification.permission === "default") await Notification.requestPermission();
  if (Notification.permission !== "granted") throw new Error("Der Browser hat keine Benachrichtigungen erlaubt.");
  await notifyRegister();
}

$("#notify-form").addEventListener("submit", async (e) => {
  e.preventDefault();
  const f = e.target;
  showErr("#notify-error", null);
  try {
    if (f.on.checked) await askNotifyPermission();
    const boxes = [...$("#notify-accounts").querySelectorAll("input")];
    const accounts = boxes.length && boxes.some((b) => !b.checked) ? boxes.filter((b) => b.checked).map((b) => +b.value) : null;
    localStorage.setItem(notifyKey(), JSON.stringify({ on: f.on.checked, preview: f.preview.checked, silent: f.silent.checked, accounts }));
    notify.cursor = null;
    fillNotifyForm();
    checkNotify();
    status(f.on.checked ? "Benachrichtigungen eingeschaltet" : "Benachrichtigungen ausgeschaltet");
  } catch (err) { fillNotifyForm(); showErr("#notify-error", err); }
});
$("#notify-test").addEventListener("click", async () => {
  showErr("#notify-error", null);
  try {
    await askNotifyPermission();
    const f = $("#notify-form");
    await showNotice(f.preview.checked ? "Erika Mustermann" : "Neue E-Mail in HotelMail",
      { body: f.preview.checked ? "Anfrage Doppelzimmer\n(Test von HotelMail)" : "(Test von HotelMail)", tag: "hm-test",
        icon: "/apple-touch-icon.png", silent: f.silent.checked, data: {} });
    fillNotifyForm();
  } catch (err) { showErr("#notify-error", err); }
});

// Liste neu laden, ohne dass sie springt: gleich viele Seiten, gleiche Scrollposition
async function reloadListKeep() {
  if (state.view === "archive") return; // das Archiv ändert sich nur durch Zuwachs
  const list = $("#msg-list");
  const top = list.scrollTop;
  const had = state.messages.length;
  const status0 = $("#status").textContent;
  await loadList();
  for (let i = 0; i < 10 && state.more && state.messages.length < had; i++) await loadList(true);
  list.scrollTop = top;
  if (status0 && /Verschoben|gelöscht|Papierkorb|gesendet/i.test(status0)) status(status0);
  // Ist die geöffnete Mail woanders verschoben oder gelöscht worden?
  const cur = state.current?.message;
  if (!cur || state.messages.some((m) => m.id === cur.id)) return;
  try {
    await api("GET", `/api/messages/${cur.id}/thread`);
  } catch (_) {
    if (state.current?.message.id !== cur.id) return;
    state.current = null;
    state.selectedId = null;
    $("#reader").replaceChildren(h("div", { class: "empty" },
      "Diese Mail wurde inzwischen in einem anderen Programm verschoben oder gelöscht."));
  }
}

// --- Sonstiges ------------------------------------------------------------------------
$("#user-btn").addEventListener("click", () => { $("#user-menu").hidden = !$("#user-menu").hidden; });
document.addEventListener("click", (e) => { if (!e.target.closest(".menu")) $("#user-menu").hidden = true; });
$("#account-select").addEventListener("change", async (e) => {
  state.accountId = +e.target.value;
  state.query = "";
  $("#search").value = "";
  await loadFolders(true);
});
$("#sync-btn").addEventListener("click", async () => {
  await api("POST", "/api/sync").catch(() => {});
  status("Abruf gestartet …");
  setTimeout(async () => { await refreshCounts(); if (!state.query) loadList(); }, 3000);
});

// --- Drucken -------------------------------------------------------------------------
// Eigene Druckseite in einem neuen Tab: nur diese Nachricht (ohne zitierten Verlauf)
// oder der ganze Verlauf. Externe Bilder nur, wenn sie gerade angezeigt werden.
function printMail(m, scope) {
  const q = new URLSearchParams({ umfang: scope });
  try { q.set("tz", Intl.DateTimeFormat().resolvedOptions().timeZone || ""); } catch { /* ältere Browser */ }
  if (state.readerImages && state.current?.message?.id === m.id) q.set("images", "1");
  const w = window.open(`/api/messages/${m.id}/drucken?${q}`, "_blank");
  if (!w) status("Der Browser hat das Druckfenster blockiert – Pop-ups für HotelMail erlauben.");
}

function printItems(m) {
  const n = m.threadSize || state.messages.find((x) => x.id === m.id)?.threadSize || 0;
  return [
    ctxItem("Nur diese Nachricht", () => printMail(m, "mail"), { title: "Ohne den zitierten Verlauf darunter" }),
    ctxItem(n > 1 ? `Ganzer Verlauf (${n} Mails)` : "Ganzer Verlauf", () => printMail(m, "verlauf"),
      { title: "Alle Mails des Gesprächs, neueste zuerst" }),
  ];
}

function hoverMailId() {
  const li = [...document.querySelectorAll("#msg-list .msg[data-id]:hover")].pop();
  return li ? +li.dataset.id : 0;
}

// Tastenkürzel: j/k = nächste/vorige, r = antworten, / = suchen, Entf = löschen
document.addEventListener("keydown", (e) => {
  // Strg+P bei geöffneter Mail: die Mail drucken statt der ganzen Seite
  if ((e.ctrlKey || e.metaKey) && !e.altKey && e.key.toLowerCase() === "p" && state.current?.message &&
      $("#settings-view").hidden && !document.querySelector("dialog[open]")) {
    e.preventDefault();
    printMail(state.current.message, "mail");
    return;
  }
  if (e.target.closest("input, textarea, select, dialog, [contenteditable]") || !$("#settings-view").hidden) return;
  const idx = state.messages.findIndex((m) => m.id === state.selectedId);
  if (e.key === "j" || e.key === "ArrowDown") { const n = state.messages[idx + 1]; if (n) { openMessage(n.id); e.preventDefault(); } }
  else if (e.key === "k" || e.key === "ArrowUp") { const p = state.messages[idx - 1]; if (p) { openMessage(p.id); e.preventDefault(); } }
  else if (e.key === "r" && state.current) openCompose("reply");
  else if (e.key === "/") { e.preventDefault(); $("#search").focus(); }
  else if (e.key === "Delete") {
    // Maus über einer Mail in der Liste: diese (ohne sie zu öffnen), sonst die geöffnete
    const id = hoverMailId() || state.selectedId;
    if (id) { e.preventDefault(); deleteMessage(id); }
  }
  else if (e.key === "Escape" && narrowMQ.matches) { setReading(false); setSide(false); }
});

// --- Spam-/Phishing-Einschätzung -----------------------------------------------------
const RISK_SUSPICIOUS = 35, RISK_LIKELY = 60;

function riskTag(m) {
  if ((m.phish || 0) >= RISK_LIKELY) return h("span", { class: "risk-tag phish", title: `Phishing-Risiko ${m.phish} %` }, "Phishing?");
  if ((m.phish || 0) >= RISK_SUSPICIOUS) return h("span", { class: "risk-tag warn", title: `Phishing-Risiko ${m.phish} %` }, "Verdächtig");
  if ((m.spam || 0) >= RISK_LIKELY) return h("span", { class: "risk-tag spam", title: `Spam-Risiko ${m.spam} %` }, "Spam?");
  return null;
}

// Eingeklappte Warnungen (je Mail) und Anhangsleiste (allgemein) merkt sich der Browser.
const riskCollapsed = new Set(loadPref("hm-risk-eingeklappt", []));
function setRiskCollapsed(id, on) {
  riskCollapsed.delete(id);
  if (on) riskCollapsed.add(id);
  savePref("hm-risk-eingeklappt", [...riskCollapsed].slice(-500));
}
function loadPref(key, def) {
  try { const v = JSON.parse(localStorage.getItem(key)); return v ?? def; } catch (_) { return def; }
}
function savePref(key, v) {
  try { localStorage.setItem(key, JSON.stringify(v)); } catch (_) { /* privater Modus */ }
}

// Anhangsleiste: bei vielen Dateien auf eine Zeile eingeklappt (eingebettete
// Logos und Signaturbilder zeigt der Server ohnehin nicht als Anhang).
const ATTACH_FOLD = 4;
const VIEWABLE = /\.(pdf|png|jpe?g|gif|webp|txt|csv|log)$/i;
function attachBar(m, all, base = `/api/messages/${m.id}`) {
  // PDF, Bilder und Text öffnet der Browser selbst (neuer Tab), alles andere wird heruntergeladen
  const chip = (a) => h("a", VIEWABLE.test(a.filename)
    ? { href: `${base}/attachments/${a.index}?view=1`, target: "_blank", rel: "noopener", title: `${a.filename} – im Browser öffnen` }
    : { href: `${base}/attachments/${a.index}`, download: a.filename, title: `${a.filename} – herunterladen` },
    icon("clip"), h("span", { class: "att-name" }, a.filename), h("small", {}, fmtSize(a.size)));
  if (all.length <= ATTACH_FOLD) return h("div", { class: "rd-attach" }, all.map(chip));
  const open = loadPref("hm-anhaenge-offen", false); // einmal aufgeklappt, bleibt es so
  const total = all.reduce((n, a) => n + (a.size || 0), 0);
  const bar = h("div", { class: "rd-attach foldable" + (open ? "" : " folded") });
  const toggle = h("button", { class: "att-toggle", "aria-expanded": String(open),
    title: open ? "Anhänge auf eine Zeile verkleinern" : "Alle Anhänge anzeigen",
    onclick: () => { savePref("hm-anhaenge-offen", !open); bar.replaceWith(attachBar(m, all, base)); } },
    h("span", { class: "att-caret" }, open ? "▾" : "▸"), `${all.length} Anhänge · ${fmtSize(total)}`);
  bar.append(toggle, h("div", { class: open ? "att-all" : "att-line" }, all.map(chip)));
  return bar;
}

function riskBanner(data) {
  const r = data.risk;
  const m = data.message;
  if (!r) return null;
  const phish = r.phish >= RISK_SUSPICIOUS;
  const spam = !phish && r.spam >= RISK_SUSPICIOUS;
  if (!phish && !spam) return null;
  const level = phish
    ? (r.phish >= RISK_LIKELY ? "Vorsicht: wahrscheinlich Phishing" : "Achtung: diese Mail ist verdächtig")
    : (r.spam >= RISK_LIKELY ? "Wahrscheinlich Spam" : "Möglicherweise Spam");
  const pct = phish ? r.phish : r.spam;
  const spamFolder = specialFolder("\\Junk", "spam", "junk", "junk-e-mail");
  const cls = "risk-banner " + (phish ? (r.phish >= RISK_LIKELY ? "high" : "mid") : "spam");
  const fill = h("span", { class: "risk-fill" });
  fill.style.width = pct + "%";
  const label = `${phish ? "Phishing" : "Spam"}-Risiko ${pct} %`;
  // Eingeklappt bleibt eine schmale Zeile stehen – ganz verschwinden soll die Warnung nie.
  if (riskCollapsed.has(m.id)) {
    return h("div", { class: cls + " collapsed", role: "note" },
      h("div", { class: "risk-head" },
        h("strong", {}, level), h("span", { class: "risk-meter" }, label),
        h("button", { class: "risk-toggle", title: "Warnung wieder vollständig anzeigen",
          onclick: (e) => { setRiskCollapsed(m.id, false); e.target.closest(".risk-banner").replaceWith(riskBanner(data)); } }, "Details")));
  }
  return h("div", { class: cls, role: "alert" },
    h("div", { class: "risk-head" },
      h("strong", {}, level),
      h("span", { class: "risk-meter", title: "Einschätzung anhand der unten genannten Hinweise" },
        h("span", { class: "risk-bar" }, fill), label),
      h("button", { class: "risk-toggle", title: "Warnung auf eine Zeile verkleinern (für diese Mail)",
        onclick: (e) => { setRiskCollapsed(m.id, true); e.target.closest(".risk-banner").replaceWith(riskBanner(data)); } }, "Einklappen")),
    h("ul", {}, r.reasons.map((x) => h("li", {}, x))),
    phish ? h("p", {}, "Keine Links anklicken, keine Anhänge öffnen und keine Zugangs- oder Kartendaten eingeben. "
      + "Im Zweifel direkt beim Absender nachsehen – z. B. im Booking.com-Extranet über die gewohnte Adresse, nicht über diese Mail."
      + (data.textMode && r.phish >= RISK_LIKELY ? " Die Mail wird deshalb als reiner Text ohne anklickbare Links angezeigt." : "")) : null,
    (spamFolder && spamFolder.id !== m.folderId) || spam
      ? h("div", { class: "risk-actions" },
        spam ? h("button", { title: "Bilder anzeigen und Mails dieses Absenders nie mehr als Spam markieren", onclick: (e) => {
          e.stopPropagation();
          const b = e.currentTarget.getBoundingClientRect();
          // Liegt die Mail im Spam-Ordner, kommt sie gleich zurück in den Posteingang
          const inbox = state.folders.find((f) => f.name.toUpperCase() === "INBOX");
          const back = spamFolder && spamFolder.id === m.folderId && inbox;
          showCtxMenu(trustItems(m, () => back ? moveMessage(m.id, inbox.id) : openMessage(m.id)), b.left, b.bottom + 4,
            back ? "Kein Spam – Absender ist sicher, zurück in den Posteingang" : "Kein Spam – Absender ist sicher");
        } }, "Kein Spam – Absender ist sicher …") : null,
        spamFolder && spamFolder.id !== m.folderId ? h("button", { onclick: async () => {
          await moveMessage(m.id, spamFolder.id);
          $("#reader").replaceChildren(h("div", { class: "empty" }, "In den Spam-Ordner verschoben"));
        } }, "In den Spam-Ordner") : null)
      : null);
}

// --- Regeln (Auto-Sortierer) ------------------------------------------------------------
const ruleFieldNames = { from: "Absender enthält", subject: "Betreff enthält", to: "Empfänger enthält" };
let ruleEditing = null;

function ruleFromMail(m) {
  return { id: 0, accountId: state.accountId, name: m.fromName || m.fromAddr, enabled: true, markRead: false,
    folderId: 0, conds: [{ field: "from", value: m.fromAddr }], applyNow: true };
}

function ruleSummary(r) {
  const c = r.conds.map((x) => `${ruleFieldNames[x.field] || x.field} „${x.value}“`).join(" und ");
  return `Wenn ${c} → ${folderPath(r.folderId) || "?"}${r.markRead ? " (als gelesen)" : ""}`;
}

function condRow(c) {
  const row = h("div", { class: "cond-row" },
    h("select", { name: "field", "aria-label": "Bedingung" },
      ...Object.entries(ruleFieldNames).map(([k, v]) => h("option", { value: k, selected: k === c.field }, v))),
    h("input", { name: "value", value: c.value || "", maxlength: "200", placeholder: "z. B. @booking.com oder Rechnung", "aria-label": "Suchbegriff" }),
    h("button", { type: "button", class: "ghost", title: "Bedingung entfernen", onclick: () => { row.remove(); rulePreview(); } }, "×"));
  return row;
}

function ruleFromForm() {
  const f = $("#rule-form");
  return {
    id: ruleEditing?.id || 0, accountId: ruleEditing?.accountId || state.accountId,
    name: f.name.value, folderId: +f.folderId.value || 0, markRead: f.markRead.checked, enabled: f.enabled.checked,
    applyNow: f.applyNow.checked,
    conds: [...document.querySelectorAll("#rule-conds .cond-row")].map((r) => ({
      field: r.querySelector("select").value, value: r.querySelector("input").value })),
  };
}

function openRuleDialog(rule) {
  ruleEditing = rule;
  const f = $("#rule-form");
  $("#rule-title").textContent = rule.id ? "Regel bearbeiten" : "Neue Regel";
  f.name.value = rule.name || "";
  f.markRead.checked = !!rule.markRead;
  f.enabled.checked = rule.enabled !== false;
  f.applyNow.checked = rule.id ? false : rule.applyNow !== false;
  $("#rule-conds").replaceChildren(...(rule.conds.length ? rule.conds : [{ field: "from", value: "" }]).map(condRow));
  const inbox = state.folders.find((x) => x.name.toUpperCase() === "INBOX");
  f.folderId.replaceChildren(h("option", { value: "" }, "Ordner wählen …"),
    ...sortFolders(state.folders).filter((x) => !x.noSelect && x.id !== inbox?.id)
      .map((x) => h("option", { value: x.id, selected: x.id === rule.folderId }, "  ".repeat(x.depth) + folderLabel(x)[0])));
  showErr("#rule-error", null);
  $("#rule-preview").textContent = "";
  $("#rule-dialog").showModal();
  rulePreview();
}

let rulePreviewTimer = 0;
function rulePreview() {
  clearTimeout(rulePreviewTimer);
  rulePreviewTimer = setTimeout(async () => {
    const r = ruleFromForm();
    if (!r.conds.some((c) => c.value.trim())) { $("#rule-preview").textContent = ""; return; }
    try {
      const p = await api("POST", "/api/rules/preview", r);
      $("#rule-preview").textContent = p.count
        ? `Passt im Moment auf ${p.count} Mail${p.count === 1 ? "" : "s"} im Posteingang, z. B. „${p.examples.slice(0, 3).join("“, „")}“.`
        : "Passt im Moment auf keine Mail im Posteingang.";
    } catch (_) { /* Vorschau ist nur eine Hilfe */ }
  }, 300);
}

$("#rule-form").addEventListener("input", rulePreview);
$("#rule-add-cond").addEventListener("click", () => {
  if (document.querySelectorAll("#rule-conds .cond-row").length >= 5) return;
  $("#rule-conds").append(condRow({ field: "subject", value: "" }));
});
$("#rule-cancel").addEventListener("click", () => $("#rule-dialog").close());
$("#rule-form").addEventListener("submit", async (e) => {
  e.preventDefault();
  const r = ruleFromForm();
  try {
    const res = await api("POST", "/api/rules", r);
    $("#rule-dialog").close();
    let msg = "Regel gespeichert";
    if (r.applyNow) msg += res.moved ? ` – ${res.moved} Mail${res.moved === 1 ? "" : "s"} verschoben` : " – keine vorhandene Mail passte";
    if (res.error) msg += ". " + res.error;
    if (res.moved) {
      await refreshCounts();
      await loadList();
    }
    status(msg, !!res.error);
    if (!$("[data-panel=regeln]").hidden) openRules();
  } catch (err) { showErr("#rule-error", err); }
});

async function openRules() {
  const acc = state.accounts.find((a) => a.id === state.accountId);
  $("#rules-account-name").textContent = acc ? `„${acc.name}“` : "";
  let data;
  try { data = await api("GET", `/api/rules?account=${state.accountId}`); } catch (err) { status(err.message, true); return; }
  const rules = data.rules || [];
  const list = $("#rule-list");
  if (!rules.length) {
    list.replaceChildren(h("li", { class: "hint" }, "Noch keine Regeln."));
    return;
  }
  list.replaceChildren(...rules.map((r, i) => h("li", { class: "rule" + (r.enabled ? "" : " off") },
    h("div", { class: "rule-main" },
      h("strong", {}, r.name || "(ohne Namen)", r.enabled ? null : h("span", { class: "chip" }, "ausgeschaltet")),
      h("div", {}, ruleSummary(r)),
      h("small", { class: "hint" }, r.hits ? `${r.hits}× angewendet, zuletzt ${fmtDate(r.lastHit)}` : "noch nicht angewendet",
        r.createdBy ? ` · angelegt von ${r.createdBy}` : "")),
    h("div", { class: "rule-ctl" },
      h("button", { class: "ghost", title: "nach oben", "aria-label": "nach oben", disabled: i === 0, onclick: () => moveRule(r.id, -1) }, icon("arrowUp")),
      h("button", { class: "ghost", title: "nach unten", "aria-label": "nach unten", disabled: i === rules.length - 1, onclick: () => moveRule(r.id, 1) }, icon("arrowDown")),
      h("button", { class: "ghost", onclick: () => runRule(r) }, "Jetzt anwenden"),
      h("button", { class: "ghost", onclick: () => openRuleDialog(r) }, "Bearbeiten"),
      h("button", { class: "ghost danger", onclick: () => deleteRule(r) }, "Löschen")))));
}

async function moveRule(id, dir) {
  try { await api("POST", `/api/rules/${id}/move`, { dir }); openRules(); } catch (err) { status(err.message, true); }
}
async function runRule(r) {
  try {
    const res = await api("POST", `/api/rules/${r.id}/run`);
    status(res.moved ? `${res.moved} Mail${res.moved === 1 ? "" : "s"} nach ${folderPath(r.folderId)} verschoben` : "Keine Mail im Posteingang passt zu dieser Regel");
    refreshCounts();
    openRules();
  } catch (err) { status(err.message, true); }
}
async function deleteRule(r) {
  if (!confirm(`Regel „${r.name || ruleSummary(r)}“ löschen?`)) return;
  try { await api("DELETE", `/api/rules/${r.id}`); openRules(); } catch (err) { status(err.message, true); }
}
$("#rule-new").addEventListener("click", () => openRuleDialog({ id: 0, accountId: state.accountId, name: "", enabled: true, conds: [], folderId: 0, applyNow: true }));

// Regelmäßig neue Mails anzeigen (nur wenn der Benutzer oben in der Liste ist)
setInterval(async () => {
  if ($("#app-view").hidden || !state.accountId) return;
  await refreshCounts();
  if (!state.query && $("#msg-list").scrollTop < 50 && !$("#compose").open) {
    const newest = (list) => Math.max(0, ...list.map((m) => m.received || m.date));
    const before = newest(state.messages);
    await loadList();
    if (newest(state.messages) > before) status("Neue Nachrichten");
  }
}, 60000);

start().catch((err) => { if (!(err instanceof ApiError)) status(err.message, true); });

// Rechte Maustaste: nur dort, wo HotelMail ein eigenes Menü hat (Ordner, Mails, Text beim
// Schreiben). Sonst kein Browser-Menü – außer in Eingabefeldern (Kopieren/Einfügen) und
// mit gedrückter Umschalttaste. Der Mailtext liegt in einem eigenen Rahmen und ist ausgenommen.
document.addEventListener("contextmenu", (e) => {
  if (e.defaultPrevented || e.shiftKey) return;
  if (e.target.closest?.("input, textarea, select")) return;
  e.preventDefault();
  // Handy: langes Drücken meldet sich erst, wenn das Menü schon unter dem Finger liegt
  if (!e.target.closest?.("#folder-menu")) hideFolderMenu();
});
