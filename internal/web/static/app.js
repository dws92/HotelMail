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

// --- API --------------------------------------------------------------------------
class ApiError extends Error {}

async function api(method, path, body) {
  const opts = { method, headers: { "X-Requested-With": "hotelmail" }, credentials: "same-origin" };
  if (body !== undefined) {
    opts.headers["Content-Type"] = "application/json";
    opts.body = JSON.stringify(body);
  }
  const res = await fetch(path, opts);
  if (res.status === 401 && path !== "/api/login") {
    showLogin();
    throw new ApiError("Bitte erneut anmelden");
  }
  const data = await res.json().catch(() => ({}));
  if (!res.ok) throw new ApiError(data.error || `Fehler ${res.status}`);
  return data;
}

// --- Zustand ------------------------------------------------------------------------
const state = {
  me: null, accounts: [], accountId: 0, folders: [], folderId: 0,
  query: "", messages: [], more: false, selectedId: 0, current: null, identities: [],
};

function status(msg, isError) {
  const el = $("#status");
  el.textContent = msg || "";
  el.classList.toggle("error", !!isError);
}

// --- Anmeldung ----------------------------------------------------------------------
function showLogin() {
  $("#app-view").hidden = true;
  $("#login-view").hidden = false;
  $("#login-form").username.focus();
}

$("#login-form").addEventListener("submit", async (e) => {
  e.preventDefault();
  const f = e.target;
  $("#login-error").hidden = true;
  try {
    await api("POST", "/api/login", { username: f.username.value, password: f.password.value });
    f.password.value = "";
    await start();
  } catch (err) {
    $("#login-error").textContent = err.message;
    $("#login-error").hidden = false;
  }
});

$("#logout-btn").addEventListener("click", async () => {
  await api("POST", "/api/logout").catch(() => {});
  location.reload();
});

// --- Start ------------------------------------------------------------------------
async function start() {
  const me = await api("GET", "/api/me");
  state.me = me.user;
  state.accounts = me.accounts || [];
  $("#login-view").hidden = true;
  $("#app-view").hidden = false;
  $("#user-btn").textContent = state.me.displayName + " ▾";
  $("#identities-btn").hidden = state.me.role !== "admin";
  const sel = $("#account-select");
  sel.replaceChildren(...state.accounts.map((a) => h("option", { value: a.id }, a.name)));
  sel.hidden = state.accounts.length < 2;
  if (!state.accounts.length) {
    status("Noch kein Postfach eingerichtet – siehe README (hotelmail account add).", true);
    return;
  }
  state.accountId = state.accounts[0].id;
  state.identities = await api("GET", "/api/identities");
  await loadFolders(true);
}

// --- Ordner -------------------------------------------------------------------------
const specialNames = {
  "\\Sent": ["Gesendet", "📤"], "\\Trash": ["Papierkorb", "🗑"], "\\Drafts": ["Entwürfe", "📝"],
  "\\Junk": ["Spam", "⚠"], "\\Archive": ["Archiv", "🗄"],
};
const specialOrder = ["", "\\Drafts", "\\Sent", "\\Archive", "\\Junk", "\\Trash"];

// Plesk/Dovecot legt Ordner oft als "INBOX.Gesendet" an – für die Anzeige
// wird das "INBOX."-Präfix entfernt, damit alle Ordner oben stehen.
function pathParts(f) {
  const p = f.name.split(f.delim || "/");
  return p.length > 1 && p[0].toUpperCase() === "INBOX" ? p.slice(1) : p;
}

function folderLabel(f) {
  if (f.name.toUpperCase() === "INBOX") return ["Posteingang", "📥"];
  const parts = pathParts(f);
  if (f.specialUse && specialNames[f.specialUse] && parts.length === 1) return specialNames[f.specialUse];
  return [parts[parts.length - 1], "📁"];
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
  state.folders = await api("GET", `/api/accounts/${state.accountId}/folders`);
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
    const [label, ico] = folderLabel(f);
    const depth = f.depth || 0;
    const el = h("div", {
      class: "folder" + (f.id === state.folderId && !state.query ? " active" : "") + (f.noSelect ? " noselect" : ""),
      title: f.name, role: "button", tabindex: f.noSelect ? null : "0",
      onclick: () => !f.noSelect && openFolder(f.id),
      onkeydown: (e) => e.key === "Enter" && !f.noSelect && openFolder(f.id),
    }, h("span", { class: "ico" }, ico), h("span", { class: "name" }, label),
      f.unread > 0 && f.specialUse !== "\\Trash" && f.specialUse !== "\\Junk" ? h("span", { class: "count" }, f.unread) : null);
    el.style.paddingLeft = 8 + depth * 14 + "px";
    return el;
  });
  nav.replaceChildren(...items);
}

async function openFolder(id) {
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

function cursorOf(list) {
  const last = list[list.length - 1];
  return last ? `${last.date}:${last.id}` : "";
}

async function loadList(append) {
  const before = append ? cursorOf(state.messages) : "";
  let data;
  try {
    if (state.query) {
      const params = new URLSearchParams({ q: state.query, account: state.accountId, before });
      if ($("#search-scope").value === "folder") params.set("folder", state.folderId);
      data = await api("GET", "/api/search?" + params);
    } else {
      data = await api("GET", `/api/folders/${state.folderId}/messages?before=${encodeURIComponent(before)}`);
    }
  } catch (err) {
    status(err.message, true);
    return;
  }
  state.messages = append ? state.messages.concat(data.messages) : data.messages;
  state.more = data.more;
  renderList();
  if (state.query) {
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
  const head = $("#list-head");
  if (state.query) head.textContent = `Suche: ${state.query}`;
  else head.textContent = folderName(state.folderId);
  const items = state.messages.map((m) => {
    const sent = state.folders.find((f) => f.id === m.folderId && f.specialUse === "\\Sent");
    const who = sent ? "An: " + (m.to || "") : (m.fromName || m.fromAddr);
    return h("li", {
      class: "msg" + (m.seen ? "" : " unread") + (m.id === state.selectedId ? " selected" : ""),
      "data-id": m.id, onclick: () => openMessage(m.id),
    },
    h("div", { class: "row1" }, h("span", { class: "from" }, who), h("span", { class: "date" }, fmtDate(m.date))),
    h("div", { class: "subject" },
      h("span", { class: "badges" }, m.flagged ? "⚑ " : "", m.answered ? "↩ " : "", m.hasAttach ? "📎" : ""),
      state.query ? h("span", { class: "folderchip" }, folderPath(m.folderId)) : null,
      m.subject || "(kein Betreff)"),
    h("div", { class: "snippet" }, m.snippet));
  });
  if (!items.length) items.push(h("li", { class: "msg" }, h("div", { class: "snippet" }, state.query ? "Keine Treffer" : "Keine Nachrichten")));
  $("#msg-list").replaceChildren(...items);
  $("#more-btn").hidden = !state.more;
}

$("#more-btn").addEventListener("click", () => loadList(true));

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
async function openMessage(id) {
  state.selectedId = id;
  for (const li of document.querySelectorAll(".msg")) li.classList.toggle("selected", li.dataset.id == id);
  const reader = $("#reader");
  reader.classList.remove("closed");
  reader.replaceChildren(h("div", { class: "empty" }, "Wird geladen …"));
  let data;
  try {
    data = await api("GET", `/api/messages/${id}`);
  } catch (err) {
    reader.replaceChildren(h("div", { class: "empty error" }, err.message));
    return;
  }
  if (state.selectedId !== id) return;
  state.current = data;
  renderReader(data, false);
  const m = state.messages.find((x) => x.id === id);
  if (m && !m.seen) {
    m.seen = true;
    renderList();
    api("POST", `/api/messages/${id}/flag`, { flag: "seen", value: true }).then(refreshCounts).catch(() => {});
  }
}

function renderReader(data, images) {
  const m = data.message;
  const iframe = h("iframe", {
    class: "rd-body", title: "Nachricht",
    sandbox: "allow-popups allow-popups-to-escape-sandbox",
    src: `/api/messages/${m.id}/body${images ? "?images=1" : ""}`,
  });
  const meta = h("dl", { class: "rd-meta" },
    h("dt", {}, "Von"), h("dd", {}, m.fromName ? `${m.fromName} <${m.fromAddr}>` : m.fromAddr),
    h("dt", {}, "An"), h("dd", {}, m.to || "–"),
    m.cc ? [h("dt", {}, "CC"), h("dd", {}, m.cc)] : null,
    h("dt", {}, "Datum"), h("dd", {}, fmtDate(m.date, true)));

  const moveSel = h("select", { title: "Verschieben nach", onchange: (e) => e.target.value && moveMessage(m.id, +e.target.value) },
    h("option", { value: "" }, "Verschieben nach …"),
    sortFolders(state.folders).filter((f) => !f.noSelect && f.id !== m.folderId)
      .map((f) => h("option", { value: f.id }, "\u00a0\u00a0".repeat(f.depth) + folderLabel(f)[0])));

  const actions = h("div", { class: "rd-actions" },
    h("button", { class: "primary", onclick: () => openCompose("reply") }, "Antworten"),
    h("button", { onclick: () => openCompose("replyAll") }, "Allen antworten"),
    h("button", { onclick: () => openCompose("forward") }, "Weiterleiten"),
    h("button", { onclick: () => toggleFlag(m, "seen") }, m.seen ? "Als ungelesen" : "Als gelesen"),
    h("button", { onclick: () => toggleFlag(m, "flagged") }, m.flagged ? "Markierung entfernen" : "⚑ Markieren"),
    moveSel,
    h("button", { class: "danger", onclick: () => deleteMessage(m.id) }, "Löschen"));

  const parts = [h("div", { class: "rd-head" }, h("h2", {}, m.subject || "(kein Betreff)"), meta, actions)];
  if (data.attachments.length) {
    parts.push(h("div", { class: "rd-attach" }, data.attachments.map((a) =>
      h("a", { href: `/api/messages/${m.id}/attachments/${a.index}`, download: a.filename }, `📎 ${a.filename} (${fmtSize(a.size)})`))));
  }
  if (data.hasHtml && !images) {
    parts.push(h("div", { class: "rd-notice" }, "Externe Bilder wurden zum Schutz vor Tracking blockiert.",
      h("button", { class: "ghost", onclick: () => renderReader(data, true) }, "Bilder laden")));
  }
  parts.push(iframe);
  $("#reader").replaceChildren(...parts);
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
  const next = state.messages[Math.min(idx, state.messages.length - 1)];
  if (next) openMessage(next.id);
  else $("#reader").replaceChildren(h("div", { class: "empty" }, "Keine Nachricht ausgewählt"));
}

async function moveMessage(id, folderId) {
  try {
    await api("POST", `/api/messages/${id}/move`, { folderId });
    status("Verschoben nach " + folderName(folderId));
    removeFromList(id);
    refreshCounts();
  } catch (err) { status(err.message, true); }
}

async function deleteMessage(id) {
  const f = state.folders.find((x) => x.id === state.current?.message.folderId);
  if (f && f.specialUse === "\\Trash" && !confirm("Endgültig löschen?")) return;
  try {
    await api("POST", `/api/messages/${id}/delete`);
    status("Gelöscht");
    removeFromList(id);
    refreshCounts();
  } catch (err) { status(err.message, true); }
}

async function refreshCounts() {
  try {
    state.folders = await api("GET", `/api/accounts/${state.accountId}/folders`);
    renderFolders();
  } catch (_) { /* ignorieren */ }
}

// --- Verfassen ----------------------------------------------------------------------
let composeReplyTo = 0;

function quote(text) {
  return text.split("\n").map((l) => "> " + l).join("\n");
}

function prefixSubject(prefix, subj) {
  const s = subj || "";
  return /^(aw|re|wg|fw|fwd):/i.test(s) && prefix !== "WG: " ? s : prefix + s;
}

function openCompose(mode) {
  const f = $("#compose-form");
  f.reset();
  composeReplyTo = 0;
  const ids = state.identities.filter((i) => i.accountId === state.accountId);
  f.identityId.replaceChildren(...(ids.length ? ids : state.identities).map((i) => h("option", { value: i.id }, `${i.name} <${i.email}>`)));
  if (!state.identities.length) {
    alert("Es ist noch kein Absender eingerichtet. Ein Administrator kann das unter „Absender & Signaturen“ tun.");
    return;
  }
  $("#compose-title").textContent = { reply: "Antworten", replyAll: "Allen antworten", forward: "Weiterleiten" }[mode] || "Neue E-Mail";
  const cur = state.current;
  if (mode && cur) {
    const m = cur.message;
    const header = `Am ${fmtDate(m.date, true)} schrieb ${m.fromName || m.fromAddr}:`;
    if (mode === "forward") {
      f.subject.value = prefixSubject("WG: ", m.subject);
      f.body.value = `\n\n---------- Weitergeleitete Nachricht ----------\nVon: ${m.fromName} <${m.fromAddr}>\nDatum: ${fmtDate(m.date, true)}\nBetreff: ${m.subject}\nAn: ${m.to}\n\n${cur.text}`;
    } else {
      composeReplyTo = m.id;
      f.subject.value = prefixSubject("AW: ", m.subject);
      f.to.value = m.fromName ? `"${m.fromName.replace(/"/g, "")}" <${m.fromAddr}>` : m.fromAddr;
      if (mode === "replyAll") {
        const own = new Set(state.identities.map((i) => i.email.toLowerCase()));
        own.add(m.fromAddr.toLowerCase());
        const others = [m.to, m.cc].filter(Boolean).join(", ").split(/,(?![^<]*>)/).map((s) => s.trim())
          .filter((s) => s && !own.has((s.match(/<([^>]+)>/)?.[1] || s).toLowerCase()));
        f.cc.value = others.join(", ");
      }
      f.body.value = `\n\n${header}\n${quote(cur.text)}`;
    }
    const match = ids.find((i) => (m.to + " " + m.cc).toLowerCase().includes(i.email.toLowerCase()));
    if (match) f.identityId.value = match.id;
  }
  updateSigPreview();
  $("#compose-error").hidden = true;
  $("#compose").showModal();
  (mode && mode !== "forward" ? f.body : f.to).focus();
  if (mode && mode !== "forward") f.body.setSelectionRange(0, 0);
}

function updateSigPreview() {
  const id = +$("#compose-form").identityId.value;
  const ident = state.identities.find((i) => i.id === id);
  // Vorschau kommt vom Server (bereinigt, eigene CSP, sandbox-iframe).
  $("#sig-preview").src = ident ? `/api/identities/${ident.id}/preview` : "about:blank";
}

$("#compose-btn").addEventListener("click", () => openCompose(null));
$("#compose-cancel").addEventListener("click", () => {
  const f = $("#compose-form");
  if (f.body.value.trim().length > 20 && !confirm("Entwurf verwerfen?")) return;
  $("#compose").close();
});
$("#compose-form").identityId.addEventListener("change", updateSigPreview);
$("#compose-form").addEventListener("submit", async (e) => {
  e.preventDefault();
  const f = e.target;
  const btn = f.querySelector("button[type=submit]");
  btn.disabled = true;
  btn.textContent = "Wird gesendet …";
  try {
    const res = await api("POST", "/api/send", {
      identityId: +f.identityId.value, to: f.to.value, cc: f.cc.value, bcc: f.bcc.value,
      subject: f.subject.value, body: f.body.value, replyToId: composeReplyTo,
    });
    $("#compose").close();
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
async function openIdentities() {
  $("#user-menu").hidden = true;
  const all = await api("GET", "/api/identities?all=1");
  const f = $("#identity-form");
  f.accountId.replaceChildren(...state.accounts.map((a) => h("option", { value: a.id }, a.name)));
  $("#identity-list").replaceChildren(...all.map((i) => h("li", {},
    h("span", {}, `${i.name} <${i.email}>`, i.isDefault ? " – Standard" : ""),
    h("button", { class: "ghost", onclick: () => fillIdentity(i) }, "Bearbeiten"),
    h("button", { class: "ghost danger", onclick: () => deleteIdentity(i) }, "Löschen"))));
  if (!all.length) $("#identity-list").append(h("li", {}, h("span", {}, "Noch keine Absender angelegt.")));
  fillIdentity(null);
  if (!$("#identities").open) $("#identities").showModal();
}

function fillIdentity(i) {
  const f = $("#identity-form");
  f.reset();
  f.id.value = i ? i.id : "";
  if (i) {
    f.accountId.value = i.accountId;
    f.name.value = i.name;
    f.email.value = i.email;
    f.replyTo.value = i.replyTo;
    f.signatureHtml.value = i.signatureHtml;
    f.isDefault.checked = i.isDefault;
  }
  $("#identity-error").hidden = true;
}

async function deleteIdentity(i) {
  if (!confirm(`Absender „${i.name}“ löschen?`)) return;
  await api("DELETE", `/api/identities/${i.id}`);
  state.identities = await api("GET", "/api/identities");
  openIdentities();
}

$("#identities-btn").addEventListener("click", openIdentities);
$("#identity-new").addEventListener("click", () => fillIdentity(null));
$("#identity-close").addEventListener("click", () => $("#identities").close());
$("#identity-form").addEventListener("submit", async (e) => {
  e.preventDefault();
  const f = e.target;
  try {
    await api("POST", "/api/identities", {
      id: +f.id.value || 0, accountId: +f.accountId.value, name: f.name.value, email: f.email.value,
      replyTo: f.replyTo.value, signatureHtml: f.signatureHtml.value, isDefault: f.isDefault.checked,
    });
    state.identities = await api("GET", "/api/identities");
    openIdentities();
    status("Absender gespeichert");
  } catch (err) {
    $("#identity-error").textContent = err.message;
    $("#identity-error").hidden = false;
  }
});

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

// Tastenkürzel: j/k = nächste/vorige, r = antworten, / = suchen, Entf = löschen
document.addEventListener("keydown", (e) => {
  if (e.target.closest("input, textarea, select, dialog")) return;
  const idx = state.messages.findIndex((m) => m.id === state.selectedId);
  if (e.key === "j" || e.key === "ArrowDown") { const n = state.messages[idx + 1]; if (n) { openMessage(n.id); e.preventDefault(); } }
  else if (e.key === "k" || e.key === "ArrowUp") { const p = state.messages[idx - 1]; if (p) { openMessage(p.id); e.preventDefault(); } }
  else if (e.key === "r" && state.current) openCompose("reply");
  else if (e.key === "/") { e.preventDefault(); $("#search").focus(); }
  else if (e.key === "Delete" && state.selectedId) deleteMessage(state.selectedId);
});

// Regelmäßig neue Mails anzeigen (nur wenn der Benutzer oben in der Liste ist)
setInterval(async () => {
  if ($("#app-view").hidden || !state.accountId) return;
  await refreshCounts();
  if (!state.query && $("#msg-list").scrollTop < 50 && !$("#compose").open) {
    const before = state.messages[0]?.id;
    await loadList();
    if (state.messages[0] && state.messages[0].id !== before) status("Neue Nachrichten");
  }
}, 60000);

start().catch((err) => { if (!(err instanceof ApiError)) status(err.message, true); });
