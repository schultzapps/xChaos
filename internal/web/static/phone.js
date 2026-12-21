// The phone page: paste a join code, and the PC that showed the QR code
// joins that room. The key from the QR link (after the #) goes with every
// request; nothing else here can change the PC's settings.
'use strict';
(function () {
  const key = new URLSearchParams(location.hash.slice(1)).get('k') || '';
  history.replaceState(null, '', '/'); // keep the key out of the address bar
  const $ = s => document.querySelector(s);
  const input = $('#code'), msg = $('#msg'), btn = $('#join'), hint = msg.textContent;

  async function post(path, code) {
    const r = await fetch(path, { method: 'POST', headers: { 'Content-Type': 'application/json', 'X-Key': key }, body: JSON.stringify({ code }) });
    const text = await r.text();
    let body;
    try { body = JSON.parse(text); } catch (_) { body = { error: text.trim() }; }
    if (!r.ok) throw new Error(body.error || 'Something went wrong.');
    return body;
  }
  function say(text, cls) { msg.textContent = text; msg.className = cls; }

  let timer, good = false;
  input.addEventListener('input', () => {
    clearTimeout(timer);
    good = false;
    btn.disabled = true;
    const code = input.value.trim();
    if (!code) { say(hint, 'muted'); return; }
    timer = setTimeout(async () => {
      try {
        const r = await post('/check', code);
        if (input.value.trim() !== code) return;
        good = r.ok;
        btn.disabled = !good;
        say(r.ok ? '✓ Code looks right' : r.error.charAt(0).toUpperCase() + r.error.slice(1), r.ok ? 'good' : 'bad');
      } catch (e) { say(e.message, 'bad'); }
    }, 300);
  });

  $('#form').addEventListener('submit', async e => {
    e.preventDefault();
    if (!good) return;
    btn.disabled = true;
    btn.textContent = 'Joining…';
    try {
      const r = await post('/join', input.value.trim());
      $('#form').hidden = true;
      const done = $('#done');
      done.hidden = false;
      done.textContent = r.ok ? 'Done. Your PC is joining the room; you can put your phone away.'
        : 'The code is saved on your PC, but xChaos couldn\'t start: ' + r.result.replace(/^saved, but couldn't start: /, '');
      done.className = r.ok ? 'done good' : 'done bad';
    } catch (err) {
      say(err.message, 'bad');
      btn.textContent = 'Join on my PC';
      btn.disabled = false;
    }
  });

  if (!key) say('This page needs the QR code from xChaos. Scan it again.', 'bad');
})();
