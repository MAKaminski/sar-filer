const { default: puppeteer } = await import(process.env.PUPPETEER || 'puppeteer');
import fs from 'node:fs';
const DIR = process.argv[2]; const CARDS = process.argv[3];
const dur = JSON.parse(fs.readFileSync(DIR + '/durations.json'));
const sleep = ms => new Promise(r => setTimeout(r, ms));
const browser = await puppeteer.launch({ executablePath: process.env.CHROME || undefined, headless: true,
  args: ['--window-size=1440,810', '--hide-scrollbars', '--force-color-profile=srgb'], defaultViewport: { width: 1440, height: 810, deviceScaleFactor: 1 } });
const page = await browser.newPage();
await page.evaluateOnNewDocument(() => {
  const add = () => {
    if (document.getElementById('__cur')) return;
    const c = document.createElement('div'); c.id = '__cur';
    c.innerHTML = '<svg width="26" height="26" viewBox="0 0 24 24"><path d="M4 2l15 9.5-6.6 1.3L16 20l-3 1.4-3.6-7.2L4 18.6z" fill="#111" stroke="#fff" stroke-width="1.4" stroke-linejoin="round"/></svg>';
    Object.assign(c.style, { position: 'fixed', left: '0', top: '0', zIndex: 2147483647, pointerEvents: 'none', transform: `translate(${window.__cx ?? 720}px,${window.__cy ?? 640}px)`, transition: 'transform .75s cubic-bezier(.4,0,.2,1)' });
    document.documentElement.appendChild(c);
  };
  window.__move = (x, y) => { add(); window.__cx = x; window.__cy = y; document.getElementById('__cur').style.transform = `translate(${x - 4}px,${y - 2}px)`; };
  window.__ripple = (x, y) => { const r = document.createElement('div'); Object.assign(r.style, { position: 'fixed', left: x - 18 + 'px', top: y - 18 + 'px', width: '36px', height: '36px', borderRadius: '50%', border: '3px solid #0d7680', zIndex: 2147483646, pointerEvents: 'none', transition: 'all .5s ease-out', opacity: '1' }); document.documentElement.appendChild(r); requestAnimationFrame(() => { r.style.transform = 'scale(1.8)'; r.style.opacity = '0'; }); setTimeout(() => r.parentNode && r.parentNode.removeChild(r), 600); };
  document.addEventListener('DOMContentLoaded', add);
});
const center = async sel => {
  const h = typeof sel === 'string' ? await page.waitForSelector(sel, { visible: true, timeout: 15000 }) : sel;
  await h.evaluate(e => e.scrollIntoView({ block: 'center', behavior: 'smooth' })); await sleep(500);
  const b = await h.boundingBox(); return { x: b.x + Math.min(b.width / 2, 60), y: b.y + b.height / 2 };
};
const moveTo = async sel => { const p = await center(sel); await page.evaluate((x, y) => window.__move(x, y), p.x, p.y); await page.mouse.move(p.x, p.y, { steps: 8 }); await sleep(800); return p; };
const click = async sel => { const p = await moveTo(sel); await page.evaluate((x, y) => window.__ripple(x, y), p.x, p.y); await page.mouse.click(p.x, p.y); await sleep(350); return p; };
const byText = async (sel, text) => {
  await page.waitForFunction((s, t) => [...document.querySelectorAll(s)].some(e => e.textContent.includes(t)), { timeout: 15000 }, sel, text);
  return (await page.evaluateHandle((s, t) => [...document.querySelectorAll(s)].find(e => e.textContent.includes(t)), sel, text)).asElement();
};

fs.mkdirSync(DIR + '/cap', { recursive: true });
const cdp = await page.createCDPSession(); const frames = []; let fi = 0, recording = true, paused = false, inflight = null;
const loop = (async () => { while (recording) { if (paused) { await sleep(10); continue; } try { const t = Date.now() / 1000; inflight = page.screenshot({ type: 'jpeg', quality: 90, optimizeForSpeed: true, encoding: 'base64' }); const data = await inflight;
  const name = `cap/${String(fi++).padStart(6, '0')}.jpg`; fs.writeFileSync(DIR + '/' + name, Buffer.from(data, 'base64')); frames.push({ name, ts: t, w: 1440, h: 810 }); } catch (e) { await sleep(20); } } })();
await sleep(300);
const t0wall = Date.now() / 1000;
const t0 = performance.now(); const now = () => (performance.now() - t0) / 1000;
const marks = []; let audioEnd = 0;
const waitAudio = async (pad = 0.4) => { const w = audioEnd + pad - now(); if (w > 0) await sleep(w * 1000); };
const say = async key => { await waitAudio(); const s = now(); marks.push({ key, start: s }); audioEnd = s + dur[key]; };
const at = async sec => { const w = marks[marks.length - 1].start + sec - now(); if (w > 0) await sleep(w * 1000); };
const go = async url => { paused = true; await (inflight || Promise.resolve()).catch(() => {}); await page.goto(url); await sleep(150); paused = false; };
const card = async (name, key) => { await go(`file://${CARDS}?${name}`); await sleep(200); await say(key); await waitAudio(0.8); };
const login = async email => { await page.waitForSelector('input[name=email]'); await click('input[name=email]'); await page.type('input[name=email]', email, { delay: 70 }); await sleep(300); await click('#loginf button[type=submit]'); await page.waitForSelector('.top'); await sleep(600); };
const row = caseId => byText('tr[data-href]', caseId);

try {
  await card('problem', '01_problem');
  await card('who', '02_who');
  await card('how', '03_how');

  await go('http://localhost:8080/login'); await sleep(400);
  await say('04_login'); await at(2.5); await login('a.rivera@examplecb.com');
  await say('05_queue'); await at(4); await moveTo(await row('C-0988')); await at(9.5); await moveTo(await row('C-1042'));
  await waitAudio(0.2); await click(await row('C-1042')); await page.waitForSelector('#fields'); await sleep(500);
  await say('06_draft'); await at(2); await moveTo('#fields .grp'); await at(8); await moveTo(await byText('.panel h4', 'Evidence')); await at(13); await moveTo('#send');
  await say('07_confirm'); await at(1); await moveTo('[data-confirm="activity.amount"]'); await at(dur['07_confirm'] - 0.8); await click('[data-confirm="activity.amount"]'); await sleep(1200);
  await say('08_send_fail'); await click('#send'); await sleep(1800);
  const dob = '[data-path="subjects[0].dob"]';
  await say('09_refused'); await at(3); await moveTo(dob);
  await say('10_dob'); await click(dob); await page.evaluate(s => { const e = document.querySelector(s); e.value = '1984-06-02'; e.dispatchEvent(new Event('input', { bubbles: true })); }, dob); await sleep(900); await click('#send'); await page.waitForFunction(() => location.pathname === '/queue'); await sleep(500);
  await say('11_sent'); await at(5); await moveTo(await row('C-1042'));
  await say('12_officer'); await at(2.5); await click('#logout'); await at(6.2); await login('m.chen@examplecb.com');
  await waitAudio(0.3); await click(await row('C-1042')); await page.waitForSelector('#attest'); await sleep(500);
  await say('13_review'); await at(2); await moveTo('.panel'); await at(7.5); await moveTo(await byText('a.btn', 'View the exact file'));
  await say('14_file'); await at(1); await click('#attest'); await at(3.6); await click('#file'); await page.waitForSelector('dialog[open] button[type=submit]'); await sleep(900); await click('dialog[open] button[type=submit]'); await page.waitForFunction(() => location.pathname.startsWith('/filings/')); await sleep(600);
  await say('15_sent'); await at(4); await moveTo('.panel');
  await say('16_receipt'); await at(dur['16_receipt'] - 1.6); await moveTo('#pollnow'); await waitAudio(0.1); await click('#pollnow'); await sleep(2000);
  await say('17_accepted'); await at(2.5); await moveTo(await byText('.chip', 'Accepted'));
  await say('18_audit'); await at(0.8); await click(await byText('a.btn', 'Audit trail')); await page.waitForSelector('#exp'); await at(7); await moveTo(await byText('.chip', 'Hash chain')); await at(13); await page.evaluate(() => window.scrollBy({ top: 260, behavior: 'smooth' })); await sleep(1500); await page.evaluate(() => window.scrollTo({ top: 0, behavior: 'smooth' }));
  await say('19_palette'); await at(2.6); await page.keyboard.down('Meta'); await page.keyboard.press('k'); await page.keyboard.up('Meta'); await sleep(900); await page.keyboard.type('draft', { delay: 140 }); await waitAudio(0.6); await page.keyboard.press('Escape'); await sleep(400);
  await say('20_admin'); await click('#logout'); await login('j.ortiz@examplecb.com'); await click(await byText('.top nav a', 'Settings')); await page.waitForSelector('.tbl'); await waitAudio(0.2);
  await say('21_tests'); await at(1); await click(await byText('a.btn', 'Continue setup')); await page.waitForSelector('#sendtest'); await sleep(600); await at(4.5); await click('#sendtest'); await page.waitForFunction(() => /25 of 25/.test(document.body.innerText), { timeout: 20000 }); await sleep(300); await moveTo('#tfline');
  await card('outro', '22_outro'); await sleep(1500);
} catch (e) { console.error('FAILED after', marks.at(-1)?.key, e.message); await page.screenshot({ path: DIR + '/fail.png' }); }
const total = now();
await sleep(500); recording = false; await loop; await browser.close();
fs.writeFileSync(DIR + '/frames.json', JSON.stringify({ t0wall, total, frames }));
fs.writeFileSync(DIR + '/marks.json', JSON.stringify({ marks, total }, null, 1));
console.log('done', total.toFixed(1), 's,', marks.length, 'marks');
