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
  view: "folder", // "folder" | "forme"
  users: [], templates: [], notes: {}, team: null, counts: { unread: 0, open: 0 },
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
  [state.identities, state.users, state.templates] = await Promise.all([
    api("GET", "/api/identities"), api("GET", "/api/users"), api("GET", "/api/templates")]);
  await refreshMyCounts();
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
  const c = state.counts.unread + state.counts.open;
  const forMe = h("div", {
    class: "folder forme" + (state.view === "forme" && !state.query ? " active" : ""), role: "button", tabindex: "0",
    title: "Mir zugewiesene Mails und Erwähnungen", onclick: openForMe, onkeydown: (e) => e.key === "Enter" && openForMe(),
  }, h("span", { class: "ico" }, "👤"), h("span", { class: "name" }, "Für mich"), c > 0 ? h("span", { class: "count hot" }, c) : null);
  nav.replaceChildren(forMe, h("div", { class: "folder-sep" }), ...items);
}

async function openForMe() {
  state.view = "forme";
  state.query = "";
  $("#search").value = "";
  renderFolders();
  await loadList();
}

async function openFolder(id) {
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
    } else if (state.view === "forme") {
      data = await api("GET", "/api/forme");
      state.notes = data.notes || {};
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
  if (state.view === "forme" && !state.query) {
    status(`${state.counts.open} offen zugewiesen, ${state.counts.unread} ungelesene Hinweise`);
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
  const head = $("#list-head");
  if (state.query) head.textContent = `Suche: ${state.query}`;
  else if (state.view === "forme") head.textContent = "Für mich – zugewiesen & erwähnt";
  else head.textContent = folderName(state.folderId);
  const forMe = state.view === "forme" && !state.query;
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
      state.query || forMe ? h("span", { class: "folderchip" }, folderPath(m.folderId)) : null,
      m.subject || "(kein Betreff)"),
    forMe && state.notes[m.id]?.text
      ? h("div", { class: "snippet note" + (state.notes[m.id].read ? "" : " fresh") },
        `${noteIcon(state.notes[m.id].kind)} ${state.notes[m.id].from ? state.notes[m.id].from + ": " : ""}${state.notes[m.id].text}`)
      : h("div", { class: "snippet" }, m.snippet),
    m.comments || m.assignee ? h("div", { class: "teamline" },
      m.assignee ? h("span", { class: "chip" + (m.status === "erledigt" ? " done" : "") }, (m.status === "erledigt" ? "✓ " : "👤 ") + m.assignee) : null,
      m.comments ? h("span", { class: "chip" }, `💬 ${m.comments}`) : null) : null);
  });
  if (!items.length) items.push(h("li", { class: "msg" }, h("div", { class: "snippet" },
    state.query ? "Keine Treffer" : forMe ? "Nichts zu tun – keine Zuweisungen oder Erwähnungen." : "Keine Nachrichten")));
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
  state.team = null;
  renderReader(data, false);
  loadTeam(id);
  const m = state.messages.find((x) => x.id === id);
  if (m && !m.seen) {
    m.seen = true;
    renderList();
    api("POST", `/api/messages/${id}/flag`, { flag: "seen", value: true }).then(refreshCounts).catch(() => {});
  }
}

function renderReader(data, images) {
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

  const parts = [h("div", { class: "rd-head" }, h("h2", {}, m.subject || "(kein Betreff)"), meta, actions),
    h("div", { id: "collision", class: "rd-collision", hidden: true })];
  if (data.attachments.length) {
    parts.push(h("div", { class: "rd-attach" }, data.attachments.map((a) =>
      h("a", { href: `/api/messages/${m.id}/attachments/${a.index}`, download: a.filename }, `📎 ${a.filename} (${fmtSize(a.size)})`))));
  }
  // Bildleiste wie in Outlook
  if (data.hasHtml) {
    const domain = "@" + (m.fromAddr.split("@")[1] || "");
    const viewBtn = h("button", { class: "ghost", onclick: () => { data.textMode = !textMode; renderReader(data, images); } },
      textMode ? "Als HTML anzeigen" : "Als Text anzeigen");
    if (textMode) {
      parts.push(h("div", { class: "rd-notice" }, "Nur-Text-Ansicht.", viewBtn));
    } else if (data.trusted) {
      parts.push(h("div", { class: "rd-notice ok" }, "✓ Sicherer Absender – Bilder werden angezeigt.", viewBtn));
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
  parts.push(iframe, teamPanel(m));
  $("#reader").replaceChildren(...parts);
  if (state.team && state.team.msgId === m.id) renderTeam(state.team);
}

async function trustSender(data, pattern) {
  try {
    await api("POST", "/api/safesenders", { pattern });
    data.trusted = true;
    status(`${pattern} ist jetzt ein sicherer Absender`);
    renderReader(data, true);
  } catch (err) { status(err.message, true); }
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
    await refreshMyCounts();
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
  fillTemplateSelect();
  $("#compose-error").hidden = true;
  $("#compose-warning").hidden = true;
  $("#compose").showModal();
  if (composeReplyTo) startPresence(composeReplyTo);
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
$("#compose").addEventListener("close", stopPresence);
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
    f.isDefault.checked = i.isDefault;
  }
  setSigHTML(i ? i.signatureHtml : "<p>Herzliche Grüße<br>{{name}}<br>{{position}}</p>");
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

function noteIcon(kind) {
  return { mention: "@", assign: "👤", comment: "💬" }[kind] || "•";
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
  return h("section", { class: "team", id: "team-panel" },
    h("div", { class: "team-head" },
      h("strong", {}, "🔒 Intern"),
      h("span", { class: "hint" }, "nur für Mitarbeiter sichtbar"),
      h("span", { class: "spacer" }),
      h("label", { class: "inline" }, "Zuständig:", assignSel),
      h("button", { id: "team-status", class: "ghost", onclick: () => toggleDone(m.id) }, "✓ Erledigt"),
      h("button", { id: "team-toggle", class: "ghost icon", title: "Ein-/ausklappen", onclick: () => $("#team-panel").classList.toggle("collapsed") }, "▾")),
    h("ul", { id: "team-comments", class: "team-comments" }, h("li", { class: "hint" }, "Wird geladen …")),
    h("div", { class: "team-input" }, input, h("ul", { id: "mention-popup", class: "mention-popup", hidden: true }),
      h("button", { class: "primary", onclick: () => sendComment(m.id) }, "Senden")));
}

async function loadTeam(msgId) {
  try {
    const t = await api("GET", `/api/messages/${msgId}/team`);
    if (state.selectedId !== msgId) return;
    t.msgId = msgId;
    state.team = t;
    renderTeam(t);
    refreshMyCounts().then(renderFolders);
  } catch (_) { /* Panel bleibt leer */ }
}

function renderTeam(t) {
  const list = $("#team-comments");
  if (!list) return;
  const atBottom = list.scrollHeight - list.scrollTop - list.clientHeight < 40;
  const items = t.comments.map((c) => h("li", { class: "bubble" + (c.userId === state.me.id ? " mine" : "") },
    h("div", { class: "bubble-head" }, h("b", {}, c.author), " · ", fmtStamp(c.createdAt),
      c.userId === state.me.id || state.me.role === "admin"
        ? h("button", { class: "linkish", title: "Löschen", onclick: () => deleteComment(c.id) }, "×") : null),
    h("div", { class: "bubble-body" }, renderMentions(c.body))));
  if (!items.length) items.push(h("li", { class: "hint" }, "Noch keine internen Notizen. Schreib z. B. „@max kannst du das Angebot übernehmen?“"));
  list.replaceChildren(...items);
  if (atBottom || t._fresh) list.scrollTop = list.scrollHeight;
  const a = t.assignment;
  $("#team-assign").value = a && a.userId ? a.userId : 0;
  const done = a && a.status === "erledigt";
  const btn = $("#team-status");
  btn.textContent = done ? "↺ Wieder öffnen" : "✓ Erledigt";
  btn.classList.toggle("done", !!done);
  const col = $("#collision");
  if (col) {
    col.hidden = !t.replying.length;
    col.textContent = t.replying.length ? `⚠ ${t.replying.join(", ")} ${t.replying.length > 1 ? "antworten" : "antwortet"} gerade auf diese Mail` : "";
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

// Liste sofort aktualisieren (💬-Zähler, Zuständiger)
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
    w.textContent = r.replying.length ? `⚠ ${r.replying.join(", ")} antwortet ebenfalls gerade!` : "";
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
  sel.replaceChildren(h("option", { value: "" }, "📋 Vorlage einfügen …"),
    ...[...groups].map(([c, ts]) => h("optgroup", { label: c }, ts.map((t) => h("option", { value: t.id }, t.name)))));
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
  const text = fillTemplate(t.body, values);
  const pos = f.body.selectionStart ?? 0;
  f.body.value = f.body.value.slice(0, pos) + text + f.body.value.slice(pos);
  f.body.setSelectionRange(pos + text.length, pos + text.length);
  if (t.subject && (!f.subject.value || /^(AW|WG): *$/.test(f.subject.value))) f.subject.value = fillTemplate(t.subject, values);
  f.body.focus();
  api("POST", `/api/templates/${id}/used`).catch(() => {});
}

$("#tpl-select").addEventListener("change", (e) => {
  const id = +e.target.value;
  e.target.value = "";
  if (id) insertTemplate(id);
});

$("#tpl-save-from-compose").addEventListener("click", () => {
  const f = $("#compose-form");
  const body = f.body.value.split(/\n\nAm .* schrieb .*:\n/)[0].trim();
  openTemplates({ id: 0, name: "", category: "", subject: f.subject.value.replace(/^(AW|WG): */, ""), body });
});

async function openTemplates(prefill) {
  $("#user-menu").hidden = true;
  state.templates = await api("GET", "/api/templates");
  renderTemplateList();
  fillTemplateForm(prefill || null);
  if (!$("#templates-dlg").open) $("#templates-dlg").showModal();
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
        h("span", {}, t.name), h("small", {}, t.author ? `von ${t.author}` : "")));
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
    f.body.value = t.body;
  }
  const editable = !t || !t.id || canEditTemplate(t);
  for (const el of f.elements) if (el.name) el.readOnly = !editable;
  f.querySelector("button[type=submit]").disabled = !editable;
  $("#template-delete").hidden = !(t && t.id && editable);
  $("#template-error").hidden = true;
}

$("#templates-btn").addEventListener("click", () => openTemplates());
$("#template-new").addEventListener("click", () => fillTemplateForm(null));
$("#template-close").addEventListener("click", () => { $("#templates-dlg").close(); fillTemplateSelect(); });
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
      id: +f.id.value || 0, name: f.name.value, category: f.category.value, subject: f.subject.value, body: f.body.value,
    });
    await openTemplates(t);
    fillTemplateSelect();
    status("Vorlage gespeichert");
  } catch (err) {
    $("#template-error").textContent = err.message;
    $("#template-error").hidden = false;
  }
});

// --- Sichere Absender ------------------------------------------------------------------------
async function openSafeSenders() {
  $("#user-menu").hidden = true;
  const list = await api("GET", "/api/safesenders");
  $("#safesender-list").replaceChildren(...list.map((x) => h("li", {},
    h("span", {}, x.pattern, h("small", {}, x.addedBy ? `  – ${x.addedBy}` : "")),
    h("button", { class: "ghost danger", onclick: async () => { await api("DELETE", `/api/safesenders/${x.id}`); openSafeSenders(); } }, "Entfernen"))));
  if (!list.length) $("#safesender-list").append(h("li", {}, h("span", { class: "hint" }, "Noch keine sicheren Absender.")));
  if (!$("#safesenders-dlg").open) $("#safesenders-dlg").showModal();
}
$("#safesenders-btn").addEventListener("click", openSafeSenders);
$("#safesenders-close").addEventListener("click", () => {
  $("#safesenders-dlg").close();
  if (state.current) openMessage(state.current.message.id);
});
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

// --- Mein Profil -----------------------------------------------------------------------------
$("#profile-btn").addEventListener("click", () => {
  $("#user-menu").hidden = true;
  const f = $("#profile-form");
  f.displayName.value = state.me.displayName;
  f.position.value = state.me.position || "";
  f.phone.value = state.me.phone || "";
  f.email.value = state.me.email || "";
  $("#profile-error").hidden = true;
  $("#profile-dlg").showModal();
});
$("#profile-cancel").addEventListener("click", () => $("#profile-dlg").close());
$("#profile-form").addEventListener("submit", async (e) => {
  e.preventDefault();
  const f = e.target;
  try {
    const p = { displayName: f.displayName.value, position: f.position.value, phone: f.phone.value, email: f.email.value };
    await api("POST", "/api/profile", p);
    Object.assign(state.me, p);
    $("#user-btn").textContent = state.me.displayName + " ▾";
    $("#profile-dlg").close();
    status("Profil gespeichert");
  } catch (err) {
    $("#profile-error").textContent = err.message;
    $("#profile-error").hidden = false;
  }
});

// --- HTML-Signatur-Editor --------------------------------------------------------------------
// Bearbeitet wird in einem contenteditable-Bereich. Gespeichertes HTML wird vom
// Server bereinigt; Skripte sind durch die Content-Security-Policy ohnehin gesperrt.
const sigEditor = $("#sig-editor");
const sigSource = $("#sig-source");

function setSigHTML(html) {
  sigEditor.innerHTML = html || "";
  sigSource.value = html || "";
  sigSource.hidden = true;
  sigEditor.hidden = false;
  $("#sig-source-btn").classList.remove("active");
}

function getSigHTML() {
  return sigSource.hidden ? sigEditor.innerHTML : sigSource.value;
}

function sigCmd(cmd, value) {
  sigEditor.focus();
  document.execCommand("styleWithCSS", false, cmd === "foreColor" || cmd === "fontName");
  document.execCommand(cmd, false, value);
}

$("#sig-toolbar").addEventListener("mousedown", (e) => {
  if (e.target.closest("button[data-cmd]")) e.preventDefault(); // Markierung im Editor behalten
});
$("#sig-toolbar").addEventListener("click", (e) => {
  const b = e.target.closest("button[data-cmd]");
  if (!b) return;
  const cmd = b.dataset.cmd;
  if (cmd === "createLink") {
    const url = prompt("Adresse (https://…, mailto:… oder tel:…):", "https://");
    if (url && /^(https?:|mailto:|tel:)/i.test(url)) sigCmd("createLink", url);
  } else if (cmd === "insertImage") {
    $("#sig-image-file").click();
  } else {
    sigCmd(cmd);
  }
});
for (const sel of document.querySelectorAll("#sig-toolbar select[data-cmd]")) {
  sel.addEventListener("change", () => { if (sel.value) sigCmd(sel.dataset.cmd, sel.value); sel.value = ""; });
}
$("#sig-toolbar input[type=color]").addEventListener("input", (e) => sigCmd("foreColor", e.target.value));
$("#sig-placeholder").addEventListener("change", (e) => {
  if (e.target.value) sigCmd("insertText", e.target.value);
  e.target.value = "";
});
$("#sig-image-file").addEventListener("change", (e) => {
  const file = e.target.files[0];
  e.target.value = "";
  if (!file) return;
  if (file.size > 400 * 1024) {
    alert("Bild ist zu groß (max. 400 KB). Bitte vorher verkleinern – für ein Logo reichen meist 300 Pixel Breite.");
    return;
  }
  const reader = new FileReader();
  reader.onload = () => sigCmd("insertImage", reader.result);
  reader.readAsDataURL(file);
});
$("#sig-source-btn").addEventListener("click", () => {
  if (sigSource.hidden) {
    sigSource.value = sigEditor.innerHTML;
  } else {
    sigEditor.innerHTML = sigSource.value;
  }
  sigSource.hidden = !sigSource.hidden;
  sigEditor.hidden = !sigEditor.hidden;
  $("#sig-source-btn").classList.toggle("active", !sigSource.hidden);
});
// Eingefügter Text aus Word & Co.: Bilder als Datei einfügen, sonst normal
sigEditor.addEventListener("paste", (e) => {
  const img = [...(e.clipboardData?.items || [])].find((i) => i.type.startsWith("image/"));
  if (!img) return;
  e.preventDefault();
  const reader = new FileReader();
  reader.onload = () => sigCmd("insertImage", reader.result);
  reader.readAsDataURL(img.getAsFile());
});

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
  if (e.target.closest("input, textarea, select, dialog, [contenteditable]")) return;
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
