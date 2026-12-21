'use strict';
// Room setup guide (for the room owner). Personalized with this PC's addresses. Text only
// (textContent via el()); never innerHTML.

function el(tag, props, ...kids) {
  const n = document.createElement(tag);
  if (props) {
    for (const [k, v] of Object.entries(props)) {
      if (v === undefined || v === null || v === false) continue;
      if (k === 'class') n.className = v;
      else if (k === 'text') n.textContent = v;
      else if (k === 'style') n.style.cssText = v;
      else if (k.startsWith('on')) n.addEventListener(k.slice(2), v);
      else n.setAttribute(k, v === true ? '' : String(v));
    }
  }
  for (const k of kids.flat()) {
    if (k === null || k === undefined || k === false) continue;
    n.append(k instanceof Node ? k : document.createTextNode(String(k)));
  }
  return n;
}

let toastTimer;
function toast(msg) {
  const t = document.getElementById('toast');
  t.textContent = msg;
  t.className = 'toast';
  t.hidden = false;
  clearTimeout(toastTimer);
  toastTimer = setTimeout(() => (t.hidden = true), 2200);
}
const copyBtn = text => el('button', { class: 'btn small', text: 'Copy', onclick: () => navigator.clipboard.writeText(text).then(() => toast('Copied ' + text)) });

function step(n, title, ...body) {
  return el('section', { class: 'card step' },
    el('div', { class: 'step-head' }, el('span', { class: 'step-num', text: String(n) }), el('h2', { text: title })),
    ...body);
}
const p = (...k) => el('p', null, ...k);
const b = t => el('b', { text: t });
const code = t => el('code', { class: 'mono', text: t });
const li = (...k) => el('li', null, ...k);

async function load() {
  const [S, ifs] = await Promise.all([
    fetch('/api/state').then(r => r.json()),
    fetch('/api/interfaces').then(r => r.json()).catch(() => ({ interfaces: [] })),
  ]);
  const gwIf = (ifs.interfaces || []).find(i => i.gateway && i.ips && i.ips.length) || {};
  const R = S.reach || {};
  const port = String(R.ext_port || S.config.host.port);
  const pcIP = R.local_ip || (gwIf.ips && gwIf.ips[0]) || '(this PC\'s IP)';
  const router = R.router_ip || gwIf.gateway_ip || '';
  const mac = gwIf.mac || '';
  const isWin = (S.app.os || '').startsWith('windows');
  const g = document.getElementById('guide');
  g.replaceChildren();

  // ---- top: who needs this, and is it already done? ----
  g.append(el('div', { class: 'callout' },
    b('Only the person who creates the room needs this page. '),
    'Friends who are joining don\'t change anything on their router. They just type in your join code.'));

  if (R.outside) {
    g.append(el('div', { class: 'all-good big' }, `It works: ${R.outside} connected to you from the internet. Nothing else to do.`));
  } else if (R.state === 'ok' && R.nat === 'public') {
    g.append(el('div', { class: 'all-good big' },
      `Your router already opened port ${port} automatically (${R.method}). You can probably skip this page. Text your join code to a friend to confirm. If they get stuck on "Connecting…", jump to "Still not working?" at the bottom.`));
  } else if (R.nat === 'cgnat') {
    g.append(el('div', { class: 'alert error' }, el('div', { class: 't', text: 'Port forwarding probably can\'t work on your internet connection' }),
      el('div', { class: 'd', text: `Your internet provider shares one address (${R.external}) between several customers. This is called CGNAT, and it blocks incoming connections no matter what you set on your router.` }),
      el('div', { class: 'f', text: 'Let a friend create the room instead (only one person needs a normal connection), or ask your provider for a "public IP address". Some give one free on request.' })));
  } else if (!S.running || S.config.mode !== 'host') {
    g.append(el('div', { class: 'alert warn' }, el('div', { class: 't', text: 'Try the automatic way first' }),
      el('div', { class: 'd', text: 'In xChaos, open Overview › Room, choose Create a room, press Save, then Start. xChaos asks your router to set this up by itself, which works on most home routers. Come back here only if Overview › Room says it didn\'t work.' })));
  } else if (R.state === 'failed' || R.state === 'off') {
    g.append(el('div', { class: 'alert warn' }, el('div', { class: 't', text: R.state === 'off' ? 'Automatic router setup is turned off' : 'Your router didn\'t accept automatic setup, so let\'s do it by hand' }),
      el('div', { class: 'd', text: R.err || 'Turn it on in Settings › Room, or follow the steps below.' }),
      el('div', { class: 'f', text: 'Takes about 5 minutes. You only do it once.' })));
  }

  g.append(el('p', { class: 'lead' },
    'What you\'re doing, in plain words: your router blocks connections that come from the internet unless it\'s told where to send them. You\'ll add one rule that says ',
    el('i', { text: `"game connections on port ${port} go to this PC"` }), '.'));

  // ---- the numbers ----
  const rows = [
    ['Name / Description / Service', 'xChaos'],
    ['Protocol', 'UDP', 'If there\'s no "UDP" on its own, pick "Both" or "TCP/UDP".'],
    ['External port / Public port / Start port', port],
    ['Internal port / Private port / End port', port, 'Same number in every port box.'],
    ['Internal IP / Device IP / Server IP / Local IP', pcIP, 'This PC.'],
  ];
  g.append(el('section', { class: 'card details' },
    el('h2', { text: 'Your details (keep this open next to your router\'s page)' }),
    el('div', { class: 'tablewrap' }, el('table', { class: 'kvtable' },
      el('thead', null, el('tr', null, el('th', { text: 'When the router asks for…' }), el('th', { text: 'Enter' }), el('th'))),
      el('tbody', null, rows.map(([k, v, hint]) => el('tr', null,
        el('td', null, k, hint ? el('div', { class: 'hint', text: hint }) : null),
        el('td', null, el('b', { class: 'mono big-value', text: v })),
        el('td', null, copyBtn(v))))))),
    mac ? p('If the router wants you to pick a device from a list instead of typing an address, choose the one with address ', code(pcIP), ' or MAC ', code(mac), '.') : null));

  // ---- steps ----
  g.append(step(1, 'Open your router\'s settings',
    router
      ? p('Click this address. It opens your router\'s own settings page: ', el('a', { href: 'http://' + router + '/', target: '_blank', rel: 'noreferrer noopener', class: 'mono', text: 'http://' + router }))
      : p('Type your router\'s address into your browser. It\'s often ', code('192.168.1.1'), ' or ', code('192.168.0.1'), '.'),
    p('It will ask for a password. If nobody changed it, it\'s usually printed on a sticker on the router, labelled something like "Admin password" or "Router login". That\'s often different from the Wi-Fi password.'),
    p(b('Got a phone app for your Wi-Fi instead? '), 'Some systems (eero, Google/Nest Wifi, Xfinity, Spectrum) are set up only through their app. See the list in step 2.')));

  const brands = [
    ['eero', 'eero app › Settings › Network settings › Reservations & port forwarding'],
    ['Google / Nest Wifi', 'Google Home app › Wi-Fi › Settings › Advanced networking › Port management'],
    ['Xfinity (Comcast)', 'Xfinity app › WiFi › View WiFi equipment › Advanced settings › Port forwarding'],
    ['Spectrum', 'My Spectrum app › Services › Internet › your router › Advanced settings › Port forwarding'],
    ['AT&T', 'Open 192.168.1.254 › Firewall › NAT/Gaming'],
    ['Verizon Fios', 'Open 192.168.1.1 › Advanced › Port Forwarding'],
    ['TP-Link', 'Open tplinkwifi.net › Advanced › NAT Forwarding › Virtual Servers'],
    ['Netgear / Orbi', 'Open routerlogin.net (Orbi: orbilogin.com) › Advanced › Advanced Setup › Port Forwarding / Port Triggering'],
    ['ASUS', 'Open router.asus.com › WAN › Virtual Server / Port Forwarding'],
    ['Linksys', 'Open myrouter.local › Security › Apps and Gaming › Single Port Forwarding'],
  ];
  g.append(step(2, 'Find the port forwarding page',
    p('Look for one of these names. It\'s often under ', b('Advanced'), ', ', b('Firewall'), ', ', b('NAT'), ' or ', b('Gaming'), ':'),
    el('div', { class: 'chips' }, ['Port Forwarding', 'Virtual Server', 'NAT Forwarding', 'Port Mapping', 'Applications & Gaming', 'Pinholes'].map(t => el('span', { class: 'tag', text: t }))),
    el('details', { class: 'brands' }, el('summary', { text: 'Where it is on common routers' }),
      el('div', { class: 'tablewrap' }, el('table', null, el('tbody', null, brands.map(([n, path]) => el('tr', null, el('td', null, b(n)), el('td', { text: path })))))),
      el('p', { class: 'hint', text: 'Menus move around between models and updates. If yours looks different, search the web for your router\'s model name plus "port forwarding".' })),
    p(b('Don\'t use "Port Triggering" or "DMZ". '), 'Port triggering won\'t work for a room, and DMZ exposes your whole PC to the internet. You want a forwarding rule for one port.')));

  g.append(step(3, 'Add the rule',
    p('Click ', b('Add'), ', ', b('Create'), ' or ', b('+'), ', then copy each value from ', b('Your details'), ' above into the matching box. Leave anything else (like "Remote/Source IP") empty or on "Any".')));

  g.append(step(4, 'Save it',
    p('Click ', b('Save'), ' or ', b('Apply'), '. Some routers take a minute or ask to restart. That\'s normal.')));

  g.append(step(5, 'Stop this PC\'s address from changing (recommended)',
    p('Your router can hand this PC a different address after a restart, which silently breaks the rule. Look for ', b('DHCP Reservation'), ', ', b('Address Reservation'), ', ', b('Static lease'), ' or ', b('Reserved IP'), ' and reserve ', code(pcIP), mac ? [' for MAC ', code(mac)] : null, '.'),
    p('Same idea for the Xbox, if xChaos ever reports an IP address conflict.')));

  const winFw = [
    li('The first time you create a room, Windows shows ', b('Windows Security Alert'), ' about xChaos. Tick ', b('Private networks'), ' and click ', b('Allow access'), '.'),
    li('Missed it? Open Start, type ', b('Allow an app through Windows Firewall'), ', click ', b('Change settings'), ', find xChaos and tick ', b('Private'), '.'),
    li('Check your home network is Private: Settings › Network & Internet › Ethernet › Network profile type › ', b('Private'), '.'),
  ];
  const macFw = [
    li('If your Mac\'s firewall is on (System Settings › Network › Firewall), macOS asks whether xChaos may accept incoming connections. Click ', b('Allow'), '.'),
    li('Missed it? System Settings › Network › Firewall › Options, find xChaos and set it to ', b('Allow incoming connections'), '.'),
  ];
  g.append(step(6, 'Let xChaos through this computer\'s firewall',
    el('h3', { text: isWin ? 'Windows' : 'Mac' }), el('ul', null, isWin ? winFw : macFw),
    el('details', null, el('summary', { text: isWin ? 'On a Mac instead?' : 'On Windows instead?' }), el('ul', null, isWin ? macFw : winFw))));

  g.append(step(7, 'Test it with a friend',
    p('Text your join code to a friend. When they connect, Overview › Room shows a green check: ', el('i', { text: '"… connected from the internet"' }), '.'),
    p(el('span', { class: 'muted', text: 'You can\'t really test it from your own house: many routers can\'t connect from inside your home to your own internet address, even when everything is set up right.' }))));

  // ---- troubleshooting ----
  g.append(el('section', { class: 'card step' }, el('h2', { text: 'Still not working? Friend stuck on "Connecting…"' }),
    el('ol', { class: 'checklist' },
      li(b('Same code? '), 'If you pressed "New join code", the old one stopped working. Send the new one.'),
      li(b('Is xChaos started on your PC, with Create a room chosen? '), 'The status at the top should say Connected / You own this room.'),
      li(b('UDP? '), 'The rule must be UDP (or Both). TCP alone won\'t work.'),
      li(b('Right PC? '), 'The rule must point to ', code(pcIP), '. If the PC\'s address changed, edit the rule (and do step 5).'),
      li(b('Right port? '), 'Every port box should say ', code(port), '.'),
      li(b('Two routers? '), 'If your internet company\'s box is a modem and a router, and you added your own router behind it, the port must be opened on the company\'s box too (pointing at your router), or the company\'s box set to "bridge mode". xChaos warns about this on Overview › Room when it can tell.'),
      li(b('Shared internet address (CGNAT)? '), 'If your router\'s status page shows an "Internet/WAN IP" starting with 100.64 to 100.127, or one that doesn\'t match your real internet address, your provider shares addresses and incoming connections are impossible. Ask for a public IP, or let someone else create the room.'),
      li(b('VPN? '), 'Turn off any VPN on your PC while your room is open.'),
      li(b('Last resort: '), 'let someone else in the group create the room. Only one person needs a router that cooperates, and xChaos works the same whoever owns the room.'))));
}

load().catch(e => {
  document.getElementById('guide').replaceChildren(el('div', { class: 'alert error' }, el('div', { class: 't', text: 'Couldn\'t load your details' }), el('div', { class: 'd', text: String(e) })));
});
