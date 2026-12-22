/* SAR Filing — single-page front-end over /v1.
   Screens, routes, buttons and shortcuts follow the blueprint's prototype and
   the command registry (GET /v1/commands feeds the ⌘K palette). No framework. */
'use strict';

// ---------- helpers ----------
const $ = (s, r = document) => r.querySelector(s);
const esc = s => String(s ?? '').replace(/[&<>"']/g, c => ({'&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;'}[c]));
const app = $('#app');
const money = v => (v === undefined || v === null || v === '') ? '—' : (isNaN(+v) ? esc(v) : '$' + Number(v).toLocaleString('en-US'));
const fmtTime = iso => { if (!iso) return '—'; const d = new Date(iso); if (isNaN(d)) return esc(iso); return d.toISOString().slice(0, 19).replace('T', ' ') + ' UTC'; };
const fmtDate = iso => iso ? String(iso).slice(0, 10) : '—';
const short = h => h ? h.slice(0, 4) + '…' + h.slice(-4) : '—';
const who = id => (id || '').replace(/^user:/, '');
const sleep = ms => new Promise(r => setTimeout(r, ms));

function toast(msg, bad) {
  const t = $('#toast'); t.textContent = msg; t.className = 'show' + (bad ? ' bad' : '');
  clearTimeout(toast.t); toast.t = setTimeout(() => t.className = '', bad ? 6000 : 3200);
}

// Icon states from the blueprint: draft · ready · filed · rejected.
function icon(state, size) {
  const c = {draft: '#8a939d', ready: '#0d7680', filed: '#1f7a3a', rejected: '#990f3d'}[state] || '#8a939d';
  const badge = {
    filed: '<circle cx="49" cy="49" r="12" fill="#1f7a3a" stroke="#fff" stroke-width="3"/><path d="M43 49l4 4 8-8" stroke="#fff" stroke-width="3" fill="none" stroke-linecap="round" stroke-linejoin="round"/>',
    rejected: '<circle cx="49" cy="49" r="12" fill="#990f3d" stroke="#fff" stroke-width="3"/><path d="M49 43v7M49 54v.5" stroke="#fff" stroke-width="3" stroke-linecap="round"/>'
  }[state] || '';
  return `<svg width="${size}" height="${size}" viewBox="0 0 64 64" role="img" aria-label="SAR ${state}"><rect x="2" y="2" width="60" height="60" rx="15" fill="${c}"/><path d="M19 13h18l9 9v29H19z" fill="#fff"/><path d="M37 13v9h9" fill="#dfe4e8"/><path d="M24 30h14M24 36h10" stroke="${c}" stroke-width="3" stroke-linecap="round"/><path d="M32.5 50V41m0 0l-5 5m5-5l5 5" stroke="${c}" stroke-width="3.2" fill="none" stroke-linecap="round" stroke-linejoin="round"/>${badge}</svg>`;
}
const iconFor = s => ({draft: 'draft', ready: 'ready', approved: 'ready', transmitted: 'ready', accepted: 'filed', rejected: 'rejected'}[s] || 'draft');

function statusChip(f) {
  const r = f.readiness || {};
  switch (f.status) {
    case 'draft': return `<span class="chip"><span class="dot warn"></span>Draft · ${r.confirmed} of ${r.required}</span>`;
    case 'ready': return `<span class="chip"><span class="dot info"></span>Awaiting approval</span>`;
    case 'approved': return `<span class="chip"><span class="dot info"></span>Approved · sending</span>`;
    case 'transmitted': return `<span class="chip"><span class="dot info"></span>Sent · awaiting receipt</span>`;
    case 'accepted': return `<span class="chip"><span class="dot ok"></span>Accepted</span>`;
    case 'rejected': return `<span class="chip"><span class="dot bad"></span>Rejected${f.rejectErrors ? ' · ' + f.rejectErrors + ' error' + (f.rejectErrors > 1 ? 's' : '') : ''}</span>`;
  }
  return `<span class="chip">${esc(f.status)}</span>`;
}

// ---------- API ----------
class ApiError extends Error { constructor(status, body) { super((body && body.error) || ('HTTP ' + status)); this.status = status; this.body = body; } }
async function api(method, path, body, opts = {}) {
  const init = {method, headers: {}, credentials: 'same-origin'};
  if (body instanceof FormData) init.body = body;
  else if (body !== undefined) { init.headers['Content-Type'] = 'application/json'; init.body = JSON.stringify(body); }
  Object.assign(init.headers, opts.headers || {});
  const res = await fetch(path, init);
  if (res.status === 401 && path !== '/v1/session') { S.me = null; nav('/login', true); throw new ApiError(401, {error: 'signed out'}); }
  if (opts.raw) return res;
  const text = await res.text();
  let data = null; try { data = text ? JSON.parse(text) : null; } catch { data = {error: text}; }
  if (!res.ok) throw new ApiError(res.status, data);
  return data;
}

// ---------- state & routing ----------
const S = {me: null, schema: null, commands: null, route: null, params: {}, q: {}};
const roles = () => (S.me && S.me.roles) || [];
const has = r => roles().includes(r);

const ROUTES = [
  ['/login', 'login'], ['/cases/import', 'caseImport'], ['/cases/:id', 'caseDetail'], ['/cases', 'cases'], ['/queue', 'queue'], ['/drafts/:id/approve', 'approve'], ['/drafts/:id', 'draft'],
  ['/filings/:id', 'receipt'], ['/filings', 'filings'], ['/audit', 'audit'], ['/settings/banks/new', 'wizard'], ['/settings/banks', 'banks']
];
const NAV_OF = {cases: 'cases', caseDetail: 'cases', caseImport: 'cases', queue: 'queue', draft: 'queue', approve: 'queue', receipt: 'filings', filings: 'filings', audit: 'audit', banks: 'banks', wizard: 'banks'};

function match(path) {
  for (const [pat, name] of ROUTES) {
    const keys = []; const re = new RegExp('^' + pat.replace(/:(\w+)/g, (_, k) => { keys.push(k); return '([^/]+)'; }) + '/?$');
    const m = path.match(re); if (m) { const params = {}; keys.forEach((k, i) => params[k] = decodeURIComponent(m[i + 1])); return {name, params}; }
  }
  return null;
}
function nav(url, replace) { history[replace ? 'replaceState' : 'pushState'](null, '', url); route(); }
window.addEventListener('popstate', route);
document.addEventListener('click', e => {
  const a = e.target.closest('a[href^="/"]'); if (!a || a.target === '_blank' || a.hasAttribute('download') || e.metaKey || e.ctrlKey) return;
  if (a.getAttribute('href').startsWith('/v1/')) return;
  e.preventDefault(); nav(a.getAttribute('href'));
});

async function route() {
  const m = match(location.pathname);
  S.q = Object.fromEntries(new URLSearchParams(location.search));
  if (!m) { nav('/cases', true); return; }
  if (m.name !== 'login' && !S.me) {
    try { S.me = await api('GET', '/v1/session'); } catch { S.me = null; nav('/login', true); return; }
  }
  if (m.name === 'login' && S.me) { nav('/cases', true); return; }
  S.route = m.name; S.params = m.params;
  window.scrollTo(0, 0);
  try { await VIEWS[m.name](); } catch (err) { if (err.status === 401) return; app.innerHTML = topBar() + `<div class="scr"><div class="err">${esc(err.message)}</div></div>`; }
}

// ---------- chrome ----------
function topBar() {
  const on = NAV_OF[S.route];
  const me = S.me || {};
  const banks = (me.banks || []).map(b => `<option value="${esc(b.id)}" ${b.id === me.bank ? 'selected' : ''}>${esc(b.legal_name)}</option>`).join('');
  const demo = me.demo ? `<div class="demobar" role="note"><b>Public demo.</b> Invented data only: never enter real customer or SAR information. Reports go to a built-in FinCEN simulator, never to FinCEN. Everything resets daily at 08:00 UTC. <a href="https://github.com/MAKaminski/sar-filer">Run your own copy</a></div>` : '';
  return demo + `<div class="top"><a class="brand" href="/cases">${icon('ready', 24)} SAR Filing</a><nav>${[['cases', 'Cases'], ['queue', 'Drafts'], ['filings', 'Filings'], ['audit', 'Audit'], ['banks', 'Settings']].map(([k, l]) => `<a href="/${k === 'banks' ? 'settings/banks' : k}" class="${on === k ? 'on' : ''}">${l}</a>`).join('')}<a href="/docs/api" target="_blank" rel="noopener" title="API reference (OpenAPI)">API ↗</a><a href="/docs/mcp" target="_blank" rel="noopener" title="Connect an AI agent (MCP)">MCP ↗</a></nav><span class="sp"></span>
  <span class="who">${(me.banks || []).length > 1 ? `<select id="bankpick" aria-label="Bank">${banks}</select>` : `<b>${esc(me.bank_name || '')}</b>`} · ${esc(who(me.user))} <span class="roles">${esc(roles().join(', ') || 'no role')}</span><span class="chip" title="Transport">${esc(me.environment || '')} · ${esc(me.transport || '')}</span><button id="palbtn" title="Command palette"><span class="kbd">⌘K</span></button><button id="logout">Sign out</button></span></div>`;
}
function wire() {
  const bp = $('#bankpick'); if (bp) bp.onchange = async () => { try { await api('POST', '/v1/session', {email: who(S.me.user), bank_id: bp.value}); S.me = null; route(); } catch (e) { toast(e.message, true); } };
  const lo = $('#logout'); if (lo) lo.onclick = async () => { await api('DELETE', '/v1/session').catch(() => {}); S.me = null; nav('/login'); };
  const pb = $('#palbtn'); if (pb) pb.onclick = openPalette;
}
const screen = inner => { app.innerHTML = topBar() + `<div class="scr">${inner}</div>`; wire(); };
const loading = (title) => screen(`<div class="row"><span class="h1">${esc(title)}</span></div><div class="panel"><div class="skel" style="width:40%"></div><br><div class="skel"></div><br><div class="skel" style="width:70%"></div></div>`);
const errorPanel = (e, retry) => `<div class="err">${esc(e.message)}${retry ? ` <button class="btn sm" onclick="route()">Retry</button>` : ''}</div>`;

function busy(btn, fn) {
  return async (...a) => { if (!btn || btn.classList.contains('busy')) return; btn.classList.add('busy'); const t = btn.textContent; btn.textContent = 'Working…'; try { await fn(...a); } catch (e) { toast(e.message, true); } finally { btn.classList.remove('busy'); btn.textContent = t; } };
}

// Modal dialog: returns a Promise of the form values or null.
function dialog(title, bodyHTML, okLabel = 'OK', danger = false) {
  return new Promise(resolve => {
    const d = document.createElement('dialog');
    d.innerHTML = `<form method="dialog" class="body"><h3>${esc(title)}</h3>${bodyHTML}<div class="row" style="justify-content:flex-end"><button type="button" class="btn" value="cancel">Cancel</button><button type="submit" class="btn ${danger ? 'go' : 'pri'}">${esc(okLabel)}</button></div></form>`;
    document.body.appendChild(d);
    d.querySelector('[value=cancel]').onclick = () => { d.close(); resolve(null); };
    d.querySelector('form').onsubmit = e => { e.preventDefault(); const fd = new FormData(e.target); const out = {}; for (const [k, v] of fd.entries()) out[k] = v; d.close(); resolve(out); };
    d.addEventListener('close', () => { d.remove(); resolve(null); });
    d.showModal();
    const first = d.querySelector('input,select,textarea'); if (first) first.focus();
  });
}

// ---------- schema ----------
async function schema() { if (!S.schema) S.schema = await api('GET', '/v1/fields'); return S.schema; }
const CAT_FALLBACK = {structuring: 'Structuring', fraud: 'Fraud', other: 'Other'};

// ---------- case tracker helpers ----------
const STAGE = {new: ['New', ''], investigating: ['Investigating', 'info'], drafting: ['Drafting', 'warn'], no_sar_review: ['No-SAR review', 'warn'], approval: ['Approval', 'info'], filing: ['Filing', 'info'], filed: ['Filed', 'ok'], closed_no_sar: ['Closed, no SAR', ''], rejected: ['Rejected', 'bad']};
const stageChip = s => { const [l, d] = STAGE[s] || [s, '']; return `<span class="chip"><span class="dot ${d}"></span>${esc(l)}</span>`; };
function dueChip(c) {
  if (!c.due_at) return '<span class="mute" title="No detection date yet">no date</span>';
  if (['filed', 'closed_no_sar', 'filing'].includes(c.stage)) return `<span class="mute">${fmtDate(c.due_at)}</span>`;
  const days = Math.ceil((new Date(c.due_at) - Date.now()) / 86400000);
  const cls = days < 0 ? 'red' : days <= 7 ? 'amber' : '';
  const soft = c.detection_confirmed ? '' : '<span class="due soft" title="Counted from the alert date; confirm the detection date">~</span>';
  return `<span class="due ${cls}" title="Due ${fmtDate(c.due_at)}">${soft}${days < 0 ? `${-days}d overdue` : days === 0 ? 'due today' : `${days}d left`}</span>`;
}
const loadingCases = () => screen(`<div class="cases"><div class="rail">${'<div class="skel"></div>'.repeat(8)}</div><div class="panel"><div class="skel" style="width:40%"></div><br><div class="skel"></div><br><div class="skel" style="width:70%"></div></div></div>`);
// RFC 4180 CSV: quoted fields, doubled quotes, CRLF.
function parseCSV(text) {
  const rows = []; let row = [], f = '', q = false;
  for (let i = 0; i < text.length; i++) {
    const c = text[i];
    if (q) { if (c === '"') { if (text[i + 1] === '"') { f += '"'; i++; } else q = false; } else f += c; }
    else if (c === '"') q = true;
    else if (c === ',') { row.push(f); f = ''; }
    else if (c === '\n' || c === '\r') { if (c === '\r' && text[i + 1] === '\n') i++; row.push(f); rows.push(row); row = []; f = ''; }
    else f += c;
  }
  if (f !== '' || row.length) { row.push(f); rows.push(row); }
  return rows.filter(r => r.some(x => x.trim() !== ''));
}

// ---------- screens ----------
// The sample export is written as of 2026-12-22. Move its activity dates (all in
// 2026; dates of birth are older) by the days since, so no alert arrives overdue.
const freshSample = csv => {
  const days = Math.floor((Date.now() - Date.UTC(2026, 11, 22)) / 864e5);
  return csv.replace(/\b2026-\d{2}-\d{2}\b/g, d => new Date(Date.parse(d) + days * 864e5).toISOString().slice(0, 10));
};

const VIEWS = {
  async login() {
    const hint = 'Try a.rivera (analyst), m.chen (BSA officer) or j.ortiz (admin) at examplecb.com';
    app.innerHTML = `<div class="login"><form class="box" id="loginf"><div class="row">${icon('ready', 34)}<b style="font-size:18px">SAR Filing</b></div>
      <label class="fld">Work email<input name="email" type="email" autocomplete="username" required value="${esc(S.q.email || '')}" placeholder="you@yourbank.com"></label>
      <button class="btn pri hot" type="submit">Continue with SSO <span class="kbd">Enter</span></button>
      <div id="lerr"></div>
      <div class="note">Your bank's single sign-on. Roles come from your bank's directory groups (wizard step 3).</div>
      <div class="note" id="devhint" hidden>Development sign-in: ${esc(hint)}.</div>
      <div id="demohint" hidden><div class="demobar in"><b>Public demo.</b> Invented data only. Never enter real customer or SAR information. Reports go to a FinCEN simulator, never to FinCEN. Resets daily.</div>
        <div class="note">Sign in as one of the example bank's staff:</div>
        <div class="row demousers">${[['a.rivera', 'Analyst', 'loads cases, prepares SARs'], ['m.chen', 'BSA officer', 'approves and files'], ['j.ortiz', 'Admin', 'connects banks']].map(([u, r, d]) => `<button type="button" class="btn" data-demo="${u}@examplecb.com"><b>${r}</b><small>${d}</small></button>`).join('')}</div></div></form></div>`;
    fetch('/healthz').then(r => r.json()).then(h => {
      if (!h.demo) { $('#devhint').hidden = false; return; }
      $('#demohint').hidden = false;
      document.querySelectorAll('[data-demo]').forEach(b => b.onclick = () => { $('input[name=email]').value = b.dataset.demo; $('#loginf').requestSubmit(); });
    }).catch(() => {});
    $('#loginf').onsubmit = async e => {
      e.preventDefault(); const btn = e.target.querySelector('button'); btn.classList.add('busy');
      try { await api('POST', '/v1/session', {email: e.target.email.value}); S.me = null; nav('/cases'); }
      catch (err) { $('#lerr').innerHTML = `<div class="err">${esc(err.message)}</div>`; }
      finally { btn.classList.remove('busy'); }
    };
    $('input[name=email]').focus();
  },

  // ---------- Cases: the tracker (backlog → processing → done) ----------
  async cases() {
    const q = S.q;
    let group = q.stage ? '' : (q.group || (has('officer') && !has('analyst') ? 'processing' : has('analyst') ? 'backlog' : 'all'));
    const params = new URLSearchParams({limit: '100'}); if (q.stage) params.set('stage', q.stage); else params.set('group', group);
    if (q.q) params.set('q', q.q); if (q.mine === 'true') params.set('mine', 'true'); if (q.offset) params.set('offset', q.offset);
    loadingCases();
    let d;
    try {
      d = await api('GET', '/v1/cases?' + params);
      // Nobody picked this view and it is empty: show every case instead.
      if (!q.stage && !q.group && !q.q && q.mine !== 'true' && group !== 'all' && !d.total && d.stages.some(s => s.count)) {
        group = q.group = 'all'; params.set('group', group); history.replaceState(null, '', '/cases?group=all');
        d = await api('GET', '/v1/cases?' + params);
      }
    } catch (e) { return screen(`<span class="h1">Cases</span>${errorPanel(e, true)}`); }
    const cnt = Object.fromEntries(d.stages.map(s => [s.key, s.count]));
    const gsum = g => d.stages.filter(s => s.group === g).reduce((a, s) => a + s.count, 0);
    const link = (o) => { const p = new URLSearchParams(); for (const [k, v] of Object.entries({...o, q: q.q, mine: q.mine})) if (v) p.set(k, v); return '/cases' + (p.toString() ? '?' + p : ''); };
    const item = (key, label, n, href, on, cls = '') => `<a href="${href}" class="${on ? 'on' : ''} ${cls}"><span>${esc(label)}</span><b>${n}</b></a>`;
    const groups = [['backlog', 'Backlog', 'Not started: triage, assign, decide'], ['processing', 'Processing', 'A SAR or a no-SAR decision in flight'], ['done', 'Done', 'Filed with FinCEN, or closed with a reason']];
    const totalAll = d.stages.reduce((a, s) => a + s.count, 0);
    const rail = `<aside class="rail" aria-label="Case stages">${item('all', 'All cases', totalAll, link({group: 'all'}), !q.stage && group === 'all')}
      ${groups.map(([g, label, hint]) => `<div class="rg"><a href="${link({group: g})}" class="gh ${!q.stage && group === g ? 'on' : ''}" title="${esc(hint)}"><span>${label}</span><b>${gsum(g)}</b></a>${d.stages.filter(s => s.group === g).map(s => item(s.key, s.label, s.count, link({stage: s.key}), q.stage === s.key, 'sub')).join('')}</div>`).join('')}
      <div class="rg"><span class="gh att">Needs attention</span>${item('att', 'Overdue', d.overdue, link({group: 'attention'}), group === 'attention', 'sub' + (d.overdue ? ' red' : ''))}${item('rej', 'Rejected by FinCEN', cnt.rejected || 0, link({stage: 'rejected'}), q.stage === 'rejected', 'sub' + (cnt.rejected ? ' red' : ''))}${item('rv', 'Continuing review due', d.review_due, link({group: 'attention'}), false, 'sub')}</div>
      <div class="note" style="padding:8px 4px">A case moves on its own: assigning it starts <i>Investigating</i>, starting a SAR moves it to <i>Drafting</i>, FinCEN's receipt moves it to <i>Filed</i>.</div></aside>`;
    const title = q.stage ? (d.stages.find(s => s.key === q.stage) || {label: q.stage}).label : group === 'attention' ? 'Needs attention' : group === 'all' ? 'All cases' : groups.find(g => g[0] === group)[1];
    const rows = d.cases.map(c => `<tr class="click" data-href="/cases/${c.id}" tabindex="0"><td><b>${esc(c.case_id)}</b>${c.priority === 'high' ? ' <span class="pri-h" title="High priority">▲</span>' : ''}</td><td>${esc(c.subject || '—')}</td><td class="trunc">${esc((c.category || '—'))}</td><td class="num">${money(c.amount)}</td><td>${dueChip(c)}</td><td>${c.assignee ? esc(c.assignee) : '<span class="mute">unassigned</span>'}</td><td>${stageChip(c.stage)}</td><td class="mute">${esc(c.source.replace(/^import:/, '').replace(/^connector:/, '⇄ '))}</td></tr>`).join('');
    const off = +(q.offset || 0), more = off + d.cases.length < d.total;
    const empty = totalAll === 0
      ? `<div class="empty"><b>No cases yet</b><span>Load your alert or case export (CSV or JSON), or connect your monitoring system so cases arrive on their own.</span>${has('analyst') ? '<a class="btn pri" href="/cases/import">Import cases</a>' : ''}</div>`
      : `<div class="empty"><b>Nothing here</b><span>${q.q ? `No case matches “${esc(q.q)}”.` : 'No cases in this stage.'}</span></div>`;
    screen(`<div class="cases"><div>${rail}</div><div style="display:grid;gap:12px;align-content:start;min-width:0">
      <div class="row"><span class="h1">${esc(title)}</span><span class="chip">${d.total}</span>${d.overdue ? `<a class="chip red" href="${link({group: 'attention'})}"><span class="dot bad"></span>${d.overdue} overdue</a>` : ''}<span class="grow"></span>
        <input class="search" id="cq" placeholder="Search case, subject, type, source" value="${esc(q.q || '')}" aria-label="Search cases"><label class="check" style="font-size:13px;align-items:center"><input type="checkbox" id="mine" ${q.mine === 'true' ? 'checked' : ''}> Mine</label>
        <a class="btn" href="/v1/cases?${params.toString().replace(/limit=\d+&?/, '')}&format=csv" download title="Download this view as CSV (recorded in the audit log)">Export CSV</a>${has('analyst') || has('admin') ? '<a class="btn pri" href="/cases/import">Import <span class="kbd">I</span></a>' : ''}</div>
      <div class="panel flush">${d.cases.length ? `<table class="tbl"><thead><tr><th>Case</th><th>Subject</th><th>Type</th><th class="num">Amount</th><th>Due</th><th>Assignee</th><th>Stage</th><th>Source</th></tr></thead><tbody>${rows}</tbody></table>` : empty}</div>
      ${d.total > d.cases.length ? `<div class="row"><span class="note">${off + 1}–${off + d.cases.length} of ${d.total}</span><span class="grow"></span>${off ? `<a class="btn sm" href="${link({...(q.stage ? {stage: q.stage} : {group}), offset: Math.max(0, off - 100) || ''})}">← Previous</a>` : ''}${more ? `<a class="btn sm" href="${link({...(q.stage ? {stage: q.stage} : {group}), offset: off + 100})}">Next →</a>` : ''}</div>` : ''}
      <div class="note">Due dates: 30 days from detection, 60 if no suspect is identified. <span class="due soft">~</span> marks a date counted from the alert date until someone confirms when the activity was detected.</div></div></div>`);
    app.querySelectorAll('tr[data-href]').forEach(tr => { tr.onclick = () => nav(tr.dataset.href); tr.onkeydown = e => { if (e.key === 'Enter') nav(tr.dataset.href); }; });
    const go = o => nav(link({...(q.stage ? {stage: q.stage} : {group: q.group}), ...o}));
    $('#cq').onkeydown = e => { if (e.key === 'Enter') { S.q.q = e.target.value; go({q: e.target.value}); } if (e.key === 'Escape') e.target.blur(); };
    $('#mine').onchange = e => { const p = new URLSearchParams(location.search); e.target.checked ? p.set('mine', 'true') : p.delete('mine'); p.delete('offset'); nav('/cases?' + p); };
    keys({i: () => nav('/cases/import'), '/': () => $('#cq').focus(), m: () => $('#mine').click()});
  },

  async caseDetail() {
    const id = S.params.id; loading('Case');
    let d; try { d = await api('GET', `/v1/cases/${id}`); } catch (e) { return screen(`<a class="btn" href="/cases">← Cases</a>${errorPanel(e, true)}`); }
    const c = d.case, vals = (c.data && c.data.values) || {}, raw = (c.data && c.data.raw) || null;
    const open = ['new', 'investigating'].includes(c.stage), analyst = has('analyst'), officer = has('officer');
    const meUser = who(S.me.user);
    const acts = [];
    if (open && analyst && c.assignee !== meUser) acts.push(`<button class="btn" id="assign">Assign to me <span class="kbd">A</span></button>`);
    if (open && analyst) acts.push(`<button class="btn" id="nosar">Close, no SAR</button><button class="btn pri hot" id="start">Start SAR <span class="kbd">S</span></button>`);
    if (c.stage === 'no_sar_review' && officer) acts.push(`<button class="btn" id="sendback">Send back</button><button class="btn go" id="approve">Approve: close with no SAR</button>`);
    if (c.stage === 'closed_no_sar' && (analyst || officer)) acts.push(`<button class="btn" id="reopen">Reopen</button>`);
    if (c.stage === 'filed' && analyst) acts.push(`<button class="btn pri" id="continuing">Start continuing-activity SAR</button>`);
    if (['drafting', 'approval'].includes(c.stage) && c.filing_id) acts.push(`<a class="btn pri" href="/drafts/${c.filing_id}${c.stage === 'approval' && officer ? '/approve' : ''}">Open the ${c.stage === 'approval' ? 'approval' : 'draft'}</a>`);
    const labels = Object.fromEntries(d.targets.map(t => [t.key, t.label]));
    const shown = d.targets.filter(t => vals[t.key] !== undefined && t.key !== 'case_id').map(t => `<div class="kv"><span>${esc(t.label)}</span><span>${t.kind === 'amount' && t.key === 'amount' ? money(vals[t.key]) : esc(vals[t.key] === true ? 'Business' : vals[t.key] === false && t.key === 'subject_type' ? 'Individual' : vals[t.key])}</span></div>`).join('');
    const detect = `<div class="kv"><span>Date detected</span><span>${c.detected_at ? fmtDate(c.detected_at) : '—'} ${c.detection_confirmed ? '<span class="chip"><span class="dot ok"></span>confirmed</span>' : c.detected_at ? '<span class="chip"><span class="dot warn"></span>from alert date</span>' : ''} ${open && analyst ? `<button class="btn sm" id="setdet">${c.detected_at && !c.detection_confirmed ? 'Confirm or change' : 'Set'}</button>` : ''}</span></div>
      <div class="kv"><span>Suspect identified</span><span>${c.suspect_known ? 'Yes · 30-day deadline' : 'No · 60-day deadline'}</span></div>
      <div class="kv"><span>Priority</span><span>${open && analyst ? `<select id="prio">${['high', 'normal', 'low'].map(p => `<option ${p === c.priority ? 'selected' : ''}>${p}</option>`).join('')}</select>` : esc(c.priority)}</span></div>
      <div class="kv"><span>Assignee</span><span>${esc(c.assignee || 'unassigned')}</span></div>
      <div class="kv"><span>Source</span><span><code>${esc(c.source)}</code>${c.data && c.data.file ? ` · ${esc(c.data.file)} row ${esc(c.data.row)}` : ''}</span></div>`;
    const decision = c.decision_reason ? `<div class="panel"><h4>${c.stage === 'no_sar_review' ? 'No-SAR decision · waiting for an officer' : 'No-SAR decision'}</h4><p style="margin:0 0 6px;white-space:pre-wrap">${esc(c.decision_reason)}</p><div class="note">Proposed by ${esc(who(c.proposed_by))}${c.decided_by ? ` · approved by ${esc(who(c.decided_by))} on ${fmtTime(c.decided_at)}` : ''}</div></div>` : '';
    const filings = d.filings.map(f => `<a class="frow" href="${['accepted', 'rejected', 'transmitted'].includes(f.status) ? '/filings/' : '/drafts/'}${f.id}">${icon(iconFor(f.status), 20)}<span>${esc({initial: 'Initial', continuing: 'Continuing', correct: 'Correction'}[f.type] || f.type)}${f.bsa_id ? ` · BSA ID <code>${esc(f.bsa_id)}</code>` : ''}</span>${statusChip(f)}</a>`).join('') || '<div class="note">No SAR started yet.</div>';
    const tl = d.events.slice(0, 40).map(e => `<li><time>${fmtTime(e.at)}</time><span class="dot ${/rejected|closed/.test(e.action) ? 'warn' : /accepted|ack.received/.test(e.action) ? 'ok' : 'info'}"></span><span><b>${esc(e.action)}</b> · ${esc(who(e.actor))}${e.detail && e.detail.reason ? ` · “${esc(e.detail.reason)}”` : ''}${e.detail && e.detail.note ? ` · “${esc(e.detail.note)}”` : ''}${e.detail && e.detail.changed && Array.isArray(e.detail.changed) ? ` · ${esc(e.detail.changed.join(', '))}` : ''}</span></li>`).join('');
    screen(`<div class="row"><a class="btn" href="/cases">← Cases</a><span class="h1">Case ${esc(c.case_id)}</span>${stageChip(c.stage)}${dueChip(c)}${c.priority === 'high' ? '<span class="chip"><span class="pri-h">▲</span> High priority</span>' : ''}<span class="grow"></span>${acts.join('')}</div>
      ${c.stage === 'no_sar_review' && !officer ? '<div class="banner">Waiting for an officer to approve the no-SAR decision. Until then the case cannot be filed or closed.</div>' : ''}
      ${c.review_due ? '<div class="banner warn">Continuing-activity review is due: if the activity continues, file a continuing SAR within 120 days of the last one.</div>' : ''}
      <div class="two"><div style="display:grid;gap:14px;align-content:start"><div class="panel"><h4>Subject and activity <span class="note">· from the import; a SAR started here is prefilled with these, unconfirmed, for you to confirm</span></h4><div class="kv"><span>Subject</span><span><b>${esc(c.subject || '—')}</b></span></div><div class="kv"><span>Activity type</span><span>${esc(c.category || '—')}</span></div>${shown || '<div class="note">No mapped values.</div>'}</div>
        ${raw ? `<details class="panel ev"><summary>Source row as received (${Object.keys(raw).length} columns)</summary><table class="tbl" style="margin-top:8px">${Object.entries(raw).map(([k, v]) => `<tr><td class="mute">${esc(k)}</td><td>${esc(v)}</td></tr>`).join('')}</table></details>` : ''}</div>
      <div style="display:grid;gap:14px;align-content:start"><div class="panel"><h4>Deadline and ownership</h4>${detect}</div>${decision}<div class="panel"><h4>SARs on this case</h4><div style="display:grid;gap:6px">${filings}</div></div><div class="panel"><h4>Timeline</h4>${tl ? `<ul class="tl">${tl}</ul>` : '<div class="note">No events.</div>'}</div></div></div>`);
    const patch = async body => { await api('PATCH', `/v1/cases/${id}`, body); toast('Saved'); route(); };
    const on = (sel, fn) => { const el = $(sel); if (el) el.onclick = busy(el, fn); };
    on('#assign', () => patch({assignee: meUser}));
    on('#start', async () => { const f = await api('POST', `/v1/cases/${id}/sar`, {type: 'initial'}); toast('Draft created and prefilled from the case'); nav(`/drafts/${f.id}`); });
    on('#continuing', async () => { const f = await api('POST', `/v1/cases/${id}/sar`, {type: 'continuing'}); toast('Continuing-activity draft created'); nav(`/drafts/${f.id}`); });
    on('#nosar', async () => { const v = await dialog('Close with no SAR', `<p class="note" style="margin:0">Record why this activity is not reportable. An officer approves it; examiners read it.</p><label class="fld">Reason<textarea name="reason" required minlength="10" rows="4" placeholder="What you reviewed and why it is not suspicious"></textarea></label>`, 'Send to an officer'); if (!v) return; await api('POST', `/v1/cases/${id}/no-sar`, {reason: v.reason}); toast('Sent to an officer'); route(); });
    on('#approve', async () => { const v = await dialog('Approve: close with no SAR', `<p style="margin:0">The case closes as <b>not reportable</b>. The reason and your approval are recorded in the audit log.</p><label class="fld">Note (optional)<input name="note"></label>`, 'Approve and close', true); if (!v) return; await api('POST', `/v1/cases/${id}/no-sar/decision`, {approve: true, note: v.note}); toast('Closed with no SAR'); route(); });
    on('#sendback', async () => { const v = await dialog('Send back to investigating', `<label class="fld">Why<textarea name="note" required rows="3"></textarea></label>`, 'Send back'); if (!v) return; await api('POST', `/v1/cases/${id}/no-sar/decision`, {approve: false, note: v.note}); toast('Sent back'); route(); });
    on('#reopen', async () => { const v = await dialog('Reopen case', `<label class="fld">Why<textarea name="reason" required rows="3" placeholder="New activity, new alert ID"></textarea></label>`, 'Reopen'); if (!v) return; await api('POST', `/v1/cases/${id}/reopen`, {reason: v.reason}); toast('Reopened'); route(); });
    on('#setdet', async () => { const v = await dialog('Date detected', `<p class="note" style="margin:0">The day your bank determined the activity may be suspicious. It starts the filing clock.</p><label class="fld">Date<input type="date" name="d" required value="${fmtDate(c.detected_at) !== '—' ? fmtDate(c.detected_at) : ''}"></label><label class="fld">Suspect identified?<select name="sk"><option value="true" ${c.suspect_known ? 'selected' : ''}>Yes (30 days)</option><option value="false" ${!c.suspect_known ? 'selected' : ''}>No (60 days)</option></select></label>`, 'Confirm'); if (!v) return; await patch({detected_at: v.d, suspect_known: v.sk === 'true'}); });
    const pr = $('#prio'); if (pr) pr.onchange = () => patch({priority: pr.value}).catch(e => toast(e.message, true));
    keys({a: () => $('#assign') && $('#assign').click(), s: () => $('#start') && $('#start').click()});
  },

  // ---------- Import: file → map columns → check → import; and connectors ----------
  async caseImport() {
    loading('Import cases');
    let meta, conns = null;
    try { meta = await api('GET', '/v1/intake'); if (has('admin')) conns = await api('GET', '/v1/connectors'); } catch (e) { return screen(`<span class="h1">Import cases</span>${errorPanel(e, true)}`); }
    const st = {file: null, headers: [], rows: [], mapping: {}, source: '', checked: null};
    const targetOpts = sel => `<option value="">— keep on the case, don't map —</option>` + meta.targets.map(t => `<option value="${t.key}" ${t.key === sel ? 'selected' : ''}>${esc(t.label)}</option>`).join('');
    const origin = location.origin;
    const connectPanel = `<div class="panel"><h4>Connect a system <span class="note">· cases arrive on their own</span></h4>
      <p class="note" style="margin:0 0 8px">Your monitoring or case system posts cases to the same endpoint this screen uses. Each system gets its own token, scoped to this bank; it can add cases and nothing else. Up to ${meta.max_per_call} per call; an open case with the same ID is updated, a decided one is left alone.</p>
      <pre class="key">curl -X POST ${esc(origin)}/v1/cases \\
  -H "Authorization: Bearer $SAR_CONNECTOR_TOKEN" \\
  -H "Content-Type: application/json" \\
  -d '{"source":"tm-alerts","cases":[{"values":{"case_id":"AL-20511","subject_name":"Jane Doe","amount":"12500","scenario":"Structuring - cash below CTR","alert_date":"2026-12-18"}}]}'</pre>
      <p class="note" style="margin:6px 0">Or from a script: <code>sar case add alerts.csv --source tm-alerts</code>. Agents: the <code>sar_case_add</code> MCP tool. Field keys: <code>sar intake fields</code>.</p>
      ${conns ? `<div class="grp">Connectors</div>${conns.length ? `<table class="tbl">${conns.map(c => `<tr><td><b>${esc(c.name)}</b></td><td class="mute">…${esc(c.token_hint)}</td><td class="mute">${c.revoked_at ? 'revoked ' + fmtDate(c.revoked_at) : c.last_used_at ? 'last used ' + fmtTime(c.last_used_at) : 'never used'}</td><td>${c.revoked_at ? '' : `<button class="btn sm" data-revoke="${c.id}" data-name="${esc(c.name)}">Revoke</button>`}</td></tr>`).join('')}</table>` : '<div class="note">None yet.</div>'}<div style="margin-top:8px"><button class="btn" id="newconn">New connector token</button></div>` : '<div class="note">An admin issues connector tokens here.</div>'}</div>`;
    const draw = () => {
      const step = !st.rows.length ? 1 : !st.result ? 2 : 3;
      let body;
      if (step === 1) body = `<div class="panel drop" id="drop"><b>Drop your alert or case export here</b><span class="note">CSV with a header row, or a JSON array of objects. Up to 10,000 rows. Columns are matched to SAR fields; you check the match next.</span><label class="btn pri">Choose file<input type="file" id="file" accept=".csv,.json,text/csv,application/json" hidden></label><button type="button" class="btn" id="sample">No file handy? Use the sample (12 invented alerts)</button></div>`;
      else if (step === 2) {
        const mapped = Object.values(st.mapping).filter(Boolean);
        const hasId = mapped.includes('case_id'); const dup = mapped.filter((k, i) => mapped.indexOf(k) !== i);
        const ck = st.checked;
        body = `<div class="panel"><div class="row"><h4 style="margin:0">Match columns · <code>${esc(st.file)}</code> · ${st.rows.length} rows</h4><span class="grow"></span><label class="fld" style="grid-template-columns:auto 200px;align-items:center;gap:8px">Source system<input id="src" value="${esc(st.source)}"></label></div>
          <table class="tbl map"><thead><tr><th>Column in your file</th><th>Sample values</th><th>Goes to</th></tr></thead><tbody>${st.headers.map((h, i) => `<tr class="${st.mapping[h] ? '' : 'unm'}"><td><b>${esc(h)}</b></td><td class="mute trunc">${st.rows.slice(0, 3).map(r => esc(r[h] ?? '')).filter(Boolean).join(' · ')}</td><td><select data-col="${i}">${targetOpts(st.mapping[h])}</select></td></tr>`).join('')}</tbody></table>
          ${!hasId ? '<div class="err" style="margin-top:8px">Pick the column that holds the case or alert ID.</div>' : ''}${dup.length ? `<div class="err" style="margin-top:8px">Two columns go to the same field: ${esc([...new Set(dup)].map(k => (meta.targets.find(t => t.key === k) || {}).label).join(', '))}.</div>` : ''}
          ${ck ? `<div class="banner ${ck.skipped.length ? 'warn' : ''}" style="margin-top:10px">Check: <b>${ck.created}</b> new · <b>${ck.updated}</b> updated · <b>${ck.skipped.length}</b> skipped · <b>${ck.warnings.length}</b> warnings${issuesList(ck)}</div>` : ''}
          <div class="row" style="margin-top:10px"><label class="check" style="font-size:13px"><input type="checkbox" id="save" checked> Remember this mapping for <b id="srcn">${esc(st.source)}</b></label><span class="grow"></span><button class="btn" id="reset">Choose another file</button><button class="btn" id="check" ${hasId && !dup.length ? '' : 'disabled'}>Check</button><button class="btn pri ${ck ? 'hot' : ''}" id="go" ${hasId && !dup.length ? '' : 'disabled'}>Import ${st.rows.length} rows</button></div></div>`;
      } else {
        const r = st.result;
        body = `<div class="panel"><h4>Imported</h4><div class="row"><span class="chip"><span class="dot ok"></span>${r.created} new</span><span class="chip"><span class="dot info"></span>${r.updated} updated</span><span class="chip"><span class="dot ${r.skipped.length ? 'warn' : ''}"></span>${r.skipped.length} skipped</span><span class="chip">${r.warnings.length} warnings</span></div>${issuesList(r)}<div class="row" style="margin-top:10px"><a class="btn pri" href="/cases?group=backlog&q=${encodeURIComponent(st.source)}">Open the backlog</a><button class="btn" id="reset">Import another file</button></div></div>`;
      }
      screen(`<div class="row"><a class="btn" href="/cases">← Cases</a><span class="h1">Import cases</span><span class="wiz">${['Choose file', 'Match columns', 'Done'].map((l, i) => `<span class="${i + 1 === step ? 'on' : i + 1 < step ? 'done' : ''}">${i + 1}. ${l}</span>`).join('')}</span></div>
        <div class="two"><div>${body}</div><div>${connectPanel}</div></div>`);
      wireImport();
    };
    const issuesList = r => { const all = [...r.skipped.map(x => ({...x, k: 'skipped'})), ...r.warnings.map(x => ({...x, k: 'warning'}))]; return all.length ? `<details style="margin-top:6px"><summary class="note">Show ${all.length} row notes</summary><div style="max-height:220px;overflow:auto;font-size:12.5px;margin-top:4px">${all.map(x => `<div><span class="dot ${x.k === 'skipped' ? 'bad' : 'warn'}"></span> row ${x.row} ${esc(x.case_id || '')}: ${esc(x.message)}</div>`).join('')}</div></details>` : ''; };
    const payload = dry => st.rows.map((r, i) => { const values = {}; for (const h of st.headers) if (st.mapping[h]) values[st.mapping[h]] = r[h]; return {values, raw: r, row: st.rowNo ? st.rowNo[i] : i + 2}; });
    const send = async dry => {
      const all = payload(dry), n = meta.max_per_call, tot = {created: 0, updated: 0, skipped: [], warnings: []};
      for (let i = 0; i < all.length; i += n) {
        const r = await api('POST', '/v1/cases', {source: st.source, file_name: st.file, file_sha256: st.sha, mapping: st.mapping, save_mapping: !dry && $('#save') && $('#save').checked, dry_run: dry, cases: all.slice(i, i + n)});
        tot.created += r.created; tot.updated += r.updated; tot.skipped.push(...r.skipped); tot.warnings.push(...r.warnings);
        if (!dry && all.length > n) toast(`Imported ${Math.min(i + n, all.length)} of ${all.length}…`);
      }
      return tot;
    };
    const suggest = async () => {
      const r = await api('GET', '/v1/intake?' + new URLSearchParams({source: st.source, headers: st.headers.join(',')}));
      st.mapping = Object.fromEntries(st.headers.map(h => [h, (r.suggested || {})[h] || '']));
    };
    const wireImport = () => {
      const f = $('#file'), drop = $('#drop');
      const take = async file => {
        if (!file) return; if (file.size > 10 * 1024 * 1024) return toast('File is over 10 MB; split it or use the API.', true);
        const text = await file.text(); let rows = [], headers = [];
        try {
          if (/\.json$/i.test(file.name) || text.trim().startsWith('[')) { const arr = JSON.parse(text); if (!Array.isArray(arr)) throw new Error('JSON must be an array of objects'); arr.forEach(o => Object.keys(o).forEach(k => headers.includes(k) || headers.push(k))); rows = arr.map(o => Object.fromEntries(headers.map(h => [h, o[h] == null ? '' : String(o[h])]))); }
          else { const recs = parseCSV(text.replace(/^\ufeff/, '')); headers = recs[0] || []; rows = recs.slice(1).map(r => Object.fromEntries(headers.map((h, i) => [h, r[i] ?? '']))); }
        } catch (e) { return toast('Could not read the file: ' + e.message, true); }
        if (!headers.length || !rows.length) return toast('The file needs a header row and at least one data row.', true);
        if (rows.length > 10000) return toast(`${rows.length} rows; the limit is 10,000 per import. Split the file or use the API.`, true);
        const buf = await crypto.subtle.digest('SHA-256', new TextEncoder().encode(text));
        Object.assign(st, {file: file.name, headers, rows, sha: [...new Uint8Array(buf)].map(b => b.toString(16).padStart(2, '0')).join(''), source: file.name.replace(/\.[^.]+$/, '').replace(/[_-]?\d{4}[-_]?\d{2}([-_]?\d{2})?$/, '').toLowerCase().replace(/[^a-z0-9._-]+/g, '-') || 'import', checked: null, result: null});
        await suggest(); draw();
      };
      if (f) f.onchange = () => take(f.files[0]);
      const sb = $('#sample'); if (sb) sb.onclick = async () => { try { const r = await fetch('/samples/alerts_2026-12.csv'); take(new File([freshSample(await r.text())], `alerts_${new Date().toISOString().slice(0, 7)}.csv`, {type: 'text/csv'})); } catch (e) { toast('Could not load the sample: ' + e.message, true); } };
      if (drop) { drop.ondragover = e => { e.preventDefault(); drop.classList.add('over'); }; drop.ondragleave = () => drop.classList.remove('over'); drop.ondrop = e => { e.preventDefault(); drop.classList.remove('over'); take(e.dataTransfer.files[0]); }; }
      app.querySelectorAll('select[data-col]').forEach(s => s.onchange = () => { st.mapping[st.headers[+s.dataset.col]] = s.value; st.checked = null; draw(); });
      const src = $('#src'); if (src) src.onchange = async () => { st.source = src.value.trim().toLowerCase() || 'import'; await suggest(); st.checked = null; draw(); };
      const rs = $('#reset'); if (rs) rs.onclick = () => { Object.assign(st, {file: null, headers: [], rows: [], mapping: {}, checked: null, result: null}); draw(); };
      const ck = $('#check'); if (ck) ck.onclick = busy(ck, async () => { st.checked = await send(true); draw(); });
      const go = $('#go'); if (go) go.onclick = busy(go, async () => { st.result = await send(false); toast(`${st.result.created} new, ${st.result.updated} updated`); draw(); });
      const nc = $('#newconn'); if (nc) nc.onclick = async () => { const v = await dialog('New connector token', '<label class="fld">System name<input name="name" required placeholder="tm-alerts"></label><p class="note" style="margin:0">The token is shown once. It can add cases to this bank and nothing else.</p>', 'Create token'); if (!v) return; try { const r = await api('POST', '/v1/connectors', {name: v.name}); await dialog('Copy the token now', `<p class="note" style="margin:0">Store it in ${esc(r.connector.name)}'s secret store. It will not be shown again.</p><pre class="key">${esc(r.token)}</pre>`, 'Done'); conns = await api('GET', '/v1/connectors'); draw(); } catch (e) { toast(e.message, true); } };
      app.querySelectorAll('[data-revoke]').forEach(b => b.onclick = async () => { const v = await dialog('Revoke connector', `<p style="margin:0"><b>${esc(b.dataset.name)}</b> stops being able to add cases immediately.</p>`, 'Revoke', true); if (!v) return; try { await api('DELETE', `/v1/connectors/${b.dataset.revoke}`); conns = await api('GET', '/v1/connectors'); toast('Revoked'); draw(); } catch (e) { toast(e.message, true); } });
    };
    draw();
  },

  async queue() {
    loading('Drafts');
    let list; try { list = await api('GET', '/v1/drafts'); } catch (e) { return screen(`<span class="h1">Drafts</span>${errorPanel(e, true)}`); }
    const order = {draft: 0, ready: 1, approved: 2, transmitted: 3, rejected: 4, accepted: 5};
    list.sort((a, b) => (order[a.status] - order[b.status]) || (a.due_at || '').localeCompare(b.due_at || ''));
    const nDraft = list.filter(f => f.status === 'draft').length, nReady = list.filter(f => f.status === 'ready').length;
    const officer = has('officer');
    const rowHref = f => ['accepted', 'rejected', 'transmitted'].includes(f.status) ? `/filings/${f.id}` : (f.status === 'ready' && officer ? `/drafts/${f.id}/approve` : `/drafts/${f.id}`);
    const rows = list.map(f => `<tr class="click ${(f.status === 'ready' && officer) || (f.status === 'draft' && !officer && f === list[0]) ? 'hot' : ''}" data-href="${rowHref(f)}" tabindex="0"><td>${icon(iconFor(f.status), 22)}</td><td><b>${esc(f.case_id)}</b></td><td>${esc((f.category || '').split(' · ')[0] || '—')}</td><td>${esc(f.subject)}</td><td>${money(f.amount)}</td><td>${statusChip(f)}</td><td>${['accepted', 'transmitted'].includes(f.status) ? 'Filed' : fmtDate(f.due_at)}</td></tr>`).join('');
    screen(`<div class="row"><span class="h1">Drafts</span><span class="chip"><span class="dot warn"></span>${nDraft} draft${nDraft === 1 ? '' : 's'} need${nDraft === 1 ? 's' : ''} you</span><span class="chip"><span class="dot info"></span>${nReady} awaiting ${officer ? 'your ' : ''}approval</span><span class="grow"></span>${has('analyst') ? `<button class="btn" id="upload">Upload case data <span class="kbd">U</span></button><button class="btn pri" id="newdraft">New draft <span class="kbd">N</span></button>` : ''}</div>
      <div class="panel flush">${list.length ? `<table class="tbl"><thead><tr><th></th><th>Case</th><th>Type</th><th>Subject</th><th>Amount</th><th>Status</th><th>Due</th></tr></thead><tbody>${rows}</tbody></table>` : `<div class="empty"><b>No drafts yet</b><span>Create a draft from a case, or let your discovery agents call <code>sar_draft_fill</code>.</span>${has('analyst') ? '<button class="btn pri" id="newdraft2">New draft</button>' : ''}</div>`}</div>
      <div class="note">Rows open the draft (analyst), the approval screen (officer) or the receipt (filed). Deadlines: 30 days from detection, 60 if no suspect is identified.</div>`);
    app.querySelectorAll('tr[data-href]').forEach(tr => { tr.onclick = () => nav(tr.dataset.href); tr.onkeydown = e => { if (e.key === 'Enter') nav(tr.dataset.href); }; });
    const nd = () => newDraft(false), up = () => newDraft(true);
    if ($('#newdraft')) $('#newdraft').onclick = nd; if ($('#newdraft2')) $('#newdraft2').onclick = nd; if ($('#upload')) $('#upload').onclick = up;
    keys({n: nd, u: up});
  },

  async draft() {
    const id = S.params.id; loading('SAR draft');
    let f, sc; try { [f, sc] = await Promise.all([api('GET', `/v1/drafts/${id}`), schema()]); } catch (e) { return screen(`<span class="h1">SAR draft</span>${errorPanel(e, true)}`); }
    if (['transmitted', 'accepted', 'rejected'].includes(f.status)) return nav(`/filings/${id}`, true);
    const editable = f.status === 'draft' && has('analyst');
    const dirty = {}; // path -> value
    const fieldRow = sp => {
      const fl = f.fields[sp.path] || {}; const val = fl.value;
      const flagged = sp.unknown_flag && f.fields[sp.unknown_flag] && f.fields[sp.unknown_flag].value === true;
      let dot = 'ok', src = fl.source ? esc(fl.source.replace(/^user:/, 'user ')) : '—';
      if (val === undefined || val === null || val === '') { dot = sp.required && !flagged ? 'bad' : ''; src = flagged ? 'unknown ticked' : '—'; }
      else if (fl.status === 'unconfirmed') dot = 'warn';
      else if (fl.source === 'config' || sp.filled_by === 'System') dot = 'info';
      let input;
      if (!editable) input = `<span>${sp.kind === 'amount' ? money(val) : esc(val === true ? 'yes' : val === false ? 'no' : (val ?? (flagged ? 'unknown' : 'missing')))}</span>`;
      else if (sp.kind === 'bool') input = `<select data-path="${esc(sp.path)}" data-kind="bool"><option value="" ${val === undefined ? 'selected' : ''}>—</option><option value="true" ${val === true ? 'selected' : ''}>yes</option><option value="false" ${val === false ? 'selected' : ''}>no</option></select>`;
      else if (sp.kind === 'enum') input = `<select data-path="${esc(sp.path)}"><option value="">—</option>${(sp.enum || []).map(o => `<option ${o === val ? 'selected' : ''}>${esc(o)}</option>`).join('')}</select>`;
      else input = `<input data-path="${esc(sp.path)}" data-kind="${sp.kind}" type="${sp.kind === 'date' ? 'date' : sp.kind === 'amount' ? 'number' : 'text'}" ${sp.kind === 'amount' ? 'step="0.01"' : ''} value="${esc(val ?? '')}" placeholder="${sp.required && !flagged ? 'required' : ''}">`;
      const confirmBtn = editable && fl.status === 'unconfirmed' ? `<button class="btn sm" data-confirm="${esc(sp.path)}">Confirm</button>` : '';
      const ev = (fl.evidence || []).length ? `<span title="${esc(fl.evidence.join('\n'))}">· ${fl.evidence.length} evidence</span>` : '';
      return `<div class="f"><span class="dot ${dot}"></span><span>${esc(sp.label)}${sp.required ? '' : ' <small>(optional)</small>'}</span>${input}<em>${src} ${ev} ${confirmBtn}</em></div>`;
    };
    const groups = []; for (const sp of sc.specs) { if (sp.path === 'narrative.text') continue; let g = groups.find(x => x.g === sp.group); if (!g) groups.push(g = {g: sp.group, rows: []}); g.rows.push(fieldRow(sp)); }
    const rd = f.readiness; const pct = Math.round(100 * rd.confirmed / Math.max(1, rd.required));
    const issues = (rd.issues || []).map(i => `<div class="f" style="grid-template-columns:14px 1fr"><span class="dot ${i.level === 'missing' || i.level === 'invalid' ? 'bad' : 'warn'}"></span><span>${esc(i.message)}${i.source ? ` <small>(${esc(i.source)})</small>` : ''}</span></div>`).join('') || `<div class="f" style="grid-template-columns:14px 1fr"><span class="dot ok"></span><span>All required fields confirmed. Send runs the FinCEN schema check.</span></div>`;
    const narr = f.fields['narrative.text'] || {};
    const loads = (f.events || []).filter(e => e.action === 'load.added');
    const typeChip = {initial: 'Initial report', correct: 'Corrected report', continuing: 'Continuing activity'}[f.type] || esc(f.type);
    const banner = f.status === 'ready' ? `<div class="banner">Awaiting approval. ${has('officer') ? `<a href="/drafts/${id}/approve">Open the approval screen</a>.` : 'An officer who did not prepare it will approve and file.'} Frozen file: <code>${esc(f.file_name)}</code> · sha256 ${short(f.xml_sha256)}</div>` : (!has('analyst') && f.status === 'draft' ? `<div class="banner warn">Read-only: only analysts edit drafts.</div>` : '');
    screen(`<div class="row"><a class="btn" href="${f.case_ref ? '/cases/' + f.case_ref : '/queue'}">← ${f.case_ref ? 'Case' : 'Drafts'}</a><span class="h1">SAR draft · Case ${esc(f.case_id)}</span><span class="chip">${typeChip}</span><span class="chip">Due ${fmtDate(f.due_at)}</span><span class="grow"></span>${editable ? `<button class="btn" id="save">Save</button><button class="btn pri ${rd.ready ? 'hot' : ''}" id="send">Send for approval <span class="kbd">⌘↵</span></button>` : ''}</div>${banner}
      <div class="two"><div class="panel" id="fields"><h4>Fields <span style="font-weight:400;color:#5b6470">· grouped as FinCEN's form</span></h4>${groups.map(g => `<div class="grp">${esc(g.g)}</div>${g.rows.join('')}`).join('')}</div>
      <div style="display:grid;gap:14px;align-content:start">
        <div class="panel"><h4>Readiness</h4><div class="meter"><b style="width:${pct}%"></b></div><div style="font-size:13px;margin-bottom:6px">${rd.confirmed} of ${rd.required} required · schema check runs on Send</div>${issues}</div>
        <div class="panel"><h4>Narrative <span style="font-weight:400;color:#5b6470">· ${narr.source && narr.source.startsWith('agent') ? 'agent draft, you edit' : narr.value ? 'by ' + esc(who(narr.source || '')) : 'required'}</span></h4>${editable ? `<textarea class="narr" data-path="narrative.text" placeholder="Who, what, when, where, why and how. Plain text; the first 20,000 characters are filed.">${esc(narr.value || '')}</textarea><div class="note">${narr.status === 'unconfirmed' ? '<span class="dot warn"></span> Agent draft, unconfirmed. ' : ''}Saving confirms the narrative as yours.</div>` : `<p style="font-size:13.5px;margin:0;white-space:pre-wrap">${esc(narr.value || '—')}</p>`}</div>
        <div class="panel"><h4>Evidence</h4><div style="font-size:13px;display:grid;gap:4px">${loads.map(e => `<div><code>${esc(e.detail.file)}</code> · ${esc(String(e.detail.bytes))} bytes · ${fmtTime(e.at)}</div>`).join('') || '<div class="note">No files attached yet.</div>'}${editable ? `<div><button class="btn sm" id="upl">+ Upload CSV or JSON <span class="kbd">U</span></button><input type="file" id="uplf" accept=".csv,.json" hidden></div>` : ''}</div></div>
      </div></div>`);
    if (!editable) return;
    const mark = el => { el.classList.add('dirty'); const p = el.dataset.path; let v = el.value; if (el.dataset.kind === 'bool') v = v === '' ? null : v === 'true'; else if (el.dataset.kind === 'amount') v = v === '' ? null : Number(v); dirty[p] = v; };
    app.querySelectorAll('[data-path]').forEach(el => el.addEventListener('input', () => mark(el)));
    const save = async () => {
      const writes = Object.entries(dirty).filter(([, v]) => v !== null && v !== '').map(([path, value]) => ({path, value, confirm: true}));
      if (!writes.length) { toast('Nothing to save'); return false; }
      await api('PATCH', `/v1/drafts/${id}/fields`, {fields: writes}); toast(`${writes.length} field${writes.length > 1 ? 's' : ''} saved and confirmed`); return true;
    };
    $('#save').onclick = busy($('#save'), async () => { if (await save()) route(); });
    app.querySelectorAll('[data-confirm]').forEach(b => b.onclick = busy(b, async () => { await api('PATCH', `/v1/drafts/${id}/fields`, {fields: [{path: b.dataset.confirm, confirm: true}]}); toast('Confirmed'); route(); }));
    const send = busy($('#send'), async () => {
      if (Object.keys(dirty).length) await save();
      try { await api('POST', `/v1/drafts/${id}/submit`); toast('Schema check passed. Sent for approval.'); nav('/queue'); }
      catch (e) { if (e.status === 422 && e.body && e.body.readiness) { toast(`Not ready: ${e.body.readiness.issues.length} issue${e.body.readiness.issues.length > 1 ? 's' : ''}`, true); route(); } else throw e; }
    });
    $('#send').onclick = send;
    const upl = () => $('#uplf').click();
    $('#upl').onclick = upl;
    $('#uplf').onchange = async () => { const file = $('#uplf').files[0]; if (!file) return; const fd = new FormData(); fd.append('file', file); try { const r = await api('POST', `/v1/drafts/${id}/loads`, fd); toast(`Attached ${file.name} as ${r.ref}`); route(); } catch (e) { toast(e.message, true); } };
    keys({u: upl, 'meta+enter': send});
  },

  async approve() {
    const id = S.params.id; loading('Approve and file');
    let f; try { f = await api('GET', `/v1/drafts/${id}`); } catch (e) { return screen(`<span class="h1">Approve and file</span>${errorPanel(e, true)}`); }
    if (['transmitted', 'accepted', 'rejected'].includes(f.status)) return nav(`/filings/${id}`, true);
    if (f.status === 'draft') return nav(`/drafts/${id}`, true);
    const ready = (f.events || []).find(e => e.action === 'draft.ready');
    const preparer = f.actors && f.actors['draft.ready'] || f.actors && f.actors['draft.created'] || '';
    const me = S.me.user;
    const officer = has('officer'), self = preparer === me;
    const canFile = officer && !self;
    const why = !officer ? 'Only a BSA officer can file.' : self ? 'The preparer can never approve their own report (four-eyes rule).' : '';
    const mode = S.me.transport;
    const step2 = mode === 'sftp' ? 'File sent to FinCEN over SFTP (SDTM, port 10122)' : mode === 'manual_upload' ? 'File handed to you to upload on BSA E-Filing' : 'File sent to the local FinCEN simulator (sandbox)';
    const subjects = 1;
    screen(`<div class="row"><a class="btn" href="${f.case_ref ? '/cases/' + f.case_ref : '/queue'}">← ${f.case_ref ? 'Case' : 'Drafts'}</a><span class="h1">Approve and file · Case ${esc(f.case_id)}</span></div>
      <div class="two"><div class="panel" style="display:grid;gap:10px">
        <div><b>${esc({initial: 'Initial', correct: 'Corrected', continuing: 'Continuing'}[f.type] || f.type)} SAR</b> · ${subjects} subject · ${money(f.amount)} · ${esc(f.category || '—')} · ${fmtDate(f.fields['activity.date_from'] && f.fields['activity.date_from'].value)} to ${fmtDate(f.fields['activity.date_to'] && f.fields['activity.date_to'].value)}</div>
        <div style="font-size:13px;color:#5b6470">Prepared by ${esc(who(preparer))} · Schema check passed ${fmtTime(ready && ready.at)} · file hash <span class="mono" title="${esc(f.xml_sha256)}">${short(f.xml_sha256)}</span> · <code>${esc(f.file_name)}</code></div>
        <div class="row"><a class="btn" href="/v1/drafts/${id}/xml" target="_blank" rel="noopener">View the exact file</a><a class="btn" href="/drafts/${id}">View the draft</a></div>
        <label class="check"><input type="checkbox" id="attest" ${canFile ? '' : 'disabled'}> I reviewed this report and approve filing it with FinCEN as ${esc(S.me.bank_name)}.</label>
        <div class="row">${officer ? `<button class="btn" id="ret">Return to analyst <span class="kbd">R</span></button>` : ''}<button class="btn go ${canFile ? 'hot' : ''}" id="file" disabled title="${esc(why || 'Tick the attestation first')}">File with FinCEN</button></div>
        ${why ? `<div style="font-size:12.5px;color:#990f3d">${esc(why)}</div>` : '<div class="note">Click only, no keyboard shortcut. Sending is idempotent: a second click never files twice.</div>'}</div>
      <div class="panel"><h4>What happens on click</h4><ol style="margin:0;padding-left:18px;font-size:13.5px"><li>Approval recorded with your name and time (filing.approved)</li><li>${step2} (file.transmitted)</li><li>FinCEN's receipt checked every 15 minutes</li><li>BSA ID posted to the case, usually within 1–2 business days</li></ol></div></div>`);
    const fb = $('#file'), at = $('#attest');
    if (canFile) at.onchange = () => fb.disabled = !at.checked;
    fb.onclick = busy(fb, async () => {
      const ok = await dialog('File with FinCEN', `<div>Send <code>${esc(f.file_name)}</code> for case <b>${esc(f.case_id)}</b> as ${esc(S.me.bank_name)}? This is recorded in the audit trail as your approval.</div>`, 'File now', true);
      if (!ok) return;
      const key = 'ui-' + id + '-' + Date.now();
      const r = await api('POST', `/v1/drafts/${id}/file`, {idempotency_key: key});
      if (r.download) toast('Approved. Download the file and upload it on BSA E-Filing.'); else toast(r.already ? 'Already filed; nothing sent twice.' : 'Approved and sent to FinCEN.');
      nav(`/filings/${id}`);
    });
    const ret = async () => {
      const v = await dialog('Return to analyst', `<label class="fld">Note for the analyst<textarea name="note" rows="3" required placeholder="What needs to change"></textarea></label>`, 'Return');
      if (!v) return; try { await api('POST', `/v1/drafts/${id}/return`, {note: v.note}); toast('Returned to the analyst'); nav('/queue'); } catch (e) { toast(e.message, true); }
    };
    if ($('#ret')) { $('#ret').onclick = ret; keys({r: ret}); }
  },

  async receipt() {
    const id = S.params.id; loading('Receipt');
    let f; try { f = await api('GET', `/v1/filings/${id}`); } catch (e) { return screen(`<span class="h1">Receipt</span>${errorPanel(e, true)}`); }
    if (['draft', 'ready'].includes(f.status)) return nav(`/drafts/${id}`, true);
    const ev = f.events || [];
    const ack = [...ev].reverse().find(e => e.action === 'ack.received' || e.action === 'ack.rejected');
    const errs = ack && Array.isArray(ack.detail.errors) ? ack.detail.errors : [];
    f.rejectErrors = errs.length;
    const title = f.status === 'accepted' ? `Filed · BSA ID ${esc(f.bsa_id)}` : f.status === 'rejected' ? `Rejected by FinCEN · ${errs.length} error${errs.length === 1 ? '' : 's'}` : f.status === 'transmitted' ? 'Sent · awaiting FinCEN receipt' : 'Approved · sending';
    const line = e => {
      const d = e.detail || {}; const a = who(e.actor);
      switch (e.action) {
        case 'draft.created': return ['info', `<b>Draft created</b> from case ${esc(d.case_id)} by ${esc(a)}`];
        case 'load.added': return ['info', `<b>Evidence attached</b> · ${esc(d.file)} by ${esc(a)}`];
        case 'field.set': return ['warn', `<b>${(d.paths || []).length} field${(d.paths || []).length === 1 ? '' : 's'} set</b> by ${esc(a)}${e.actor.startsWith('agent') ? ' · each linked to evidence' : ''}`];
        case 'field.confirmed': return ['ok', `<b>${(d.paths || []).length} field${(d.paths || []).length === 1 ? '' : 's'} confirmed</b> by ${esc(a)}`];
        case 'draft.ready': return ['ok', `<b>Schema check passed</b> · file frozen · sha256 ${short(d.xml_sha256)}`];
        case 'draft.returned': return ['warn', `<b>Returned to analyst</b> by ${esc(a)} · ${esc(d.note || '')}`];
        case 'filing.approved': return ['ok', `<b>Approved</b> by ${esc(a)} (BSA officer)${d.four_eyes ? ' · four-eyes check passed' : ''}`];
        case 'file.transmitted': return ['info', `<b>Sent to FinCEN</b> · ${esc(d.file_name)} · ${esc(d.mode)}`];
        case 'file.send_failed': return ['bad', `<b>Send failed</b> · ${esc(d.error)}`];
        case 'ack.received': return ['ok', `<b>Accepted</b> · BSA ID ${esc(d.bsa_id)} · receipt file stored`];
        case 'ack.rejected': return ['bad', `<b>Rejected</b> · ${(d.errors || []).map(x => esc(x.code + ' ' + (x.message || ''))).join('; ')}`];
        case 'webhook.failed': return ['warn', `<b>Webhook failed</b> · ${esc(d.error || '')}`];
      }
      return ['', `<b>${esc(e.action)}</b> by ${esc(a)}`];
    };
    const tl = ev.map(e => { const [d, h] = line(e); return `<li><time>${fmtTime(e.at)}</time><span class="dot ${d}" style="margin-top:5px"></span><span>${h}</span></li>`; }).join('');
    const manual = S.me.transport === 'manual_upload' && f.status === 'transmitted';
    screen(`<div class="row">${icon(iconFor(f.status), 30)}<span class="h1">${title}</span>${statusChip(f)}<span class="chip">Case ${esc(f.case_id)}</span><span class="grow"></span><a class="btn" id="pack" href="/v1/filings/${id}/audit?format=zip" download>Download audit pack <span class="kbd">D</span></a><a class="btn pri hot" href="/audit?q=${encodeURIComponent(f.case_id)}">Audit trail</a></div>
      ${f.status === 'rejected' ? `<div class="banner bad"><b>Fix and refile.</b> ${errs.map(x => `<div><code>${esc(x.code)}</code> ${esc(x.message || '')}${x.element ? ` · <code>${esc(x.element)}</code>` : ''}</div>`).join('')}</div>` : ''}
      ${manual ? `<div class="banner warn">Manual upload: <a href="/v1/drafts/${id}/xml" download="${esc(f.file_name)}">download ${esc(f.file_name)}</a>, upload it on BSA E-Filing, then record FinCEN's acknowledgment here: <input type="file" id="ackf" accept=".xml"> </div>` : ''}
      ${f.status === 'transmitted' && !manual && (has('officer') || has('admin')) ? `<div class="banner">Awaiting receipt. The poller checks every 15 minutes. <button class="btn sm" id="pollnow">Check now</button></div>` : ''}
      <div class="panel"><ul class="tl">${tl}</ul></div>
      <div class="note">File <code>${esc(f.file_name || '—')}</code> · sha256 <span class="mono">${esc(f.xml_sha256 || '—')}</span> · Times UTC. Kept 5 years.</div>`);
    keys({d: () => $('#pack').click()});
    if ($('#pollnow')) $('#pollnow').onclick = busy($('#pollnow'), async () => { const r = await api('POST', `/v1/banks/${S.me.bank}/poll-acks`); toast(r.acks.length ? `${r.acks.length} receipt${r.acks.length > 1 ? 's' : ''} processed` : 'No receipt yet'); route(); });
    if ($('#ackf')) $('#ackf').onchange = async () => { const file = $('#ackf').files[0]; if (!file) return; const fd = new FormData(); fd.append('file', file); try { const r = await api('POST', `/v1/filings/${id}/ack`, fd); toast(r.ack.accepted ? `Accepted · BSA ID ${r.ack.bsa_id}` : 'FinCEN rejected the file', !r.ack.accepted); route(); } catch (e) { toast(e.message, true); } };
  },

  async filings() {
    loading('Filings');
    let list; try { list = await api('GET', '/v1/filings'); } catch (e) { return screen(`<span class="h1">Filings</span>${errorPanel(e, true)}`); }
    list.sort((a, b) => (b.created_at || '').localeCompare(a.created_at || ''));
    const sentAt = f => { const m = (f.file_name || '').match(/\.(\d{8}T\d{6})\./); return m ? m[1].replace(/(\d{4})(\d{2})(\d{2})T(\d{2})(\d{2})(\d{2})/, '$1-$2-$3 $4:$5:$6 UTC') : fmtTime(f.created_at); };
    const rows = list.map((f, i) => `<tr class="click ${i === 0 ? 'hot' : ''}" data-href="/filings/${f.id}" tabindex="0"><td>${icon(iconFor(f.status), 22)}</td><td><b>${esc(f.case_id)}</b></td><td class="mono">${sentAt(f)}</td><td class="mono" title="${esc(f.file_name)}">${esc((f.file_name || '').slice(0, 24))}…</td><td class="mono">${esc(f.bsa_id || '—')}</td><td>${statusChip(f)}</td></tr>`).join('');
    screen(`<div class="row"><span class="h1">Filings</span><span class="chip">${list.length} sent</span></div><div class="panel flush">${list.length ? `<table class="tbl"><thead><tr><th></th><th>Case</th><th>Sent</th><th>File</th><th>BSA ID</th><th>Status</th></tr></thead><tbody>${rows}</tbody></table>` : `<div class="empty"><b>Nothing filed yet</b><span>Filed reports, receipts and BSA IDs appear here.</span></div>`}</div>`);
    app.querySelectorAll('tr[data-href]').forEach(tr => { tr.onclick = () => nav(tr.dataset.href); tr.onkeydown = e => { if (e.key === 'Enter') nav(tr.dataset.href); }; });
  },

  async audit() {
    const q = S.q.q || '';
    loading('Audit');
    let evs, chain; try { [evs, chain] = await Promise.all([api('GET', `/v1/audit?limit=500${q ? '&q=' + encodeURIComponent(q) : ''}`), api('GET', '/v1/audit/verify')]); } catch (e) { return screen(`<span class="h1">Audit</span>${errorPanel(e, true)}`); }
    const detail = e => { const d = {...e.detail}; delete d.ack_xml; const main = d.bsa_id ? `BSA ID ${d.bsa_id}` : d.file_name ? `${d.file_name}${d.xml_sha256 ? ' · ' + short(d.xml_sha256) : ''}` : d.paths ? d.paths.join(', ') : d.case_id ? `case ${d.case_id}` : d.note ? d.note : d.legal_name ? d.legal_name : d.step ? `step ${d.step}` : d.tcc ? `TCC ${d.tcc}` : d.error ? d.error : ''; return `${esc(main)} <details class="ev"><summary>json</summary><pre>${esc(JSON.stringify(d, null, 1))}</pre></details>`; };
    const rows = evs.map(e => `<tr><td class="mono" style="white-space:nowrap">${fmtTime(e.at)}</td><td class="mono">${esc(e.actor)}</td><td><code>${esc(e.action)}</code></td><td>${detail(e)}</td><td class="mono" title="${esc(e.hash)}">${short(e.hash)}</td></tr>`).join('');
    screen(`<div class="row"><span class="h1">Audit</span><form id="qf" class="row" style="gap:6px"><input class="search" name="q" aria-label="Search events" value="${esc(q)}" placeholder="Case, actor, action…"><button class="btn sm" type="submit">Search</button>${q ? `<a class="btn sm" href="/audit">Clear</a>` : ''}</form><span class="chip">${chain.valid ? `<span class="dot ok"></span>Hash chain verified ✓ · ${chain.events} events` : `<span class="dot bad"></span>Chain broken at event ${chain.broke_at}: ${esc(chain.reason)}`}</span><span class="grow"></span><button class="btn" id="exp">Export JSON</button></div>
      <div class="panel flush">${evs.length ? `<table class="tbl"><thead><tr><th>Time (UTC)</th><th>Actor</th><th>Action</th><th>Detail</th><th>Hash</th></tr></thead><tbody>${rows}</tbody></table>` : `<div class="empty"><b>No events${q ? ' match “' + esc(q) + '”' : ''}</b></div>`}</div>
      <div class="note">Append-only: every row is sha256(prev_hash ‖ row). Newest first, ${evs.length} shown.</div>`);
    $('#qf').onsubmit = e => { e.preventDefault(); nav('/audit' + (e.target.q.value ? '?q=' + encodeURIComponent(e.target.q.value) : '')); };
    $('#exp').onclick = () => { const blob = new Blob([JSON.stringify(evs, null, 2)], {type: 'application/json'}); const a = document.createElement('a'); a.href = URL.createObjectURL(blob); a.download = `audit-${S.me.bank}-${new Date().toISOString().slice(0, 10)}.json`; a.click(); };
  },

  async banks() {
    loading('Settings · Banks');
    if (!has('admin')) return screen(`<div class="row"><span class="h1">Settings · Banks</span></div><div class="panel"><div class="empty"><b>Admins only</b><span>Each bank is a tenant with its own setup, users and audit trail. Ask an admin (directory group SAR-Admins) for changes.</span></div></div>`);
    let banks; try { banks = await api('GET', '/v1/banks'); } catch (e) { return screen(`<span class="h1">Settings · Banks</span>${errorPanel(e, true)}`); }
    const path = b => ({sftp: 'SFTP (own SDTM)', manual_upload: 'Manual upload', sandbox_local: 'Local simulator'}[b.config.transport.mode] || b.config.transport.mode || '—');
    const st = b => b.setup_status === 'live' ? `<span class="chip"><span class="dot ok"></span>Live</span>` : b.setup_status === 'test_passed' ? `<span class="chip"><span class="dot ok"></span>Test passed · ready to go live</span>` : `<span class="chip"><span class="dot warn"></span>Test filing ${b.config.test_filing.accepted} of ${b.config.test_filing.required}</span>`;
    const rows = banks.map(b => `<tr><td><b>${esc(b.legal_name)}</b><div class="note">${esc(b.tin)}</div></td><td>${esc(b.regulator || '—')}</td><td>${path(b)}</td><td>${esc(b.environment)}</td><td>${st(b)}</td><td class="row" style="gap:6px">${b.setup_status !== 'live' ? `<a class="btn sm" href="/settings/banks/new?bank=${b.id}&step=${b.setup_status === 'test_passed' ? 5 : 4}">Continue setup</a>` : ''}<a class="btn sm" href="/v1/banks/${b.id}/config.yaml" target="_blank" rel="noopener">Config YAML</a><button class="btn sm" data-poll="${b.id}">Poll receipts</button></td></tr>`).join('');
    screen(`<div class="row"><span class="h1">Settings · Banks</span><span class="grow"></span><a class="btn pri hot" href="/settings/banks/new">+ Add bank</a></div>
      <div class="panel flush">${banks.length ? `<table class="tbl"><thead><tr><th>Bank</th><th>Regulator</th><th>Filing path</th><th>Environment</th><th>Status</th><th></th></tr></thead><tbody>${rows}</tbody></table>` : `<div class="empty"><b>No banks yet</b><a class="btn pri" href="/settings/banks/new">Add the first bank</a></div>`}</div>
      <div class="note">Admins only. Each bank is a tenant with its own setup, users and audit trail. Sandbox uses transmitter code TBSATEST; production PBSA8180.</div>`);
    app.querySelectorAll('[data-poll]').forEach(b => b.onclick = busy(b, async () => { const r = await api('POST', `/v1/banks/${b.dataset.poll}/poll-acks`); toast(`${r.acks.length} receipt${r.acks.length === 1 ? '' : 's'} processed`); route(); }));
  },

  async wizard() {
    if (!has('admin')) return nav('/settings/banks', true);
    const step = Math.min(5, Math.max(1, +S.q.step || 1)); const bankId = S.q.bank || '';
    let b = null;
    if (bankId) { loading('Add bank'); try { b = await api('GET', `/v1/banks/${bankId}`); } catch (e) { return screen(`<span class="h1">Add bank</span>${errorPanel(e, true)}`); } }
    if (step > 1 && !b) return nav('/settings/banks/new?step=1', true);
    const st = ['Bank details', 'FinCEN access', 'People', 'Test filing', 'Go live'];
    const bar = `<div class="wiz">${st.map((s, i) => `<span class="${i + 1 === step ? 'on' : i + 1 < step ? 'done' : ''}">${i + 1} · ${s}</span>`).join('')}</div>`;
    const c = b ? b.config : {filing_institution: {}, contact_office: {}, transport: {folders: {}}, approval: {}, roles: {}, webhook: {}, test_filing: {required: 25, sent: 0, accepted: 0, rejected: 0}};
    const inst = c.filing_institution || {};
    const v = (x) => esc(x ?? '');
    const sel = (name, opts, cur) => `<select name="${name}">${opts.map(([k, l]) => `<option value="${k}" ${k === cur ? 'selected' : ''}>${l}</option>`).join('')}</select>`;
    let body = '', nextLabel = 'Next', nextClass = 'pri';
    if (step === 1) body = `<b>1 · Bank details</b><div class="form">
      <label class="fld">Legal name<input name="legal_name" required value="${v(b && b.legal_name)}"></label><label class="fld">EIN (TIN)<input name="tin" required value="${v(b && b.tin)}" placeholder="58-0000000"></label>
      <label class="fld">Primary regulator${sel('regulator', [['FDIC', 'FDIC'], ['FRB', 'FRB'], ['OCC', 'OCC'], ['NCUA', 'NCUA']], (b && b.regulator) || 'FDIC')}</label><label class="fld">RSSD ID<input name="rssd_id" value="${v(b && b.rssd_id)}"></label>
      <label class="fld">Street<input name="street" required value="${v(inst.street)}"></label><label class="fld">City<input name="city" required value="${v(inst.city)}"></label><label class="fld">State<input name="state" required maxlength="2" value="${v(inst.state)}"></label><label class="fld">ZIP<input name="zip" required value="${v(inst.zip)}"></label>
      <label class="fld">Contact office<input name="co_name" required value="${v((c.contact_office || {}).name)}" placeholder="BSA Department"></label><label class="fld">Contact office phone<input name="co_phone" required value="${v((c.contact_office || {}).phone)}" placeholder="4045550142"></label></div>
      <div class="why">These print on every SAR as the filer of record and the office law enforcement calls.</div>`;
    else if (step === 2) { const t = c.transport || {}; body = `<b>2 · FinCEN access</b><div class="form">
      <label class="fld">How will the bank file SARs?${sel('mode', [['sftp', 'Batch over SFTP (SDTM)'], ['manual_upload', 'Batch upload on the BSA E-Filing website'], ['sandbox_local', 'Local simulator (development only)']], t.mode || 'sftp')}</label>
      <label class="fld">Who transmits?${sel('transmitter', [['bank', 'The bank (own connection)'], ['vendor', 'Us, as vendor (bank stays filer)']], c.transmitter || 'bank')}</label>
      <label class="fld">SDTM user ID<input name="user" value="${v(t.user)}" placeholder="PSAV01"></label><label class="fld">SDTM host<input name="host" value="${v(t.host)}" placeholder="sdtm.fincen.gov"></label>
      <label class="fld">Inbox folder<input name="inbox" value="${v((t.folders || {}).inbox)}" placeholder="/inbox"></label><label class="fld">Acknowledgments folder<input name="acks" value="${v((t.folders || {}).acks)}" placeholder="/acks"></label>
      <label class="fld">SSH private key (secret reference)<input name="ssh_key" value="${v(t.ssh_key)}" placeholder="secret://${esc((b && b.legal_name || 'bank').toLowerCase().split(' ')[0])}/sdtm_key"></label><label class="fld">SDTM host public key (pinned)<input name="host_key" value="${v(t.host_key)}" placeholder="ssh-ed25519 AAAA…"></label>
      <label class="fld">Local simulator directory (sandbox_local only)<input name="local_dir" value="${v(t.local_dir)}"></label></div>
      <div class="why">SDTM is FinCEN's server-to-server channel (SFTP, port 10122); its folders come from FinCEN at setup. The private key never enters this app: it stays in the bank's secret store and is referenced by name. No SDTM yet? Pick upload and the app gives you a file to upload instead.</div>`; }
    else if (step === 3) { const r = c.roles || {}, a = c.approval || {}; body = `<b>3 · People</b><div class="form">
      <label class="fld">BSA officers (can file), comma separated<input name="officers" required value="${v((r.officers || []).join(', '))}" placeholder="k.walsh, d.mills"></label><label class="fld">Analysts (prepare drafts)<input name="analysts" required value="${v((r.analysts || []).join(', '))}"></label>
      <label class="fld">Admins<input name="admins" value="${v((r.admins || []).join(', ') || who(S.me.user))}"></label><label class="fld">Approvers (officers who may file)<input name="approvers" value="${v((a.approvers || []).join(', '))}" placeholder="defaults to all officers"></label>
      <label class="fld">Four-eyes rule${sel('four_eyes', [['true', "On: preparer can't approve"], ['false', 'Off']], String(a.four_eyes !== false))}</label><label class="fld">Status webhook (optional)<input name="webhook" value="${v((c.webhook || {}).url)}" placeholder="https://cases.example.com/hooks/sar"></label></div>
      <div class="why">Roles come from the bank's single sign-on groups, so access is removed when people leave. Here you name the directory users; in dev they sign in by email.</div>`; }
    else if (step === 4) { const tf = c.test_filing; const pct = Math.round(100 * tf.accepted / Math.max(1, tf.required)); const left = Math.max(0, tf.required - tf.accepted); const sftpable = ['sftp', 'sandbox_local'].includes((c.transport || {}).mode);
      body = `<b>4 · Test filing</b><div class="row"><span class="chip"><span class="dot info"></span>FinCEN test system · code TBSATEST</span><span class="chip">${esc((c.transport || {}).mode)}</span></div><div class="meter"><b style="width:${pct}%"></b></div>
      <div style="font-size:13.5px" id="tfline">${tf.accepted} of ${tf.required} fake reports accepted · ${tf.rejected} rejected · ${tf.sent} sent</div>
      <div class="row">${sftpable ? `<button type="button" class="btn" id="sendtest" ${left ? '' : 'disabled'}>Send ${left ? 'remaining ' + left : 'more'} test reports</button><button type="button" class="btn" id="pollt">Fetch receipts</button>` : '<div class="banner warn">With manual upload the bank tests on BSA E-Filing directly; record the result with your FinCEN liaison, then continue.</div>'}</div>
      <div class="why">FinCEN requires ${tf.required} or more fake reports to pass in its test system before production, and receipts must be processed within 2 business days. Everything sent here is invented data.</div>`;
      nextLabel = b.setup_status === 'test_passed' || b.setup_status === 'live' ? 'Next' : 'Next (after the test passes)'; }
    else { const tf = c.test_filing, r = c.roles || {}; const okd = x => `<span class="dot ${x ? 'ok' : 'bad'}"></span>`; const t = c.transport || {};
      body = `<b>5 · Go live</b><div class="list"><div>${okd(b.legal_name && b.tin)} Bank details complete</div><div>${okd(t.mode && t.mode !== 'sandbox_local')} ${t.mode === 'sftp' ? 'SFTP configured · host key pinned' : t.mode === 'manual_upload' ? 'Manual upload on BSA E-Filing' : 'Transport is the local simulator: switch to SFTP or manual upload in step 2'}</div><div>${okd(b.setup_status !== 'draft')} ${tf.accepted} of ${tf.required} test reports accepted</div><div>${okd((r.officers || []).length)} ${(r.officers || []).length} BSA officer${(r.officers || []).length === 1 ? '' : 's'}, ${(r.analysts || []).length} analyst${(r.analysts || []).length === 1 ? '' : 's'}</div></div>
      <div class="key">environment: ${b.setup_status === 'live' ? 'production' : 'sandbox → production'} · transmitter code: ${b.setup_status === 'live' ? 'PBSA8180' : 'TBSATEST → PBSA8180'} · config saved to bank table and exported as YAML</div>
      <div class="why">Going live switches the transmitter code to production and is recorded in the audit trail as bank.live.</div>`;
      nextLabel = b.setup_status === 'live' ? 'Already live · back to banks' : 'Go live'; nextClass = b.setup_status === 'live' ? '' : 'go'; }
    const back = step > 1 ? `<a class="btn" href="/settings/banks/new?step=${step - 1}&bank=${bankId}">Back</a>` : `<a class="btn" href="/settings/banks">Cancel</a>`;
    screen(`<form id="wz"><div class="row"><span class="h1">Add bank${b ? ' · ' + esc(b.legal_name) : ''}</span><span class="grow"></span>${bar}</div><div class="panel" style="display:grid;gap:14px;margin-top:14px">${body}</div><div class="row" style="justify-content:flex-end;margin-top:14px">${back}<button class="btn ${nextClass} hot" type="submit" id="next">${nextLabel} <span class="kbd">↵</span></button></div></form>`);
    const list = s => s.split(',').map(x => x.trim()).filter(Boolean);
    $('#wz').onsubmit = async e => {
      e.preventDefault(); const fd = Object.fromEntries(new FormData(e.target).entries()); const btn = $('#next'); btn.classList.add('busy');
      try {
        if (step === 1) {
          const inst = {legal_name: fd.legal_name, tin: fd.tin, regulator: fd.regulator, rssd_id: fd.rssd_id, street: fd.street, city: fd.city, state: fd.state.toUpperCase(), zip: fd.zip, country: 'US', phone: fd.co_phone};
          const payload = {legal_name: fd.legal_name, tin: fd.tin, regulator: fd.regulator, rssd_id: fd.rssd_id, config: {filing_institution: inst, contact_office: {name: fd.co_name, phone: fd.co_phone}}};
          const nb = b ? await api('PATCH', `/v1/banks/${b.id}`, {...payload, step: 1}) : await api('POST', '/v1/banks', payload);
          nav(`/settings/banks/new?step=2&bank=${nb.id}`);
        } else if (step === 2) {
          const tr = {mode: fd.mode, host: fd.host, port: fd.mode === 'sftp' ? 10122 : 0, user: fd.user, ssh_key: fd.ssh_key, host_key: fd.host_key, folders: {inbox: fd.inbox, acks: fd.acks}, local_dir: fd.local_dir};
          await api('PATCH', `/v1/banks/${b.id}`, {step: 2, config: {transport: tr, transmitter: fd.transmitter}});
          nav(`/settings/banks/new?step=3&bank=${b.id}`);
        } else if (step === 3) {
          const officers = list(fd.officers); const approvers = list(fd.approvers); const cfg = {roles: {officers, analysts: list(fd.analysts), admins: list(fd.admins)}, approval: {approvers: approvers.length ? approvers : officers, four_eyes: fd.four_eyes === 'true'}};
          if (fd.webhook) cfg.webhook = {url: fd.webhook};
          await api('PATCH', `/v1/banks/${b.id}`, {step: 3, config: cfg});
          nav(`/settings/banks/new?step=4&bank=${b.id}`);
        } else if (step === 4) {
          if (b.setup_status === 'draft' && c.transport.mode !== 'manual_upload') { toast(`${c.test_filing.accepted} of ${c.test_filing.required} accepted: send the test reports and fetch receipts first`, true); }
          else nav(`/settings/banks/new?step=5&bank=${b.id}`);
        } else {
          if (b.setup_status === 'live') return nav('/settings/banks');
          const ok = await dialog('Go live', `<div>Switch <b>${esc(b.legal_name)}</b> to production (transmitter code PBSA8180)? Filings after this are real.</div>`, 'Go live', true);
          if (!ok) return;
          await api('POST', `/v1/banks/${b.id}/live`, {}); toast(`${b.legal_name} is live`); S.me = null; nav('/settings/banks');
        }
      } catch (err) { toast(err.message, true); } finally { btn.classList.remove('busy'); }
    };
    if ($('#sendtest')) $('#sendtest').onclick = busy($('#sendtest'), async () => { await api('POST', `/v1/banks/${b.id}/test-batch`, {count: 0}); const r = await api('POST', `/v1/banks/${b.id}/poll-acks`); toast(`${r.acks.length} receipts processed`); route(); });
    if ($('#pollt')) $('#pollt').onclick = busy($('#pollt'), async () => { const r = await api('POST', `/v1/banks/${b.id}/poll-acks`); toast(`${r.acks.length} receipts processed`); route(); });
  }
};

// ---------- keyboard shortcuts (per the registry) ----------
let KEYS = {};
function keys(map) { KEYS = map; }
document.addEventListener('keydown', e => {
  const tag = (e.target.tagName || '').toLowerCase();
  const typing = ['input', 'textarea', 'select'].includes(tag) || e.target.isContentEditable;
  if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 'k') { e.preventDefault(); openPalette(); return; }
  if ($('#palette').hidden === false) return;
  if ((e.metaKey || e.ctrlKey) && e.key === 'Enter' && KEYS['meta+enter']) { e.preventDefault(); KEYS['meta+enter'](); return; }
  if (typing || e.metaKey || e.ctrlKey || e.altKey) return;
  const fn = KEYS[e.key.toLowerCase()]; if (fn) { e.preventDefault(); fn(); }
});

// ---------- ⌘K command palette (fed by GET /v1/commands) ----------
async function openPalette() {
  if (!S.me) return;
  if (!S.commands) { try { S.commands = await api('GET', '/v1/commands'); } catch (e) { toast(e.message, true); return; } }
  const screenHref = c => { const s = c.screen; if (!s || !s.startsWith('/')) return null; if (s.includes(':id')) return S.params.id && location.pathname.startsWith(s.split(':id')[0]) ? s.replace(':id', S.params.id) : null; return s; };
  const allowed = c => c.roles.includes('any') || c.roles.some(r => has(r));
  const items = S.commands.filter(c => allowed(c) && !['session login', 'session whoami', 'commands list', 'fields list', 'draft get', 'filing get', 'case get', 'intake fields', 'connector list', 'draft check', 'bank get', 'bank config', 'draft xml'].includes(c.name)).map(c => ({...c, href: screenHref(c)})).filter(c => c.href || c.name === 'session logout');
  for (const [name, href] of [['go cases', '/cases'], ['go import', '/cases/import'], ['go drafts', '/queue'], ['go filings', '/filings'], ['go audit', '/audit'], ['go settings', '/settings/banks']]) items.unshift({name, summary: 'Open ' + href, href, shortcut: ''});
  const pal = $('#palette'); pal.hidden = false; let sel = 0, filtered = items;
  const draw = () => { pal.innerHTML = `<div class="pal"><input placeholder="Type a command: sar <noun> <verb>…" aria-label="Command"><ul>${filtered.map((c, i) => `<li class="${i === sel ? 'on' : ''}" data-i="${i}"><span><b>${esc(c.name)}</b> <small>${esc(c.summary)}</small></span><small>${esc(c.href || '')}</small><span>${c.shortcut && c.shortcut !== 'none (click only)' ? `<span class="kbd">${esc(c.shortcut)}</span>` : ''}</span></li>`).join('') || '<li><small>No command matches</small></li>'}</ul><div class="foot"><span>↑↓ move</span><span>↵ run</span><span>esc close</span><span>Same verbs as the CLI and the MCP tool.</span></div></div>`; };
  draw(); const inp = () => $('#palette input'); inp().focus();
  const run = c => { close(); if (!c) return; if (c.name === 'session logout') { $('#logout').click(); return; } const sameScreen = c.href === location.pathname; nav(c.href); if (sameScreen) { const k = (c.shortcut || '').toLowerCase().replace('⌘ enter', 'meta+enter'); if (KEYS[k]) setTimeout(KEYS[k], 50); } else if (c.shortcut && c.shortcut !== 'none (click only)') { const k = c.shortcut.toLowerCase().replace('⌘ enter', 'meta+enter'); setTimeout(() => KEYS[k] && KEYS[k](), 400); } };
  const close = () => { pal.hidden = true; pal.innerHTML = ''; };
  pal.onclick = e => { if (e.target === pal) close(); const li = e.target.closest('li[data-i]'); if (li) run(filtered[+li.dataset.i]); };
  pal.onkeydown = e => {
    if (e.key === 'Escape') { close(); return; }
    if (e.key === 'ArrowDown') { sel = Math.min(filtered.length - 1, sel + 1); e.preventDefault(); const v = inp().value; draw(); inp().value = v; inp().focus(); return; }
    if (e.key === 'ArrowUp') { sel = Math.max(0, sel - 1); e.preventDefault(); const v = inp().value; draw(); inp().value = v; inp().focus(); return; }
    if (e.key === 'Enter') { run(filtered[sel]); return; }
  };
  pal.oninput = e => { const q = e.target.value.toLowerCase().trim(); filtered = items.filter(c => (c.name + ' ' + c.summary + ' ' + (c.href || '')).toLowerCase().includes(q)); sel = 0; const v = e.target.value; draw(); inp().value = v; inp().focus(); inp().setSelectionRange(v.length, v.length); };
}

// ---------- new draft dialog ----------
async function newDraft(withFile) {
  const v = await dialog(withFile ? 'Upload case data' : 'New draft', `<label class="fld">Case ID<input name="case_id" required placeholder="C-1043"></label><label class="fld">Report type<select name="type"><option value="initial">Initial</option><option value="correct">Corrected</option><option value="continuing">Continuing activity</option></select></label><label class="fld">Prior BSA ID (corrected or continuing only)<input name="prior_bsa_id" pattern="\\d{14}" placeholder="14 digits"></label><label class="fld">Date detected<input name="detected_at" type="date" value="${new Date().toISOString().slice(0, 10)}"></label><label class="fld">Suspect identified?<select name="suspect_known"><option value="true">Yes (30-day deadline)</option><option value="false">No (60-day deadline)</option></select></label>${withFile ? `<label class="fld">Case data (CSV or JSON)<input name="file" type="file" accept=".csv,.json" required></label>` : ''}`, withFile ? 'Create and upload' : 'Create draft');
  if (!v) return;
  try {
    const d = await api('POST', '/v1/drafts', {case_id: v.case_id, type: v.type, prior_bsa_id: v.prior_bsa_id || '', detected_at: v.detected_at, suspect_known: v.suspect_known === 'true'});
    if (withFile && v.file && v.file.size) { const fd = new FormData(); fd.append('file', v.file); await api('POST', `/v1/drafts/${d.id}/loads`, fd); }
    toast(`Draft created for ${v.case_id}`); nav(`/drafts/${d.id}`);
  } catch (e) { toast(e.message, true); }
}

route();
