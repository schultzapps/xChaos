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
let tab = 'overview';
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
function rttClass(v) {
  if (!(v > 0)) return '';
  if (v < 60) return 'q-good';
  if (v < 120) return 'q-ok';
  if (v < 180) return 'q-warn';
  return 'q-bad';
}
const PATH = { direct: 'Direct', lan: 'Same LAN', relay: 'Relayed', host: 'Via host', down: 'Down', connecting: 'Connecting…', you: 'You' };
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
    ? (st.is_host ? 'Hosting this session' : `Joined ${st.server}`)
    : st.message;
  $('#status-msg').title = $('#status-msg').textContent; // full text where it's cut short

  const facts = $('#facts');
  facts.replaceChildren();
  const fact = (k, v, cls) => facts.append(el('div', null, el('dt', { text: k }), el('dd', { text: v, class: cls })));
  fact('Gamertag', S.config.gamertag || '(not set)');
  fact('Mode', S.config.mode === 'host' ? 'Host' : 'Join');
  if (S.running && st.state === 'connected') {
    fact('Players', st.max_players ? `${st.players} / ${st.max_players}` : String(st.players));
    fact('Server ping', st.is_host ? 'local' : ms(st.server_rtt), st.is_host ? '' : rttClass(st.server_rtt));
    fact('Xbox', S.xboxes && S.xboxes.length ? `${S.xboxes.length} detected` : 'not detected', S.xboxes && S.xboxes.length ? 'q-good' : 'q-warn');
    fact('Up', dur(st.uptime));
    if (st.locked) fact('Session', 'Locked', 'q-warn');
  }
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

  const errs = S.alerts.filter(a => a.sev === 'error').length;
  const warns = S.alerts.filter(a => a.sev === 'warn').length;
  const b = $('#badge-alerts');
  b.hidden = !(errs || warns);
  b.textContent = String(errs || warns);
  b.className = 'badge' + (errs ? '' : ' warn');
  $('#tab-host').hidden = !(S.config.mode === 'host' || S.status.can_admin);
}

// ---------- tabs ----------
function render() {
  if (!S) return;
  renderStatus();
  if (tab === 'settings') {
    if (!settingsLoaded) renderSettings();
    return;
  }
  const main = $('#main');
  const scroll = window.scrollY;
  const view = { overview: viewOverview, connections: viewConnections, network: viewNetwork, host: viewHost, log: viewLog, packets: viewPackets }[tab];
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

function setTab(t) {
  const prev = tab;
  tab = t;
  document.querySelectorAll('#tabs button').forEach(b => {
    b.classList.toggle('active', b.dataset.tab === t);
    if (b.dataset.tab === t) b.scrollIntoView({ block: 'nearest', inline: 'nearest' });
  });
  settingsLoaded = false;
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
  if (!S.running) return el('div', { class: 'empty', text: 'Start the client to see the players in your session.' });
  const head = ['Gamertag', 'Status', 'Xbox IP', 'System Link IP', 'Xbox MAC', 'Console', 'PC IP', 'Adapter', 'Ping', 'Loss', 'Path'];
  return el('div', { class: 'tablewrap stackwrap' }, labelled(head, el('table', { class: 'sticky1 stack' },
    el('thead', null, el('tr', null, head.map(h => el('th', { text: h })))),
    el('tbody', null, rows.map(r => el('tr', { class: r.me ? 'me' : '' },
      el('td', null, el('b', { text: r.name }), r.me ? el('span', { class: 'tag you', text: 'you' }) : null,
        r.host ? el('span', { class: 'tag host', text: 'host' }) : null),
      el('td', null, el('span', { class: 'pill ' + (r.online ? 'ok' : 'down'), text: r.online ? 'Online' : 'Silent' })),
      ipCell(r.xbox_ips, r.ip_clash, r.xbox_macs && r.xbox_macs.length ? 'learning…' : '—'),
      ipCell(r.sl_ips, r.ip_clash),
      el('td', null, (r.xbox_macs || []).length ? r.xbox_macs.map((m, i) => {
        const bad = (r.mac_clash || []).includes(m);
        return el('span', { class: bad ? 'clash' : 'mono' }, i ? ', ' : '', m, bad ? el('span', { class: 'clash-tag', text: 'DUPLICATE' }) : null);
      }) : el('span', { class: 'q-warn', text: 'no Xbox' })),
      el('td', { text: r.vendor || (r.xbox_macs && r.xbox_macs.length ? 'Xbox' : '—') }),
      el('td', { class: 'mono', text: r.pc_ip || '—' }),
      el('td', null, r.capture === 'error' ? el('span', { class: 'q-bad', text: 'capture error' })
        : el('span', { class: r.wired ? '' : 'q-warn', text: r.wired ? 'Wired' : (r.capture === 'sim' ? 'Simulated' : 'Wi-Fi / other') })),
      el('td', { class: rttClass(r.rtt), text: r.me ? '—' : ms(r.rtt) }),
      el('td', { class: r.loss >= 3 ? 'q-bad' : '', text: r.me ? '—' : pct(r.loss) }),
      el('td', null, r.me ? el('span', { class: 'muted', text: '—' }) : el('span', { class: 'pill ' + r.path, text: PATH[r.path] || r.path })),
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
  return el('div', null, el('div', { class: 'tablewrap' }, t),
    el('div', { class: 'legend' },
      el('span', { class: 'q-good', text: '● < 60 ms' }), el('span', { class: 'q-ok', text: '● < 120 ms' }),
      el('span', { class: 'q-warn', text: '● < 180 ms' }), el('span', { class: 'q-bad', text: '● 180+ ms / down' }),
      el('span', { text: 'Each row is that player\'s own measurement to every other player.' })));
}

function hostPick() {
  const hs = (S.matrix && S.matrix.hosts) || [];
  if (!S.running || hs.length < 2) return null;
  const best = hs[0];
  const head = best.complete
    ? el('div', null, 'Best player to host the match on their Xbox: ', el('b', { text: best.name }),
      ` (farthest player ${ms(best.worst)}, average ${ms(best.avg)})`)
    : el('div', { text: 'Not every player can reach every other yet, so there\'s no host recommendation.' });
  return el('div', { class: 'card', style: 'margin-top:14px' },
    el('h3', { text: 'Who should host the match?' }), head,
    el('p', { class: 'muted small', text: 'In System Link the console that creates the match is the game host: it plays with zero lag, and everyone else plays at their ping to it. The fairest host is the player whose farthest opponent is closest.' }),
    el('div', { class: 'row small' }, hs.map((h, i) => el('span', { class: 'tag' + (i === 0 && h.complete ? ' you' : '') },
      `${i + 1}. ${h.name}: ${h.complete ? 'worst ' + ms(h.worst) : 'missing links'}`))));
}

function viewOverview() {
  const c = S.counters || {};
  return el('div', null,
    S.alerts.length ? [el('h2', { text: 'Problems' }), alertList()] : null, // no section when there are none
    el('h2', { text: 'Players' }), playersTable(),
    el('p', { class: 'hint', text: 'Every console in the session needs its own IP address. PC IPs don\'t matter: only the Xboxes share the virtual LAN. Original Xbox games always use 0.0.0.1 as their System Link IP, which is normal.' }),
    el('h2', { text: 'Ping between every pair of players' }), matrixTable(), hostPick(),
    S.running ? el('p', { class: 'muted small', text: `Your Xbox traffic: ${c.frames_out || 0} frames sent (${bytes(c.bytes_out)}), ${c.frames_in || 0} received (${bytes(c.bytes_in)}).` }) : null);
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

function viewConnections() {
  if (!S.running) return el('div', { class: 'empty', text: 'Start the client to see connections.' });
  const st = S.status;
  const me = el('div', { class: 'card' }, el('h3', { text: 'You → server' }),
    el('dl', { class: 'kv' },
      el('dt', { text: 'Server' }), el('dd', { class: 'mono', text: st.is_host ? 'Built-in (you are hosting)' : st.server }),
      el('dt', { text: 'Ping / loss' }), el('dd', { text: st.is_host ? 'local' : `${ms(st.server_rtt)} / ${pct(st.server_loss)}` }),
      el('dt', { text: 'Your public address' }), el('dd', { class: 'mono', text: st.is_host ? '(hosting)' : (st.public_addr || '—') }),
      el('dt', { text: 'Your UDP port' }), el('dd', { class: 'mono', text: String(st.local_port || '—') })));
  const peers = (S.peers || []).map(p => el('div', { class: 'card' },
    el('div', { class: 'row' }, el('h3', { text: p.name }), p.host ? el('span', { class: 'tag host', text: 'host' }) : null,
      el('span', { class: 'spacer' }), el('span', { class: 'pill ' + p.path, text: PATH[p.path] || p.path })),
    el('dl', { class: 'kv' },
      el('dt', { text: 'Ping' }), el('dd', { class: rttClass(p.rtt), text: `${ms(p.rtt)}  (jitter ${ms(p.jitter)})` }),
      el('dt', { text: 'Loss' }), el('dd', { class: p.loss >= 3 ? 'q-bad' : '', text: pct(p.loss) }),
      el('dt', { text: 'Direct path' }), el('dd', { class: 'mono', text: p.direct_addr ? `${p.direct_addr} · ${ms(p.direct_rtt)}` : (p.relay_only ? 'disabled (relay-only)' : 'not established') }),
      el('dt', { text: 'Relay path' }), el('dd', { text: `${ms(p.relay_rtt)} · loss ${pct(p.relay_loss)}` }),
      el('dt', { text: 'Their address' }), el('dd', { class: 'mono', text: p.addr || (p.host ? 'host (via server)' : 'hidden (relay-only)') }),
      el('dt', { text: 'Xbox frames' }), el('dd', { text: `sent ${p.tx_frames} (${bytes(p.tx_bytes)}) · received ${p.rx_frames} (${bytes(p.rx_bytes)})` }),
      el('dt', { text: 'Blocked from them' }), el('dd', { class: p.drop_spoof ? 'q-bad' : '', text: `${p.drop_policy} filtered · ${p.drop_spoof} spoofed · ${p.drop_rate} rate-limited${p.last_drop ? ' (last: ' + p.last_drop + ')' : ''}` }),
      el('dt', { text: 'Crypto' }), el('dd', { text: `${p.bad_auth} failed authentication · ${p.replays} replays rejected` }),
      el('dt', { text: 'Their report' }), el('dd', { text: p.report ? ago(p.report_age) : 'none yet' }),
      el('dt', { text: 'Running' }), el('dd', { text: `xChaos ${p.app} on ${p.os}` })),
    el('div', { class: 'muted small', text: 'Ping, last 60 s (dashed line = 100 ms)' }), sparkline(p.hist)));
  return el('div', null, el('h2', { text: 'Connections' }), el('div', { class: 'grid' }, me, peers),
    !S.peers || !S.peers.length ? el('p', { class: 'empty', text: 'No other players yet.' }) : null);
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
function joinCodeCard() {
  const jc = S.join_code, link = S.invite;
  return el('div', { class: 'card' },
    el('h3', { text: 'Your join code' }),
    jc ? el('div', null,
      el('div', { class: 'joincode-box' }, el('span', { class: 'joincode', text: jc }), el('span', { class: 'spacer' }),
        el('button', { class: 'btn', text: 'Copy', onclick: () => navigator.clipboard.writeText(jc).then(() => toast('Join code copied')) })),
      el('p', { class: 'muted', text: 'Text this to your friends. They type it into xChaos › Settings › Join code. Capital letters and dashes are optional, and a typo is caught straight away.' }))
      : el('div', { class: 'empty', text: S.join_code_why || 'Press Start to create your join code.' }),
    link ? el('details', { class: 'small' }, el('summary', { text: 'Full link (for pasting, or if you use a host name)' }),
      el('div', { class: 'invite-box' }, el('span', { text: link }), el('span', { class: 'spacer' }),
        el('button', { class: 'btn small', text: 'Copy', onclick: () => navigator.clipboard.writeText(link).then(() => toast('Link copied')) }))) : null,
    el('p', { class: 'hint', text: 'Only share it with your friends. Anyone with the code can join while the session is unlocked.' }),
    el('div', { class: 'row' },
      el('button', { class: 'btn small', text: 'New join code', onclick: async () => {
        if (!confirm('Make a new join code? The old one stops working for new joins (players already connected stay connected). You\'ll need to text the new code to anyone still joining.')) return;
        await act('/api/new-code', null, 'New join code created');
      } })));
}

function reachCard() {
  const r = S.reach || {}, port = r.ext_port || S.config.host.port;
  const mark = { ok: 'check-circle', bad: 'close-circle', wait: 'clock-circle', off: 'minus-circle' };
  const item = (cls, _, title, sub) => el('li', { class: cls }, el('span', { class: 'ic' }, icon(mark[cls])),
    el('div', null, el('div', { text: title }), sub ? el('div', { class: 'sub', text: sub }) : null));
  const items = [];
  if (!S.running) {
    items.push(item('off', '–', 'Not hosting right now', 'Press Start to host. xChaos then checks all of this for you.'));
  } else {
    switch (r.state) {
      case 'ok': items.push(item('ok', '✓', `Your router opened port ${port} automatically (${r.method})`, r.permanent ? 'Your router only allows permanent openings. Remove "xChaos" from its port forwarding list if you stop using xChaos.' : 'Removed again automatically when you stop hosting.')); break;
      case 'trying': items.push(item('wait', '…', `Asking your router to open port ${port}…`)); break;
      case 'failed': items.push(item('bad', '✕', 'Your router didn\'t open the port automatically', r.err)); break;
      case 'off': items.push(item('off', '–', 'Automatic router setup is off', 'Turn it on in Settings › Host, or set up port forwarding by hand with the guide below.')); break;
    }
    if (r.nat === 'cgnat') items.push(item('bad', '✕', 'Your internet provider shares your address with other customers (CGNAT)', 'Friends probably can\'t connect to you as host. Easiest fix: let a friend host.'));
    else if (r.nat === 'double-nat') items.push(item('bad', '✕', 'There\'s a second router between you and the internet', `Your router reports the address ${r.external}, which belongs to another box. The guide shows what to do.`));
    else if (r.nat === 'public') items.push(item('ok', '✓', `Your internet address: ${r.external}`));
    if (r.outside) items.push(item('ok', '✓', `${r.outside} connected from the internet: hosting works!`));
    else items.push(item('wait', '…', 'Waiting for the first friend to connect from outside your home', 'This turns green when someone joins. Testing from your own house usually doesn\'t work, even when everything is set up right.'));
  }
  return el('div', { class: 'card', style: 'margin-top:14px' },
    el('h3', { text: 'Can friends reach you?' }),
    el('ul', { class: 'reach' }, items),
    el('div', { class: 'row', style: 'margin-top:8px' },
      el('a', { class: 'btn primary', href: '/guide', target: '_blank', text: 'Step-by-step setup guide' }),
      S.running && (r.state === 'failed' || r.state === 'off') ? el('button', { class: 'btn', text: 'Try automatic setup again', onclick: () => act('/api/portmap', null, 'Asking your router…') }) : null),
    el('p', { class: 'hint', text: 'Joining someone else\'s session instead? You don\'t need any of this.' }));
}

// ---------- host ----------
function viewHost() {
  const out = el('div', null, el('h2', { text: 'Host a session' }));
  if (S.config.mode !== 'host' && !S.status.can_admin) {
    out.append(el('div', { class: 'empty', text: 'Switch to "Host a session" in Settings to run the session from this PC.' }));
    return out;
  }
  if (S.config.mode === 'host') {
    out.append(joinCodeCard(), reachCard());
  }
  const h = S.host;
  const locked = S.status.locked;
  out.append(el('h2', { text: 'Players in your session' }));
  out.append(el('div', { class: 'row' },
    el('span', { class: 'pill ' + (locked ? 'relay' : 'ok'), text: locked ? 'Locked: nobody new can join' : 'Open: anyone with the link can join' }),
    S.running ? el('button', { class: 'btn small', text: locked ? 'Unlock' : 'Lock session', onclick: () => act('/api/host', { action: locked ? 'unlock' : 'lock' }) }) : null));
  if (!S.running) {
    out.append(el('div', { class: 'empty', text: 'Not running.' }));
    return out;
  }
  const rows = (h && h.clients) || (S.players || []).map(p => ({ id: p.id, name: p.name, host: p.host }));
  const hostHead = ['Gamertag', 'Address', 'Joined', 'Last packet', 'Relayed', 'Rejected packets', ''];
  out.append(el('div', { class: 'tablewrap stackwrap', style: 'margin-top:10px' }, labelled(hostHead, el('table', { class: 'sticky1 stack' },
    el('thead', null, el('tr', null, hostHead.map(t => el('th', { text: t })))),
    el('tbody', null, rows.map(c => el('tr', null,
      el('td', null, el('b', { text: c.name }), c.host ? el('span', { class: 'tag host', text: 'you' }) : null),
      el('td', { class: 'mono', text: c.host ? 'this PC' : (c.addr || '—') }),
      el('td', { text: c.joined_ago !== undefined ? ago(c.joined_ago) : '—' }),
      el('td', { text: c.last_seen !== undefined ? ago(c.last_seen) : '—' }),
      el('td', { text: c.relay !== undefined ? `${c.relay} pkts (${c.relay_kb} KB)` : '—' }),
      el('td', { text: c.dropped !== undefined ? String(c.dropped) : '—' }),
      el('td', null, c.host || c.id === S.status.my_id ? null : el('button', { class: 'btn small danger', text: 'Kick', onclick: async () => {
        if (!confirm(`Kick ${c.name}? They can rejoin with the join code unless you lock the session or make a new join code.`)) return;
        act('/api/host', { action: 'kick', id: c.id }, `${c.name} removed`);
      } })))))))));
  return out;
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
    if (tab !== 'settings' || seq !== settingsSeq) return;
  }
  const c = S.config;
  const ifs = ifaceCache.interfaces || [];
  const autoName = (ifs.find(i => i.id === ifaceCache.auto) || {}).name;
  const adapterSel = el('select', { id: 'f-iface' },
    el('option', { value: '', text: 'Automatic' + (autoName ? ` (currently: ${autoName})` : '') }),
    ifs.map(i => el('option', { value: i.id, selected: c.interface === i.id, disabled: !(i.up && i.mac && i.ips && i.ips.length),
      text: `${i.name} — ${i.kind}${i.ips && i.ips.length ? ', ' + i.ips[0] : ', no IP'}${i.gateway ? ', internet' : ''}` })));

  const modeSeg = el('div', { class: 'seg' },
    el('label', null, el('input', { type: 'radio', name: 'mode', value: 'join', checked: c.mode !== 'host' }), el('span', { text: 'Join a session' })),
    el('label', null, el('input', { type: 'radio', name: 'mode', value: 'host', checked: c.mode === 'host' }), el('span', { text: 'Host a session' })));

  const codeMsg = el('div', { id: 'code-msg' });
  let checkTimer;
  const checkCode = () => {
    clearTimeout(checkTimer);
    checkTimer = setTimeout(async () => {
      const val = $('#f-invite').value.trim();
      if (!val) { codeMsg.className = ''; codeMsg.textContent = ''; return; }
      try {
        const r = await api('/api/check-invite', { invite: val });
        codeMsg.className = r.ok ? 'code-ok' : 'code-bad';
        codeMsg.textContent = r.ok ? `✓ Code looks right (host ${r.host}${r.port !== 34500 ? ', port ' + r.port : ''})` : r.error.charAt(0).toUpperCase() + r.error.slice(1);
      } catch (_) { /* ignore */ }
    }, 350);
  };
  const joinBox = el('div', { id: 'join-box' },
    field('Join code', el('input', { type: 'text', id: 'f-invite', class: 'mono code-input', value: c.invite || '', placeholder: 'e.g. KQM4-XPA9-FDRW-T3HX',
      autocomplete: 'off', spellcheck: 'false', oninput: checkCode }), 'the code the host texted you (a full xchaos:// link works too)'),
    codeMsg);
  setTimeout(checkCode, 0);
  const hostBox = el('div', { id: 'host-box' },
    el('div', { class: 'three' },
      field('Host UDP port', el('input', { type: 'number', id: 'f-hport', min: 1024, max: 65535, value: c.host.port }), 'forward this on your router'),
      field('Max players', el('input', { type: 'number', id: 'f-max', min: 2, max: 16, value: c.host.max_players })),
      el('div')),
    check('f-upnp', 'Open the port on my router automatically (recommended)', c.host.auto_port_map,
      'Uses UPnP / NAT-PMP, like an Xbox does. Opens only this one UDP port, only while you\'re hosting, and removes it when you stop.'),
    field('Public address', el('div', { class: 'inline' },
      el('input', { type: 'text', id: 'f-public', placeholder: 'your public IP or a dynamic-DNS name', value: c.host.public_addr || '' }),
      el('button', { type: 'button', class: 'btn small', text: 'Detect', title: 'Asks api.ipify.org for your public IP', onclick: async () => {
        const r = await act('/api/detect-ip', null);
        if (r) { $('#f-public').value = r.ip; toast('Detected ' + r.ip + ' (via api.ipify.org)'); }
      } })), 'optional when automatic router setup works; goes into your join code'),
    el('p', { class: 'hint', text: c.host.code ? 'Your join code is on the Host tab.' : 'Your join code is created the first time you Start.' }));

  const form = el('form', { class: 'settings', onsubmit: e => e.preventDefault() },
    el('fieldset', null, el('legend', { text: 'Player' }),
      field('Gamertag', el('input', { type: 'text', id: 'f-tag', maxlength: 20, value: c.gamertag || '', placeholder: 'e.g. ShadowOps', required: true }), 'shown to everyone in the session')),
    el('fieldset', null, el('legend', { text: 'Session' }), modeSeg, joinBox, hostBox),
    el('fieldset', null, el('legend', { text: 'Network' }),
      field('Network adapter', adapterSel, 'the wired adapter your Xbox is on'),
      el('div', { class: 'two' },
        field('Client UDP port', el('input', { type: 'number', id: 'f-cport', min: 0, max: 65535, value: c.client_port || 0 }), '0 = automatic; set & forward it for better direct connections'),
        field('Console port', el('input', { type: 'number', id: 'f-uiport', min: 1024, max: 65535, value: c.ui_port }), 'this page (127.0.0.1 only); takes effect next launch')),
      check('f-auto', 'Detect my Xbox automatically', c.auto_detect, 'Finds the console from its System Link broadcasts.'),
      field('Xbox MAC address(es)', el('input', { type: 'text', id: 'f-macs', value: (c.xbox_macs || []).join(', '), placeholder: 'optional, e.g. 00:50:f2:12:34:56' }), 'Settings › Network › Advanced on the Xbox')),
    el('details', null, el('summary', { text: 'Advanced & security' }),
      el('fieldset', { style: 'margin-top:10px' },
        check('f-relay', 'Relay only (hide my IP address from other players)', c.relay_only, 'All your traffic goes through the host. Adds latency.'),
        check('f-tcp', 'Allow TCP on the System Link port', c.allow_tcp, 'Some games use it. Only ever delivered to your Xbox.'),
        check('f-arp', 'Allow ARP (less safe)', c.allow_arp, 'Only for games that need it. Lets other players\' consoles send address-resolution packets onto your LAN.'),
        field('Extra UDP/TCP ports', el('input', { type: 'text', id: 'f-ports', value: (c.extra_ports || []).join(', '), placeholder: 'none' }), 'only if a specific game needs more than 3074'),
        check('f-autostart', 'Start the client automatically when xChaos opens', c.auto_start),
        field('Admin key', el('input', { type: 'text', id: 'f-admin', value: c.admin_key || '', placeholder: 'only for a standalone xchaos server' }), 'lets you kick/lock on a server you run elsewhere'))),
    el('fieldset', null, el('legend', { text: 'App' }), el('div', { class: 'row', style: 'margin-top:4px' },
      el('button', { type: 'button', class: 'btn', text: 'Reset to defaults…', disabled: S.app.demo, onclick: confirmReset }),
      S.app.can_uninstall ? el('button', { type: 'button', class: 'btn danger', text: 'Uninstall xChaos…', onclick: confirmUninstall }) : '',
      el('button', { type: 'button', class: 'btn danger', text: 'Quit xChaos', onclick: async () => {
        if (!confirm('Quit xChaos? Your client will disconnect.')) return;
        await act('/api/quit');
        document.body.replaceChildren(el('main', { class: 'locked-box', style: 'margin:15vh auto' }, el('h1', { text: 'xChaos has quit' }), el('p', { text: 'You can close this tab. Open the xChaos app to start it again.' })));
      } }))),
    el('div', { class: 'form-actions' },
      el('button', { type: 'button', class: 'btn primary', text: 'Save', onclick: () => saveSettings(false) }),
      el('button', { type: 'button', class: 'btn', text: 'Save & restart client', onclick: () => saveSettings(true) }),
      el('span', { class: 'form-msg', id: 'form-msg' })));
  const syncMode = () => {
    const host = form.querySelector('input[name=mode]:checked').value === 'host';
    joinBox.hidden = host;
    hostBox.hidden = !host;
  };
  form.querySelectorAll('input[name=mode]').forEach(r => r.addEventListener('change', syncMode));
  if (S.app.demo) form.querySelectorAll('input,select,textarea').forEach(n => (n.disabled = true));
  const saved = S.app.config_path
    ? el('p', { class: 'muted small', text: `Your gamertag and settings are saved on this computer (${S.app.config_path}) and load automatically every time xChaos starts.` })
    : null;
  main.replaceChildren(S.app.demo ? el('p', { class: 'demo-banner', text: 'Settings are read-only in demo mode.' }) : '', form, saved || '');
  syncMode();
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
    el('p', { text: 'Your network adapter, ports, Xbox MAC addresses and the Advanced & security options go back to their original values. This can\'t be undone.' }),
    el('label', { class: 'check' }, keep, el('span', null, 'Keep my gamertag and join codes',
      el('div', { class: 'hint', text: 'Recommended. Unticking also clears your gamertag, the join code you joined with, and your host join code. The code your friends have will stop working.' }))),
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

async function saveSettings(restart) {
  const v = id => $(id).value.trim();
  const b = id => $(id).checked;
  const cfg = Object.assign({}, S.config, {
    gamertag: v('#f-tag'),
    mode: $('input[name=mode]:checked').value,
    invite: v('#f-invite'),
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
  const msg = $('#form-msg');
  msg.className = 'form-msg';
  if (!cfg.gamertag) { msg.textContent = 'Enter a gamertag.'; msg.className = 'form-msg err'; return; }
  try {
    const r = await api('/api/config', cfg);
    msg.textContent = 'Saved.';
    if (restart) {
      await api(S.running ? '/api/restart' : '/api/start');
      msg.textContent = 'Saved and started.';
    } else if (r.restart_needed) {
      msg.textContent = 'Saved. Restart the client to apply.';
    }
    ifaceCache = null;
  } catch (e) {
    msg.textContent = e.message;
    msg.className = 'form-msg err';
  }
}

// ---------- wire up ----------
$('#tabs').addEventListener('click', e => {
  const b = e.target.closest('button[data-tab]');
  if (b) setTab(b.dataset.tab);
});
$('#btn-start').addEventListener('click', () => act('/api/start', null).then(r => { if (!r && S && !S.config.gamertag) setTab('settings'); }));
$('#btn-restart').addEventListener('click', () => act('/api/restart', null, 'Restarting…'));
$('#btn-stop').addEventListener('click', () => act('/api/stop', null, 'Stopped'));

// Info button (narrow windows): shows the session details as an overlay.
function showFacts(open) {
  $('#main-header').classList.toggle('facts-open', open);
  $('#btn-info').setAttribute('aria-expanded', String(open));
}
$('#btn-info').addEventListener('click', e => {
  e.stopPropagation();
  showFacts(!$('#main-header').classList.contains('facts-open'));
});
document.addEventListener('click', e => { if (!e.target.closest('#facts')) showFacts(false); });
document.addEventListener('keydown', e => { if (e.key === 'Escape') showFacts(false); });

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
    if (!S.config.gamertag) tab = 'settings';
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
