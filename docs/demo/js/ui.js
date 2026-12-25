import { h, icon, fill } from './dom.js';
import * as api from './api.js';

export function toast(msg, kind = 'ok') {
  const t = h('div', { class: `toast ${kind}` }, icon(kind === 'ok' ? 'ok' : 'error'), h('span', {}, msg));
  document.getElementById('toasts').append(t);
  setTimeout(() => t.remove(), kind === 'ok' ? 3500 : 7000);
}

export const fail = (e) => { if (e?.code !== 'login_required') toast(e?.message || 'Unbekannter Fehler.', 'error'); };

// button runs an async action, blocks double taps and reports errors.
export function button(label, onclick, { kind = '', ico, title, disabled, type = 'button' } = {}) {
  const b = h('button', { type, class: `btn ${kind}`, title, disabled, 'aria-label': label ? null : title }, ico && icon(ico), label && h('span', {}, label));
  b.addEventListener('click', async (ev) => {
    if (b.getAttribute('aria-busy') === 'true') return;
    b.setAttribute('aria-busy', 'true');
    try { await onclick?.(ev); } catch (e) { fail(e); } finally { b.removeAttribute('aria-busy'); }
  });
  return b;
}

const states = { running: ['ok', 'läuft'], stopped: ['stop', 'gestoppt'], unknown: ['unknown', 'kein Status'], ok: ['ok', 'in Ordnung'], warn: ['warn', 'Hinweis'], error: ['error', 'Fehler'], info: ['unknown', 'Info'] };
export function status(state, text) {
  const [i, t] = states[state] || states.unknown;
  return h('span', { class: `status ${state}` }, icon(i), text || t);
}

export const loading = (text = 'Wird geladen') => h('div', { class: 'state', role: 'status' }, h('span', { class: 'spinner' }), text);
export const empty = (title, text, action) => h('div', { class: 'state' }, h('strong', {}, title), text && h('p', {}, text), action);
export const problem = (e, retry) => h('div', { class: 'state', role: 'alert' }, icon('error'), h('strong', {}, 'Das hat nicht geklappt'),
  h('p', {}, e.message), retry && button('Erneut versuchen', retry));

// load shows loading, result or error in el.
export async function load(el, get, render) {
  el.classList.add('stack');
  fill(el, loading());
  try { const d = await get(); if (el.isConnected || !el.dataset.live) fill(el, render(d)); }
  catch (e) { fill(el, problem(e, () => load(el, get, render))); }
}

export function panel(title, ...kids) {
  return h('section', { class: 'panel' }, title && h('h2', {}, title), kids);
}
export const row = (label, value) => h('div', { class: 'row' }, h('dt', {}, label), h('dd', {}, value ?? 'nicht verfügbar'));
export const rows = (...r) => h('dl', { class: 'rows' }, r);

export function field(label, input, hint) {
  const id = input.id || `f${Math.random().toString(36).slice(2)}`;
  input.id = id;
  if (hint) input.setAttribute('aria-describedby', `${id}h`);
  return h('div', { class: 'field' }, h('label', { for: id }, label), input, hint && h('small', { id: `${id}h` }, hint));
}

// dialog resolves with whatever done() receives; closing it resolves undefined.
export function dialog(title, build) {
  return new Promise((resolve) => {
    const opener = document.activeElement;
    let result;
    const d = h('dialog', { class: 'dialog', 'aria-label': title });
    const done = (v) => { result = v; d.close(); };
    fill(d, h('header', {}, h('h2', {}, title), button('', () => done(), { ico: 'close', kind: 'plain', title: 'Schließen' })), h('div', { class: 'dialog-body' }, build(done, d)));
    d.addEventListener('close', () => { d.remove(); opener?.focus?.({ preventScroll: true }); resolve(result); });
    document.body.append(d);
    d.showModal();
  });
}

export function confirm(title, text, action, { danger = false, word } = {}) {
  return dialog(title, (done) => {
    const input = word && h('input', { autocomplete: 'off', autocapitalize: 'none', autocorrect: 'off', spellcheck: 'false' });
    const go = button(action, () => done(true), { kind: danger ? 'danger' : 'primary', disabled: !!word });
    input?.addEventListener('input', () => { go.disabled = input.value.trim() !== word; });
    return [[text].flat().map((t) => (typeof t === 'string' ? h('p', {}, t) : t)), word && field(`Zur Bestätigung „${word}“ eingeben`, input),
      h('div', { class: 'actions' }, button('Abbrechen', () => done(false)), go)];
  });
}

export function prompt(title, label, value = '', action = 'Speichern') {
  return dialog(title, (done, d) => {
    const input = h('input', { value, autocomplete: 'off', autocapitalize: 'none', autocorrect: 'off', spellcheck: 'false', enterkeyhint: 'done' });
    setTimeout(() => { if (d.open) { input.focus(); input.select(); } });
    return h('form', { onsubmit: (e) => { e.preventDefault(); if (input.value.trim()) done(input.value.trim()); } }, field(label, input),
      h('div', { class: 'actions' }, button('Abbrechen', () => done()), h('button', { class: 'btn primary' }, action)));
  });
}

let asking = null;
export function askPassword() {
  asking ||= dialog('Mit Passwort bestätigen', (done, d) => {
    const input = h('input', { type: 'password', autocomplete: 'current-password', required: true, enterkeyhint: 'go' });
    const msg = h('p', { class: 'form-error', role: 'alert' });
    const go = h('button', { class: 'btn primary' }, 'Bestätigen');
    setTimeout(() => d.open && input.focus());
    return h('form', {
      onsubmit: async (e) => {
        e.preventDefault();
        go.disabled = true;
        try { await api.post('confirm', { password: input.value }); done(true); }
        catch (x) { msg.textContent = x.message; input.select(); } finally { go.disabled = false; }
      },
    }, h('p', {}, 'Diese Aktion verändert den Server. Die Bestätigung gilt fünf Minuten.'), field('Passwort', input), msg,
    h('div', { class: 'actions' }, button('Abbrechen', () => done(false)), go));
  }).finally(() => { asking = null; });
  return asking;
}

export async function copy(text, what = 'Text') {
  try { await navigator.clipboard.writeText(text); toast(`${what} kopiert.`); }
  catch {
    await dialog('Zum Kopieren markieren', () => {
      const t = h('textarea', { readonly: true, rows: 8, class: 'code' });
      t.value = text;
      setTimeout(() => t.select());
      return t;
    });
  }
}

export function meter(label, value, max, text, note) {
  const p = max ? Math.min(100, value / max * 100) : 0;
  const bar = h('div', { class: 'meter-fill' });
  bar.style.width = `${p}%`;
  return h('div', { class: 'meter' }, h('div', { class: 'meter-head' }, h('span', {}, label), h('strong', {}, text)),
    h('div', { class: 'meter-track', role: 'meter', 'aria-label': label, 'aria-valuemin': 0, 'aria-valuemax': 100, 'aria-valuenow': Math.round(p) }, bar), note && h('small', {}, note));
}

export const segmented = (options, value, onchange, label) => h('div', { class: 'segmented', role: 'group', 'aria-label': label },
  options.map(([v, t]) => h('button', { type: 'button', 'aria-pressed': String(v === value), onclick: () => onchange(v) }, t)));
