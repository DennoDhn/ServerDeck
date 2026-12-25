import { h, icon, fill } from './dom.js';
import * as api from './api.js';
import { button, field, toast, askPassword, loading, problem, fail } from './ui.js';
import overview from './views/overview.js';
import services from './views/services.js';
import files from './views/files.js';
import workflows from './views/workflows.js';
import diagnostics from './views/diagnostics.js';
import backup from './views/backup.js';
import account from './views/account.js';

const views = { system: overview, services, files, workflows, diagnostics, backup, account };
const icons = { system: 'overview', services: 'services', files: 'files', workflows: 'workflows', diagnostics: 'diagnostics', backup: 'backup', account: 'account' };
const root = document.getElementById('app');
export const state = { session: null };
let cleanup = null;
let main = null;

const ranks = ['viewer', 'operator', 'admin'];
export const can = (role) => ranks.indexOf(state.session?.role) >= ranks.indexOf(role);

// A view can register a question to ask before it is left with unsaved work.
let guard = null;
export const setGuard = (f) => { guard = f; };
let current = '';

export function go(path) { location.hash = `#/${path}`; }

function route() {
  const [name, ...rest] = location.hash.replace(/^#\/?/, '').split('/');
  const mods = state.session.modules.map((m) => m.id);
  const id = (mods.includes(name) || name === 'account' || name === 'more') ? name : (mods[0] || 'account');
  return { id, args: rest.map((x) => { try { return decodeURIComponent(x); } catch { return x; } }) };
}

async function render() {
  if (!state.session) return;
  if (guard && location.hash !== current) {
    const target = location.hash;
    if (!(await guard())) { history.replaceState(null, '', current || '#/'); return; }
    guard = null;
    if (location.hash !== target) history.replaceState(null, '', target);
  }
  current = location.hash;
  const { id, args } = route();
  cleanup?.();
  cleanup = null;
  for (const a of root.querySelectorAll('[data-nav]')) {
    const on = a.dataset.nav === id || (a.dataset.nav === 'more' && ['diagnostics', 'backup', 'account', 'more'].includes(id));
    if (on) a.setAttribute('aria-current', 'page'); else a.removeAttribute('aria-current');
  }
  const view = h('div', { class: `view view-${id}` });
  fill(main, view);
  window.scrollTo(0, 0);
  if (id === 'more') { more(view); return; }
  try { cleanup = await views[id](view, args) || null; } catch (e) { fill(view, problem(e, render)); }
}

function navItems() {
  return [...state.session.modules, { id: 'account', name: 'Konto' }];
}

function more(el) {
  fill(el, h('h1', {}, 'Mehr'), h('nav', { class: 'list', 'aria-label': 'Weitere Bereiche' },
    navItems().filter((m) => !['system', 'services', 'files', 'workflows'].includes(m.id)).map((m) =>
      h('a', { class: 'item', href: `#/${m.id}` }, icon(icons[m.id]), h('span', { class: 'grow' }, m.name), icon('next')))));
}

function shell() {
  const nav = (m, cls = '') => h('a', { href: `#/${m.id}`, 'data-nav': m.id, class: cls }, icon(icons[m.id] || 'more'), h('span', {}, m.name));
  const mobile = ['system', 'services', 'files', 'workflows'];
  const conn = h('div', { class: 'offline', role: 'alert', hidden: true });
  main = h('main', { id: 'main', tabindex: -1 });
  fill(root, h('a', { class: 'skip', href: '#main', onclick: (e) => { e.preventDefault(); main.focus(); } }, 'Zum Inhalt'),
    h('nav', { class: 'nav', 'aria-label': 'Hauptnavigation' },
      h('div', { class: 'brand' }, h('strong', {}, 'ServerDeck'), h('small', {}, state.session.host)),
      navItems().map((m) => nav(m, mobile.includes(m.id) ? '' : 'wide')), nav({ id: 'more', name: 'Mehr' }, 'narrow')),
    h('div', { class: 'content' }, conn, main));
  const show = (on) => {
    conn.hidden = on;
    fill(conn, icon('warn'), h('span', {}, 'Keine Verbindung zum Server. Angezeigte Werte können veraltet sein.'));
    if (!on) reconnect();
  };
  stopConn?.();
  stopConn = api.onConnection(show);
  show(api.isOnline());
}
let stopConn = null;

let retry = null;
function reconnect(delay = 2000) {
  clearTimeout(retry);
  retry = setTimeout(async () => {
    if (document.hidden) return; // visibilitychange continues
    try { await check(); if (api.isOnline()) toast('Verbindung wiederhergestellt.'); }
    catch { reconnect(Math.min(delay * 1.7, 30000)); }
  }, delay);
}

// check asks the server who we are, after waking up or a change of network.
async function check() {
  const s = await api.get('session', null, { timeout: 6000 });
  if (!s.user) { if (state.session) login('Deine Sitzung ist abgelaufen. Bitte melde dich erneut an.'); return; }
  api.setCSRF(s.csrf);
  state.session = s;
}

function login(message = '') {
  // Keep the page behind it: an unsaved text survives an expired session.
  if (document.querySelector('.login')) return;
  const resume = !!state.session;
  const user = h('input', { name: 'username', autocomplete: 'username', autocapitalize: 'none', autocorrect: 'off', spellcheck: 'false', required: true, enterkeyhint: 'next' });
  if (resume) user.value = state.session.user;
  const pass = h('input', { type: 'password', name: 'password', autocomplete: 'current-password', required: true, enterkeyhint: 'go' });
  const otp = h('input', { name: 'code', inputmode: 'numeric', autocomplete: 'one-time-code', maxlength: 7 });
  const otpField = field('Einmalcode', otp);
  otpField.hidden = true;
  const msg = h('p', { class: 'form-error', role: 'alert' }, message);
  const submit = h('button', { class: 'btn primary' }, 'Anmelden');
  const box = h('dialog', { class: 'login', 'aria-label': 'Anmeldung', oncancel: (e) => e.preventDefault() }, h('form', {
    onsubmit: async (e) => {
      e.preventDefault();
      submit.disabled = true;
      msg.textContent = '';
      try {
        const s = await api.post('login', { user: user.value.trim().toLowerCase(), password: pass.value, code: otp.value });
        const same = resume && state.session.user === s.user;
        state.session = s;
        api.setCSRF(s.csrf);
        box.close();
        box.remove();
        if (!same) { guard = null; shell(); await render(); }
      } catch (x) {
        msg.textContent = x.message;
        if (x.code === 'totp_required') { otpField.hidden = false; otp.focus(); } else pass.select();
      } finally { submit.disabled = false; }
    },
  }, h('img', { src: 'icons/icon.svg', alt: '', width: 64, height: 64 }), h('h1', {}, 'ServerDeck'), field('Benutzername', user), field('Passwort', pass), otpField, msg, submit));
  document.body.append(box);
  box.showModal();
  (resume ? pass : user).focus();
}

export async function logout() {
  await api.post('logout');
  location.hash = '';
  location.reload();
}

async function start() {
  fill(root, loading('Verbindung wird aufgebaut'));
  try {
    const s = await api.get('session');
    if (!s.user) { fill(root); login(); return; }
    state.session = s;
    api.setCSRF(s.csrf);
    shell();
    await render();
  } catch (e) {
    fill(root, h('div', { class: 'startup' }, problem(e, start), h('p', {}, 'Bist du im Heimnetz oder per VPN verbunden? ServerDeck ist von außen absichtlich nicht erreichbar.')));
  }
}

api.setHandlers({ login: () => state.session && login('Deine Sitzung ist abgelaufen. Bitte melde dich erneut an.'), confirm: askPassword });
window.addEventListener('hashchange', () => render().catch(fail));
const wake = () => { if (!document.hidden && state.session) check().catch(() => reconnect()); };
document.addEventListener('visibilitychange', wake);
window.addEventListener('online', wake);
window.addEventListener('pageshow', (e) => e.persisted && wake());

if (!api.DEMO && 'serviceWorker' in navigator && window.isSecureContext) {
  navigator.serviceWorker.register('sw.js', { updateViaCache: 'none' }).then((reg) => {
    const offer = (w) => {
      if (document.querySelector('.update')) return;
      document.body.append(h('div', { class: 'update', role: 'status' }, h('span', {}, 'Eine neue Version der Oberfläche ist bereit.'),
        button('Neu laden', async () => {
          if (guard && !(await guard())) return;
          navigator.serviceWorker.addEventListener('controllerchange', () => location.reload(), { once: true });
          w.postMessage('activate');
        }, { kind: 'primary' })));
    };
    if (reg.waiting && reg.active) offer(reg.waiting);
    reg.addEventListener('updatefound', () => {
      if (!reg.active) return; // first installation, nothing to replace
      const w = reg.installing;
      w.addEventListener('statechange', () => w.state === 'installed' && offer(w));
    });
    document.addEventListener('visibilitychange', () => !document.hidden && reg.update().catch(() => {}));
  }).catch(() => {}); // e.g. certificate not trusted yet: the app works without it
}

start();
