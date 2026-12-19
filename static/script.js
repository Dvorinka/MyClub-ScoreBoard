let state = {};

// Derive 3-letter uppercase abbreviation similar to backend makeShort()
function deriveShort(name) {
  if (!name) return '---';
  let s = ('' + name).trim().toUpperCase();
  if (!s) return '---';
  const map = new Map([
    ['Á','A'],['Ä','A'],['Å','A'],['Â','A'],['À','A'],
    ['Č','C'],['Ć','C'],['Ç','C'],
    ['Ď','D'],
    ['É','E'],['Ě','E'],['È','E'],['Ë','E'],['Ê','E'],
    ['Í','I'],['Ì','I'],['Ï','I'],['Î','I'],
    ['Ň','N'],['Ń','N'],
    ['Ó','O'],['Ö','O'],['Ô','O'],['Ò','O'],
    ['Ř','R'],
    ['Š','S'],['Ś','S'],
    ['Ť','T'],
    ['Ú','U'],['Ů','U'],['Ù','U'],['Ü','U'],['Û','U'],
    ['Ý','Y'],
    ['Ž','Z'],
  ]);
  let out = '';
  for (const ch of s) {
    let c = ch;
    if (map.has(ch)) c = map.get(ch);
    if (c >= 'A' && c <= 'Z') {
      out += c;
      if (out.length === 3) break;
    }
  }
  while (out.length < 3) out += '-';
  return out;
}

async function loadState() {
  const res = await fetch("/api/state");
  state = await res.json();
  // Ensure fouls present
  if (typeof state.homeFouls !== 'number' || isNaN(state.homeFouls)) state.homeFouls = 0;
  if (typeof state.awayFouls !== 'number' || isNaN(state.awayFouls)) state.awayFouls = 0;
  state.homeFouls = Math.max(0, Math.min(5, state.homeFouls));
  state.awayFouls = Math.max(0, Math.min(5, state.awayFouls));
  // Derive short codes if missing on load
  let changed = false;
  if (!state.homeShort || !state.homeShort.trim()) {
    state.homeShort = deriveShort(state.homeName || '');
    changed = true;
  }
  if (!state.awayShort || !state.awayShort.trim()) {
    state.awayShort = deriveShort(state.awayName || '');
    changed = true;
  }
  updateInputs();
  if (changed) {
    saveState();
  }
  // If logos exist but colors are missing, try to derive
  tryAutoColorsFromLogos();
  updateTimerButton();
  updateQuickControls();
}

function updateInputs() {
  const hn = document.getElementById("homeName");
  const an = document.getElementById("awayName");
  const hl = document.getElementById("homeLogo");
  const al = document.getElementById("awayLogo");
  const half = document.getElementById("halfLength");
  if (hn) hn.value = state.homeName;
  if (an) an.value = state.awayName;
  if (hl) hl.value = state.homeLogo;
  if (al) al.value = state.awayLogo;
  if (half) half.value = state.halfLength;
  const themeEl = document.getElementById("theme");
  if (themeEl) themeEl.value = state.theme || "classic";
  const hs = document.getElementById("homeShort");
  const as = document.getElementById("awayShort");
  if (hs) {
    hs.value = state.homeShort || "";
    // if empty, mark auto mode so name changes will populate it
    hs.dataset.auto = hs.value ? 'false' : 'true';
  }
  if (as) {
    as.value = state.awayShort || "";
    as.dataset.auto = as.value ? 'false' : 'true';
  }
  const pc = document.getElementById("primaryColor");
  const sc = document.getElementById("secondaryColor");
  if (pc && state.primaryColor) pc.value = toColorInput(state.primaryColor);
  if (sc && state.secondaryColor) sc.value = toColorInput(state.secondaryColor);

  // QR schedule inputs
  const qe = document.getElementById('qrEvery');
  const qd = document.getElementById('qrDuration');
  if (qe) qe.value = (state.qrEvery && state.qrEvery > 0) ? state.qrEvery : (state.QRShowEveryMinutes || 5);
  if (qd) qd.value = (state.qrDuration && state.qrDuration > 0) ? state.qrDuration : (state.QRShowDurationSeconds || 60);
}

// Attempt to auto-derive colors from logos if present
async function tryAutoColorsFromLogos() {
  const needHome = !state.primaryColor && state.homeLogo;
  const needAway = !state.secondaryColor && state.awayLogo;
  if (!needHome && !needAway) return;
  if (needHome) {
    const col = await dominantColorFromImage(state.homeLogo).catch(() => null);
    if (col) {
      state.primaryColor = col;
      const pc = document.getElementById('primaryColor');
      if (pc) pc.value = toColorInput(col);
    }
  }
  if (needAway) {
    const col = await dominantColorFromImage(state.awayLogo).catch(() => null);
    if (col) {
      state.secondaryColor = col;
      const sc = document.getElementById('secondaryColor');
      if (sc) sc.value = toColorInput(col);
    }
  }
  if (needHome || needAway) saveState();
}

// Compute a simple dominant color (average over downscaled pixels). Returns hex string like #RRGGBB
function dominantColorFromImage(url) {
  return new Promise((resolve, reject) => {
    if (!url) return resolve(null);
    const img = new Image();
    // Try to request CORS-enabled; if the server allows it, canvas won't be tainted
    img.crossOrigin = 'anonymous';
    img.onload = () => {
      try {
        const maxDim = 64; // downscale for speed
        const ratio = Math.max(img.width, img.height) / maxDim || 1;
        const w = Math.max(1, Math.round(img.width / ratio));
        const h = Math.max(1, Math.round(img.height / ratio));
        const canvas = document.createElement('canvas');
        canvas.width = w;
        canvas.height = h;
        const ctx = canvas.getContext('2d');
        ctx.drawImage(img, 0, 0, w, h);
        const data = ctx.getImageData(0, 0, w, h).data;
        let r = 0, g = 0, b = 0, count = 0;
        for (let i = 0; i < data.length; i += 4) {
          const alpha = data[i+3];
          if (alpha < 32) continue; // skip near-transparent
          r += data[i];
          g += data[i+1];
          b += data[i+2];
          count++;
        }
        if (!count) return resolve(null);
        r = Math.round(r / count); g = Math.round(g / count); b = Math.round(b / count);
        const hex = '#' + [r,g,b].map(v => v.toString(16).padStart(2,'0')).join('');
        resolve(hex);
      } catch (e) {
        // Likely a CORS-tainted canvas
        resolve(null);
      }
    };
    img.onerror = () => resolve(null);
    img.src = url;
  });
}

let saveInFlight = false;
let savePending = false;

function hasPendingStateSave() {
  return saveInFlight || savePending;
}

function saveState() {
  if (saveInFlight) {
    savePending = true;
    return;
  }
  saveInFlight = true;
  fetch("/api/update", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(state)
  }).catch(() => {}).finally(() => {
    saveInFlight = false;
    if (savePending) {
      savePending = false;
      saveState();
    }
  });
}

function updateQuickControls(data = state) {
  const hs = Number(data.homeScore || 0);
  const as = Number(data.awayScore || 0);
  const qs = document.getElementById('quick-score');
  if (qs) qs.textContent = `${hs} - ${as}`;
  const qt = document.getElementById('quick-timer');
  if (qt && data.timer) qt.textContent = data.timer;
  const hl = document.getElementById('quick-homeLogo');
  const al = document.getElementById('quick-awayLogo');
  if (hl && typeof data.homeLogo !== 'undefined') {
    if (data.homeLogo) hl.src = data.homeLogo; else hl.removeAttribute('src');
  }
  if (al && typeof data.awayLogo !== 'undefined') {
    if (data.awayLogo) al.src = data.awayLogo; else al.removeAttribute('src');
  }
  const homeBox = document.getElementById('quick-home-box');
  const awayBox = document.getElementById('quick-away-box');
  if (homeBox && typeof data.homeLogo !== 'undefined') homeBox.classList.toggle('no-logo', !data.homeLogo);
  if (awayBox && typeof data.awayLogo !== 'undefined') awayBox.classList.toggle('no-logo', !data.awayLogo);
  const paint = (elId, count) => {
    document.querySelectorAll(`#${elId} .foul-dot`).forEach((d, i) => {
      d.classList.toggle('active', i < count);
    });
  };
  paint('quick-home-fouls', Math.max(0, Math.min(5, Number(data.homeFouls || 0))));
  paint('quick-away-fouls', Math.max(0, Math.min(5, Number(data.awayFouls || 0))));
  const st = document.getElementById('quick-timer-status');
  const stt = document.getElementById('quick-timer-status-text');
  if (typeof data.running !== 'undefined') {
    if (st) st.classList.toggle('running', !!data.running);
    if (stt) stt.textContent = data.running ? 'Běží' : 'Pauza';
  }
}

// Export current state to JSON file
async function exportToFile() {
  try {
    const res = await fetch('/api/export');
    if (!res.ok) throw new Error('Request failed');
    const blob = await res.blob();
    const url = URL.createObjectURL(blob);
    const a = document.createElement('a');
    a.href = url;
    const ts = new Date().toISOString().replace(/[:.]/g, '-');
    a.download = `scoreboard-state-${ts}.json`;
    document.body.appendChild(a);
    a.click();
    a.remove();
    URL.revokeObjectURL(url);
  } catch (e) {
    alert('Export se nezdařil');
  }
}

function addGoal(team) {
  if (team === "home") state.homeScore = (state.homeScore || 0) + 1;
  if (team === "away") state.awayScore = (state.awayScore || 0) + 1;
  updateQuickControls();
  saveState();
}

function resetScores() {
  state.homeScore = 0;
  state.awayScore = 0;
  updateQuickControls();
  saveState();
}

function removeGoal(team) {
  if (team === "home") state.homeScore = Math.max(0, (state.homeScore || 0) - 1);
  if (team === "away") state.awayScore = Math.max(0, (state.awayScore || 0) - 1);
  updateQuickControls();
  saveState();
}

// --- Fouls helpers ---
function addFoul(team) {
  if (team === 'home') state.homeFouls = Math.min(5, (state.homeFouls || 0) + 1);
  if (team === 'away') state.awayFouls = Math.min(5, (state.awayFouls || 0) + 1);
  updateQuickControls();
  saveState();
}
function removeFoul(team) {
  if (team === 'home') state.homeFouls = Math.max(0, (state.homeFouls || 0) - 1);
  if (team === 'away') state.awayFouls = Math.max(0, (state.awayFouls || 0) - 1);
  updateQuickControls();
  saveState();
}
function setFouls(team, count) {
  const v = Math.max(0, Math.min(5, Number(count||0)));
  if (team === 'home') state.homeFouls = v;
  if (team === 'away') state.awayFouls = v;
  updateQuickControls();
  saveState();
}

let timerChain = Promise.resolve();
function toggleTimer() {
  const targetRunning = !state.running;
  state.running = targetRunning;
  updateTimerButton();
  updateQuickControls();
  timerChain = timerChain.then(async () => {
    if (targetRunning) await startTimer(); else await pauseTimer();
  }).catch(async () => {
    try { await loadState(); } catch {}
    alert(targetRunning ? 'Start času se nezdařil' : 'Pozastavení času se nezdařilo');
  });
  return timerChain;
}

function updateTimerButton() {
  const btn = document.getElementById('timer-toggle');
  if (!btn) return;
  if (state.running) {
    btn.innerText = '⏸ Pauza';
    btn.classList.add('pausing');
  } else {
    btn.innerText = '▶ Start';
    btn.classList.remove('pausing');
  }
}

// Ruční zadání času (MM:SS), výše nebo níže než aktuální
async function setManualTimer() {
  const inp = document.getElementById('manual-time');
  if (!inp || !inp.value.trim()) return;
  const v = inp.value.trim();
  const m = v.match(/^(\d{1,3}):(\d{2})$/);
  if (!m) {
    alert('Zadejte čas ve formátu MM:SS (např. 12:30).');
    return;
  }
  const ss = Number(m[2]);
  if (ss >= 60) {
    alert('Sekundy musí být 00–59.');
    return;
  }
  const minutes = String(Number(m[1])).padStart(2, '0');
  const formatted = `${minutes}:${m[2]}`;
  state.timer = formatted;
  updateQuickControls();
  try {
    const res = await fetch('/api/timer/set', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ timer: formatted })
    });
    if (!res.ok) throw new Error(await res.text());
    if (inp.value.trim() === v) inp.value = '';
  } catch (e) {
    try { await loadState(); } catch {}
    alert('Nastavení času se nezdařilo: ' + e);
  }
}

async function startTimer() {
  const res = await fetch('/api/timer/start', { method: 'POST' });
  if (!res.ok) throw new Error(await res.text());
}

async function pauseTimer() {
  const res = await fetch('/api/timer/pause', { method: 'POST' });
  if (!res.ok) throw new Error(await res.text());
}

async function resetTimer() {
  if (!(await confirmReset())) return;
  state.timer = '00:00';
  state.running = false;
  updateTimerButton();
  updateQuickControls();
  try {
    const res = await fetch('/api/timer/reset', { method: 'POST' });
    if (!res.ok) throw new Error(await res.text());
  } catch (e) {
    try { await loadState(); } catch {}
    alert('Reset času se nezdařil');
  }
}

// --- Reset confirmation modal (Czech) ---
function confirmReset() {
  return new Promise(resolve => {
    const modal = document.getElementById('reset-confirm-modal');
    if (!modal) { resolve(true); return; }
    modal.style.display = 'flex';
    window.__resetResolve = resolve;
  });
}

function doResetConfirm() {
  closeResetConfirm();
  const r = window.__resetResolve;
  if (r) { window.__resetResolve = null; r(true); }
}

function cancelResetConfirm() {
  closeResetConfirm();
  const r = window.__resetResolve;
  if (r) { window.__resetResolve = null; r(false); }
}

function closeResetConfirm() {
  const modal = document.getElementById('reset-confirm-modal');
  if (modal) modal.style.display = 'none';
}

window.doResetConfirm = doResetConfirm;
window.cancelResetConfirm = cancelResetConfirm;

// Swap teams and scores (also names, logos, shorts, colors)
async function swapSides() {
  try {
    const res = await fetch('/api/swapSides', { method: 'POST' });
    if (!res.ok) throw new Error('swap failed');
    await loadState();
  } catch (e) {
    alert('Prohození stran se nezdařilo');
  }
}

// Start second half: swaps sides, resets timer to 00:00 and starts running
async function startSecondHalf() {
  try {
    const res = await fetch('/api/timer/secondHalf', { method: 'POST' });
    if (!res.ok) throw new Error('second half failed');
    await loadState();
  } catch (e) {
    alert('Start 2. poločasu se nezdařil');
  }
}

// při změně inputů rovnou aktualizujeme stav
document.querySelectorAll("input").forEach(inp => {
  inp.addEventListener("input", (e) => {
    const id = e.target.id;
    if (id === "homeName" || id === "awayName" || id === "homeLogo" || id === "awayLogo") {
      state[id] = e.target.value;
      // If logo changed, try deriving colors for that side
      if (id === 'homeLogo' && state.homeLogo) {
        dominantColorFromImage(state.homeLogo).then(col => {
          if (!col) return;
          state.primaryColor = col;
          const pc = document.getElementById('primaryColor');
          if (pc) pc.value = toColorInput(col);
          saveState();
        });
      }
      if (id === 'awayLogo' && state.awayLogo) {
        dominantColorFromImage(state.awayLogo).then(col => {
          if (!col) return;
          state.secondaryColor = col;
          const sc = document.getElementById('secondaryColor');
          if (sc) sc.value = toColorInput(col);
          saveState();
        });
      }
      // when team name changes and short code field is empty or in auto mode, auto-fill locally
      if (id === "homeName") {
        const hs = document.getElementById('homeShort');
        if (hs && (hs.dataset.auto === 'true' || !hs.value)) {
          const val = deriveShort(e.target.value);
          hs.value = val;
          hs.dataset.auto = 'true';
          state.homeShort = val;
        }
      }
      if (id === "awayName") {
        const as = document.getElementById('awayShort');
        if (as && (as.dataset.auto === 'true' || !as.value)) {
          const val = deriveShort(e.target.value);
          as.value = val;
          as.dataset.auto = 'true';
          state.awayShort = val;
        }
      }
    }
    if (id === "halfLength") state.halfLength = parseInt(e.target.value);
    if (id === "homeShort") {
      const raw = (e.target.value || "").toUpperCase().slice(0,3);
      if (raw.trim() === "") {
        // switch back to auto mode and derive from current name
        e.target.dataset.auto = 'true';
        const val = deriveShort(state.homeName || '');
        e.target.value = val;
        state.homeShort = val;
      } else {
        e.target.dataset.auto = 'false';
        state.homeShort = raw;
      }
    }
    if (id === "awayShort") {
      const raw = (e.target.value || "").toUpperCase().slice(0,3);
      if (raw.trim() === "") {
        e.target.dataset.auto = 'true';
        const val = deriveShort(state.awayName || '');
        e.target.value = val;
        state.awayShort = val;
      } else {
        e.target.dataset.auto = 'false';
        state.awayShort = raw;
      }
    }
    if (id === "primaryColor") state.primaryColor = e.target.value;
    if (id === "secondaryColor") state.secondaryColor = e.target.value;
    if (id === 'qrEvery') {
      const v = parseInt(e.target.value, 10);
      if (!isNaN(v) && v > 0) state.qrEvery = v;
    }
    if (id === 'qrDuration') {
      const v = parseInt(e.target.value, 10);
      if (!isNaN(v) && v > 0) state.qrDuration = v;
    }
    saveState();
  });
});

// also listen to theme <select>
const themeSelect = document.getElementById('theme');
if (themeSelect) {
  themeSelect.addEventListener('change', (e) => {
    state.theme = e.target.value;
    saveState();
  });
}

loadState();

// Import dat z JSON souboru
async function importFromFile(file) {
  if (!file) return;
  const form = new FormData();
  form.append('file', file);
  const res = await fetch('/api/import', {
    method: 'POST',
    body: form
  });
  if (!res.ok) {
    alert('Import se nezdařil');
    return;
  }
  await loadState();
}

function toColorInput(val){
  // ensure hex format for <input type="color">
  if (!val) return '#000000';
  if (val.startsWith('#') && (val.length === 7 || val.length === 4)) return val;
  // simple named colors or rgb() not supported by color input; fallback
  return '#000000';
}

// --- Server persistence helpers (Admin only) ---
let savesRequestSeq = 0;
async function refreshSavesList() {
  const container = document.getElementById('savesList');
  if (!container) return; // not on admin page
  const requestSeq = ++savesRequestSeq;
  container.innerHTML = '';
  try {
    const res = await fetch('/api/saves');
    if (!res.ok) throw new Error('bad');
    const arr = await res.json();
    if (requestSeq !== savesRequestSeq) return;
    for (const name of arr) {
      const base = name.replace(/\.json$/, '');
      const card = document.createElement('div');
      card.className = 'save-item';

      const nameSpan = document.createElement('span');
      nameSpan.className = 'save-name';
      nameSpan.textContent = base;

      const actions = document.createElement('div');
      actions.className = 'save-actions';

      const loadBtn = document.createElement('button');
      loadBtn.textContent = 'Načíst';
      loadBtn.addEventListener('click', () => loadFromServer(base));

      const editBtn = document.createElement('button');
      editBtn.textContent = 'Upravit';
      editBtn.addEventListener('click', () => editSave(base));

      const delBtn = document.createElement('button');
      delBtn.textContent = 'Smazat';
      delBtn.className = 'save-delete';
      delBtn.addEventListener('click', () => deleteSave(base));

      actions.appendChild(loadBtn);
      actions.appendChild(editBtn);
      actions.appendChild(delBtn);
      card.appendChild(nameSpan);
      card.appendChild(actions);
      container.appendChild(card);
    }
  } catch (e) {
    // ignore
  }
}

async function deleteSave(filename) {
  if (!confirm('Opravdu smazat uložený stav "' + filename + '"?')) return;
  try {
    const res = await fetch('/api/delete?filename=' + encodeURIComponent(filename), { method: 'DELETE' });
    if (!res.ok) { alert('Smazání se nezdařilo'); return; }
    refreshSavesList();
  } catch (e) {
    alert('Smazání se nezdařilo: ' + e);
  }
}

async function editSave(filename) {
  const entered = prompt('Nový název uloženého stavu:', filename);
  const newName = entered ? entered.trim() : '';
  if (!newName || newName === filename) return;
  const res = await fetch('/api/rename', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ oldName: filename, newName })
  });
  if (!res.ok) {
    if (res.status === 409) {
      alert('Soubor s tímto názvem už existuje');
    } else {
      alert('Přejmenování se nezdařilo');
    }
    return;
  }
  refreshSavesList();
}

async function saveToServer() {
  const inp = document.getElementById('saveFilename');
  const filename = inp ? (inp.value || '').trim() : '';
  await fetch('/api/save', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ filename })
  });
  refreshSavesList();
}

async function loadFromServer(filename) {
  if (!filename) {
    const sel = document.getElementById('savesList');
    if (!sel || !sel.value) { alert('Vyberte soubor'); return; }
    filename = sel.value;
  }
  const res = await fetch('/api/load?filename=' + encodeURIComponent(filename + '.json'), { method: 'POST' });
  if (!res.ok) { alert('Načtení se nepodařilo'); return; }
  await loadState();
}

// Populate saves list if present
refreshSavesList();

// Ensure functions are available globally for inline onclick handlers
// This helps in environments where script execution order or scoping is altered (e.g., Cloudflare optimizations)
window.addGoal = addGoal;
window.removeGoal = removeGoal;
window.resetScores = resetScores;
window.startTimer = startTimer;
window.pauseTimer = pauseTimer;
window.resetTimer = resetTimer;
window.toggleTimer = toggleTimer;
window.setManualTimer = setManualTimer;
window.updateTimerButton = updateTimerButton;
window.swapSides = swapSides;
window.startSecondHalf = startSecondHalf;

// --- Keyboard controls (always active, ignored while typing in inputs) ---
function initKeyboardControls() {
  document.addEventListener('keydown', (e) => {
    const target = e.target;
    const isInput = target && (target.tagName === 'INPUT' || target.tagName === 'SELECT' || target.isContentEditable);
    if (isInput) return;
    const k = e.key.toLowerCase();
    if (k === ' ') { e.preventDefault(); toggleTimer(); }
    else if (k === 'r') { e.preventDefault(); resetTimer(); }
    else if (k === 'h') { e.preventDefault(); addGoal('home'); }
    else if (k === 'g') { e.preventDefault(); removeGoal('home'); }
    else if (k === 'j') { e.preventDefault(); addGoal('away'); }
    else if (k === 'k') { e.preventDefault(); removeGoal('away'); }
    else if (k === 'u') { e.preventDefault(); addFoul('home'); }
    else if (k === 'i') { e.preventDefault(); removeFoul('home'); }
    else if (k === 'o') { e.preventDefault(); addFoul('away'); }
    else if (k === 'p') { e.preventDefault(); removeFoul('away'); }
  });
}
initKeyboardControls();
window.importFromFile = importFromFile;
window.exportToFile = exportToFile;
window.saveToServer = saveToServer;
window.loadFromServer = loadFromServer;
window.deleteSave = deleteSave;
window.editSave = editSave;
window.addFoul = addFoul;
window.removeFoul = removeFoul;
window.setFouls = setFouls;

// Fallback bindings: if inline handlers are stripped or blocked, bind events via JS
// We skip elements that still have an inline onclick to avoid double actions
document.addEventListener('DOMContentLoaded', () => {
  const bindIfNoInline = (selector, handler) => {
    document.querySelectorAll(selector).forEach(el => {
      if (el.hasAttribute('onclick')) return; // inline present; let it handle
      el.addEventListener('click', (e) => {
        e.preventDefault();
        e.stopPropagation();
        try { handler(e); } catch {}
      });
    });
  };

  bindIfNoInline("button[onclick*=\"addGoal('home')\"]", () => addGoal('home'));
  bindIfNoInline("button[onclick*=\"addGoal('away')\"]", () => addGoal('away'));
  bindIfNoInline("button[onclick*=\"removeGoal('home')\"]", () => removeGoal('home'));
  bindIfNoInline("button[onclick*=\"removeGoal('away')\"]", () => removeGoal('away'));
  bindIfNoInline("button[onclick*=\"resetScores()\"]", () => resetScores());

  bindIfNoInline("button[onclick*=\"addFoul('home')\"]", () => addFoul('home'));
  bindIfNoInline("button[onclick*=\"addFoul('away')\"]", () => addFoul('away'));
  bindIfNoInline("button[onclick*=\"removeFoul('home')\"]", () => removeFoul('home'));
  bindIfNoInline("button[onclick*=\"removeFoul('away')\"]", () => removeFoul('away'));
  // Tap dots fallback
  document.querySelectorAll('[onclick^="setFouls("]').forEach(el => {
    if (el.hasAttribute('onclick')) return;
    // not expected, but keep for completeness
  });

  bindIfNoInline("button[onclick*=\"toggleTimer()\"]", () => toggleTimer());
  bindIfNoInline("button[onclick*=\"setManualTimer()\"]", () => setManualTimer());
  bindIfNoInline("button[onclick*=\"resetTimer()\"]", () => resetTimer());

  bindIfNoInline("button[onclick*=\"swapSides()\"]", () => swapSides());
  bindIfNoInline("button[onclick*=\"startSecondHalf()\"]", () => startSecondHalf());

  // Initialize sponsors admin section if present
  try { refreshSponsorsAdmin(); } catch {}
  try { refreshQRPreview(); } catch {}
});

// --- Sponsors & QR admin helpers ---
async function refreshSponsorsAdmin() {
  const container = document.getElementById('sponsorsList');
  if (!container) return; // not on admin page
  container.innerHTML = '';
  try {
    const res = await fetch('/api/sponsors');
    if (!res.ok) throw new Error('bad');
    const list = await res.json();
    if (!Array.isArray(list)) return;
    for (const url of list) {
      const name = (url.split('/').pop() || '').trim();
      const card = document.createElement('div');
      card.className = 'sponsor-item';
      const img = document.createElement('img');
      img.src = url; img.alt = name;
      const btn = document.createElement('button');
      btn.textContent = 'Smazat';
      btn.addEventListener('click', async () => {
        try {
          await fetch('/api/sponsors/delete?name=' + encodeURIComponent(name), { method: 'POST' });
          refreshSponsorsAdmin();
        } catch {}
      });
      card.appendChild(img);
      card.appendChild(btn);
      container.appendChild(card);
    }
  } catch {}
}

async function uploadSponsorsFromInput() {
  const inp = document.getElementById('sponsorFiles');
  if (!inp || !inp.files || inp.files.length === 0) return;
  const fd = new FormData();
  Array.from(inp.files).forEach(f => fd.append('files', f));
  await fetch('/api/sponsors/upload', { method: 'POST', body: fd });
  inp.value = '';
  refreshSponsorsAdmin();
}

async function refreshQRPreview() {
  const img = document.getElementById('qrPreview');
  if (!img) return;
  try {
    const res = await fetch('/api/qr');
    if (!res.ok) throw new Error('bad');
    const j = await res.json();
    img.src = j && j.qr ? j.qr : '';
  } catch {
    img.removeAttribute('src');
  }
}

async function uploadQRFromInput() {
  const inp = document.getElementById('qrFile');
  if (!inp || !inp.files || !inp.files[0]) return;
  const fd = new FormData();
  fd.append('file', inp.files[0]);
  await fetch('/api/qr/upload', { method: 'POST', body: fd });
  inp.value = '';
  refreshQRPreview();
}

// expose for inline handlers
window.uploadSponsorsFromInput = uploadSponsorsFromInput;
window.uploadQRFromInput = uploadQRFromInput;

// --- Klávesové zkratky: zobrazit příslušnou klávesu pod tlačítkem ---
(function decorateKeyHints() {
  const hints = [
    ["addGoal('home')", 'H'],
    ["removeGoal('home')", 'G'],
    ["addGoal('away')", 'J'],
    ["removeGoal('away')", 'K'],
    ["addFoul('home')", 'U'],
    ["removeFoul('home')", 'I'],
    ["addFoul('away')", 'O'],
    ["removeFoul('away')", 'P'],
    ['toggleTimer()', 'Space'],
    ['startTimer()', 'Space'],
    ['pauseTimer()', 'Space'],
    ['resetTimer()', 'R'],
  ];
  function decorate() {
    hints.forEach(([action, key]) => {
      document.querySelectorAll(`button[onclick*="${action}"]`).forEach((btn) => {
        if (btn.querySelector('.kbd-hint')) return;
        const s = document.createElement('span');
        s.className = 'kbd-hint';
        s.textContent = key;
        btn.appendChild(s);
      });
    });
  }
  if (document.readyState === 'loading') document.addEventListener('DOMContentLoaded', decorate);
  else decorate();
})();
