'use strict';
/* Space Bridge Link interface, shared by Windows and Android. No dependencies. */
const $ = s => document.querySelector(s);
const esc = s => String(s ?? '').replace(/[&<>"']/g, c => ({'&':'&amp;','<':'&lt;','>':'&gt;','"':'&quot;',"'":'&#39;'}[c]));
const phone = () => matchMedia('(max-width:640px)').matches;
const touch = () => matchMedia('(pointer:coarse)').matches;
const A = window.Android || null;

let S = null;                       // engine state
let P = {roots: [], places: []};    // drives and quick access
let hist = [{t: 'home'}], at = 0;
const sel = new Map();              // path -> entry, kept while moving between folders
let L = null;                       // current listing {entries, total, shown, scanned, error}
let sort = {by: 'name', dir: 1}, view = 'details', query = '', anchor = null;
let rep = {};                       // storage reports by root
let folderRep = null;
const here = () => hist[at];

async function api(path, body, method) {
  const r = await fetch('/api/' + path, method || body !== undefined ? {method: method || 'POST', body: body instanceof Blob ? body : JSON.stringify(body ?? {})} : {});
  const j = await r.json().catch(() => ({error: 'Space Bridge Link stopped responding. Close it and open it again.'}));
  if (!r.ok) throw new Error(j.error || 'Something went wrong.');
  return j;
}
const enc = encodeURIComponent;
let toastT;
function toast(m) { const t = $('#toast'); t.textContent = m; t.classList.add('show'); clearTimeout(toastT); toastT = setTimeout(() => t.classList.remove('show'), 4200); }
const tryDo = f => f().catch(e => toast(e.message));

/* ---- formatting ---- */
function size(n) {
  if (n < 0 || n == null) return '';
  const k = S && S.self.platform === 'android' ? 1000 : 1024; // matches what each system shows itself
  const u = ['bytes', 'KB', 'MB', 'GB', 'TB']; let i = 0;
  while (n >= k && i < 4) { n /= k; i++; }
  return (i === 0 || n >= 100 ? Math.round(n) : n.toFixed(1)) + ' ' + u[i];
}
const count = n => n.toLocaleString();
const items = n => count(n) + (n === 1 ? ' item' : ' items');
const files = n => count(n) + (n === 1 ? ' file' : ' files');
const dfmt = new Intl.DateTimeFormat(undefined, {dateStyle: 'short', timeStyle: 'short'}), dshort = new Intl.DateTimeFormat(undefined, {dateStyle: 'medium'});
const when = ms => dfmt.format(ms), day = ms => dshort.format(ms);
function eta(s) { return !isFinite(s) ? '' : s < 60 ? Math.max(1, Math.ceil(s)) + ' s left' : s < 3600 ? Math.ceil(s / 60) + ' min left' : (s / 3600).toFixed(1) + ' h left'; }

/* ---- icons ---- */
const line = (d, n = 18, w = 1.5) => `<svg class="ic" width="${n}" height="${n}" viewBox="0 0 20 20" fill="none" stroke="currentColor" stroke-width="${w}" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">${d}</svg>`;
const I = {
  back: '<path d="M16 10H4M9 5l-5 5 5 5"/>', fwd: '<path d="M4 10h12M11 5l5 5-5 5"/>', up: '<path d="M10 16V4M5 9l5-5 5 5"/>',
  refresh: '<path d="M15.5 7A6.2 6.2 0 1 0 16 11.500M16 3.500V7.500h-4"/>', find: '<circle cx="8.500" cy="8.500" r="5"/><path d="M12.300 12.300 16.500 16.500"/>',
  send: '<path d="M10 13V3M6 7l4-4 4 4M3.500 12v4h13v-4"/>', gear: '<circle cx="10" cy="10" r="2.600"/><path d="M10 2.500v2.200M10 15.300v2.200M2.500 10h2.200M15.300 10h2.200M4.700 4.700l1.600 1.600M13.700 13.700l1.600 1.600M15.300 4.700l-1.600 1.600M6.300 13.700l-1.600 1.600"/>',
  home: '<path d="M3 9.500 10 3.500l7 6V16.500h-4.500v-5h-5v5H3z"/>', bars: '<path d="M3 4v13M3 5.500h11M3 10.500h7M3 15.500h3.500" stroke-width="2"/>',
  bridge: '<path d="M1.500 14.500h17M6 5v12M14 5v12M1.500 11.500Q4.500 9.500 6 5.500 10 15.500 14 5.500 15.500 9.500 18.500 11.500"/>',
  plus: '<path d="M10 4v12M4 10h12"/>', x: '<path d="M5 5l10 10M15 5 5 15"/>', check: '<path d="M4.500 10.500 8.300 14 15.500 6.500"/>',
  list: '<path d="M7 5h10M7 10h10M7 15h10M3 5h.01M3 10h.01M3 15h.01"/>', tiles: '<rect x="3" y="3" width="6" height="6" rx="1"/><rect x="11" y="3" width="6" height="6" rx="1"/><rect x="3" y="11" width="6" height="6" rx="1"/><rect x="11" y="11" width="6" height="6" rx="1"/>',
  pc: '<rect x="2.500" y="3.500" width="15" height="10" rx="1.500"/><path d="M7 17h6M10 13.500V17"/>', phone: '<rect x="5.500" y="2" width="9" height="16" rx="2"/><path d="M9 15.500h2"/>',
  drive: '<rect x="2" y="6" width="16" height="8.500" rx="1.800"/><path d="M5 11.500h5M14.500 11.500h.01"/>', usb: '<path d="M6 8h8v9.500H6zM7.500 8V3h5v5"/>',
  photos: '<rect x="2.500" y="3.500" width="15" height="13" rx="1.800"/><circle cx="7" cy="8" r="1.400"/><path d="M3 14.500l4.500-4 3.500 3 2.500-2 3.500 3"/>', videos: '<rect x="2.500" y="4" width="15" height="12" rx="1.800"/><path d="M8.500 7.500v5l4-2.500z"/>',
  audio: '<path d="M7.500 15V4.500l8.500-1.500v10.500"/><circle cx="5.500" cy="15" r="2"/><circle cx="14" cy="13.500" r="2"/>', documents: '<path d="M5 2.500h6.500L15.500 6.500v11H5zM11.500 2.500v4h4M7.500 10.500h5.500M7.500 13.500h5.500"/>',
  open: '<path d="M8 4H4v12h12v-4M11 3.500h5.500V9M16 4l-7 7"/>', chev: '<path d="M7.500 5l5 5-5 5"/>', down: '<path d="M5 7.500l5 5 5-5"/>', desktop: '<rect x="2.500" y="3.500" width="15" height="10" rx="1.500"/><path d="M7 17h6"/>',
  sun: '<circle cx="10" cy="10" r="3.400"/><path d="M10 2.200v1.600M10 16.200v1.600M2.200 10h1.600M16.200 10h1.600M4.500 4.500l1.100 1.100M14.400 14.400l1.100 1.100M15.500 4.500l-1.100 1.100M5.600 14.400l-1.100 1.100"/>', moon: '<path d="M16.500 11.800A7 7 0 0 1 8.200 3.500a7 7 0 1 0 8.300 8.300z"/>',
  downloads: '<path d="M10 3v10M6 9l4 4 4-4M4 16.500h12"/>', folder: '<path d="M2.500 5h5l1.500 2h8.500v9h-15z"/>',
};
I.pictures = I.photos; I.music = I.audio;
const ic = (n, s, w) => line(I[n] || I.folder, s, w);
const devIcon = p => p === 'android' ? 'phone' : 'pc';
function bigIcon(kind, n = 40) {
  if (kind === 'folder') return `<svg width="${n}" height="${n}" viewBox="0 0 40 40" aria-hidden="true"><path fill="url(#g-back)" d="M4 9.500A2.500 2.500 0 0 1 6.500 7H15l4 4h14.500a2.500 2.500 0 0 1 2.500 2.500V16H4z"/><path fill="url(#g-front)" d="M4 15h32v15.500a2.500 2.500 0 0 1-2.500 2.500h-27A2.500 2.500 0 0 1 4 30.500z"/><path fill="none" stroke="#fff" stroke-opacity=".55" d="M5 15.500h30"/></svg>`;
  const g = {photos: '<path d="M11 28l6-7 4 4 3-3 5 6z"/><circle cx="24" cy="17.500" r="2"/>', videos: '<path d="M16 16v12l10-6z"/>', audio: '<path d="M17 15l9-2v11.500a3 3 0 1 1-2-2.800V17l-5 1v8.500a3 3 0 1 1-2-2.800z"/>', documents: '<path d="M13 17h14v2H13zM13 22h14v2H13zM13 27h9v2h-9z"/>', archives: '<path d="M18 11h2v3h-2zM20 14h2v3h-2zM18 17h2v3h-2zM20 20h2v3h-2zM17.500 24h5v5h-5z"/>', apps: '<path d="M13 16h6v6h-6zM21 16h6v6h-6zM13 24h6v6h-6zM21 24h6v6h-6z"/>'}[kind] || '<circle cx="20" cy="23" r="4"/>';
  return `<svg width="${n}" height="${n}" viewBox="0 0 40 40" aria-hidden="true"><path fill="var(--paper)" stroke="var(--hair2)" d="M8.500 5.500A2 2 0 0 1 10.500 3.500H25l6.500 6.500v24.500a2 2 0 0 1-2 2h-19a2 2 0 0 1-2-2z"/><path fill="none" stroke="var(--hair2)" d="M25 3.500V10h6.500"/><g fill="var(--${kind in KIND ? kind : 'system'})">${g}</g></svg>`;
}
const KIND = {photos: 'Photos', videos: 'Videos', audio: 'Audio', documents: 'Documents', archives: 'Archives and installers', apps: 'Apps', other: 'Other files', system: 'System and reserved'};
const KONE = {photos: 'image', videos: 'video', audio: 'audio', documents: 'document', archives: 'archive', apps: 'app file', other: 'file'};
function typeName(e) { if (e.dir) return 'File folder'; const m = /\.([^.]{1,8})$/.exec(e.name); return (m ? m[1].toUpperCase() + ' ' : '') + KONE[e.kind]; }

/* ---- the bridge: light crosses from sender to receiver as bytes arrive ---- */
function span(id, frac, toLeft, moving) {
  const d = '<path stroke-width="3" d="M4 50H276"/><path stroke-width="3.500" d="M70 12V58M210 12V58"/><path stroke-width="2" d="M4 44Q48 38 70 14Q140 72 210 14Q232 38 276 44"/>' +
    '<path stroke-width="1.200" d="M24 41v9M40 36v14M55 28v22M88 27v23M104 35v15M120 40v10M140 42.500v7.500M160 40v10M176 35v15M192 27v23M225 28v22M240 36v14M256 41v9"/>';
  const w = 280 * frac;
  const sparks = moving && Scene.moving ? `<g class="${toLeft ? 'left' : ''}"><circle class="spark" cy="50" r="2.600"/><circle class="spark b" cy="50" r="2"/><circle class="spark c" cy="50" r="2.300"/></g>` : '';
  return `<svg class="span" viewBox="0 0 280 80" aria-hidden="true"><circle cx="16" cy="65" r="14" fill="url(#g-world)"/><circle cx="268" cy="61" r="10" fill="url(#g-world)"/><clipPath id="c-${id}"><rect data-clip="${id}" x="${toLeft ? 280 - w : 0}" y="0" width="${w}" height="62"/></clipPath><g class="base">${d}</g><g class="lit" clip-path="url(#c-${id})">${d}</g>${sparks}</svg>`;
}

/* ---- navigation ---- */
function go(r, replace) {
  const was = here();
  if (replace) hist[at] = r; else { hist = hist.slice(0, at + 1); hist.push(r); at++; }
  travel(replace ? 0 : 1, was);
}
function step(d) { if (hist[at + d]) { const was = here(); at += d; travel(d, was); } }
/* Going in moves towards you, going back moves away. Within one storage report the page stays put and only the bars move. */
let entering = 0, stay = false;
function travel(d, was) {
  const r = here();
  stay = was.t === 'storage' && r.t === 'storage' && was.root === r.root;
  entering = stay ? 0 : d;
  if (!stay && d) Scene.nudge(d);
  load();
}
const ease = 'cubic-bezier(.22,.9,.28,1)', spring = 'cubic-bezier(.3,1.45,.45,1)';
function enter() {
  const d = entering; entering = 0;
  if (!d || !Scene.moving) return;
  [...$('#view').querySelectorAll('.tile,.row,.cell,.sec,.hero,.top,.seg.tall,.br,.card,.hist,.ni,.nh,.empty,.lh')].slice(0, 30).forEach((n, i) =>
    n.animate([{opacity: 0, transform: d > 0 ? 'translateY(14px) scale(.975)' : 'translateY(-8px) scale(1.02)'}, {opacity: 1, transform: 'none'}], {duration: 380, delay: i * 11, easing: ease, fill: 'backwards'}));
}
window.fbBack = () => { if ($('#dlg').open) { closeDlg(); return true; } if (closeMenu()) return true; if (at > 0) { step(-1); return true; } if (sel.size) { sel.clear(); paintSel(); return true; } return false; };

let loadId = 0;
async function load(keep) {
  const r = here(), id = ++loadId;
  if (!keep) { query = ''; $('#q').value = ''; $('#find').classList.remove('has'); anchor = null; }
  if (r.t === 'folder' || r.t === 'lib') {
    if (!keep) { L = null; if (r.t === 'lib') view = r.kind === 'photos' || r.kind === 'videos' ? 'tiles' : 'details'; else view = localStorage.view || 'details'; sort = r.t === 'lib' ? {by: 'none', dir: 1} : {by: 'name', dir: 1}; }
    if (!keep) paint();
    try {
      const j = r.t === 'folder' ? await api('browse?path=' + enc(r.path)) : await api(`library?kind=${r.kind}&offset=0`);
      if (id !== loadId) return;
      L = {...j, shown: 300};
    } catch (e) { if (id !== loadId) return; L = {entries: [], error: e.message}; }
  } else L = null;
  if (r.t === 'storage') { paint(); enter(); await loadStorage(); if (id !== loadId) return; }
  const scroll = !keep && !stay; if (!keep) stay = false;
  paint(); enter();
  if (scroll) $('#view').scrollTop = 0;
}

function paint() { paintBar(); paintCmd(); paintNav(); paintView(); paintPane(); paintStatus(); }
const last = new Map();
function html(el, s, key = s) { // re-render only when something changed, keeping focus
  if (last.get(el) === key) return false;
  last.set(el, key);
  const f = el.contains(document.activeElement) ? document.activeElement.dataset.key : null;
  const old = el.id === 'view' && Scene.moving ? new Map([...el.querySelectorAll('[data-m]')].map(n => [n.dataset.m, n.style.width])) : null;
  el.innerHTML = s;
  if (old) [...el.querySelectorAll('[data-m]')].slice(0, 60).forEach((n, i) => {
    const from = old.get(n.dataset.m) ?? '0%';
    if (from !== n.style.width) n.animate([{width: from}, {width: n.style.width}], {duration: 620, delay: Math.min(i, 14) * 14, easing: ease, fill: 'backwards'});
  });
  if (f) el.querySelector(`[data-key="${CSS.escape(f)}"]`)?.focus();
  return true;
}

const placeName = p => { const a = [...P.places, ...P.roots].find(x => x.path === p); return a ? a.name : p.split(/[\\/]/).filter(Boolean).pop() || p; };
function title(r = here()) {
  return {home: 'Home', nav: 'Files', bridge: 'Bridge', storage: 'Storage', lib: KIND[r.kind], folder: r.path && placeName(r.path), device: S.peers.find(p => p.id === r.id)?.name || 'Device'}[r.t];
}
function crumbs(path) {
  const win = /^[A-Za-z]:/.test(path), sep = win ? '\\' : '/';
  const root = P.roots.filter(r => path.startsWith(r.path)).sort((a, b) => b.path.length - a.path.length)[0];
  const out = []; let cur = root ? root.path : win ? path.slice(0, 3) : '/';
  out.push([root ? root.name : cur, cur]);
  for (const s of path.slice(cur.length).split(sep).filter(Boolean)) { cur = cur.replace(/[\\/]$/, '') + sep + s; out.push([s, cur]); }
  return out;
}
function paintBar() {
  const r = here(), [b, f, u, re] = document.querySelectorAll('.navbtns .ib');
  b.innerHTML ||= ic('back'); f.innerHTML ||= ic('fwd'); u.innerHTML ||= ic('up'); re.innerHTML ||= ic('refresh'); $('.find-ic').innerHTML ||= ic('find', 16);
  b.disabled = at === 0; f.disabled = at >= hist.length - 1; u.disabled = !(r.t === 'folder' && L?.parent);
  $('#main').dataset.glass = {home: .3, device: .6, bridge: .6}[r.t] || 1; Scene.stir(600); paintLook();
  $('#find').style.display = r.t === 'folder' || r.t === 'lib' ? '' : 'none';
  $('#q').placeholder = 'Filter ' + title();
  const icon = {home: 'home', storage: 'bars', lib: r.kind, folder: 'folder', device: 'phone', bridge: 'bridge', nav: 'folder'}[r.t];
  let h = ic(icon, 17);
  if (phone()) h += `<span class="phone-title cut">${esc(title())}</span>`;
  else if (r.t === 'folder') h += crumbs(r.path).map(([n, p], i) => (i ? `<span class="sep">${ic('chev', 11)}</span>` : '') + `<button data-act="folder" data-path="${esc(p)}">${esc(n)}</button>`).join('') + '<span class="gap" data-act="typepath" title="Click to type a path"></span>';
  else h += `<button data-act="${r.t === 'storage' ? 'storage' : ''}">${esc(title())}</button><span class="gap" data-act="typepath"></span>`;
  if (html($('#addr'), h)) { const a = $('#addr'); a.scrollLeft = 1e6; a.classList.toggle('cutoff', a.scrollLeft > 0); }
}
function paintLook() {
  const n = Scene.dark ? 'Switch to light mode' : 'Switch to dark mode', b = $('#look');
  if (html(b, ic(Scene.dark ? 'sun' : 'moon', phone() ? 21 : 18))) { b.title = n; b.setAttribute('aria-label', n); }
}
/* The marker behind the current item flows from where it was. */
function flow(box, s) {
  const was = box.querySelector('.on')?.getBoundingClientRect();
  if (!html(box, s)) return;
  const el = box.querySelector('.on'), now = el?.getBoundingClientRect(); if (!was?.width || !now?.width || !Scene.moving) return;
  const x = was.left - now.left, y = was.top - now.top; if (!x && !y) return;
  const sx = 1 + Math.min(.35, Math.abs(x) / 700), sy = 1 + Math.min(.7, Math.abs(y) / 260);
  el.querySelector('.pill').animate([{transform: `translate(${x}px,${y}px)`}, {transform: `translate(${x * .4}px,${y * .4}px) scale(${sx},${sy})`, offset: .4}, {transform: 'none'}], {duration: 460, easing: ease});
}
function targets() { return S.peers.filter(p => p.trusted && p.online); }
function sendLabel() { const t = targets(); return t.length === 1 ? 'Send to ' + t[0].name : 'Send to…'; }
function paintCmd() {
  const r = here(), lst = r.t === 'folder' || r.t === 'lib', n = sel.size;
  let h = `<button class="btn go" data-act="send" data-key="send" ${n ? '' : 'disabled'}>${ic('send', 16)}<span class="cut" style="max-width:220px">${esc(sendLabel())}</span></button>${lst ? '<span class="cmdsep"></span>' : ''}`;
  if (lst) {
    h += `<button class="cb" data-act="all">Select all</button><button class="cb" data-act="none" ${n ? '' : 'disabled'}>Clear selection</button>`;
    if (S.self.platform === 'windows') h += `<button class="cb" data-act="reveal" ${n === 1 || r.t === 'folder' ? '' : 'disabled'}>${ic('open', 15)}Show in File Explorer</button>`;
    h += '<span class="grow"></span>';
    if (r.t === 'folder' && L && !L.scanned && rootOf(r.path)) h += scanning(rootOf(r.path)) ? '<span class="muted small">Measuring folder sizes…</span>' : `<button class="cb" data-act="measure" title="Scan this drive so folders show their size">${ic('bars', 16)}Measure folder sizes</button>`;
    h += `<button class="ib" data-act="view" data-v="details" aria-label="Details view" title="Details" aria-pressed="${view === 'details'}">${ic('list', 17)}</button><button class="ib" data-act="view" data-v="tiles" aria-label="Tiles view" title="Tiles" aria-pressed="${view === 'tiles'}">${ic('tiles', 17)}</button>`;
  } else h += '<span class="grow"></span>';
  html($('#cmd'), h);
}
const rootOf = p => P.roots.filter(r => p.startsWith(r.path)).sort((a, b) => b.path.length - a.path.length)[0]?.path;
const scanning = root => !!S.scans[root]?.running;

const PILL = '<i class="pill"></i>';
function navItem(act, attrs, icon, name, on, extra = '') {
  return `<button class="ni ${on ? 'on' : ''}" data-act="${act}" ${attrs} data-key="n-${esc(act + attrs)}" ${on ? 'aria-current="page"' : ''}>${on ? PILL : ''}${ic(icon, phone() ? 21 : 18)}<span class="cut">${esc(name)}</span>${extra}</button>`;
}
function placesHTML() {
  const r = here();
  return '<div class="nh">All files by type</div>' + ['photos', 'videos', 'audio', 'documents'].map(k => navItem('lib', `data-kind="${k}"`, k, KIND[k], r.t === 'lib' && r.kind === k)).join('') +
    '<div class="nh">Quick access</div>' + P.places.map(p => navItem('folder', `data-path="${esc(p.path)}"`, p.icon, p.name, r.t === 'folder' && r.path === p.path)).join('') +
    `<div class="nh">${S.self.platform === 'android' ? 'This phone' : 'This PC'}</div>` + P.roots.map(p => navItem('folder', `data-path="${esc(p.path)}"`, p.kind === 'removable' ? 'usb' : S.self.platform === 'android' ? 'phone' : 'drive', p.name, r.t === 'folder' && r.path === p.path)).join('');
}
function paintNav() {
  const r = here();
  flow($('#nav'), navItem('home', '', 'home', 'Home', r.t === 'home') + navItem('storage', '', 'bars', 'Storage', r.t === 'storage') +
    '<div class="nh">Across the bridge</div>' + S.peers.filter(p => p.trusted).map(p => navItem('device', `data-id="${p.id}"`, devIcon(p.platform), p.name, r.t === 'device' && r.id === p.id, `<span class="dot ${p.online ? '' : 'off'}" title="${p.online ? 'Connected' : 'Not reachable'}"></span>`)).join('') +
    navItem('add', '', 'plus', 'Pair a device', false) + placesHTML() + '<span class="grow" style="min-height:12px"></span>' + navItem('settings', '', 'gear', 'Settings', false));
  const pend = S.transfers.some(t => t.status === 'active' || t.status === 'waiting');
  const tab = {home: 0, device: 3, bridge: 3, nav: 1, folder: 1, lib: 1, storage: 2}[r.t];
  flow($('#dock'), [['home', 'home', 'Home'], ['nav', 'folder', 'Files'], ['storage', 'bars', 'Storage'], ['bridge', 'bridge', 'Bridge']].map(([a, i, n], k) => `<button data-act="${a}" class="${tab === k ? 'on' : ''}" ${tab === k ? 'aria-current="page"' : ''}>${tab === k ? PILL : ''}${ic(i, 23)}${n}${a === 'bridge' && pend ? '<span class="badge"></span>' : ''}</button>`).join(''));
}

/* ---- views ---- */
function paintView() {
  const r = here(), v = $('#view');
  if (r.t === 'home') html(v, homeHTML());
  else if (r.t === 'nav') html(v, `<div style="padding:6px 6px 20px">${placesHTML()}</div>`);
  else if (r.t === 'storage') html(v, storageHTML());
  else if (r.t === 'bridge') { html(v, `<div class="pad">${paneHTML()}<div style="height:14px"></div><button class="btn" style="width:100%" data-act="settings">${ic('gear')}Settings</button></div>`, 'br' + paneKey()); live(); }
  else if (r.t === 'device') html(v, deviceHTML(r.id));
  else paintList();
}
function segHTML(root, cls = '') {
  const rp = rep[root.path];
  if (!rp) return `<div class="seg"><i data-m="u${esc(root.path)}" style="width:${100 * (root.total - root.free) / root.total}%;background:var(--photos)"></i></div>`;
  return `<div class="seg ${cls}">${rp.cats.filter(c => c.size > rp.total / 2000).map(c => `<i data-m="s${cls + c.key + esc(root.path)}" style="width:${100 * c.size / rp.total}%;background:var(--${c.key})" data-tip="${esc(KIND[c.key])}|${size(c.size)}, ${pct(c.size, rp.used)} of used space"></i>`).join('')}</div>`;
}
const pct = (a, b) => { const p = 100 * a / (b || 1); return p > 0 && p < 1 ? 'under 1%' : Math.round(p) + '%'; };
function homeHTML() {
  const ps = S.peers.filter(p => p.trusted), near = S.peers.filter(p => !p.trusted);
  let h = '<div class="pad"><h2 class="sec">Across the bridge</h2><div class="tiles">';
  for (const p of ps) h += `<button class="tile" data-act="device" data-id="${p.id}">${ic(devIcon(p.platform), 36, 1)}<div><div class="cut">${esc(p.name)}</div><small style="display:flex;align-items:center;gap:6px"><span class="dot ${p.online ? '' : 'off'}"></span>${p.online ? 'Connected' : 'Not reachable'}</small></div></button>`;
  for (const p of near) h += `<button class="tile dash" data-act="pair" data-id="${p.id}">${ic(devIcon(p.platform), 36, 1)}<div><div class="cut">${esc(p.name)}</div><small>Nearby. Select to pair</small></div></button>`;
  h += `<button class="tile dash" data-act="add">${ic('plus', 36, 1)}<div><div>Pair a device</div><small>${S.self.platform === 'android' ? 'Connect this phone to your PC' : 'Connect your phone to this PC'}</small></div></button></div>`;
  h += `<h2 class="sec">${S.self.platform === 'android' ? 'Storage' : 'Devices and drives'}</h2><div class="tiles">` + P.roots.map(r => `<button class="tile" data-act="${phone() ? 'storage' : 'folder'}" data-path="${esc(r.path)}" data-root="${esc(r.path)}">${ic(r.kind === 'removable' ? 'usb' : S.self.platform === 'android' ? 'phone' : 'drive', 36, 1)}<div><div class="cut">${esc(r.name)}</div>${segHTML(r)}<small>${size(rep[r.path]?.free ?? r.free)} free of ${size(rep[r.path]?.total ?? r.total)}</small></div></button>`).join('') + '</div>';
  h += '<h2 class="sec">Quick access</h2><div class="tiles">' + P.places.map(p => `<button class="tile" data-act="folder" data-path="${esc(p.path)}">${bigIcon('folder', 36)}<div class="cut">${esc(p.name)}</div></button>`).join('') + '</div></div>';
  return h;
}
function deviceHTML(id) {
  const p = S.peers.find(x => x.id === id && x.trusted);
  if (!p) return '<div class="empty"><p>This device isn’t paired any more.</p></div>';
  const ts = S.transfers.filter(t => t.peerId === id);
  return `<div class="pad stor"><div class="top">${ic(devIcon(p.platform), 52, .8)}<div><h1>${esc(p.name)}</h1><p class="muted">${p.online ? 'Connected' : 'Not reachable. Open Space Bridge Link on it and check it’s on the same Wi-Fi.'}</p></div></div>
    <div class="tl" style="margin-bottom:22px;flex-wrap:wrap"><button class="btn go" data-act="sendto" data-id="${id}" ${sel.size && p.online ? '' : 'disabled'}>${ic('send', 16)}${sel.size ? 'Send ' + items(sel.size) : 'Nothing selected yet'}</button><button class="btn" data-act="lib" data-kind="photos">Choose photos</button><button class="btn" data-act="unpair" data-id="${id}">Remove device</button></div>
    <h2 class="sec">History</h2>${ts.length ? ts.map(histHTML).join('') : '<p class="muted">Files you send or receive show up here.</p>'}</div>`;
}

/* ---- file list ---- */
function rows() {
  let a = L.entries;
  if (query) { const q = query.toLowerCase(); a = a.filter(e => e.name.toLowerCase().includes(q)); }
  if (sort.by === 'none') return a;
  const col = new Intl.Collator(undefined, {numeric: true, sensitivity: 'base'});
  const f = {name: (x, y) => col.compare(x.name, y.name), date: (x, y) => x.mtime - y.mtime, type: (x, y) => col.compare(typeName(x), typeName(y)), size: (x, y) => x.size - y.size}[sort.by];
  return [...a].sort((x, y) => (sort.by !== 'size' && y.dir - x.dir) || sort.dir * f(x, y) || col.compare(x.name, y.name));
}
let cur = [], before = new Map();
function thumb(e) { return (e.kind === 'photos' || (e.kind === 'videos' && A)) && !e.cloud ? `<img loading="lazy" decoding="async" alt="" src="/api/thumb?path=${enc(e.path)}&v=${e.mtime}">` : ''; }
function rowHTML(e, i, max) {
  const s = sel.has(e.path) ? 'sel' : '', ck = `<span class="ck" data-act="check"><b>${ic('check', 13, 2.4)}</b></span>`;
  const attr = `data-i="${i}" role="option" aria-selected="${!!s}" tabindex="${i ? -1 : 0}" draggable="${!touch()}"`;
  const w = max && e.size > 0 ? Math.max(1, 100 * e.size / max) : 0;
  if (view === 'tiles') return `<div class="cell ${s} ${thumb(e) ? '' : 'named'}" ${attr} title="${esc(e.name)}">${ck}<div class="th">${bigIcon(e.kind, 64)}${thumb(e)}</div><p class="cut">${esc(e.name)}</p></div>`;
  const sz = e.cloud ? 'Online only' : e.size < 0 ? '—' : size(e.size);
  return `<div class="row ${s}" ${attr}>${ck}<div class="nm">${bigIcon(e.kind, phone() ? 36 : 20)}<div class="cut"><div class="cut">${esc(e.name)}</div><div class="meta">${e.cloud ? 'Online only' : (e.size < 0 ? '' : size(e.size) + ', ') + day(e.mtime)}${w ? `<span class="m"><i style="width:${w}%"></i></span>` : ''}</div></div></div><div class="c-date muted cut">${when(e.mtime)}</div><div class="c-type muted cut">${esc(typeName(e))}</div><div class="sz num"><span class="m">${w ? `<i data-m="r${esc(e.path)}" style="width:${w}%"></i>` : ''}</span><span>${sz}</span></div></div>`;
}
function paintList() {
  const v = $('#view');
  if (!L) return html(v, '<div class="empty opening"><p>Opening…</p></div>');
  if (L.error) return html(v, `<div class="empty">${ic('folder', 48, .8)}<p>${esc(L.error)}</p><button class="btn" data-act="home">Go to Home</button></div>`);
  cur = rows();
  if (!cur.length) return html(v, `<div class="empty">${ic('folder', 48, .8)}<p>${query ? `Nothing here matches “${esc(query)}”.` : here().t === 'lib' ? `No ${KIND[here().kind].toLowerCase()} found in your folders.` : 'This folder is empty.'}</p></div>`);
  const max = here().t === 'folder' ? Math.max(...cur.map(e => e.cloud ? 0 : e.size)) : 0;
  const part = cur.slice(0, L.shown).map((e, i) => rowHTML(e, i, max)).join('');
  const hd = (k, n, c = '') => `<button class="${c}" data-act="sort" data-by="${k}">${n}${sort.by === k ? `<span aria-hidden="true">${sort.dir > 0 ? '▴' : '▾'}</span><span hidden>${sort.dir > 0 ? 'ascending' : 'descending'}</span>` : ''}</button>`;
  html(v, (view === 'tiles' ? `<div class="grid" role="listbox" aria-multiselectable="true">${part}</div>` : `<div class="list"><div class="lh"><span></span>${hd('name', 'Name')}${hd('date', 'Date modified')}${hd('type', 'Type', 'c-type')}${hd('size', 'Size')}</div><div role="listbox" aria-multiselectable="true">${part}</div></div>`) + (cur.length > L.shown || L.entries.length < (L.total || 0) ? '<div id="more" style="height:60px"></div>' : ''));
  const m = $('#more'); if (m) new IntersectionObserver((x, o) => { if (x[0].isIntersecting) { o.disconnect(); more(); } }, {root: v, rootMargin: '800px'}).observe(m);
}
async function more() {
  const l = L;
  l.shown += 300;
  if (l.shown > l.entries.length && l.entries.length < (l.total || 0)) {
    const j = await api(`library?kind=${here().kind}&offset=${l.entries.length}`).catch(() => null);
    if (!j || l !== L) return;
    if (!j.entries.length) l.total = l.entries.length; // the library shrank meanwhile
    l.entries.push(...j.entries);
  }
  const t = $('#view').scrollTop; paintList(); $('#view').scrollTop = t;
}
function paintSel() {
  document.querySelectorAll('#view [data-i]').forEach(n => { const on = sel.has(cur[n.dataset.i]?.path); n.classList.toggle('sel', on); n.setAttribute('aria-selected', on); });
  paintCmd(); paintPane(); paintStatus();
  if (here().t === 'device') paintView();
}
function pickRow(i, ev) {
  const e = cur[i]; if (!e) return;
  if (ev.shift && anchor != null) { if (!ev.ctrl) sel.clear(); for (let k = Math.min(anchor, i); k <= Math.max(anchor, i); k++) sel.set(cur[k].path, cur[k]); }
  else { if (ev.toggle) sel.has(e.path) ? sel.delete(e.path) : sel.set(e.path, e); else { sel.clear(); sel.set(e.path, e); } anchor = i; }
  paintSel();
}
function openEntry(e) {
  if (e.dir) return go({t: 'folder', path: e.path});
  if (A) return A.open(e.path);
  tryDo(() => api('open?path=' + enc(e.path), {}));
}
function paintStatus() {
  const r = here(), n = sel.size, k = [...sel.values()];
  const total = k.reduce((s, e) => s + Math.max(0, e.size), 0), unk = k.some(e => e.size < 0);
  const picked = n ? `${items(n)} selected${total ? ', ' + size(total) + (unk ? ' plus folders' : '') : ''}` : '';
  html($('#status'), `<span>${(r.t === 'folder' || r.t === 'lib') && L && !L.error ? items(query ? cur.length : L.total || L.entries.length) : ''}</span><span>${picked}</span><span class="grow"></span><span>Visible as ${esc(S.self.name)}</span>`);
  $('#tray').className = n ? 'on' : '';
  html($('#tray'), n ? `<button class="ib" data-act="none" aria-label="Clear selection">${ic('x')}</button><div><div class="cut">${items(n)}</div><div class="small cut">${total ? size(total) : 'Folders'}</div></div><button class="btn go" data-act="send">${ic('send')}<span class="cut" style="max-width:46vw">${esc(sendLabel())}</span></button>` : '');
}

/* ---- storage ---- */
async function loadStorage() {
  const r = here();
  if (!r.root) r.root = P.roots[0]?.path;
  if (!r.root) return;
  const st = S.scans[r.root];
  if (!st) { await api('scan?root=' + enc(r.root), {}).catch(e => toast(e.message)); return; }
  if (st.running) return;
  try {
    rep[r.root] = await api('scan/report?root=' + enc(r.root));
    folderRep = await api(`scan/folder?path=${enc(r.path || r.root)}&cat=${r.cat || ''}`);
  } catch (e) { folderRep = null; }
}
function storageHTML() {
  const r = here(), root = P.roots.find(x => x.path === r.root), st = S.scans[r.root], rp = rep[r.root];
  if (!root) return '<div class="empty"><p>No drives found.</p></div>';
  let h = '<div class="pad stor"><div class="top"><div class="pick">' + (P.roots.length > 1 ? P.roots.map(x => `<button class="cb" data-act="storage" data-root="${esc(x.path)}" aria-pressed="${x.path === r.root}">${ic(x.kind === 'removable' ? 'usb' : 'drive', 16)}${esc(x.name)}</button>`).join('') : `<h1>${esc(root.name)}</h1>`) + `</div><span class="grow"></span><button class="btn" data-act="rescan" ${st?.running ? 'disabled' : ''}>${ic('refresh', 15)}Scan again</button></div>`;
  const used = rp?.used ?? root.total - root.free;
  h += `<p class="hero">${size(used)}<small>used of ${size(rp?.total ?? root.total)}, ${size(rp?.free ?? root.free)} free</small></p>`;
  if (!rp || st?.running) {
    const u = st?.used || used;
    h += `<div class="scanbar"><i style="width:${Math.min(98, 100 * (st?.bytes || 0) / (u || 1))}%"></i></div><p class="muted num">Measuring. ${files(st?.files || 0)} so far. You can keep using Space Bridge Link.</p>`;
    if (!rp) return h + '</div>';
  }
  h += segHTML(root, 'tall');
  const cats = rp.cats.filter(c => c.size > 0).sort((a, b) => b.size - a.size), max = cats[0]?.size || 1;
  h += `<div class="bars" role="list" aria-label="Space used by type">` + cats.map(c => `<button class="br ${r.cat === c.key ? 'on' : ''}" data-act="cat" data-cat="${c.key}" data-key="c-${c.key}" aria-pressed="${r.cat === c.key}" data-tip="${KIND[c.key]}|${size(c.size)}, ${pct(c.size, rp.used)} of used space"><span class="l"><span class="sw" style="background:var(--${c.key})"></span><span class="cut">${KIND[c.key]}</span></span><span class="t"><i data-m="b${c.key}" style="width:${100 * c.size / max}%;background:var(--${c.key})"></i></span><span class="v num">${size(c.size)}</span></button>`).join('') + '</div>';
  if (rp.needsAccess && A) h += `<div class="note"><p>App sizes are counted under “System and reserved” until you allow usage access. Android asks for this separately.</p><button class="btn" data-act="usage">Allow usage access</button></div>`;
  if (rp.cloud > 0) h += `<div class="note"><p>${size(rp.cloud)} more is stored online only (such as OneDrive) and takes no space here.</p></div>`;
  if (r.cat === 'apps' && rp.apps.length) {
    const m = rp.apps[0].size;
    return h + `<h2 class="sec">Biggest apps</h2>` + rp.apps.slice(0, 60).map(a => `<div class="br" data-tip="${esc(a.name)}|${size(a.size)}, of which ${size(a.cache)} is cache"><span class="l"><span class="cut">${esc(a.name)}</span></span><span class="t"><i data-m="a${esc(a.name)}" style="width:${100 * a.size / m}%;background:var(--apps)"></i></span><span class="v lite num">${size(a.size)}</span></div>`).join('') + '</div>';
  }
  const f = folderRep; if (!f) return h + '</div>';
  const col = `var(--${r.cat || 'photos'})`, what = r.cat ? KIND[r.cat].toLowerCase() : 'files', path = r.path || r.root;
  h += `<h2 class="sec">${r.cat ? 'Folders with the most ' + what : 'Biggest folders'}<span class="grow"></span>${r.cat ? '<button class="link small" data-act="cat" data-cat="">Show all types</button>' : ''}</h2>`;
  const cr = crumbs(path); if (cr.length > 1) h += `<div class="crumbs">${cr.map(([n, p], i) => (i ? ic('chev', 10) : '') + `<button data-act="into" data-path="${esc(p)}">${esc(n)}</button>`).join('')}</div>`;
  const list = f.folders.slice(0, r.all ? 200 : 10), fm = Math.max(f.folders[0]?.size || 0, f.loose);
  const fr = (n, s, p) => `<${p ? `button data-act="into" data-path="${esc(p)}"` : 'div'} class="br"><span class="l">${bigIcon(p ? 'folder' : 'other', 20)}<span class="cut">${esc(n)}</span></span><span class="t"><i data-m="f${esc(p || '.')}" style="width:${100 * s / (fm || 1)}%;background:${col}"></i></span><span class="v lite num">${size(s)}</span></${p ? 'button' : 'div'}>`;
  h += list.map(x => fr(x.name, x.size, x.path)).join('') + (f.loose > 0 && (r.all || f.folders.length <= 10) ? fr('Files directly in this folder', f.loose) : '') || `<p class="muted">${r.cat === 'system' ? 'This space is managed by the system and isn’t visible as files.' : 'Nothing here.'}</p>`;
  if (f.folders.length > 10 && !r.all) h += `<button class="cb" data-act="allf">Show ${Math.min(200, f.folders.length) - 10} more folders</button>`;
  if (path !== r.root) h += `<button class="btn" style="margin-top:10px" data-act="folder" data-path="${esc(path)}">${ic('folder', 16)}Open this folder</button>`;
  if (f.biggest.length) h += `<h2 class="sec">Biggest ${what}</h2>` + f.biggest.slice(0, 20).map(b => `<button class="br" data-act="infolder" data-path="${esc(b.path)}" data-tip="${esc(b.name)}|${esc(b.path)}"><span class="l">${bigIcon(b.kind, 20)}<span class="cut">${esc(b.name)}</span></span><span class="t"><i data-m="g${esc(b.path)}" style="width:${100 * b.size / f.biggest[0].size}%;background:${col}"></i></span><span class="v lite num">${size(b.size)}</span></button>`).join('');
  return h + `<p class="small" style="margin-top:20px">${files(rp.files)} measured in ${rp.seconds < 1 ? 'under a second' : Math.round(rp.seconds) + ' s'}.${rp.skipped ? ` ${count(rp.skipped)} folders the system keeps private are counted under “System and reserved”.` : ''} Space Bridge Link only reads; it never deletes anything.</p></div>`;
}

/* ---- bridge pane ---- */
const ACTIVE = ['preparing', 'waiting', 'active'];
const tkey = t => [t.id, t.status, t.skipped.length, t.error].join();
function paneKey() { return JSON.stringify([S.self.name, S.peers, S.transfers.map(tkey), [...sel.keys()], phone()]); }
function activeHTML(t) {
  const out = t.dir === 'send', fr = t.total ? t.bytes / t.total : 0;
  return `<div class="card"><div class="ends"><span class="cut">${esc(S.self.name)}</span><span class="cut">${esc(t.peerName)}</span></div>${span(t.id, t.status === 'active' ? fr : 0, !out, t.status === 'active')}<div class="cut" data-cur="${t.id}"></div><div class="small num" data-num="${t.id}"></div><div class="tl"><span class="cut"></span><button class="btn" data-act="cancel" data-id="${t.id}">Cancel</button></div></div>`;
}
function live() {
  const act = S.transfers.find(t => t.status === 'active'); Scene.flow(act ? (act.dir === 'send' ? 1 : -1) : 0);
  for (const t of S.transfers) {
    if (!ACTIVE.includes(t.status)) continue;
    const fr = t.status === 'active' ? (t.total ? Math.min(1, t.bytes / t.total) : 1) : 0;
    document.querySelectorAll(`[data-clip="${t.id}"]`).forEach(c => { c.setAttribute('width', 280 * fr); c.setAttribute('x', t.dir === 'send' ? 0 : 280 - 280 * fr); });
    const a = t.status === 'preparing' ? 'Gathering files…' : t.status === 'waiting' ? (t.dir === 'send' ? `Waiting for ${t.peerName} to accept` : 'Waiting for your answer') : (t.current || 'Starting…');
    const b = t.status === 'active' ? `${size(t.bytes)} of ${size(t.total)}${t.rate > 0 ? `, ${size(t.rate)}/s, ${eta((t.total - t.bytes) / t.rate)}` : ''}${t.files > 1 ? `. File ${Math.min(t.files, t.doneFiles + 1)} of ${count(t.files)}` : ''}` : t.files ? `${files(t.files)}, ${size(t.total)}` : '';
    document.querySelectorAll(`[data-cur="${t.id}"]`).forEach(n => n.textContent = a);
    document.querySelectorAll(`[data-num="${t.id}"]`).forEach(n => n.textContent = b);
  }
}
function histHTML(t) {
  const n = t.files === 1 || !t.files ? (t.names[0] || 'Transfer') : files(t.files), ok = t.status === 'done';
  const verb = {done: t.dir === 'send' ? 'Sent to ' : 'Received from ', declined: '', failed: '', cancelled: ''}[t.status];
  let d = ok ? verb + esc(t.peerName) + ', ' + size(t.total) : esc(t.error || t.status);
  if (ok && t.skipped.length) d += `. ${files(t.skipped.length)} couldn’t be read and ${t.skipped.length === 1 ? 'was' : 'were'} left out: ${esc(t.skipped.slice(0, 3).join(', '))}`;
  return `<div class="hist"><span style="color:var(${ok ? '--good' : '--ink2'});margin-top:1px">${ic(ok ? 'check' : 'x', 17, 2)}</span><div><div class="cut">${esc(n)}</div><div class="small">${d}</div>${ok && t.dir === 'recv' && t.firstPath ? `<button class="link small" data-act="infolder" data-path="${esc(t.firstPath)}">Show in folder</button>` : ''}</div></div>`;
}
function paneHTML() {
  const act = S.transfers.filter(t => ACTIVE.includes(t.status) && !(t.dir === 'recv' && t.status === 'waiting')), old = S.transfers.filter(t => !ACTIVE.includes(t.status));
  const on = targets(), any = S.peers.some(p => p.trusted);
  let h = act.map(activeHTML).join('');
  if (sel.size && !phone()) {
    h += `<h2 class="sec">Ready to send<span class="grow"></span><button class="link small" data-act="none">Clear</button></h2><div class="picked">${[...sel.values()].slice(0, 40).map(e => `<div>${bigIcon(e.kind, 18)}<span class="cut">${esc(e.name)}</span><button class="ib" style="width:24px;height:24px" data-act="drop1" data-path="${esc(e.path)}" aria-label="Remove ${esc(e.name)}">${ic('x', 12)}</button></div>`).join('')}${sel.size > 40 ? `<div class="muted">and ${count(sel.size - 40)} more</div>` : ''}</div><div class="stack">${on.map(p => `<button class="btn go" data-act="sendto" data-id="${p.id}">${ic('send', 16)}<span class="cut">Send to ${esc(p.name)}</span></button>`).join('')}</div>`;
    if (!on.length) h += any ? '<p class="muted">None of your devices is reachable right now. Open Space Bridge Link on the other one.</p>' : '<button class="btn go" style="width:100%" data-act="add">Pair a device to send</button>';
  } else if (!act.length) {
    h += `<div class="card"><div class="ends"><span class="cut">${esc(S.self.name)}</span><span class="cut">${esc(on[0]?.name || 'No device yet')}</span></div>${span('idle', on.length ? 1 : .25, false)}<p class="muted">${on.length ? (phone() ? 'Connected. Pick files, then send them across.' : 'Connected. Select files, or drop them here, to send them across.') : any ? 'Open Space Bridge Link on your other device to connect.' : 'Pair your PC and phone once. After that they find each other on the same Wi-Fi.'}</p>${any ? '' : '<button class="btn go" style="width:100%;margin-top:10px" data-act="add">Pair a device</button>'}</div>`;
  }
  if (phone()) h += '<h2 class="sec">Devices</h2>' + S.peers.filter(p => p.trusted).map(p => `<button class="ni" data-act="device" data-id="${p.id}">${ic(devIcon(p.platform), 22)}<span class="cut">${esc(p.name)}</span><span class="dot ${p.online ? '' : 'off'}"></span></button>`).join('') + `<button class="ni" data-act="add">${ic('plus', 22)}<span class="cut">Pair a device</span></button>`;
  if (old.length) h += `<h2 class="sec">Recent<span class="grow"></span><button class="link small" data-act="clearhist">Clear list</button></h2>` + old.slice(0, 15).map(histHTML).join('');
  return h;
}
function paintPane() { if (!phone()) html($('#pane'), paneHTML(), paneKey()); else if (here().t === 'bridge') paintView(); live(); }

const greeted = new Set();
function paintOffers() {
  const fresh = html($('#offers'), S.transfers.filter(t => t.dir === 'recv' && t.status === 'waiting').map(t => `<div class="offer float" data-offer="${t.id}"><h3>${esc(t.peerName)} wants to send you ${t.files === 1 ? 'a file' : files(t.files)}</h3><p class="muted cut">${esc(t.names.join(', '))}${t.files > 3 ? '…' : ''}</p><p class="small cut">${size(t.total)}. Saves to ${esc(t.savedTo.split(/[\\/]/).slice(-2).join(' › '))}</p><div class="acts"><button class="btn" data-act="decline" data-id="${t.id}">Decline</button><button class="btn go" data-act="accept" data-id="${t.id}">Accept</button></div></div>`).join(''));
  if (fresh) document.querySelectorAll('[data-offer]').forEach(n => { if (!greeted.has(n.dataset.offer) && Scene.moving) n.animate([{opacity: 0, transform: 'translateY(40px) scale(.92)'}, {opacity: 1, transform: 'none'}], {duration: 520, easing: spring}); greeted.add(n.dataset.offer); });
}

/* ---- dialogs ---- */
let dlg = null;
function openDlg(name, h) { const d = $('#dlg'); dlg = name; html(d, h); if (!d.open) d.showModal(); }
function closeDlg() { if (dlg === 'pair') api('pair/answer', {ok: false}).catch(() => {}); dlg = null; last.delete($('#dlg')); $('#dlg').close(); }
function addHTML(keep) {
  const near = S.peers.filter(p => !p.trusted), other = S.self.platform === 'android' ? 'PC' : 'phone';
  return `<h2>Pair a device</h2><p class="muted">Open Space Bridge Link on your ${other}, on the same Wi-Fi. It should appear here within a few seconds.</p>
  <div style="margin:14px 0 4px">${near.length ? near.map(p => `<div class="devrow">${ic(devIcon(p.platform), 26, 1.2)}<div><div class="cut">${esc(p.name)}</div><small class="small">${esc(p.addr)}</small></div><button class="btn go" data-act="pair" data-id="${p.id}">Pair</button></div>`).join('') : `<p class="devrow muted"><span class="radar"></span>Looking for devices…</p>`}</div>
  <label class="field"><span>Not showing up? Type its address</span><span class="fl"><input type="text" id="ad" data-key="ad" placeholder="192.168.1.20:47811" inputmode="url" value="${esc(keep)}"><button class="btn" data-act="connect">Connect</button></span></label>
  <p class="small" style="margin-top:10px">This device’s address: <span class="sel-text">${esc(S.self.addrs?.slice(0, 2).join(' or ') || 'not on a network')}</span></p>
  <div class="acts"><button class="btn" data-act="close">Close</button></div>`;
}
function pairHTML(p) {
  const n = esc(p.name);
  if (p.status === 'done') return `<h2>Paired with ${n}</h2><p class="muted">You can now send files both ways. They’ll reconnect by themselves on the same Wi-Fi.</p><div class="acts"><button class="btn go" data-act="answer" data-ok="">Done</button></div>`;
  if (p.status === 'failed') return `<h2>Not paired</h2><p class="muted">${esc(p.error)}</p><div class="acts"><button class="btn" data-act="answer" data-ok="">Close</button></div>`;
  if (!p.code) return `<h2>Connecting to ${n}…</h2><div class="acts"><button class="btn" data-act="answer" data-ok="">Cancel</button></div>`;
  return `<h2>Is this code on ${n} too?</h2><p class="muted">If both screens show the same number, the connection is private to these two devices.</p><div class="code">${p.code.slice(0, 3)} ${p.code.slice(3)}</div>` +
    (p.status === 'waiting' ? `<p class="muted" style="text-align:center">Now confirm on ${n}.</p><div class="acts"><button class="btn" data-act="answer" data-ok="">Cancel</button></div>` : '<div class="acts"><button class="btn" data-act="answer" data-ok="">It’s different</button><button class="btn go" data-act="answer" data-ok="1" data-key="match">Codes match</button></div>');
}
const lookHTML = v => [['', 'pc', 'System'], ['light', 'sun', 'Light'], ['dark', 'moon', 'Dark']].map(([k, i, n]) => `<button type="button" class="${v === k ? 'on' : ''}" data-act="pickLook" data-v="${k}" aria-pressed="${v === k}">${v === k ? PILL : ''}${ic(i, 16)}${n}</button>`).join('');
function settings() {
  const s = S.self;
  openDlg('settings', `<h2>Settings</h2><label class="field"><span>Name other devices see</span><input type="text" id="s-name" maxlength="40" value="${esc(s.name)}"></label>
  <label class="field"><span>Save received files in</span><span class="fl"><input type="text" id="s-dir" value="${esc(s.saveDir)}" spellcheck="false">${s.canPick ? '<button class="btn" data-act="pickdir">Browse…</button>' : ''}</span></label>
  <div class="field"><span>Appearance</span><div class="choice" id="s-look" data-v="${s.theme}">${lookHTML(s.theme)}</div></div>
  <label class="check"><input type="checkbox" id="s-still" ${s.still ? 'checked' : ''}><span>Keep the background still and turn off animation</span></label>
  <label class="check"><input type="checkbox" id="s-auto" ${s.autoAccept ? 'checked' : ''}><span>Accept files from paired devices without asking</span></label>
  <p class="small" style="margin-top:16px">Space Bridge Link ${esc(s.version)}. Files go straight between your devices, encrypted, and never through the internet.</p>
  <div class="acts"><button class="btn" data-act="close">Cancel</button><button class="btn go" data-act="savesettings">Save</button></div>`);
}
function paintDlg() {
  const d = $('#dlg');
  if (S.pairing) openDlg('pair', pairHTML(S.pairing));
  else if (dlg === 'pair') { dlg = null; d.close(); last.delete(d); }
  else if (dlg === 'add') { const i = $('#ad'), v = i ? i.value : '', c = i?.selectionStart; openDlg('add', addHTML(v)); if (document.activeElement?.id === 'ad') $('#ad').setSelectionRange(c, c); else if ($('#ad').value !== v) $('#ad').value = v; }
}
function closeMenu() { const m = $('.menu'); m?.remove(); return !!m; }

async function sendTo(id) {
  if (!sel.size) return;
  const p = S.peers.find(x => x.id === id);
  await api('send', {to: id, paths: [...sel.keys()]});
  toast(`Sending ${items(sel.size)} to ${p.name}`);
  sel.clear(); paintSel();
  if (phone()) go({t: 'bridge'});
}
function infolder(path) {
  const d = path.replace(/[\\/][^\\/]*$/, '');
  go({t: 'folder', path: /^[A-Za-z]:$/.test(d) ? d + '\\' : d || '/'});
}

/* ---- light and dark ---- */
let saving = 0;
function setLook(b) { // show it at once, then remember it
  Scene.set(b.theme, Scene.still); last.delete($('#look')); paintLook();
  S.self.theme = b.theme; saving++; api('settings', b).catch(e => toast(e.message)).finally(() => saving--);
}

/* ---- actions ---- */
const acts = {
  back: () => step(-1), fwd: () => step(1), up: () => L?.parent && go({t: 'folder', path: L.parent}),
  refresh: async () => { await places(); load(true); },
  home: () => go({t: 'home'}), nav: () => go({t: 'nav'}), bridge: () => go({t: 'bridge'}),
  folder: d => go({t: 'folder', path: d.path}), lib: d => go({t: 'lib', kind: d.kind}), device: d => go({t: 'device', id: d.id}),
  storage: d => go({t: 'storage', root: d.root || here().root}), infolder: d => infolder(d.path),
  cat: d => go({t: 'storage', root: here().root, cat: here().cat === d.cat ? '' : d.cat}, true),
  into: d => go({t: 'storage', root: here().root, cat: here().cat, path: d.path}), allf: () => { here().all = true; paintView(); },
  rescan: () => tryDo(() => api('scan?root=' + enc(here().root), {})), measure: () => tryDo(() => api('scan?root=' + enc(rootOf(here().path)), {})),
  usage: () => A.openUsageAccess(),
  sort: d => { sort = {by: d.by, dir: sort.by === d.by ? -sort.dir : d.by === 'size' || d.by === 'date' ? -1 : 1}; paintList(); },
  view: d => { view = d.v; if (here().t === 'folder') localStorage.view = view; paintCmd(); paintList(); },
  all: () => { cur.forEach(e => sel.set(e.path, e)); paintSel(); }, none: () => { sel.clear(); paintSel(); }, drop1: d => { sel.delete(d.path); paintSel(); },
  reveal: () => tryDo(() => api('reveal?path=' + enc(sel.size === 1 ? [...sel.keys()][0] : here().path), {})),
  send: (d, el) => {
    const t = targets();
    if (t.length === 1) return tryDo(() => sendTo(t[0].id));
    if (!t.length) return S.peers.some(p => p.trusted) ? toast('None of your devices is reachable. Open Space Bridge Link on the other one.') : acts.add();
    const m = document.createElement('div'), b = el.getBoundingClientRect(); closeMenu();
    m.className = 'menu float'; m.style.left = b.left + 'px'; m.style.top = b.bottom + 4 + 'px';
    m.innerHTML = t.map(p => `<button data-act="sendto" data-id="${p.id}">${ic(devIcon(p.platform))}${esc(p.name)}</button>`).join('');
    document.body.append(m); m.querySelector('button').focus();
  },
  sendto: d => tryDo(() => sendTo(d.id)),
  cancel: d => api(`transfer/${d.id}/cancel`, {}), accept: d => { api(`transfer/${d.id}/accept`, {}); if (phone()) go({t: 'bridge'}); }, decline: d => api(`transfer/${d.id}/decline`, {}),
  clearhist: () => api('history/clear', {}),
  add: () => openDlg('add', addHTML('')), close: () => closeDlg(), settings,
  pair: d => tryDo(async () => { await api('pair', {id: d.id}); }),
  connect: () => tryDo(async () => { const r = await api('connect', {addr: $('#ad').value}); if (S.peers.find(p => p.id === r.id)?.trusted) { toast('Connected'); closeDlg(); } else await api('pair', {id: r.id}); }),
  answer: d => tryDo(() => api('pair/answer', {ok: !!d.ok})),
  unpair: d => { const p = S.peers.find(x => x.id === d.id); openDlg('unpair', `<h2>Remove ${esc(p.name)}?</h2><p class="muted">It won’t be able to send you files until you pair again. Files you already received stay.</p><div class="acts"><button class="btn" data-act="close">Keep</button><button class="btn go" data-act="unpair2" data-id="${esc(d.id)}">Remove</button></div>`); },
  unpair2: d => tryDo(async () => { await api('unpair', {id: d.id}); closeDlg(); go({t: 'home'}); }),
  pickdir: () => tryDo(async () => { const r = await api('pick?folder=1', {}); if (r[0]) $('#s-dir').value = r[0].path; }),
  savesettings: () => tryDo(async () => { const b = {name: $('#s-name').value, autoAccept: $('#s-auto').checked, still: $('#s-still').checked}; if ($('#s-dir').value !== S.self.saveDir) b.saveDir = $('#s-dir').value; await api('settings', b); closeDlg(); toast('Settings saved'); }),
  look: () => setLook({theme: Scene.dark ? 'light' : 'dark'}),
  pickLook: d => { flow($('#s-look'), lookHTML(d.v)); setLook({theme: d.v}); },
  files: () => A.requestFiles(),
  typepath: () => {
    const a = $('#addr'); html(a, `<input aria-label="Path" value="${esc(here().path || '')}" spellcheck="false">`);
    const i = a.firstChild; i.focus(); i.select();
    i.onkeydown = e => { if (e.key === 'Enter' && i.value.trim()) go({t: 'folder', path: i.value.trim()}); if (e.key === 'Escape') i.blur(); e.stopPropagation(); };
    i.onblur = () => paintBar();
  },
};
document.addEventListener('click', ev => {
  const b = ev.target.closest('[data-act]'), row = ev.target.closest('[data-i]');
  if (!ev.target.closest('.menu')) closeMenu();
  if (b && b.dataset.act === 'check' && row) return pickRow(+row.dataset.i, {toggle: true});
  if (b && acts[b.dataset.act]) { if (!b.disabled) acts[b.dataset.act](b.dataset, b); closeMenuAfter(b); return; }
  if (row) {
    const i = +row.dataset.i;
    if (touch()) { if (cur[i].dir && !sel.size) openEntry(cur[i]); else if (cur[i].dir) openEntry(cur[i]); else pickRow(i, {toggle: true}); return; }
    if (ev.detail === 1) before = new Map(sel);
    row.focus(); pickRow(i, {shift: ev.shiftKey, ctrl: ev.ctrlKey, toggle: ev.ctrlKey});
  } else if (ev.target.closest('#view') && (here().t === 'folder' || here().t === 'lib') && !touch()) { sel.clear(); paintSel(); }
});
const closeMenuAfter = b => { if (b.closest('.menu')) closeMenu(); };
document.addEventListener('dblclick', ev => { const r = ev.target.closest('[data-i]'); if (!r || touch() || ev.target.closest('.ck')) return;
  const e = cur[r.dataset.i];
  if (e.dir) { sel.clear(); before.forEach((v, k) => sel.set(k, v)); } // opening a folder is not choosing it
  openEntry(e);
});
let press; // long-press opens a file on touch screens
document.addEventListener('touchstart', ev => { const r = ev.target.closest('[data-i]'); clearTimeout(press); if (r) press = setTimeout(() => { const e = cur[r.dataset.i]; if (e && !e.dir) openEntry(e); press = null; }, 550); }, {passive: true});
for (const t of ['touchend', 'touchmove', 'touchcancel']) document.addEventListener(t, ev => { if (press === null && t === 'touchend') ev.preventDefault(); clearTimeout(press); press = undefined; }, {passive: false});
document.addEventListener('contextmenu', ev => { if (!ev.target.closest('input')) ev.preventDefault(); });
document.addEventListener('error', ev => { if (ev.target.tagName === 'IMG') { ev.target.closest('.cell')?.classList.add('named'); ev.target.remove(); } }, true);

document.addEventListener('keydown', ev => {
  if (ev.altKey && ev.key === 'ArrowLeft') return ev.preventDefault(), step(-1);
  if (ev.altKey && ev.key === 'ArrowRight') return ev.preventDefault(), step(1);
  if (ev.altKey && ev.key === 'ArrowUp') return ev.preventDefault(), acts.up();
  if (ev.key === 'F5') return ev.preventDefault(), acts.refresh();
  if (ev.target.tagName === 'INPUT') { if (ev.key === 'Enter' && ev.target.id === 'ad') acts.connect(); return; }
  if ($('#dlg').open) return;
  if (ev.key === 'Escape') { if (!closeMenu()) acts.none(); return; }
  if (!(here().t === 'folder' || here().t === 'lib') || !L) return;
  if (ev.ctrlKey && ev.key === 'a') return ev.preventDefault(), acts.all();
  if (ev.ctrlKey && ev.key === 'f') return ev.preventDefault(), $('#q').focus();
  if (ev.key === 'Backspace') return step(-1);
  const n = document.activeElement.closest?.('[data-i]'); if (!n && !['ArrowDown', 'ArrowUp'].includes(ev.key)) return;
  const i = n ? +n.dataset.i : -1, per = view === 'tiles' ? Math.max(1, Math.round($('.grid').clientWidth / ($('.cell').offsetWidth + 6))) : 1;
  const d = {ArrowDown: per, ArrowUp: -per, ArrowRight: view === 'tiles' ? 1 : 0, ArrowLeft: view === 'tiles' ? -1 : 0}[ev.key];
  if (d) { ev.preventDefault(); const k = Math.max(0, Math.min(cur.length - 1, n ? i + d : 0)), t = $(`#view [data-i="${k}"]`); if (t) { t.focus(); if (ev.shiftKey && anchor === null) anchor = Math.max(0, i); pickRow(k, {shift: ev.shiftKey}); } }
  else if (ev.key === 'Enter') { if (cur[i].dir && sel.size === 1) sel.delete(cur[i].path); openEntry(cur[i]); }
  else if (ev.key === ' ') { ev.preventDefault(); pickRow(i, {toggle: true}); }
});
$('#q').addEventListener('input', ev => { query = ev.target.value; $('#find').classList.toggle('has', !!query); if (L) L.shown = 300; paintList(); paintStatus(); });
$('#dlg').addEventListener('cancel', ev => { ev.preventDefault(); closeDlg(); });

/* tooltips on chart marks */
document.addEventListener('pointermove', ev => {
  const t = ev.pointerType === 'mouse' && ev.target.closest?.('[data-tip]'), b = $('#tip');
  if (!t) return void (b.hidden = true);
  const [a, c] = t.dataset.tip.split('|'); b.replaceChildren(Object.assign(document.createElement('b'), {textContent: a}), c); b.hidden = false;
  b.style.left = Math.min(ev.clientX + 14, innerWidth - b.offsetWidth - 8) + 'px'; b.style.top = Math.min(ev.clientY + 16, innerHeight - b.offsetHeight - 8) + 'px';
});

/* drag rows onto a device, or files from outside onto the window */
let inner = false, depth = 0;
document.addEventListener('dragstart', ev => { const r = ev.target.closest?.('[data-i]'); if (!r) return; const e = cur[r.dataset.i]; if (!sel.has(e.path)) { sel.clear(); sel.set(e.path, e); paintSel(); } inner = true; ev.dataTransfer.setData('text/plain', items(sel.size)); ev.dataTransfer.effectAllowed = 'copy'; });
document.addEventListener('dragend', () => { inner = false; document.querySelectorAll('.dropok').forEach(n => n.classList.remove('dropok')); });
const devTarget = ev => { const n = ev.target.closest?.('[data-act=device],[data-act=sendto]'); return n && targets().some(p => p.id === n.dataset.id) ? n : null; };
document.addEventListener('dragover', ev => { ev.preventDefault(); const n = inner && devTarget(ev); document.querySelectorAll('.dropok').forEach(x => x !== n && x.classList.remove('dropok')); if (n) n.classList.add('dropok'); ev.dataTransfer.dropEffect = inner && !n ? 'none' : 'copy'; });
document.addEventListener('dragenter', ev => { if (!inner && ev.dataTransfer.types.includes('Files')) { depth++; $('#drop').hidden = false; } });
document.addEventListener('dragleave', () => { if (!inner && --depth <= 0) { depth = 0; $('#drop').hidden = true; } });
document.addEventListener('drop', async ev => {
  ev.preventDefault(); depth = 0; $('#drop').hidden = true;
  if (inner) { const n = devTarget(ev); inner = false; if (n) tryDo(() => sendTo(n.dataset.id)); return; }
  const ents = [...ev.dataTransfer.items].filter(i => i.kind === 'file').map(i => i.webkitGetAsEntry?.() || i.getAsFile()).filter(Boolean); if (!ents.length) return;
  const batch = [...crypto.getRandomValues(new Uint8Array(8))].map(b => b.toString(16).padStart(2, '0')).join(''), tops = new Set();
  const put = async (e, rel) => {
    if (e instanceof File) { tops.add((await api(`drop?batch=${batch}&name=${enc(e.name)}`, e, 'PUT')).path); return; }
    if (e.isFile) { const f = await new Promise((a, b) => e.file(a, b)); tops.add((await api(`drop?batch=${batch}&name=${enc(rel + e.name)}`, f, 'PUT')).path); }
    else { const rd = e.createReader(); for (;;) { const c = await new Promise((a, b) => rd.readEntries(a, b)); if (!c.length) break; for (const k of c) await put(k, rel + e.name + '/'); } }
  };
  toast('Adding dropped files…');
  tryDo(async () => { for (const e of ents) await put(e, ''); for (const e of await api('describe', [...tops])) sel.set(e.path, e); paintSel(); toast(`Added ${items(tops.size)}`); });
});

/* ---- live state ---- */
async function places() { P = await api('places'); }
const seenScan = {}; let wasShared = '';
function onState(s) {
  const first = !S; S = s;
  if (first) return;
  for (const [root, sc] of Object.entries(s.scans)) {
    if (!sc.running && seenScan[root] !== sc.started) {
      seenScan[root] = sc.started;
      api('scan/report?root=' + enc(root)).then(x => { rep[root] = x; if (['storage', 'folder', 'home'].includes(here().t)) load(true); }).catch(() => {});
    }
  }
  const sh = s.shared.join('|');
  if (sh && sh !== wasShared) tryDo(async () => { const l = await api('describe', s.shared); api('shared', []); sel.clear(); l.forEach(e => sel.set(e.path, e)); paint(); acts.send({}, $('#tray .btn') || $('#cmd .btn')); });
  wasShared = sh;
  if (!saving) { Scene.set(s.self.theme, s.self.still); paintLook(); }
  paintNav(); paintCmd(); paintPane(); paintStatus(); paintOffers(); paintDlg();
  if (['home', 'storage', 'device', 'bridge'].includes(here().t)) paintView();
}
window.fbAppsChanged = () => { if (here().t === 'storage') load(true); };
window.fbResume = () => { Scene.stir(); boot(); };
/* Android: space taken by the status bar, gesture bar and any camera cut-out, in CSS pixels */
window.fbInsets = (t, r, b, l) => { const s = document.documentElement.style; s.setProperty('--top', t + 'px'); s.setProperty('--right', r + 'px'); s.setProperty('--bottom', b + 'px'); s.setProperty('--left', l + 'px'); Scene.stir(); };
if (A?.insets) fbInsets(...JSON.parse(A.insets()));

let es;
async function boot() {
  if (A && !A.hasFiles()) {
    $('#app').style.display = 'none';
    let g = $('#gate'); if (!g) { g = document.createElement('div'); g.id = 'gate'; document.body.append(g); }
    g.innerHTML = `<div class="empty" style="height:100vh;color:var(--ink)"><img src="icon.svg" width="84" height="84" alt=""><h1 style="font:600 24px/1.2 var(--display)">Let Space Bridge Link see your files</h1><p class="muted">It needs access to all files to send them, save what you receive, and measure what’s using your space. Nothing is uploaded or deleted.</p><button class="btn go" data-act="files">Allow access</button></div>`;
    return;
  }
  $('#gate')?.remove(); $('#app').style.display = '';
  if (es) { if (es.readyState === 2) connect(); await places().catch(() => {}); return load(true); }
  S = await api('state'); await places(); connect(); load();
}
function connect() {
  es = new EventSource('/api/events');
  es.onmessage = m => onState(JSON.parse(m.data));
}
matchMedia('(prefers-color-scheme:dark)').addEventListener('change', () => S && paintLook());
addEventListener('resize', () => { last.clear(); if (S) { paint(); paintOffers(); } });
boot().catch(e => toast(e.message));
