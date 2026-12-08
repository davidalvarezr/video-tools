"use strict";

const $ = (id) => document.getElementById(id);

// Videos ticked in the browser, by full path, in the order they were picked.
const selected = new Map();
// The folder the server serves, learned from the first listing.
let root = null;
let listing = null;

function el(tag, attrs = {}, ...children) {
  const node = document.createElement(tag);
  for (const [k, v] of Object.entries(attrs)) {
    if (k === "class") node.className = v;
    else if (k.startsWith("on")) node.addEventListener(k.slice(2), v);
    else node.setAttribute(k, v);
  }
  node.append(...children);
  return node;
}

function size(bytes) {
  if (bytes >= 1e9) return (bytes / 1e9).toFixed(1) + " GB";
  if (bytes >= 1e6) return (bytes / 1e6).toFixed(1) + " MB";
  return Math.max(1, Math.round(bytes / 1e3)) + " kB";
}

function basename(path) {
  return path.slice(path.lastIndexOf("/") + 1);
}

// ---- Folder browser ----

async function browse(path = "") {
  const res = await fetch("/api/browse?path=" + encodeURIComponent(path));
  const body = await res.json();
  if (!res.ok) {
    $("browse-error").textContent = body.error;
    $("browse-error").hidden = false;
    return;
  }
  $("browse-error").hidden = true;
  listing = body;
  if (root === null) root = body.path;
  clearSearch();
  renderListing();
  if (worthOpen) loadKnown();
}

function renderListing() {
  // The full path, with each folder from the served one down clickable.
  const crumbs = $("crumbs");
  crumbs.replaceChildren();
  const above = root.slice(0, root.lastIndexOf("/") + 1);
  if (above.length > 1) crumbs.append(el("span", { class: "sep" }, above));
  let path = root;
  crumbs.append(crumbLink(basename(root) || "/", path));
  for (const part of listing.path.slice(root.length).split("/").filter(Boolean)) {
    path += "/" + part;
    crumbs.append(el("span", { class: "sep" }, "/"), crumbLink(part, path));
  }
  $("up").disabled = !listing.parent;

  if (results) renderEntries(results, true);
  else renderEntries(listing, false);
}

// renderEntries lists folders, then videos. Search results also show where
// each one is, relative to the current folder.
function renderEntries(found, showWhere) {
  const where = (entry) => {
    if (!showWhere) return "";
    const rel = entry.path.slice(listing.path.length + 1);
    const dir = rel.slice(0, Math.max(0, rel.lastIndexOf("/")));
    return el("span", { class: "where" }, dir ? dir + "/" : "./");
  };
  const name = (entry) => el("span", { class: "name" }, entry.name, where(entry));

  const entries = $("entries");
  entries.replaceChildren();
  for (const dir of found.dirs) {
    entries.append(el("li", {},
      el("button", { type: "button", class: "row", title: dir.path, onclick: () => browse(dir.path) },
        "📁", name(dir))));
  }
  for (const video of found.videos) {
    const box = el("input", { type: "checkbox", "aria-label": video.path });
    box.checked = selected.has(video.path);
    box.addEventListener("change", () => toggle(video, box.checked));
    entries.append(el("li", {},
      el("label", { class: "row", title: video.path },
        box, name(video), el("span", { class: "size" }, size(video.size)))));
  }
  if (!found.dirs.length && !found.videos.length) {
    entries.append(el("li", { class: "empty" }, showWhere ? "Nothing matches." : "No folders or videos here."));
  }
}

// ---- Search ----

// The results of the current search, or null to show the folder.
let results = null;
let searchTimer = null;
let searchAbort = null;

$("search").addEventListener("input", () => {
  clearTimeout(searchTimer);
  // Wait for a pause in typing: each search walks the folders on disk.
  searchTimer = setTimeout(search, 250);
});
$("search").addEventListener("keydown", (event) => {
  if (event.key === "Escape") {
    clearSearch();
    renderListing();
  }
});

async function search() {
  const query = $("search").value.trim();
  if (searchAbort) searchAbort.abort();
  if (!query) {
    clearSearch();
    renderListing();
    return;
  }

  searchAbort = new AbortController();
  const status = $("search-status");
  status.textContent = "Searching…";
  status.hidden = false;
  let res;
  try {
    res = await fetch(`/api/search?path=${encodeURIComponent(listing.path)}&q=${encodeURIComponent(query)}`,
      { signal: searchAbort.signal });
  } catch (err) {
    if (err.name === "AbortError") return; // a newer search replaced this one
    throw err;
  }
  const body = await res.json();
  if (!res.ok) {
    status.textContent = body.error;
    return;
  }

  results = body;
  const count = body.dirs.length + body.videos.length;
  status.textContent = body.truncated
    ? `First ${count} results: add words to narrow the search.`
    : `${count} result${count === 1 ? "" : "s"}`;
  renderListing();
}

function clearSearch() {
  clearTimeout(searchTimer);
  if (searchAbort) searchAbort.abort();
  results = null;
  $("search").value = "";
  $("search-status").hidden = true;
}

function crumbLink(label, path) {
  return el("a", { title: path, onclick: () => browse(path) }, label);
}

function toggle(video, on) {
  if (on) selected.set(video.path, video);
  else selected.delete(video.path);
  renderSelected();
}

function renderSelected() {
  const list = $("selected");
  list.replaceChildren();
  for (const path of selected.keys()) {
    list.append(el("li", {},
      el("span", {}, path),
      el("button", { type: "button", title: "Remove", "aria-label": "Remove " + path, onclick: () => {
        selected.delete(path);
        renderSelected();
        renderListing();
      } }, "✕")));
  }
  $("selected-count").textContent = selected.size;
  $("selected-empty").hidden = selected.size > 0;
  $("add").disabled = selected.size === 0;
  $("add").textContent = selected.size > 1 ? `Add ${selected.size} videos to the queue` : "Add to the queue";
}

$("up").addEventListener("click", () => listing && listing.parent && browse(listing.parent));

// ---- Settings ----

const form = $("settings");

function syncSettings() {
  const mode = form.mode.value;
  $("height-field").hidden = mode === "gpu" || mode === "audio";
  $("cq-field").hidden = mode === "downscale" || mode === "audio";
  // Only removing audio tracks needs an audio choice.
  if (mode === "audio" && !form.audio.value) form.audio.value = "main";
  $("audio-all").disabled = mode === "audio";

  // Replacing keeps the original's name, so a suffix makes no sense.
  const replace = form.replace.checked;
  if (replace) form.useSuffix.checked = false;
  form.useSuffix.disabled = replace;
  form.suffix.disabled = replace || !form.useSuffix.checked;
  $("replace-note").hidden = !replace;
}
form.addEventListener("change", syncSettings);

form.addEventListener("submit", async (event) => {
  event.preventDefault();
  const mode = form.mode.value;
  const fit = form.height.value === "fit1080";
  const request = {
    paths: [...selected.keys()],
    height: mode === "gpu" || mode === "audio" ? 0 : fit ? 1080 : Number(form.height.value),
    maxWidth: (mode === "downscale" || mode === "both") && fit ? 1920 : 0,
    compress: mode === "gpu" || mode === "both" ? "gpu" : "",
    cq: mode === "gpu" || mode === "both" ? Number(form.cq.value || 0) : 0,
    ...outputChoices(),
  };
  $("add").disabled = true;
  if (!(await addToQueue(request))) {
    $("add").disabled = false;
    return;
  }
  selected.clear();
  renderSelected();
  renderListing();
});

// The Output part of the settings, which also applies to the suggested
// settings of the videos worth compressing.
function outputChoices() {
  return {
    suffix: form.useSuffix.checked ? form.suffix.value : "",
    audio: form.audio.value,
    replace: form.replace.checked,
  };
}

async function addToQueue(request) {
  const res = await fetch("/api/queue", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(request),
  });
  if (!res.ok) alert("Could not add to the queue: " + (await res.text()));
  return res.ok;
}

// ---- Videos worth compressing, or worth removing audio tracks from ----

let worthOpen = false;
// worthView is the list shown: "compress", or "audio" for the videos worth
// removing audio tracks from. One analysis finds both.
let worthView = "compress";
const views = {
  compress: { toggle: "worth-toggle", title: "Videos worth compressing", what: "worth compressing" },
  audio: { toggle: "audio-toggle", title: "Videos worth removing audio tracks from", what: "worth removing audio" },
};

// The candidates earlier analyses found under the current folder.
let worthKnown = { candidates: [], audio: {} };
// The server's analysis, from the event stream.
let analysis = { run: 0, running: false, candidates: [], audio: {} };
// Ticked candidates, by path, and the last one clicked, for Shift-click.
const worthSelected = new Map();
let worthLast = null;
let shiftClick = false;

// The audio choice of the "worth removing audio" list, remembered in this
// browser; the page works without it.
try {
  $("worth-audio").value = localStorage.getItem("worth-audio") || "main";
} catch {}
$("worth-audio").addEventListener("change", () => {
  try {
    localStorage.setItem("worth-audio", $("worth-audio").value);
  } catch {}
  worthSelected.clear();
  worthLast = null;
  renderWorth();
});

$("worth-toggle").addEventListener("click", () => setWorthOpen(!(worthOpen && worthView === "compress"), "compress"));
$("audio-toggle").addEventListener("click", () => setWorthOpen(!(worthOpen && worthView === "audio"), "audio"));
$("worth-close").addEventListener("click", () => setWorthOpen(false));

function setWorthOpen(open, view = worthView) {
  if (view !== worthView) {
    worthSelected.clear();
    worthLast = null;
  }
  worthOpen = open;
  worthView = view;
  $("worth").hidden = !open;
  $("entries").hidden = open;
  $("search").disabled = open;
  $("search-status").hidden = open || !results;
  for (const [name, v] of Object.entries(views)) $(v.toggle).setAttribute("aria-expanded", open && name === view);
  $("worth-title").textContent = views[view].title;
  for (const node of document.querySelectorAll("#worth [data-view]")) node.hidden = node.dataset.view !== view;
  if (open) loadKnown();
}

// loadKnown shows what earlier analyses found here, without analysing.
async function loadKnown() {
  const res = await fetch("/api/analysis/known?path=" + encodeURIComponent(listing.path));
  if (res.ok) worthKnown = await res.json();
  renderWorth();
}

// Analysing this folder now, or done with it in this session.
function analysisHere() {
  return analysis.run > 0 && analysis.path === listing.path;
}

$("worth-play").addEventListener("click", async () => {
  const action = analysis.running && analysisHere() && !analysis.paused ? "pause" : "play";
  if (action === "play" && analysis.running && !analysisHere() &&
      !confirm(`Stop analysing ${analysis.path} and analyse this folder instead?`)) return;
  const res = await fetch("/api/analysis/" + action, {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ path: listing.path }),
  });
  if (!res.ok) alert(`Could not ${action} the analysis: ${await res.text()}`);
});
$("worth-stop").addEventListener("click", () => fetch("/api/analysis/stop", { method: "POST" }));

$("worth-all").addEventListener("change", () => {
  for (const c of worthCandidates()) {
    if ($("worth-all").checked) worthSelected.set(c.path, c);
    else worthSelected.delete(c.path);
  }
  renderWorth();
});

$("worth-add").addEventListener("click", async () => {
  // One request per kind of settings: each video gets its own.
  const groups = new Map();
  for (const c of worthSelected.values()) {
    const key = JSON.stringify(c.request);
    if (!groups.has(key)) groups.set(key, { ...c.request, paths: [] });
    groups.get(key).paths.push(c.path);
  }
  // Removing audio tracks keeps its own audio choice, and the panel has its
  // own replace choice, ticked by default.
  const output = { ...outputChoices(), replace: $("worth-replace").checked };
  if (worthView === "audio") delete output.audio;
  $("worth-add").disabled = true;
  for (const request of groups.values()) {
    if (!(await addToQueue({ ...request, ...output }))) break;
  }
  worthSelected.clear();
  renderWorth();
});

// The ticked candidates join Selected, where the Settings panel applies.
$("worth-select").addEventListener("click", () => {
  for (const c of worthSelected.values()) selected.set(c.path, { path: c.path, name: c.name });
  worthSelected.clear();
  if (worthView === "audio") {
    form.mode.value = "audio";
    form.audio.value = $("worth-audio").value;
  }
  form.replace.checked = $("worth-replace").checked;
  syncSettings();
  renderSelected();
  renderListing();
  renderWorth();
  $("settings-title").scrollIntoView({ behavior: "smooth", block: "start" });
});

// Replacing the originals is the default here, and the red warning says the
// originals get deleted.
$("worth-replace").addEventListener("change", () => {
  $("worth-replace-warning").hidden = !$("worth-replace").checked;
  renderWorth();
});

// bigSaving is the share of its size a video must save to pass the
// "at least 30%" filter.
const bigSaving = 0.3;

function savesALot(c) {
  return c.saving >= bigSaving * c.size;
}

// The filter is remembered in this browser; the page works without it.
try {
  $("worth-big").checked = localStorage.getItem("worth-big") === "1";
} catch {}
$("worth-big").addEventListener("change", () => {
  try {
    localStorage.setItem("worth-big", $("worth-big").checked ? "1" : "0");
  } catch {}
  renderWorth();
});

// allWorthCandidates are the candidates of the view found here, unfiltered.
function allWorthCandidates() {
  const found = analysisHere() ? analysis : worthKnown;
  const list = worthView === "audio" ? (found.audio || {})[$("worth-audio").value] : found.candidates;
  return list || [];
}

// Shift-click ticks or unticks every candidate from the last one clicked.
// The click comes from the box or its label, so the key is read on mousedown.
$("worth-list").addEventListener("mousedown", (event) => {
  shiftClick = event.shiftKey;
  // Keep Shift-click from selecting the text in between.
  if (event.shiftKey) event.preventDefault();
});

function tick(candidates, c, on) {
  const from = shiftClick ? candidates.findIndex((x) => x.path === worthLast) : -1;
  const to = candidates.indexOf(c);
  const range = from < 0 ? [c] : candidates.slice(Math.min(from, to), Math.max(from, to) + 1);
  for (const r of range) {
    if (on) worthSelected.set(r.path, r);
    else worthSelected.delete(r.path);
  }
  worthLast = c.path;
  shiftClick = false;
  renderWorth();
}

// worthCandidates are the candidates listed, once filtered.
function worthCandidates() {
  const all = allWorthCandidates();
  return $("worth-big").checked ? all.filter(savesALot) : all;
}

function renderWorth() {
  if (!worthOpen || !listing) return;
  const here = analysisHere();
  const running = analysis.running && here;
  const candidates = worthCandidates();

  $("worth").classList.toggle("paused", running && analysis.paused);
  $("worth-play").textContent = !running ? "▶ Analyse" : analysis.paused ? "▶ Play" : "⏸ Pause";
  $("worth-stop").disabled = !running;

  const saving = candidates.reduce((sum, c) => sum + c.saving, 0);
  const hidden = allWorthCandidates().length - candidates.length;
  const found = `${candidates.length} ${views[worthView].what}` + (candidates.length ? `, saving about ${size(saving)}` : "") +
    (hidden ? ` (${hidden} more save less than ${100 * bigSaving}%)` : "");
  let status;
  if (running && !analysis.total) status = "Listing the videos…";
  else if (running) {
    status = `${analysis.paused ? "⏸ Paused at" : "Analysing"} ${analysis.checked} / ${analysis.total}` +
      (analysis.current ? `: ${basename(analysis.current)}` : "") + ` · ${found}`;
  } else if (here) {
    status = `Checked ${analysis.checked} of ${analysis.total} videos · ${found}` +
      (analysis.checked < analysis.total ? " (stopped)" : "");
  } else if (analysis.running) {
    status = `Analysing another folder: ${analysis.path}. ` +
      (candidates.length ? `Earlier analyses found ${found} here.` : "Press ▶ Analyse to analyse this one instead.");
  } else if (candidates.length) status = `Earlier analyses found ${found} here. Press ▶ Analyse to check again.`;
  else status = "Press ▶ Analyse to look for them here. It takes a few seconds per video, and is remembered.";
  if (analysis.failed && here) status += ` · ${analysis.failed} could not be read`;
  $("worth-status").textContent = status;

  $("worth-bar-wrap").hidden = !running;
  $("worth-bar").style.width = (analysis.total ? (100 * analysis.checked) / analysis.total : 0) + "%";

  const list = $("worth-list");
  list.replaceChildren();
  for (const c of candidates) {
    const box = el("input", { type: "checkbox", "aria-label": c.path });
    box.checked = worthSelected.has(c.path);
    box.addEventListener("change", () => tick(candidates, c, box.checked));
    const rel = c.path.slice(listing.path.length + 1);
    const dir = rel.slice(0, Math.max(0, rel.lastIndexOf("/")));
    const perHour = c.seconds ? ` (${(c.size / 1e9 / (c.seconds / 3600)).toFixed(1)} GB/h)` : "";
    const pct = Math.round((100 * c.saving) / c.size);
    list.append(el("li", {},
      el("label", { class: "row", title: c.path },
        box,
        el("span", { class: "name" }, c.name,
          el("span", { class: "where" }, dir ? dir + "/" : "./"),
          el("span", { class: "facts" },
            `${c.kind || `${c.width}×${c.height}`} ${c.codec.toUpperCase()}${c.hdr ? " HDR" : ""} · ${size(c.size)}${perHour} → ~${size(c.estimate)}, `,
            el("strong", {}, `saves ${size(c.saving)} (−${pct}%)`),
            ` · ${c.audioTracks || c.settings}`)))));
  }
  if (!candidates.length) {
    list.append(el("li", { class: "empty" },
      hidden ? `None saves at least ${100 * bigSaving}%; untick the filter to see the other ${hidden}.` : "None listed yet."));
  }

  // Keep only ticks of videos still listed.
  for (const path of worthSelected.keys()) {
    if (!candidates.some((c) => c.path === path)) worthSelected.delete(path);
  }
  $("worth-all").checked = candidates.length > 0 && worthSelected.size === candidates.length;
  $("worth-add").disabled = worthSelected.size === 0;
  $("worth-select").disabled = worthSelected.size === 0;
  $("worth-add").textContent = worthAddLabel();
}

// worthAddLabel names the ticked videos and the space they save: freed when
// they replace their originals, otherwise only how much smaller the new files
// are, since the originals stay.
function worthAddLabel() {
  const replace = $("worth-replace").checked;
  const output = replace ? ", replacing the originals" : ", keeping the originals";
  const n = worthSelected.size;
  if (n === 0) return "Add to the queue with suggested settings" + output;
  const saving = [...worthSelected.values()].reduce((sum, c) => sum + c.saving, 0);
  const saved = replace ? `frees ~${size(saving)}` : `~${size(saving)} smaller`;
  return `Add ${n} video${n === 1 ? "" : "s"} (${saved}) to the queue with suggested settings${output}`;
}

// ---- Queue ----

const icons = { queued: "○", running: "▶", done: "✓", kept: "⚠", failed: "✗", stopped: "⏹" };

let paused = false;

$("play-pause").addEventListener("click", () => post(paused ? "play" : "pause"));
$("stop").addEventListener("click", () => {
  const running = lastItems.find((it) => it.status === "running");
  const waiting = lastItems.filter((it) => it.status === "queued").length;
  const what = [running && basename(running.path), waiting && `${waiting} waiting video${waiting === 1 ? "" : "s"}`]
    .filter(Boolean).join(" and ");
  if (confirm(`Stop ${what}?\nThe partial file is deleted; the originals are untouched.`)) post("stop");
});

async function post(action) {
  const res = await fetch("/api/" + action, { method: "POST" });
  if (!res.ok) alert(`Could not ${action}: ${await res.text()}`);
}

let lastItems = [];

function renderQueue(items, isPaused) {
  lastItems = items;
  paused = isPaused;
  $("play-pause").textContent = paused ? "▶ Play" : "⏸ Pause";
  $("play-pause").title = paused ? "Resume the current video and the queue" : "Freeze the current video and hold the queue";
  $("stop").disabled = !items.some((it) => it.status === "running" || it.status === "queued");

  const current = items.find((it) => it.status === "running");
  $("current").classList.toggle("paused", paused);
  $("current-name").textContent = current
    ? (paused ? "⏸ Paused: " : "") + basename(current.path)
    : paused ? "⏸ Paused: no video will start" : "Nothing running";
  $("current-name").className = current ? "" : "muted";
  $("current-name").title = current ? current.path : "";
  $("current-percent").textContent = current ? current.percent + "%" : "";
  $("current-bar").style.width = (current ? current.percent : 0) + "%";
  document.querySelector(".bar").setAttribute("aria-valuenow", current ? current.percent : 0);

  const queue = $("queue");
  queue.replaceChildren();
  for (const it of items) {
    let note = "";
    if (it.status === "done" && !it.message && it.output) note = "→ " + basename(it.output);
    // Deleting the original must not go unnoticed.
    let danger = "";
    if (it.replace && (it.status === "queued" || it.status === "running")) {
      danger = "⚠ deletes the original if the new file is smaller";
    } else if (it.status === "done" && it.replace && it.output === it.path) {
      danger = "⚠ original deleted, replaced by the new file";
    }
    queue.append(el("li", { class: it.status },
      el("span", { class: "icon", title: it.status }, icons[it.status] || "?"),
      el("span", { class: "title" }, el("strong", {}, basename(it.path)), it.settings ? "  ·  " + it.settings : ""),
      el("span", { class: "pct" }, it.status === "running" ? it.percent + "%" : ""),
      el("div", { class: "details" },
        el("span", { class: "path" }, it.path),
        danger ? el("span", { class: "danger" }, danger + " ") : "",
        el("span", { class: "msg" }, it.message || note))));
  }
  $("queue-empty").hidden = items.length > 0;
}

// ---- History ----

async function loadHistory() {
  const res = await fetch("/api/history");
  if (res.ok) renderHistory((await res.json()).entries);
}

function renderHistory(entries) {
  $("history-count").textContent = entries.length;
  $("history-empty").hidden = entries.length > 0;
  const list = $("history");
  list.replaceChildren();
  for (const e of entries) {
    const pct = e.sourceSize ? Math.round((100 * (e.outputSize - e.sourceSize)) / e.sourceSize) : 0;
    const sizes = `${size(e.sourceSize)} → ${size(e.outputSize)} (${pct > 0 ? "+" : "−"}${Math.abs(pct)}%)`;
    let outcome = sizes;
    if (e.status === "kept") outcome = `kept the original: the result was not smaller, ${sizes}`;
    const deleted = e.status !== "kept" && e.output === e.source;
    if (deleted) outcome = sizes;
    else if (e.output) outcome = `→ ${basename(e.output)}, ${sizes}`;
    const date = new Date(e.date);
    list.append(el("li", { class: e.status },
      el("span", { class: "icon", title: e.status }, icons[e.status] || "?"),
      el("span", { class: "title" }, el("strong", {}, basename(e.source)), e.settings ? "  ·  " + e.settings : ""),
      el("span", { class: "when" },
        el("time", { datetime: e.date, title: date.toLocaleString() }, date.toLocaleDateString()),
        el("button", { type: "button", title: "Let the analysis propose this video again", onclick: () => forget(e) }, "Forget")),
      el("div", { class: "details" },
        el("span", { class: "path" }, e.source),
        deleted ? el("span", { class: "danger" }, "⚠ original deleted, replaced by the new file ") : "",
        el("span", { class: "msg" }, outcome))));
  }
}

async function forget(e) {
  if (!confirm(`Forget ${basename(e.source)}?\nThe analysis may propose it again; the files are untouched.`)) return;
  const res = await fetch("/api/history/forget", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ id: e.id }),
  });
  if (!res.ok) {
    alert("Could not forget it: " + (await res.text()));
    return;
  }
  renderHistory((await res.json()).entries);
  if (worthOpen) loadKnown();
}

// How many items finished with an entry in the history; the history is
// fetched again when it changes.
let encodedCount = -1;

// The server sends the whole queue on connection and after each change;
// EventSource reconnects by itself if the connection drops.
new EventSource("/api/events").onmessage = (event) => {
  const state = JSON.parse(event.data);
  renderQueue(state.items, state.paused);
  const encoded = state.items.filter((it) => it.status === "done" || it.status === "kept").length;
  if (encoded !== encodedCount) {
    encodedCount = encoded;
    loadHistory();
    // An encoded video leaves the videos worth compressing.
    if (worthOpen && encoded > 0) loadKnown();
  }
  const finished = analysis.running && !state.analysis.running;
  analysis = state.analysis;
  // A finished analysis updated what is known for the other folders too.
  if (finished && worthOpen && !analysisHere()) loadKnown();
  else renderWorth();
};

syncSettings();
renderSelected();
browse();
