'use strict';
// xChaos console. Security note: every string that can come from another
// player (gamertags, reports) is inserted with textContent via el(); this
// file never assigns innerHTML.

const $ = (s, r = document) => r.querySelector(s);

function el(tag, props, ...kids) {
  const n = document.createElement(tag);
  if (props) {
    for (const [k, v] of Object.entries(props)) {
      if (v === undefined || v === null || v === false) continue;
      if (k === 'class') n.className = v;
      else if (k === 'text') n.textContent = v;
      else if (k === 'style') n.style.cssText = v; // CSSOM: allowed under the strict CSP
      else if (k.startsWith('on')) n.addEventListener(k.slice(2), v);
      else if (k === 'dataset') Object.assign(n.dataset, v);
      else if (k in n && typeof v !== 'string') n[k] = v;
      else n.setAttribute(k, v === true ? '' : String(v));
    }
  }
  for (const k of kids.flat()) {
    if (k === null || k === undefined || k === false) continue;
    n.append(k instanceof Node ? k : document.createTextNode(String(k)));
  }
  return n;
}

const svgNS = 'http://www.w3.org/2000/svg';
function svg(tag, attrs) {
  const n = document.createElementNS(svgNS, tag);
  for (const [k, v] of Object.entries(attrs || {})) n.setAttribute(k, String(v));
  return n;
}

// Solar icons (bold) by 480 Design, solar-icons.dev.
const ICONS = {
  'check-circle': 'M22 12C22 17.5228 17.5228 22 12 22C6.47715 22 2 17.5228 2 12C2 6.47715 6.47715 2 12 2C17.5228 2 22 6.47715 22 12ZM16.0303 8.96967C16.3232 9.26256 16.3232 9.73744 16.0303 10.0303L11.0303 15.0303C10.7374 15.3232 10.2626 15.3232 9.96967 15.0303L7.96967 13.0303C7.67678 12.7374 7.67678 12.2626 7.96967 11.9697C8.26256 11.6768 8.73744 11.6768 9.03033 11.9697L10.5 13.4393L12.7348 11.2045L14.9697 8.96967C15.2626 8.67678 15.7374 8.67678 16.0303 8.96967Z',
  'close-circle': 'M22 12C22 17.5228 17.5228 22 12 22C6.47715 22 2 17.5228 2 12C2 6.47715 6.47715 2 12 2C17.5228 2 22 6.47715 22 12ZM8.96963 8.96965C9.26252 8.67676 9.73739 8.67676 10.0303 8.96965L12 10.9393L13.9696 8.96967C14.2625 8.67678 14.7374 8.67678 15.0303 8.96967C15.3232 9.26256 15.3232 9.73744 15.0303 10.0303L13.0606 12L15.0303 13.9696C15.3232 14.2625 15.3232 14.7374 15.0303 15.0303C14.7374 15.3232 14.2625 15.3232 13.9696 15.0303L12 13.0607L10.0303 15.0303C9.73742 15.3232 9.26254 15.3232 8.96965 15.0303C8.67676 14.7374 8.67676 14.2625 8.96965 13.9697L10.9393 12L8.96963 10.0303C8.67673 9.73742 8.67673 9.26254 8.96963 8.96965Z',
  'clock-circle': 'M12 2C17.5228 2 22 6.47715 22 12C22 17.5228 17.5228 22 12 22C6.47715 22 2 17.5228 2 12C2 6.47715 6.47715 2 12 2ZM12 7.25C11.5858 7.25 11.25 7.58579 11.25 8V12C11.25 12.1989 11.3291 12.3896 11.4697 12.5303L13.9697 15.0303C14.2626 15.3232 14.7374 15.3232 15.0303 15.0303C15.3232 14.7374 15.3232 14.2626 15.0303 13.9697L12.75 11.6895V8C12.75 7.58579 12.4142 7.25 12 7.25Z',
  'minus-circle': 'M22 12C22 17.5228 17.5228 22 12 22C6.47715 22 2 17.5228 2 12C2 6.47715 6.47715 2 12 2C17.5228 2 22 6.47715 22 12ZM15.75 12C15.75 12.4142 15.4142 12.75 15 12.75H9C8.58579 12.75 8.25 12.4142 8.25 12C8.25 11.5858 8.58579 11.25 9 11.25H15C15.4142 11.25 15.75 11.5858 15.75 12Z',
};
function icon(name) {
  const n = svg('svg', { viewBox: '0 0 24 24', class: 'sicon', 'aria-hidden': 'true' });
  n.append(svg('path', { d: ICONS[name], 'fill-rule': 'evenodd', 'clip-rule': 'evenodd', fill: 'currentColor' }));
  return n;
}

let S = null;          // latest state from the app
let tab = 'players';
let pollTimer = null;
let installedSeen = false; // "xChaos is installed" banner dismissed
let mouseDown = false;   // the user may be dragging to select text
let selChangedAt = 0;    // when the text selection last changed
document.addEventListener('mousedown', () => { mouseDown = true; });
document.addEventListener('mouseup', () => { mouseDown = false; });
document.addEventListener('selectionchange', () => { selChangedAt = Date.now(); });
let pollSeq = 0;
let settingsLoaded = false;
let ifaceCache = null;

// ---------- formatting ----------
const ms = v => (v > 0 ? `${Math.round(v)} ms` : '—');
const pct = v => (v > 0 ? `${v < 10 ? v.toFixed(1) : Math.round(v)}%` : '0%');
function ago(sec) {
  if (sec === undefined || sec < 0) return 'never';
  if (sec < 2) return 'now';
  if (sec < 90) return `${Math.round(sec)}s ago`;
  if (sec < 5400) return `${Math.round(sec / 60)} min ago`;
  return `${(sec / 3600).toFixed(1)} h ago`;
}
function dur(sec) {
  sec = Math.floor(sec || 0);
  const h = Math.floor(sec / 3600), m = Math.floor((sec % 3600) / 60), s = sec % 60;
  return h ? `${h}h ${m}m` : m ? `${m}m ${s}s` : `${s}s`;
}
function bytes(n) {
  if (!n) return '0 B';
  const u = ['B', 'KB', 'MB', 'GB'];
  let i = 0;
  while (n >= 1024 && i < u.length - 1) { n /= 1024; i++; }
  return `${n < 10 && i ? n.toFixed(1) : Math.round(n)} ${u[i]}`;
}
// Ping colors for System Link play. These games were made for a LAN and
// most have little or no lag compensation, so the bands are tight:
//   < 50 ms   feels like a LAN
//   < 100 ms  plays well; the game host's edge starts to show
//   < 150 ms  noticeable lag in shooters
//   150+ ms   laggy; matches the "High ping" notice (app/view.go)
function rttClass(v) {
  if (!(v > 0)) return '';
  if (v < 50) return 'q-good';
  if (v < 100) return 'q-ok';
  if (v < 150) return 'q-warn';
  return 'q-bad';
}
const PATH = { direct: 'Direct', lan: 'Same LAN', relay: 'Relayed', host: 'Via owner', down: 'Down', connecting: 'Connecting…', you: 'You' };
const STATE = { stopped: 'Stopped', starting: 'Starting…', joining: 'Connecting…', connected: 'Connected', reconnecting: 'Reconnecting…', rejected: 'Rejected', kicked: 'Removed', error: 'Error' };
const fmtTime = t => new Date(t).toLocaleTimeString([], { hour12: false });

// ---------- API ----------
async function api(path, body) {
  const r = await fetch(path, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json', 'X-xChaos': '1' },
    body: JSON.stringify(body || {}),
    credentials: 'same-origin',
  });
  let j = {};
  try { j = await r.json(); } catch (_) { /* empty */ }
  if (!r.ok) throw new Error(j.error || r.statusText);
  return j;
}

let toastTimer;
function toast(msg, err) {
  const t = $('#toast');
  t.textContent = msg;
  t.className = 'toast' + (err ? ' err' : '');
  t.hidden = false;
  clearTimeout(toastTimer);
  toastTimer = setTimeout(() => (t.hidden = true), err ? 6000 : 2600);
}

async function act(path, body, okMsg) {
  try {
    const r = await api(path, body);
    if (okMsg) toast(okMsg);
    return r;
  } catch (e) {
    toast(e.message, true);
    return null;
  }
}

// ---------- live updates ----------
// The console asks for the state once a second with short requests, rather
// than keeping a stream open. Browsers allow only six open connections to
// one address, so a stream per console window starved new windows and the
// Settings tab once several were open.
function connect() {
  clearTimeout(pollTimer);
  const seq = ++pollSeq; // a newer connect() (e.g. a tab change) supersedes this loop
  const next = ms => { if (seq === pollSeq) pollTimer = setTimeout(poll, ms); };
  async function poll() {
    if (document.hidden) return next(1000); // no updates for a window nobody is looking at
    const ctl = new AbortController();
    const timer = setTimeout(() => ctl.abort(), 5000);
    try {
      const r = await fetch('/api/state' + (tab === 'packets' ? '?trace=1' : ''), { signal: ctl.signal, cache: 'no-store' });
      if (!r.ok) throw new Error(r.status);
      const st = await r.json();
      if (seq !== pollSeq) return;
      st.alerts = st.alerts || []; // an older app sends null when there are no problems
      $('#disconnected').hidden = true;
      S = st;
      // A bug while drawing is not a lost connection: log it and keep polling.
      try { render(); } catch (e) { console.error('xChaos console render failed:', e); }
      next(1000);
    } catch (_) {
      if (seq !== pollSeq) return;
      $('#disconnected').hidden = false;
      next(2000);
    } finally {
      clearTimeout(timer);
    }
  }
  poll();
}
document.addEventListener('visibilitychange', () => { if (!document.hidden) connect(); });

// ---------- status bar ----------
function renderStatus() {
  const st = S.status;
  const dot = $('#status-dot');
  dot.className = 'dot ' + ({ connected: 'connected', starting: 'busy', joining: 'busy', reconnecting: 'busy', rejected: 'error', kicked: 'error', error: 'error' }[st.state] || '');
  $('#status-state').textContent = STATE[st.state] || st.state;
  $('#status-msg').textContent = st.state === 'connected'
    ? (st.is_host ? 'Room owner' : `Joined ${st.server}`)
    : st.message;
  $('#status-msg').title = $('#status-msg').textContent; // full text where it's cut short

  const facts = $('#facts');
  facts.replaceChildren();
  const fact = (k, v, cls) => facts.append(el('div', null, el('dt', { text: k }), el('dd', { text: v, class: cls })));
  // Just what the rest of the console doesn't already show: whether your
  // Xbox is seen, and how long you've been connected. Players, room lock and
  // pings live on the Overview tab.
  if (S.running && st.state === 'connected') {
    fact('Xbox', S.xboxes && S.xboxes.length ? `${S.xboxes.length} detected` : 'not detected', S.xboxes && S.xboxes.length ? 'q-good' : 'q-warn');
    fact('Connected', dur(st.connected_for)); // since the latest (re)connect
  }
  // Nothing to show while stopped: no info button opening an empty box.
  $('#btn-info').hidden = !facts.children.length;
  if (!facts.children.length) showFacts(false);
  // On narrow windows the facts sit behind the info button; a dot on it
  // flags one that needs attention (e.g. no Xbox detected).
  const flag = facts.querySelector('.q-bad') ? 'bad' : facts.querySelector('.q-warn') ? 'warn' : '';
  const dotEl = $('.info-dot');
  dotEl.hidden = !flag;
  dotEl.className = 'info-dot' + (flag === 'bad' ? ' bad' : '');
  $('#btn-start').disabled = S.running || st.state === 'starting';
  $('#btn-restart').disabled = !S.running;
  $('#btn-stop').disabled = !S.running;
  $('#demo-banner').hidden = !S.app.demo;
  $('#installed-banner').hidden = !S.app.just_installed || installedSeen;

}

// ---------- tabs ----------
function render() {
  if (!S) return;
  if (syncRoomPages()) return; // moved to Room, which rendered
  renderStatus();
  alertCounts();
  if (onSettings()) {
    if (!settingsLoaded) renderSettings();
    else showSettingsPage();
    return;
  }
  if (tab === 'room') {
    renderRoom();
    return;
  }
  const main = $('#main');
  const scroll = window.scrollY;
  const view = { players: viewPlayers, ping: viewPing, alerts: viewAlerts, connections: viewConnections, network: viewNetwork, log: viewLog, packets: viewPackets }[tab];
  if (tab === 'log' && document.activeElement && document.activeElement.id === 'log-filter') return;
  // Hold still while the user is selecting text, and briefly afterwards so
  // they can copy it. Not longer: a forgotten highlight must not freeze the
  // view (the status bar above keeps updating either way).
  const sel = window.getSelection();
  if (sel && !sel.isCollapsed && main.contains(sel.anchorNode) &&
      (mouseDown || Date.now() - selChangedAt < 5000)) return;
  // The view is rebuilt on every update, so remember which drawers
  // (<details>) are open and open them again afterwards.
  const open = new Set([...main.querySelectorAll('details[open] > summary')].map(x => tab + '|' + x.textContent));
  // Keep sideways-scrolled tables (and the log) where the user left them.
  const scrolled = [...main.querySelectorAll('.tablewrap, .log')].map(x => [x.scrollLeft, x.scrollTop]);
  main.replaceChildren(view());
  for (const x of main.querySelectorAll('details > summary')) {
    if (open.has(tab + '|' + x.textContent)) x.parentElement.open = true;
  }
  main.querySelectorAll('.tablewrap, .log').forEach((x, i) => {
    if (scrolled[i]) [x.scrollLeft, x.scrollTop] = scrolled[i];
  });
  main.querySelectorAll('.tablewrap').forEach(x => edgeFade(x, 'more'));
  window.scrollTo(0, scroll);
}

// edgeFade marks a sideways-scrolling box whose content continues past
// its left or right edge (classes <prefix>-l, <prefix>-r) for CSS to fade.
function edgeFade(n, prefix) {
  const set = () => {
    n.classList.toggle(prefix + '-l', n.scrollLeft > 2);
    n.classList.toggle(prefix + '-r', n.scrollLeft + n.clientWidth < n.scrollWidth - 2);
  };
  set();
  if (!n.edgeFade) {
    n.edgeFade = set;
    n.addEventListener('scroll', set, { passive: true });
  }
}
window.addEventListener('resize', () => {
  edgeFade($('#tabs'), 'fade');
  document.querySelectorAll('.tablewrap').forEach(x => edgeFade(x, 'more'));
});

// Tabs that hold pages, shown in the bar under the tabs. A tab always
// opens on its home page (the first, unless it names another).
const PAGES = {
  overview: { label: 'Overview pages', home: 'players', pages: [['room', 'Room'], ['players', 'Players'], ['ping', 'Ping'], ['alerts', 'Alerts']] },
  settings: { label: 'Settings pages', pages: [['s-player', 'Player'], ['s-room', 'Room'], ['s-network', 'Network'], ['s-advanced', 'Advanced'], ['s-phone', 'Phone'], ['s-app', 'App']] },
  diag: { label: 'Diagnostics pages', pages: [['connections', 'Connections'], ['network', 'My Network'], ['log', 'Log'], ['packets', 'Packets']] },
};
const onSettings = () => groupOf(tab) === 'settings';
// Players and Ping only mean something once you're in a room: you own it,
// or you've joined one (a brief reconnect doesn't count as leaving).
const ROOM_PAGES = ['players', 'ping'];
const inRoom = () => !S || S.config.mode === 'host' || ['connected', 'reconnecting'].includes(S.status.state);
function syncRoomPages() {
  const show = inRoom();
  document.querySelectorAll('#subtabs button').forEach(b => { if (ROOM_PAGES.includes(b.dataset.sub)) b.hidden = !show; });
  if (!show && ROOM_PAGES.includes(tab)) { setTab('room'); return true; }
  return false;
}
const groupOf = t => Object.keys(PAGES).find(g => PAGES[g].pages.some(([id]) => id === t));

function setTab(t) {
  if (PAGES[t]) t = PAGES[t].home || PAGES[t].pages[0][0]; // a tab always opens on its home page
  if (ROOM_PAGES.includes(t) && !inRoom()) t = 'room'; // not in a room yet: start there
  const prev = tab;
  tab = t;
  if (prev === 'room' && t !== 'room') stopPhone();
  const group = groupOf(t);
  const top = group || t;
  document.querySelectorAll('#tabs button').forEach(b => {
    b.classList.toggle('active', b.dataset.tab === top);
    if (b.dataset.tab === top) b.scrollIntoView({ block: 'nearest', inline: 'nearest' });
  });
  // Shown when the tabs are folded into the menu, to say where you are.
  const tb = document.querySelector(`#tabs button[data-tab="${top}"]`);
  $('#page-title').textContent = tb ? tb.firstChild.textContent.trim() : '';
  const nav = $('#subtabs');
  nav.hidden = !group;
  if (group && nav.dataset.group !== group) {
    nav.dataset.group = group;
    nav.setAttribute('aria-label', PAGES[group].label);
    nav.replaceChildren(...PAGES[group].pages.map(([id, name]) => el('button', { 'data-sub': id }, name)));
    alertCounts();
  }
  syncRoomPages();
  document.querySelectorAll('#subtabs button').forEach(b => {
    b.classList.toggle('active', b.dataset.sub === t);
    b.setAttribute('aria-current', b.dataset.sub === t ? 'page' : 'false');
  });
  // Moving between Settings pages keeps the form, and anything typed in it.
  if (groupOf(prev) !== 'settings' || group !== 'settings') settingsLoaded = false;
  roomForm = null;
  if ((prev === 'packets') !== (t === 'packets')) connect();
  if (t === 'packets' && S && !S.trace_on) act('/api/trace', { on: true });
  if (prev === 'packets' && t !== 'packets') act('/api/trace', { on: false });
  render();
}

// ---------- overview ----------
// "Install Npcap" button with live progress (Windows without Npcap).
function npcapInstall() {
  const st = S.app.npcap_state || '';
  const busy = st === 'working' || st === 'installer';
  return el('div', { class: 'row', style: 'margin-top:10px' },
    el('button', { type: 'button', class: 'btn primary small', text: busy ? 'Installing Npcap…' : 'Install Npcap', disabled: busy,
      onclick: () => act('/api/npcap/install') }),
    S.app.npcap_msg ? el('span', { class: st === 'error' ? 'q-bad small' : 'muted small', text: ' ' + S.app.npcap_msg }) : null);
}

function alertList() {
  return el('div', { class: 'alerts' }, S.alerts.map(a =>
    el('div', { class: 'alert ' + a.sev },
      el('div', { class: 't', text: a.title }),
      a.detail ? el('div', { class: 'd', text: a.detail }) : null,
      a.fix ? el('div', { class: 'f', text: a.fix }) : null,
      a.code === 'no-npcap' ? npcapInstall() : null)));
}

function ipCell(list, clash, emptyText) {
  if (!list || !list.length) return el('td', { class: 'muted', text: emptyText || '—' });
  return el('td', null, list.map((ip, i) => {
    const bad = clash && clash.includes(ip);
    return el('span', { class: bad ? 'clash' : 'mono', title: bad ? 'Another player\'s Xbox uses this IP' : null },
      i ? ', ' : '', ip, bad ? el('span', { class: 'clash-tag', text: 'CONFLICT' }) : null);
  }));
}

function playersTable() {
  const rows = S.players || [];
  if (!S.running) return el('div', { class: 'empty', text: 'Start the client to see the players in your room.' });
  const admin = S.status.can_admin;
  const head = ['Gamertag', 'Xbox IP', 'System Link IP', 'Xbox MAC', 'Console', 'Adapter', 'Ping', 'Loss', ...(admin ? [''] : [])];
  return el('div', { class: 'tablewrap stackwrap' }, labelled(head, el('table', { class: 'sticky1 stack' },
    el('thead', null, el('tr', null, head.map(h => el('th', { text: h })))),
    el('tbody', null, rows.map(r => el('tr', { class: r.me ? 'me' : '' },
      el('td', null, el('b', { text: r.name }),
        r.host ? el('span', { class: 'tag host', text: 'owner', title: 'Created this xChaos room' }) : null),
      ipCell(r.xbox_ips, r.ip_clash, r.xbox_macs && r.xbox_macs.length ? 'learning…' : '—'),
      ipCell(r.sl_ips, r.ip_clash),
      el('td', null, (r.xbox_macs || []).length ? r.xbox_macs.map((m, i) => {
        const bad = (r.mac_clash || []).includes(m);
        return el('span', { class: bad ? 'clash' : 'mono' }, i ? ', ' : '', m, bad ? el('span', { class: 'clash-tag', text: 'DUPLICATE' }) : null);
      }) : el('span', { class: 'q-warn', text: 'no Xbox' })),
      el('td', { text: r.vendor || (r.xbox_macs && r.xbox_macs.length ? 'Xbox' : '—') }),
      el('td', null, r.capture === 'error' ? el('span', { class: 'q-bad', text: 'capture error' })
        : el('span', { class: r.wired ? '' : 'q-warn', text: r.wired ? 'Wired' : (r.capture === 'sim' ? 'Simulated' : 'Wi-Fi / other') })),
      el('td', { class: rttClass(r.rtt), text: r.me ? '—' : ms(r.rtt) }),
      el('td', { class: r.loss >= 3 ? 'q-bad' : '', text: r.me ? '—' : pct(r.loss) }),
      admin ? el('td', null, r.me || r.host ? null : kickButton(r)) : null,
    ))))));
}

// labelled gives each cell its column's name, shown beside it when a table
// becomes cards on phones. The first column is the card's title.
function labelled(head, table) {
  for (const tr of table.querySelectorAll('tbody tr')) {
    [...tr.children].forEach((td, i) => { if (i > 0 && head[i]) td.dataset.label = head[i]; });
  }
  return table;
}

function matrixTable() {
  const m = S.matrix;
  if (!S.running || !m || !m.ids || m.ids.length < 2) return el('div', { class: 'empty', text: 'The ping matrix appears when at least two players are connected.' });
  const t = el('table', { class: 'matrix sticky1' },
    el('thead', null, el('tr', null, el('th', { class: 'rowh', text: 'From ↓  To →' }), m.names.map(n => el('th', { text: n })))),
    el('tbody', null, m.ids.map((from, i) => el('tr', null,
      el('th', { class: 'rowh', text: m.names[i] }),
      m.ids.map(to => {
        if (from === to) return el('td', { class: 'self', text: '·' });
        const c = m.cells[`${from}-${to}`];
        if (!c) return el('td', { class: 'muted', text: '…' });
        if (!c.up) return el('td', { class: 'q-bad', text: c.path === 'connecting' ? '…' : '✕' });
        return el('td', { title: `${PATH[c.path] || c.path}, jitter ${ms(c.jitter)}, loss ${pct(c.loss)}` },
          el('div', { class: 'cell-rtt ' + rttClass(c.rtt), text: ms(c.rtt) }),
          el('div', { class: 'cell-sub' + (c.loss >= 3 ? ' q-bad' : ''), text: `${PATH[c.path] || c.path}${c.loss > 0 ? ' · ' + pct(c.loss) : ''}` }));
      })))));
  return el('div', { class: 'tablewrap' }, t);
}

function hostPick() {
  const hs = (S.matrix && S.matrix.hosts) || [];
  if (!S.running || hs.length < 2) return null;
  // Ranked by each player's ping to their farthest opponent: lowest is the
  // fairest game host. The top row is the pick.
  return el('div', { class: 'card' },
    hs[0].complete ? null : el('p', { class: 'muted small', text: 'Not every player can reach every other yet.' }),
    el('table', { class: 'hostrank', style: 'margin-top:0' },
      el('thead', null, el('tr', null, el('th', { text: '#' }), el('th', { text: 'Player' }), el('th', { text: 'Ping to farthest player' }))),
      el('tbody', null, hs.map((h, i) => el('tr', { class: i === 0 && h.complete ? 'me' : null },
        el('td', { class: 'muted', text: String(i + 1) }),
        el('td', null, el('b', { text: h.name })),
        h.complete ? el('td', { class: rttClass(h.worst), text: ms(h.worst) }) : el('td', { class: 'muted', text: 'missing links' }))))));
}

// Alerts: problems with a fix, and plain status messages. The Alerts page
// button shows how many of each kind there are.
function alertCounts() {
  const b = document.querySelector('#subtabs button[data-sub="alerts"]');
  if (!b) return;
  const n = sev => (S && S.alerts ? S.alerts.filter(a => a.sev === sev).length : 0);
  b.replaceChildren('Alerts', ...[['error', 'needs a fix', 'need a fix'], ['warn', 'warning', 'warnings'], ['info', 'message', 'messages']]
    .filter(([sev]) => n(sev))
    .map(([sev, one, many]) => { const k = n(sev); return el('span', { class: 'badge ' + sev, title: `${k} ${k === 1 ? one : many}`, text: String(k) }); }));
}

// Kick and lock, for the room owner (or the admin of a standalone server).
function kickButton(p) {
  return el('button', { class: 'btn small danger', text: 'Kick', onclick: async () => {
    if (!confirm(`Kick ${p.name}? They can rejoin with the join code unless you lock the room or make a new join code.`)) return;
    act('/api/host', { action: 'kick', id: p.id }, `${p.name} removed`);
  } });
}
// Locking takes about a second to come back in the room's status. Until it
// does, the button shows a spinner and what it's doing.
let lockWant = null; // true = locking, false = opening, null = idle
let lockTimer;
async function setLock(want) {
  lockWant = want;
  clearTimeout(lockTimer);
  lockTimer = setTimeout(() => {
    lockWant = null;
    toast(`The room didn't ${want ? 'lock' : 'open'}. Try again.`, true);
    render();
  }, 8000);
  render();
  if (!await act('/api/host', { action: want ? 'lock' : 'unlock' })) lockDone();
}
function lockDone() {
  clearTimeout(lockTimer);
  lockWant = null;
  render();
}

function lockBar() {
  if (!S.running || !S.status.can_admin) {
    clearTimeout(lockTimer);
    lockWant = null;
    return null;
  }
  const locked = !!S.status.locked;
  if (lockWant === locked) { // it's happened
    clearTimeout(lockTimer);
    lockWant = null;
  }
  if (lockWant !== null) {
    const spin = el('span', { class: 'spinner', 'aria-hidden': 'true' });
    // The page is rebuilt on every update; keep the turn going smoothly.
    spin.style.animationDelay = -(Date.now() % 800) + 'ms';
    return el('div', { class: 'row', style: 'margin-top:10px' },
      el('button', { class: 'btn small lock-btn', disabled: true, 'aria-busy': 'true' }, spin, lockWant ? 'Locking…' : 'Opening…'));
  }
  // The padlock and the words both show how the room is now; pressing the
  // button switches it, and the tooltip says so.
  const pad = svg('svg', { viewBox: '0 0 24 24', class: 'lock-icon ' + (locked ? 'shut' : 'open'), 'aria-hidden': 'true' });
  pad.append(
    svg('rect', { x: 4.5, y: 10.5, width: 15, height: 11, rx: 2.5 }),
    svg('path', { d: locked ? 'M8 10.5V7.5a4 4 0 0 1 8 0v3' : 'M8 10.5V7.5a4 4 0 0 1 7.6-1.75' }),
    svg('circle', { cx: 12, cy: 16, r: 1.4, class: 'keyhole' }));
  return el('div', { class: 'row', style: 'margin-top:10px' },
    el('button', { class: 'btn small lock-btn',
      title: locked ? 'Nobody new can join. Click to open the room to anyone with the join code.' : 'Anyone with the join code can join. Click to lock the room once everyone is in.',
      onclick: () => setLock(!locked) }, pad, locked ? 'Room locked' : 'Room open'));
}

function viewPlayers() {
  const c = S.counters || {};
  return el('div', null,
    playersTable(),
    lockBar(),
    el('p', { class: 'hint', text: 'Every console in the room needs its own IP address. PC IPs don\'t matter: only the Xboxes share the virtual LAN. Original Xbox games always use 0.0.0.1 as their System Link IP, which is normal.' }),
    S.running ? el('p', { class: 'muted small', text: `Your Xbox traffic: ${c.frames_out || 0} frames sent (${bytes(c.bytes_out)}), ${c.frames_in || 0} received (${bytes(c.bytes_in)}).` }) : null);
}

// The grid of every player's ping to every other, then who should host
// the match on their Xbox, ranked from it.
function viewPing() {
  const best = hostPick();
  return el('div', null, matrixTable(), best ? [el('h2', { text: 'Best host' }), best] : null);
}

function viewAlerts() {
  return S.alerts.length ? alertList() : el('div', { class: 'empty', text: 'No alerts. Everything looks fine.' });
}

// ---------- connections ----------
function sparkline(hist) {
  const w = 300, h = 46;
  const s = svg('svg', { class: 'spark', viewBox: `0 0 ${w} ${h}`, preserveAspectRatio: 'none' });
  if (!hist || hist.length < 2) return s;
  const max = Math.max(60, ...hist) * 1.15;
  const pts = hist.map((v, i) => `${(i / (hist.length - 1)) * w},${h - (v / max) * h}`).join(' ');
  const y100 = h - (100 / max) * h;
  if (y100 > 0) s.append(svg('line', { x1: 0, x2: w, y1: y100, y2: y100 }));
  s.append(svg('polyline', { points: pts }));
  return s;
}

// Connections: one row per player with what matters when something's wrong
// (path, ping, jitter, loss, the last minute of ping, and any problems), and
// the raw counters a click away. Open rows stay open across live updates.
const openConns = new Set();

// The problems worth flagging for one player, worst first.
function connIssues(p) {
  const out = [];
  const add = (sev, text, title) => out.push({ sev, text, title });
  if (p.path === 'down') add('bad', 'No connection', 'Neither the direct nor the relayed path is getting through.');
  if (p.loss >= 3) add('bad', `${pct(p.loss)} loss`, 'Packets are being lost. Expect rubber-banding or desyncs.');
  if (p.drop_spoof) add('bad', `${p.drop_spoof} spoofed`, 'Frames from them claimed another console\'s address and were blocked.');
  if (p.bad_auth || p.replays) add('bad', 'Crypto errors', `${p.bad_auth} failed authentication, ${p.replays} replays rejected.`);
  if (p.jitter >= 30) add('warn', `Jitter ${ms(p.jitter)}`, 'Their ping swings a lot, usually Wi-Fi or a busy connection.');
  if (p.rtt >= 150) add('warn', 'High ping', 'Above about 150 ms, System Link games may lag or desync.');
  if (p.app && S.app.version && p.app !== S.app.version) add('warn', `xChaos ${p.app}`, `They run xChaos ${p.app}; you run ${S.app.version}.`);
  if (!p.report || p.report_age > 10) add('warn', 'No report', 'Their xChaos hasn\'t sent a status report lately.');
  if (p.path === 'relay') add('info', 'Relayed', 'No direct connection, so traffic goes through the room owner\'s PC. Usually fine; it adds a little ping.');
  if (p.drop_policy || p.drop_rate) add('info', `${p.drop_policy + p.drop_rate} filtered`, `${p.drop_policy} not System Link traffic, ${p.drop_rate} over the rate limit.${p.last_drop ? ' Last: ' + p.last_drop : ''}`);
  return out;
}

function viewConnections() {
  if (!S.running) return el('div', { class: 'empty', text: 'Start the client to see connections.' });
  const st = S.status;
  const item = (k, v, cls) => el('div', null, el('dt', { text: k }), el('dd', { class: cls, text: v }));
  const me = el('dl', { class: 'conn-me' },
    st.is_host ? item('Room server', 'On this PC (you own the room)')
      : [item('Room server', st.server, 'mono'), item('Ping', ms(st.server_rtt), rttClass(st.server_rtt)),
        item('Loss', pct(st.server_loss), st.server_loss >= 3 ? 'q-bad' : '')],
    st.is_host ? null : item('Your public address', st.public_addr || '—', 'mono'),
    item('Your UDP port', String(st.local_port || '—'), 'mono'));

  const peers = S.peers || [];
  const rows = peers.map(p => {
    const key = String(p.id);
    const issues = connIssues(p);
    const spark = sparkline(p.hist);
    spark.setAttribute('class', 'spark mini');
    const kv = (...pairs) => el('dl', { class: 'kv' }, pairs.flatMap(([k, v, cls]) => [el('dt', { text: k }), el('dd', { class: cls || '', text: v })]));
    const group = (title, body) => el('section', null, el('h4', { text: title }), body);
    return el('details', { class: 'conn', open: openConns.has(key), ontoggle: e => (e.currentTarget.open ? openConns.add(key) : openConns.delete(key)) },
      el('summary', { class: 'conn-row' },
        el('span', { class: 'c-name' }, el('b', { text: p.name }), p.host ? el('span', { class: 'tag host', text: 'owner', title: 'Created this xChaos room' }) : null),
        el('span', { class: 'c-ping ' + rttClass(p.rtt), text: ms(p.rtt) }),
        el('span', { class: 'c-jit' + (p.jitter >= 30 ? ' q-warn' : ''), text: ms(p.jitter) }),
        el('span', { class: 'c-loss' + (p.loss >= 3 ? ' q-bad' : ''), text: pct(p.loss) }),
        el('span', { class: 'c-trend' }, spark),
        el('span', { class: 'c-issues' + (issues.length ? '' : ' ok') }, issues.length
          ? issues.map(i => el('span', { class: 'issue ' + i.sev, title: i.title, text: i.text }))
          : el('span', { class: 'q-good', text: 'OK' })),
        el('span', { class: 'chev', 'aria-hidden': 'true' })),
      el('div', { class: 'conn-detail' },
        group('Paths', kv(
          ['In use', PATH[p.path] || p.path],
          ['Direct', p.direct_addr ? `${ms(p.direct_rtt)} · ${p.direct_addr}` : (p.relay_only ? 'Off (relay only)' : 'Not established'), p.direct_addr ? 'mono' : 'muted'],
          ['Relayed', `${ms(p.relay_rtt)} · ${pct(p.relay_loss)} loss`],
          ['Their address', p.addr || (p.host ? 'Room owner (via the room server)' : 'Hidden (relay only)'), 'mono'])),
        group('Xbox traffic', kv(
          ['Sent', `${p.tx_frames} frames · ${bytes(p.tx_bytes)}`],
          ['Received', `${p.rx_frames} frames · ${bytes(p.rx_bytes)}`])),
        group('Blocked from them', kv(
          ['Not System Link', String(p.drop_policy)],
          ['Spoofed', String(p.drop_spoof), p.drop_spoof ? 'q-bad' : ''],
          ['Rate-limited', String(p.drop_rate)],
          ['Failed auth / replays', `${p.bad_auth} / ${p.replays}`, p.bad_auth || p.replays ? 'q-bad' : ''],
          ...(p.last_drop ? [['Last blocked', p.last_drop]] : []))),
        group('Their xChaos', kv(
          ['Version', `${p.app || '?'} on ${p.os || '?'}`, p.app && S.app.version && p.app !== S.app.version ? 'q-warn' : ''],
          ['Last report', p.report ? ago(p.report_age) : 'None yet', !p.report || p.report_age > 10 ? 'q-warn' : '']))));
  });
  return el('div', null,
    me,
    peers.length ? el('div', { class: 'conn-list' },
      el('div', { class: 'conn-row conn-head', 'aria-hidden': 'true' },
        ['Player', 'Ping', 'Jitter', 'Loss', 'Last 60 s', 'Issues', ''].map(t => el('span', { text: t }))),
      rows) : el('p', { class: 'empty', text: 'No other players yet.' }));
}

// ---------- network ----------
function viewNetwork() {
  if (!S.running) return el('div', { class: 'empty', text: 'Start the client to see your adapter and Xbox.' });
  const i = S.iface || {}, cap = S.capture || {};
  const adapter = el('div', { class: 'card' }, el('h3', { text: 'Network adapter' }),
    el('dl', { class: 'kv' },
      el('dt', { text: 'Adapter' }), el('dd', { text: i.desc || i.name || '—' }),
      el('dt', { text: 'Device' }), el('dd', { class: 'mono', text: i.id || '—' }),
      el('dt', { text: 'Type' }), el('dd', { class: i.wired ? 'q-good' : 'q-warn', text: i.wired ? 'Wired Ethernet' : (i.kind || 'unknown') }),
      el('dt', { text: 'PC IP' }), el('dd', { class: 'mono', text: (i.ips || []).join(', ') || '—' }),
      el('dt', { text: 'PC MAC' }), el('dd', { class: 'mono', text: i.mac || '—' }),
      el('dt', { text: 'Capture' }), el('dd', { class: cap.state === 'ok' || cap.state === 'sim' ? 'q-good' : 'q-bad', text: cap.state === 'ok' ? 'Running' : cap.state === 'sim' ? 'Simulated' : 'Not running' }),
      el('dt', { text: 'Driver' }), el('dd', { text: cap.lib || '—' })),
    cap.err ? el('p', { class: 'q-bad', text: cap.err }) : null,
    S.app.need_npcap ? npcapInstall() : null,
    cap.state === 'error' && S.app.can_fix_capture ? el('button', { class: 'btn small', text: 'Grant capture access', onclick: async () => {
      if (await act('/api/fix-capture', null, 'Access granted. Restarting…')) act('/api/restart');
    } }) : null);
  const xb = (S.xboxes || []).map(x => el('div', { class: 'card' },
    el('div', { class: 'row' }, el('h3', { text: 'Xbox ' + x.mac }), el('span', { class: 'spacer' }),
      el('button', { class: 'btn small', text: 'Not my Xbox', title: 'Stop using this device', onclick: () => act('/api/xbox/forget', { mac: x.mac }, 'Removed') })),
    el('dl', { class: 'kv' },
      el('dt', { text: 'Maker' }), el('dd', { text: x.vendor || 'unknown (MAC prefix not recognised)' }),
      el('dt', { text: 'LAN IP' }), el('dd', { class: 'mono', text: (x.ips || []).join(', ') || 'not seen yet' }),
      el('dt', { text: 'System Link IP' }), el('dd', { class: 'mono', text: x.sl_ip || 'not seen yet' }),
      el('dt', { text: 'Found by' }), el('dd', { text: x.auto ? 'auto-detect (System Link broadcast)' : 'entered in Settings' }),
      el('dt', { text: 'Last seen' }), el('dd', { text: ago(x.seen_ago) }),
      el('dt', { text: 'Frames' }), el('dd', { text: `sent ${x.out} · received ${x.in}` }))));
  const d = S.drops || {}, pol = S.policy || {};
  const filter = el('div', { class: 'card' }, el('h3', { text: 'Security filter' }),
    el('dl', { class: 'kv' },
      el('dt', { text: 'Allowed in/out' }), el('dd', { text: `UDP${pol.allow_tcp ? '/TCP' : ''} port ${(pol.ports || []).join(', ')}${pol.allow_arp ? ', ARP' : ''}` }),
      el('dt', { text: 'Onto your LAN' }), el('dd', { text: 'Only to your Xbox, or System Link broadcasts' }),
      el('dt', { text: 'Blocked (not System Link)' }), el('dd', { text: String(d.in_policy || 0) }),
      el('dt', { text: 'Blocked (spoofed source)' }), el('dd', { class: d.in_spoof ? 'q-bad' : '', text: String(d.in_spoof || 0) }),
      el('dt', { text: 'Blocked (flooding)' }), el('dd', { text: String(d.in_rate || 0) }),
      el('dt', { text: 'Kept home' }), el('dd', { text: `${d.out_policy || 0} of your Xbox's non-System-Link frames` }),
      el('dt', { text: 'Protected devices' }), el('dd', { text: `${S.local_devices || 0} ${S.local_devices === 1 ? 'device' : 'devices'} on your LAN can't be impersonated` })));
  return el('div', null, el('h2', { text: 'My network' }), el('div', { class: 'grid' }, adapter, filter),
    el('h2', { text: 'My Xbox' }), xb.length ? el('div', { class: 'grid' }, xb)
      : el('div', { class: 'empty', text: 'No Xbox detected yet. Open the game\'s System Link screen; make sure the Xbox and this PC are wired to the same router/switch. Or enter its MAC in Settings.' }));
}

// ---------- host: join code + reachability ----------
function joinCodeSection() {
  const jc = S.join_code, link = S.invite;
  return el('div', null,
    el('div', { class: 'code-head' }, el('h3', { text: 'Your join code' }),
      el('button', { type: 'button', class: 'btn small', text: 'New join code', onclick: async () => {
        if (!confirm('Make a new join code? The old one stops working for new joins (players already connected stay connected). You\'ll need to text the new code to anyone still joining.')) return;
        await act('/api/new-code', null, 'New join code created');
      } })),
    jc ? el('div', { class: 'joincode-box' }, el('span', { class: 'joincode', text: jc }), el('span', { class: 'spacer' }),
        el('button', { type: 'button', class: 'btn', text: 'Copy', onclick: () => navigator.clipboard.writeText(jc).then(() => toast('Join code copied')) }))
      : el('div', { class: 'empty', text: S.join_code_why || 'Press Start to create your join code.' }),
    // Scanning it puts the code on your phone, ready to text to friends.
    jc ? el('div', { class: 'code-qr' },
      el('div', { class: 'phone-panel' }, qrFor(jc),
        el('div', { class: 'phone-text' },
          el('b', { text: 'Scan with your phone\'s camera' }),
          el('p', { text: 'Your phone shows the join code. Tap or long-press it to copy, then paste it into a text to your friends.' })))) : null,
    link ? el('details', { class: 'small' }, el('summary', { text: 'Full link' }),
      el('div', { class: 'invite-box' }, el('span', { text: link }), el('span', { class: 'spacer' }),
        el('button', { type: 'button', class: 'btn small', text: 'Copy', onclick: () => navigator.clipboard.writeText(link).then(() => toast('Link copied')) }))) : null);
}

function reachCard() {
  const r = S.reach || {}, port = r.ext_port || S.config.host.port;
  const mark = { ok: 'check-circle', bad: 'close-circle', wait: 'clock-circle', off: 'minus-circle' };
  const item = (cls, _, title, sub) => el('li', { class: cls }, el('span', { class: 'ic' }, icon(mark[cls])),
    el('div', null, el('div', { text: title }), sub ? el('div', { class: 'sub', text: sub }) : null));
  const items = [];
  if (!S.running) {
    items.push(item('off', '–', 'Your room isn\'t open right now', 'Press Start to open it. xChaos then checks all of this for you.'));
  } else {
    switch (r.state) {
      case 'ok': items.push(item('ok', '✓', `Your router opened port ${port} automatically (${r.method})`, r.permanent ? 'Your router only allows permanent openings. Remove "xChaos" from its port forwarding list if you stop using xChaos.' : 'Removed again automatically when you press Stop.')); break;
      case 'trying': items.push(item('wait', '…', `Asking your router to open port ${port}…`)); break;
      case 'failed': items.push(item('bad', '✕', 'Your router didn\'t open the port automatically', r.err)); break;
      case 'off': items.push(item('off', '–', 'Automatic router setup is off', 'Turn it on in Settings › Room, or set up port forwarding by hand with the guide below.')); break;
    }
    if (r.nat === 'cgnat') items.push(item('bad', '✕', 'Your internet provider shares your address with other customers (CGNAT)', 'Friends probably can\'t connect to a room you create. Easiest fix: let a friend create the room.'));
    else if (r.nat === 'double-nat') items.push(item('bad', '✕', 'There\'s a second router between you and the internet', `Your router reports the address ${r.external}, which belongs to another box. The guide shows what to do.`));
    else if (r.nat === 'public') items.push(item('ok', '✓', `Your internet address: ${r.external}`));
    if (r.outside) items.push(item('ok', '✓', `${r.outside} connected from the internet: your room is reachable!`));
    else items.push(item('wait', '…', 'Waiting for the first friend to connect from outside your home'));
  }
  return el('div', { class: 'card', style: 'margin-top:14px' },
    el('h3', { text: 'Can friends reach you?' }),
    el('ul', { class: 'reach' }, items),
    el('div', { class: 'row', style: 'margin-top:8px' },
      el('a', { class: 'btn primary', href: '/guide', target: '_blank', text: 'Step-by-step setup guide' }),
      S.running && (r.state === 'failed' || r.state === 'off') ? el('button', { class: 'btn', text: 'Try automatic setup again', onclick: () => act('/api/portmap', null, 'Asking your router…') }) : null));
}

// ---------- room ----------
// One place to set up the room: join someone's with their code, or create
// one and manage it. The form is built once per visit so typing isn't
// lost; the live part under it (join code, router, players) refreshes.
let roomForm = null;

function renderRoom() {
  const main = $('#main');
  if (!roomForm || !main.contains(roomForm.node)) {
    roomForm = buildRoomForm();
    main.replaceChildren(roomForm.node);
  }
  // Refill the live parts, keeping open drawers and sideways scroll.
  const refill = (box, kids) => {
    const scrolled = [...box.querySelectorAll('.tablewrap')].map(x => x.scrollLeft);
    const open = new Set([...box.querySelectorAll('details[open] > summary')].map(x => x.textContent));
    box.replaceChildren(kids);
    box.querySelectorAll('details > summary').forEach(x => { if (open.has(x.textContent)) x.parentElement.open = true; });
    box.querySelectorAll('.tablewrap').forEach((x, i) => { if (scrolled[i]) x.scrollLeft = scrolled[i]; edgeFade(x, 'more'); });
  };
  refill(roomForm.code, S.config.mode === 'host' ? joinCodeSection() : '');
  refill(roomForm.live, roomLive());
  roomForm.sync();
}

function buildRoomForm() {
  const c = S.config;
  const modeSeg = el('div', { class: 'seg mode-seg' },
    el('label', null, el('input', { type: 'radio', name: 'mode', value: 'join', checked: c.mode !== 'host' }), el('span', { text: 'Join a room' })),
    el('label', null, el('input', { type: 'radio', name: 'mode', value: 'host', checked: c.mode === 'host' }), el('span', { text: 'Create a room' })));

  // Under the code box: how to type it, until the code checks out (or not).
  const CODE_HINT = 'Capital letters and dashes are optional (a full xchaos:// link works too)';
  const codeMsg = el('div', { id: 'code-msg', class: 'muted', text: CODE_HINT });
  let checkTimer;
  const checkCode = () => {
    clearTimeout(checkTimer);
    checkTimer = setTimeout(async () => {
      const inp = $('#f-invite');
      const val = inp ? inp.value.trim() : '';
      if (!val) { codeMsg.className = 'muted'; codeMsg.textContent = CODE_HINT; return; }
      try {
        const r = await api('/api/check-invite', { invite: val });
        codeMsg.className = r.ok ? 'code-ok' : 'code-bad';
        codeMsg.textContent = r.ok ? `✓ Code looks right (room at ${r.host}${r.port !== 34500 ? ', port ' + r.port : ''})` : r.error.charAt(0).toUpperCase() + r.error.slice(1);
      } catch (_) { /* ignore */ }
    }, 350);
  };
  const phone = phoneBox();
  const joinBox = el('div', { id: 'join-box' },
    field('Join code', el('input', { type: 'text', id: 'f-invite', class: 'mono code-input', value: c.invite || '', placeholder: 'e.g. KQM4-XPA9-FDRW-T3HX',
      autocomplete: 'off', spellcheck: 'false', oninput: checkCode })),
    codeMsg,
    phone.node);
  setTimeout(checkCode, 0);
  const code = el('div', { class: 'code-slot' }); // your join code, refreshed by renderRoom
  const saveBtn = el('button', { type: 'button', class: 'btn', text: 'Save', disabled: true, onclick: saveRoom });
  const form = el('form', { class: 'settings', onsubmit: e => { e.preventDefault(); if (!saveBtn.disabled) saveRoom(); } },
    // Join or create: the page's main choice, on its own above the details.
    modeSeg,
    el('fieldset', null, joinBox, code), // one or the other shows
    el('div', { class: 'form-actions' }, saveBtn, el('span', { class: 'form-msg', id: 'room-msg' })));
  const live = el('div');
  const sync = () => {
    const host = form.querySelector('input[name=mode]:checked').value === 'host';
    joinBox.hidden = host;
    phone.show(!host);
    // One button, like Settings: grey with nothing to save, green once
    // something changed. Every room setting is read when the client starts,
    // so while it runs, saving also restarts it, and the label says so.
    const dirty = roomChanged(roomFormConfig());
    saveBtn.disabled = !dirty || S.app.demo;
    saveBtn.classList.toggle('primary', dirty);
    const switching = host !== (S.config.mode === 'host');
    saveBtn.textContent = !(dirty && S.running) ? 'Save'
      : host ? (switching ? 'Save & open room' : 'Save & restart room')
      : (switching ? 'Save & join' : 'Save & rejoin');
    // The live part describes the saved choice: hide it while the user is
    // looking at the other one.
    live.hidden = host !== (S.config.mode === 'host');
    code.hidden = !host || S.config.mode !== 'host';
    // Nothing to show until a new room is saved and has a join code.
    form.querySelector('fieldset').hidden = host && code.hidden;
  };
  form.addEventListener('input', sync);
  form.addEventListener('change', sync);
  if (S.app.demo) form.querySelectorAll('input,select,textarea,button').forEach(n => (n.disabled = true));
  const node = el('div', null,
    S.app.demo ? el('p', { class: 'demo-banner', text: 'Room settings are read-only in demo mode.' }) : '',
    form, live);
  return { node, live, code, sync };
}

// roomLive is the refreshing part of Overview › Room: for a room you own, the
// router checks. The players, with Kick and Lock, are on Overview › Players.
function roomLive() {
  return el('div', null, S.config.mode === 'host' ? reachCard() : null);
}

// ---------- phone handoff ----------
// While "Join a room" shows, so does a QR code that opens a one-box page on
// the phone, served by this PC over the home Wi-Fi (web/phone.go). The
// player pastes the join code their friend texted, and this PC joins.
let phoneOn = false; // this page wants the QR code open
let phonePoll = null;
let phoneReq = Promise.resolve(); // on/off requests, one after another

function setPhone(on) {
  const r = phoneReq.then(() => api('/api/phone', { on }));
  phoneReq = r.catch(() => {});
  return r;
}

// phoneBox returns the box and show(bool), which opens or closes the QR code.
function phoneBox() {
  const node = el('div', { class: 'phone-box' });
  let shown = false;
  if (onPhone) return { node, show() {} }; // already on the phone: just paste
  async function open() {
    phoneOn = true;
    clearInterval(phonePoll);
    let st;
    try { st = await setPhone(true); } catch (e) {
      if (shown) node.replaceChildren(el('p', { class: 'muted small', text: 'No QR code for your phone: ' + e.message }));
      return;
    }
    if (!shown || !phoneOn) return; // closed meanwhile
    node.replaceChildren(el('div', { class: 'phone-panel' },
      qrSvg(st.qr),
      el('div', { class: 'phone-text' },
        el('b', { text: 'Code on your phone? Scan this' }),
        el('p', { text: 'Then paste the join code from your messages, and this PC joins the room.' }),
        el('p', { class: 'muted small', text: `Your phone must be on the same Wi-Fi as this PC. Page won't open? Allow xChaos through the firewall on private networks. It opens ${st.network}.` }))));
    clearInterval(phonePoll);
    const poll = phonePoll = setInterval(async () => {
      let p;
      try { p = await (await fetch('/api/phone-state')).json(); } catch (_) { return; }
      if (phonePoll !== poll) return;
      if (p.done) {
        clearInterval(poll);
        toast(p.done === 'joining' ? 'Got the code from your phone. Joining…' : 'Got the code from your phone, but ' + p.done.replace(/^saved, but /, ''), p.done !== 'joining');
        await new Promise(r => setTimeout(r, 1000)); // let the phone get its answer
        // Rebuild the form around the code the phone saved.
        try { S.config = (await (await fetch('/api/state')).json()).config; } catch (_) { /* next poll */ }
        if (phonePoll !== poll || !phoneOn) return;
        roomForm = null;
        render();
      } else if ((!p.on || p.url !== st.url) && !document.hidden) {
        open(); // expired: show a fresh one
      }
    }, 1500);
  }
  return { node, show(on) {
    if (on === shown) return;
    shown = on;
    if (on) open();
    else { stopPhone(); node.replaceChildren(); }
  } };
}

function stopPhone() {
  if (!phoneOn) return;
  phoneOn = false;
  clearInterval(phonePoll);
  phonePoll = null;
  setPhone(false).catch(() => {});
}

// A QR code for short text, fetched once per text and kept.
const qrCache = new Map();
function qrFor(text) {
  if (qrCache.has(text)) return qrSvg(qrCache.get(text));
  fetch('/api/qr?text=' + encodeURIComponent(text)).then(r => r.json()).then(j => {
    if (j.qr) { qrCache.set(text, j.qr); render(); }
  }).catch(() => {});
  return el('div', { class: 'qr qr-wait' });
}

// A QR code from rows of "0"/"1", dark on white with the standard margin.
function qrSvg(rows) {
  const n = rows.length;
  let d = '';
  rows.forEach((row, y) => { for (let x = 0; x < n; x++) if (row[x] === '1') d += `M${x} ${y}h1v1h-1z`; });
  const s = svg('svg', { viewBox: `-4 -4 ${n + 8} ${n + 8}`, class: 'qr', role: 'img', 'aria-label': 'QR code for your phone' });
  s.append(svg('rect', { x: -4, y: -4, width: n + 8, height: n + 8, fill: '#fff' }), svg('path', { d, fill: '#000' }));
  return s;
}

function qrIcon() {
  const s = svg('svg', { viewBox: '0 0 24 24', class: 'qr-icon', 'aria-hidden': 'true' });
  for (const [x, y] of [[3, 3], [14, 3], [3, 14]]) s.append(svg('rect', { x, y, width: 7, height: 7, rx: 1.5 }));
  s.append(svg('path', { d: 'M14 14h3v3h-3zM18 18h3v3h-3zM14 20h2M20 14v2' }));
  return s;
}

// The room settings as the Room form has them now.
function roomFormConfig() {
  const v = id => $(id).value.trim();
  return Object.assign({}, S.config, {
    mode: $('input[name=mode]:checked').value,
    invite: v('#f-invite'),
  });
}

// Whether the form differs from the saved room settings. Unset and blank
// count as the same.
function roomChanged(cfg) {
  const norm = x => JSON.stringify(x == null || x === '' ? null : x);
  const was = S.config;
  return norm(was.mode === 'host' ? 'host' : 'join') !== norm(cfg.mode) || norm(was.invite) !== norm(cfg.invite);
}

async function saveRoom() {
  const cfg = roomFormConfig();
  const msg = $('#room-msg');
  msg.className = 'form-msg';
  if (cfg.mode === 'join' && !cfg.invite) { msg.textContent = 'Enter the join code first.'; msg.className = 'form-msg err'; return; }
  const restart = S.running;
  try {
    await api('/api/config', cfg);
    S.config = cfg;
    if (restart) await api('/api/restart');
    msg.textContent = !restart ? 'Saved.' : cfg.mode === 'host' ? 'Saved. Restarting your room…' : 'Saved. Rejoining…';
  } catch (e) {
    msg.textContent = e.message;
    msg.className = 'form-msg err';
  }
  roomForm && roomForm.sync();
}

// ---------- log ----------
let logFilter = 'all';
function viewLog() {
  const evs = (S.events || []).filter(e => logFilter === 'all' || (logFilter === 'problems' && e.sev !== 'info'));
  const box = el('div', { class: 'log' }, evs.slice().reverse().map(e =>
    el('div', { class: e.sev }, el('span', { class: 'time', text: fmtTime(e.t) }), e.msg)));
  return el('div', null,
    el('div', { class: 'row' }, el('h2', { text: 'Event log' }), el('span', { class: 'spacer' }),
      el('select', { id: 'log-filter', onchange: e => { logFilter = e.target.value; e.target.blur(); render(); } },
        el('option', { value: 'all', text: 'All events', selected: logFilter === 'all' }),
        el('option', { value: 'problems', text: 'Warnings & errors', selected: logFilter === 'problems' })),
      el('a', { class: 'btn small', href: '/api/diagnostics', text: 'Download diagnostics' })),
    el('p', { class: 'muted small', text: 'Newest first. The diagnostics file (join code removed) is handy to share when troubleshooting.' }),
    evs.length ? box : el('div', { class: 'empty', text: 'No events yet.' }));
}

// ---------- packets ----------
function viewPackets() {
  const items = (S.trace || []).slice().reverse();
  return el('div', null,
    el('div', { class: 'row' }, el('h2', { text: 'Packet trace' }), el('span', { class: 'spacer' }),
      el('span', { class: 'muted small', text: S.trace_on ? 'Recording while this tab is open' : 'Paused' })),
    el('p', { class: 'muted small', text: 'Every frame your Xbox sends and every frame other players send you, and what the security filter did with it.' }),
    items.length ? el('div', { class: 'tablewrap' }, el('table', { class: 'sticky1' },
      el('thead', null, el('tr', null, ['Time', 'Dir', 'Result', 'Player', 'From MAC', 'To MAC', 'Bytes', 'Packet'].map(t => el('th', { text: t })))),
      el('tbody', null, items.map(t => el('tr', null,
        el('td', { class: 'mono', text: fmtTime(t.t) }),
        el('td', { text: t.dir === 'out' ? '↑ out' : '↓ in' }),
        el('td', { class: t.action.startsWith('blocked') ? 'q-bad' : t.action.startsWith('kept') ? 'muted' : 'q-good', text: t.action }),
        el('td', { text: t.peer || '—' }),
        el('td', { class: 'mono', text: t.src }), el('td', { class: 'mono', text: t.dst }),
        el('td', { text: String(t.len) }), el('td', { class: 'mono', text: t.summary }))))))
      : el('div', { class: 'empty', text: S.running ? 'Waiting for packets… (turn on the Xbox System Link screen)' : 'Start the client first.' }));
}

// ---------- settings ----------
function field(label, input, hint) {
  return el('label', { class: 'field' }, el('span', null, label, hint ? el('span', { class: 'hint', text: ' — ' + hint }) : null), input);
}
function check(id, label, checked, hint) {
  return el('label', { class: 'check' }, el('input', { type: 'checkbox', id, checked: !!checked }),
    el('span', null, label, hint ? el('div', { class: 'hint', text: hint }) : null));
}

let settingsSeq = 0;
async function renderSettings() {
  settingsLoaded = true;
  const seq = ++settingsSeq;
  const main = $('#main');
  if (!ifaceCache) {
    main.replaceChildren(el('p', { class: 'muted', text: 'Loading settings…' }));
    let list;
    try { list = await (await fetch('/api/interfaces')).json(); } catch (_) { list = { interfaces: [] }; }
    ifaceCache = ifaceCache || list;
    // The user may have switched tabs, or opened Settings again, meanwhile.
    if (!onSettings() || seq !== settingsSeq) return;
  }
  const c = S.config;
  const ifs = ifaceCache.interfaces || [];
  const autoName = (ifs.find(i => i.id === ifaceCache.auto) || {}).name;
  const adapterSel = el('select', { id: 'f-iface' },
    el('option', { value: '', text: 'Automatic' + (autoName ? ` (currently: ${autoName})` : '') }),
    ifs.map(i => el('option', { value: i.id, selected: c.interface === i.id, disabled: !(i.up && i.mac && i.ips && i.ips.length),
      text: `${i.name} — ${i.kind}${i.ips && i.ips.length ? ', ' + i.ips[0] : ', no IP'}${i.gateway ? ', internet' : ''}` })));

  const form = el('form', { class: 'settings', onsubmit: e => e.preventDefault(), oninput: updateSaveButton, onchange: updateSaveButton },
    el('fieldset', { 'data-page': 's-player' },
      field('Gamertag', el('input', { type: 'text', id: 'f-tag', maxlength: 20, value: c.gamertag || '', placeholder: 'e.g. ShadowOps', required: true }))),
    el('fieldset', { 'data-page': 's-room' },
      el('p', { class: 'muted', text: 'Used when you create a room.' }),
      el('div', { class: 'three' },
        field('Room UDP port', el('input', { type: 'number', id: 'f-hport', min: 1024, max: 65535, value: c.host.port }), 'forward this on your router'),
        field('Max players', el('input', { type: 'number', id: 'f-max', min: 2, max: 16, value: c.host.max_players })),
        // Same defaults as app.DefaultConfig (proto.DefaultPort, 8 players).
        el('div', { class: 'field-btn' }, el('button', { type: 'button', class: 'btn small', text: 'Reset to defaults', disabled: S.app.demo,
          title: 'Room UDP port 34500, max players 8', onclick: () => {
            $('#f-hport').value = 34500;
            $('#f-max').value = 8;
            updateSaveButton();
          } }))),
      check('f-upnp', 'Open the port on my router automatically (recommended)', c.host.auto_port_map,
        'Uses UPnP / NAT-PMP, like an Xbox does. Opens only this one UDP port, only while your room is open, and removes it when you press Stop.'),
      field('Public address', el('div', { class: 'inline' },
        el('input', { type: 'text', id: 'f-public', placeholder: 'your public IP or a dynamic-DNS name', value: c.host.public_addr || '' }),
        el('button', { type: 'button', class: 'btn small', text: 'Detect', disabled: S.app.demo, title: 'Asks api.ipify.org for your public IP', onclick: async () => {
          const r = await act('/api/detect-ip', null);
          if (r) { $('#f-public').value = r.ip; toast('Detected ' + r.ip + ' (via api.ipify.org)'); updateSaveButton(); }
        } })), 'optional when automatic router setup works; goes into your join code')),
    el('fieldset', { 'data-page': 's-network' },
      field('Network adapter', adapterSel, 'the wired adapter your Xbox is on'),
      el('div', { class: 'two' },
        field('Client UDP port', el('input', { type: 'number', id: 'f-cport', min: 0, max: 65535, value: c.client_port || 0 }), '0 = automatic; set & forward it for better direct connections'),
        field('Console port', el('input', { type: 'number', id: 'f-uiport', min: 1024, max: 65535, value: c.ui_port }), 'this page (127.0.0.1 only); takes effect next launch')),
      check('f-auto', 'Detect my Xbox automatically', c.auto_detect, 'Finds the console from its System Link broadcasts.'),
      field('Xbox MAC address(es)', el('input', { type: 'text', id: 'f-macs', value: (c.xbox_macs || []).join(', '), placeholder: 'optional, e.g. 00:50:f2:12:34:56' }), 'Settings › Network › Advanced on the Xbox')),
    el('fieldset', { 'data-page': 's-advanced' },
        check('f-relay', 'Relay only (hide my IP address from other players)', c.relay_only, 'All your traffic goes through the room owner\'s PC. Adds latency.'),
        check('f-tcp', 'Allow TCP on the System Link port', c.allow_tcp, 'Some games use it. Only ever delivered to your Xbox.'),
        check('f-arp', 'Allow ARP (less safe)', c.allow_arp, 'Only for games that need it. Lets other players\' consoles send address-resolution packets onto your LAN.'),
        field('Extra UDP/TCP ports', el('input', { type: 'text', id: 'f-ports', value: (c.extra_ports || []).join(', '), placeholder: 'none' }), 'only if a specific game needs more than 3074'),
        check('f-autostart', 'Start the client automatically when xChaos opens', c.auto_start),
        field('Admin key', el('input', { type: 'text', id: 'f-admin', value: c.admin_key || '', placeholder: 'only for a standalone xchaos server' }), 'lets you kick/lock on a server you run elsewhere')),
    el('fieldset', { 'data-page': 's-phone' }, remoteBox()),
    el('fieldset', { 'data-page': 's-app' }, updateBox(), el('div', { class: 'row', style: 'margin-top:4px' },
      el('button', { type: 'button', class: 'btn', text: 'Reset to defaults…', disabled: S.app.demo, onclick: confirmReset }),
      S.app.can_uninstall ? el('button', { type: 'button', class: 'btn danger', text: 'Uninstall xChaos…', onclick: confirmUninstall }) : '',
      el('button', { type: 'button', class: 'btn danger', text: 'Quit xChaos', onclick: async () => {
        if (!confirm('Quit xChaos? Your client will disconnect.')) return;
        await act('/api/quit');
        document.body.replaceChildren(el('main', { class: 'locked-box', style: 'margin:15vh auto' }, el('h1', { text: 'xChaos has quit' }), el('p', { text: 'You can close this tab. Open the xChaos app to start it again.' })));
      } }))),
    el('div', { class: 'form-actions' },
      el('button', { type: 'button', class: 'btn', id: 'f-save', text: 'Save', disabled: true, onclick: saveSettings }),
      el('span', { class: 'form-msg', id: 'form-msg' })));
  if (S.app.demo) form.querySelectorAll('input,select,textarea').forEach(n => (n.disabled = true));
  const saved = S.app.config_path
    ? el('p', { class: 'muted small', text: `Your gamertag and settings are saved on this computer (${S.app.config_path}) and load automatically every time xChaos starts.` })
    : null;
  main.replaceChildren(S.app.demo ? el('p', { class: 'demo-banner', text: 'Settings are read-only in demo mode.' }) : '', form, saved || '');
  showSettingsPage();
}

// ---------- app updates (GitHub releases) ----------
const RELEASES_URL = 'https://github.com/schultzapps/xChaos/releases';
let updateInfo = null; // the last check, kept while the console is open

function extLink(href, text, cls) {
  return el('a', { href, text, class: cls || '', target: '_blank', rel: 'noopener noreferrer' });
}

function updateBox() {
  const box = el('div', { class: 'update-box' });
  const result = el('div', { class: 'update-result' });
  const btn = el('button', { type: 'button', class: 'btn small', text: 'Check for updates', title: 'Asks GitHub for the latest xChaos release',
    onclick: async () => {
      btn.disabled = true;
      btn.textContent = 'Checking…';
      const r = await act('/api/check-update', null);
      btn.disabled = false;
      btn.textContent = 'Check again';
      if (r) { updateInfo = r; showUpdate(result); }
    } });
  if (updateInfo) btn.textContent = 'Check again';
  box.append(
    el('h3', { text: 'Version' }),
    el('div', { class: 'row' },
      el('span', null, 'You have xChaos ', el('strong', { text: S.app.version || '?' })),
      btn,
      extLink(RELEASES_URL, 'All releases', 'small')),
    result);
  if (updateInfo) showUpdate(result);
  return box;
}

function showUpdate(result) {
  const u = updateInfo;
  const when = u.published ? new Date(u.published).toLocaleDateString(undefined, { year: 'numeric', month: 'short', day: 'numeric' }) : '';
  const title = (u.name || 'xChaos ' + u.latest) + (when ? ' — released ' + when : '');
  if (!u.newer) {
    result.replaceChildren(el('p', { class: 'q-good small', text: `You're up to date. The latest release is ${u.latest}${when ? ' (' + when + ')' : ''}.` }));
    return;
  }
  result.replaceChildren(el('div', { class: 'update-new' },
    el('p', null, el('strong', { text: `xChaos ${u.latest} is available.` }), ' ', el('span', { class: 'muted small', text: title })),
    u.notes ? el('pre', { class: 'update-notes', text: u.notes }) : null,
    el('div', { class: 'row' },
      extLink(u.url || RELEASES_URL, 'Download ' + u.latest + ' from GitHub', 'btn primary small'),
      el('span', { class: 'muted small', text: (S.app.os || '').startsWith('darwin') ? 'Quit xChaos, then replace it in Applications with the new download. Your settings are kept.' : 'Open the new download: it replaces this copy and keeps your settings.' }))));
}

// The Settings form holds every page; show the one that's open. Save
// covers all of them, so it's hidden only on App, which has nothing to save.
function showSettingsPage() {
  const form = $('#main form.settings');
  if (!form) return;
  form.querySelectorAll('fieldset[data-page]').forEach(f => (f.hidden = f.dataset.page !== tab));
  form.querySelector('.form-actions').hidden = tab === 's-app' || tab === 's-phone';
  updateSaveButton(); // the client may have started or stopped
}

// ---------- the console on your phone (web/remote.go) ----------
const onPhone = !['127.0.0.1', 'localhost'].includes(location.hostname);

function remoteBox() {
  const box = el('div', { class: 'phone-box' });
  if (onPhone) {
    box.append(el('p', { class: 'muted', text: 'You\'re using xChaos from your phone. To turn this off, use Settings › Phone on the PC.' }));
    return box;
  }
  const show = st => {
    if (!st.on) {
      box.replaceChildren(
        el('p', { class: 'muted', text: 'Use this console from your phone on the same Wi-Fi: start, stop, kick, change settings, everything.' }),
        el('button', { type: 'button', class: 'btn phone-open', onclick: async () => {
          try { show(await api('/api/remote', { on: true })); } catch (e) { toast(e.message, true); }
        } }, qrIcon(), 'Open on my phone'));
      return;
    }
    box.replaceChildren(el('div', { class: 'phone-panel' }, qrSvg(st.qr),
      el('div', { class: 'phone-text' },
        el('b', { text: 'Scan with your phone\'s camera' }),
        el('p', { text: 'Your phone opens this console and can control everything. It stays on, with the same link, every time xChaos runs, until you turn it off here. Bookmark it or add it to your home screen.' }),
        el('p', { class: 'muted small', text: `Same Wi-Fi only. Page won't open? Allow xChaos through the firewall on private networks. It opens ${st.network}.` }),
        el('button', { type: 'button', class: 'btn small danger', text: 'Turn off', onclick: async () => {
          await act('/api/remote', { on: false }, 'Turned off. Your phone\'s saved link no longer works.');
          show({ on: false });
        } }))));
  };
  fetch('/api/remote-state').then(r => r.json()).then(show).catch(() => show({ on: false }));
  return box;
}

function confirmUninstall() {
  if (!confirm('Uninstall xChaos from this PC?\n\nThe client disconnects, and xChaos is removed with its Start menu shortcut. Your settings (gamertag, join codes) stay on this PC, so reinstalling brings them back.')) return;
  act('/api/uninstall').then(r => {
    if (!r) return;
    document.body.replaceChildren(el('main', { class: 'locked-box', style: 'margin:15vh auto' },
      el('h1', { text: 'xChaos was uninstalled' }),
      el('p', { text: 'You can close this tab. To use xChaos again, download it from GitHub and open it.' })));
  });
}

// A real dialog (not confirm()) so it can offer the keep-identity choice.
function confirmReset() {
  const keep = el('input', { type: 'checkbox', checked: true });
  const dlg = el('dialog', { class: 'modal' });
  const close = () => { dlg.close(); dlg.remove(); };
  dlg.append(
    el('h3', { text: 'Reset settings to defaults?' }),
    el('p', { text: 'Your network adapter, ports, room options, Xbox MAC addresses and the Advanced options go back to their original values. This can\'t be undone.' }),
    el('label', { class: 'check' }, keep, el('span', null, 'Keep my gamertag and join codes',
      el('div', { class: 'hint', text: 'Recommended. Unticking also clears your gamertag, the join code you joined with, and your room\'s join code. The code your friends have will stop working.' }))),
    el('div', { class: 'row modal-actions' }, el('span', { class: 'spacer' }),
      el('button', { type: 'button', class: 'btn', text: 'Cancel', onclick: close }),
      el('button', { type: 'button', class: 'btn danger-solid', text: 'Reset settings', onclick: async () => {
        try {
          const r = await api('/api/reset', { keep_identity: keep.checked });
          close();
          ifaceCache = null;
          S.config = (await (await fetch('/api/state')).json()).config;
          settingsLoaded = false;
          render();
          toast(r.restart_needed ? 'Settings reset. Restart the client to apply.' : 'Settings reset to defaults.');
        } catch (e) {
          toast(e.message, true);
        }
      } })));
  dlg.addEventListener('cancel', close); // Esc key
  document.body.append(dlg);
  dlg.showModal();
}

function numList(s) {
  return s.split(/[\s,]+/).filter(Boolean).map(x => parseInt(x, 10)).filter(x => x > 0 && x < 65536);
}

// Settings the client reads when it starts. The rest (console port, start
// automatically) only matter the next time xChaos opens.
const NEEDS_RESTART = ['gamertag', 'interface', 'client_port', 'auto_detect', 'xbox_macs', 'relay_only', 'allow_tcp', 'allow_arp', 'extra_ports', 'admin_key'];

// The settings as the form has them now.
function formConfig() {
  const v = id => $(id).value.trim();
  const b = id => $(id).checked;
  return Object.assign({}, S.config, {
    gamertag: v('#f-tag'),
    interface: $('#f-iface').value,
    client_port: parseInt(v('#f-cport') || '0', 10),
    ui_port: parseInt(v('#f-uiport') || '0', 10),
    auto_detect: b('#f-auto'),
    xbox_macs: v('#f-macs').split(/[\s,]+/).filter(Boolean),
    relay_only: b('#f-relay'),
    allow_tcp: b('#f-tcp'),
    allow_arp: b('#f-arp'),
    extra_ports: numList(v('#f-ports')),
    auto_start: b('#f-autostart'),
    admin_key: v('#f-admin'),
    host: Object.assign({}, S.config.host, {
      port: parseInt(v('#f-hport') || '0', 10),
      max_players: parseInt(v('#f-max') || '8', 10),
      public_addr: v('#f-public'),
      auto_port_map: b('#f-upnp'),
    }),
  });
}

// Which settings the form changes. A setting that was never set comes back
// as null or missing; the form has an empty list or blank text for it.
// Those are the same thing.
// The room options sit under "host" in the config, and are listed as
// host.port and so on.
const ROOM_KEYS = ['host.port', 'host.max_players', 'host.public_addr', 'host.auto_port_map'];
const SETTINGS_KEYS = [...NEEDS_RESTART, 'ui_port', 'auto_start', ...ROOM_KEYS];
function changedSettings(cfg) {
  const norm = x => JSON.stringify(x == null || x === '' || (Array.isArray(x) && !x.length) ? null : x);
  const get = (o, k) => k.split('.').reduce((x, p) => (x == null ? x : x[p]), o);
  return SETTINGS_KEYS.filter(k => norm(get(S.config, k)) !== norm(get(cfg, k)));
}

// Whether saving the form should also restart the client: only while it's
// running, and only for a change the client reads when it starts.
function saveRestarts(cfg) {
  // The room options are read when your room opens, so they need a restart
  // only while you own the room.
  return !!(S.running && changedSettings(cfg).some(k => NEEDS_RESTART.includes(k) || (ROOM_KEYS.includes(k) && S.config.mode === 'host')));
}

// One button: "Save", or "Save & restart" once the edits need a restart.
// The label says so before you press it, since a restart drops you from
// the match for a moment.
function updateSaveButton() {
  const btn = $('#f-save');
  if (!btn) return;
  const cfg = formConfig();
  const restart = saveRestarts(cfg);
  // Nothing to save: a plain, inactive button instead of a green one.
  const dirty = changedSettings(cfg).length > 0;
  btn.disabled = !dirty || S.app.demo;
  btn.classList.toggle('primary', dirty);
  btn.textContent = restart ? 'Save & restart' : 'Save';
  btn.title = restart ? 'These changes take effect when the client restarts. You drop out of the match for a few seconds.' : '';
}

async function saveSettings() {
  const cfg = formConfig();
  const msg = $('#form-msg');
  msg.className = 'form-msg';
  if (!cfg.gamertag) { msg.textContent = 'Enter a gamertag.'; msg.className = 'form-msg err'; return; }
  const restart = saveRestarts(cfg);
  const portMoved = S.config.ui_port !== cfg.ui_port;
  try {
    await api('/api/config', cfg);
    S.config = cfg; // so the button goes back to "Save" straight away
    if (restart) await api('/api/restart');
    msg.textContent = (restart ? 'Saved and restarted.' : 'Saved.') +
      (portMoved ? ' The new console port is used the next time xChaos opens.' : '');
    ifaceCache = null;
  } catch (e) {
    msg.textContent = e.message;
    msg.className = 'form-msg err';
  }
  updateSaveButton();
}

// ---------- wire up ----------
$('#tabs').addEventListener('click', e => {
  const b = e.target.closest('button[data-tab]');
  if (!b) return;
  setTab(b.dataset.tab);
  showMenu(false);
});
$('#subtabs').addEventListener('click', e => {
  const b = e.target.closest('button[data-sub]');
  if (b) setTab(b.dataset.sub);
});
$('#btn-start').addEventListener('click', () => act('/api/start', null).then(r => {
  if (r || !S) return;
  if (!S.config.gamertag) setTab('s-player');
  else if (S.config.mode !== 'host' && !S.config.invite) setTab('room');
}));
$('#btn-restart').addEventListener('click', () => act('/api/restart', null, 'Restarting…'));
$('#btn-stop').addEventListener('click', () => act('/api/stop', null, 'Stopped'));

// Info button (narrow windows): shows the session details as an overlay.
function showFacts(open) {
  $('#main-header').classList.toggle('facts-open', open);
  $('#btn-info').setAttribute('aria-expanded', String(open));
}
$('#btn-info').addEventListener('click', e => {
  e.stopPropagation();
  showMenu(false);
  showFacts(!$('#main-header').classList.contains('facts-open'));
});
document.addEventListener('click', e => { if (!e.target.closest('#facts')) showFacts(false); });
document.addEventListener('keydown', e => { if (e.key === 'Escape') { showFacts(false); showMenu(false); } });

// Menu button (narrow windows): opens the tabs as a drawer under the header.
function showMenu(open) {
  $('#tabs').classList.toggle('open', open);
  $('#btn-menu').setAttribute('aria-expanded', String(open));
}
$('#btn-menu').addEventListener('click', e => {
  e.stopPropagation();
  showFacts(false);
  showMenu(!$('#tabs').classList.contains('open'));
});
// A tap outside the open drawer only closes it (it doesn't also press what
// was under the dimmed page), except in the header, whose buttons work.
document.addEventListener('click', e => {
  if (!$('#tabs').classList.contains('open') || e.target.closest('#tabs, #btn-menu')) return;
  showMenu(false);
  if (!e.target.closest('#main-header')) { e.preventDefault(); e.stopPropagation(); }
}, true);
// The tabs go into the menu only when they don't fit in one row: measure
// the row (laid out normally for a moment, never painted that way).
const narrow = matchMedia('(max-width: 760px)');
function fitTabs() {
  const root = document.documentElement, t = $('#tabs');
  const was = root.classList.contains('tabs-collapsed');
  root.classList.remove('tabs-collapsed');
  const over = narrow.matches && t.scrollWidth > t.clientWidth + 1;
  root.classList.toggle('tabs-collapsed', over);
  if (!over) showMenu(false);
  if (was !== over) edgeFade(t, 'fade');
}
narrow.addEventListener('change', fitTabs);
window.addEventListener('resize', fitTabs);
fitTabs();
// The drawer opens right under the header, whose height varies.
new ResizeObserver(() => document.documentElement.style.setProperty('--hdr-h', $('#main-header').offsetHeight + 'px')).observe($('#main-header'));

// Tabs scroll sideways when they don't fit: fade the cut-off edge, and let a
// mouse wheel scroll them too.
const tabsEl = $('#tabs');
edgeFade(tabsEl, 'fade');
tabsEl.addEventListener('wheel', e => {
  if (tabsEl.scrollWidth <= tabsEl.clientWidth || Math.abs(e.deltaX) > Math.abs(e.deltaY)) return;
  tabsEl.scrollLeft += e.deltaY;
  e.preventDefault();
}, { passive: false });

(async function init() {
  try {
    S = await (await fetch('/api/state')).json();
    if (!S.config.gamertag) tab = 's-player';
    setTab(tab);
  } catch (_) { /* stream will retry */ }
  connect();
})();

document.addEventListener('click', e => {
  if (e.target && e.target.id === 'installed-ok') {
    installedSeen = true;
    $('#installed-banner').hidden = true;
    api('/api/installed-ok').catch(() => {}); // so it stays hidden in other windows and later visits
  }
});
