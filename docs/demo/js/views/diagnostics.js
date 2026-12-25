import { h, icon, fill } from '../dom.js';
import * as api from '../api.js';
import { button, dialog, empty, load, segmented, status, copy } from '../ui.js';
import { can } from '../app.js';

export default async function diagnostics(el) {
  const f = { src: null, q: '', level: '', hours: '' };
  const box = h('div', {}), bar = h('div', { class: 'filters' });
  const q = () => ({ q: f.q, level: f.level, hours: f.hours });
  const anon = h('input', { type: 'checkbox' });
  const show = () => load(box, () => (f.src === 'serverdeck' ? api.get('diagnostics/events', q()) : api.get(`diagnostics/log/${encodeURIComponent(f.src)}`, q())), (d) => {
    const l = d.lines || d.events.map((e) => ({ time: e.time, level: e.level, proc: e.action, msg: [e.user && `Benutzer ${e.user}`, e.remote, e.msg, e.data && JSON.stringify(e.data)].filter(Boolean).join(', ') }));
    if (!l.length) return empty('Keine passenden Einträge', f.q || f.level || f.hours ? 'Lockere die Filter.' : 'Dieses Protokoll ist leer.');
    return [h('ol', { class: 'log' }, l.map((x) => h('li', { class: x.level }, h('div', { class: 'log-head' }, status(x.level, { error: 'Fehler', warn: 'Warnung', info: 'Info' }[x.level]), x.time && h('time', { datetime: x.time }, new Date(x.time).toLocaleString('de-DE')), x.proc && h('span', {}, x.proc),
      button('', () => copy(`${x.time || ''} ${x.proc || ''}: ${x.msg}`, 'Eintrag'), { ico: 'copy', kind: 'plain', title: 'Eintrag kopieren' })), h('p', {}, x.msg)))),
    d.truncated && h('p', { class: 'muted' }, 'Es gibt weitere Treffer. Grenze die Suche ein oder exportiere das Protokoll.')];
  });
  const exp = () => dialog('Protokoll exportieren', () => [h('p', {}, 'Exportiert wird die aktuelle Filterauswahl. Zugangsdaten werden maskiert.'), h('label', { class: 'check-row' }, anon, 'Netzwerkadressen maskieren'), h('div', { class: 'actions' }, ['txt', 'json', 'csv'].map((x) => button(x.toUpperCase(), () => api.download(`diagnostics/export/${encodeURIComponent(f.src)}`, { ...q(), format: x, anon: anon.checked ? 1 : '' }))))]);
  const report = () => dialog('Diagnosebericht', () => [h('p', {}, 'Ein ZIP-Archiv mit Systemdaten, Diensten, Prozessen und Protokollen, aufbereitet für die Analyse durch einen KI-Assistenten.'), h('p', {}, 'Zugangsdaten werden anhand von Mustern maskiert. Das kann Lücken haben, lies den Bericht vor dem Weitergeben durch.'), h('label', { class: 'check-row' }, anon, 'Netzwerkadressen und Hostnamen maskieren'), h('div', { class: 'actions' }, button('Bericht laden', () => api.download('diagnostics/report', { anon: anon.checked ? 1 : '' }), { kind: 'primary' }))]);
  fill(el, h('header', { class: 'head' }, h('h1', {}, 'Diagnose'), can('admin') && button('Bericht erstellen', report, { kind: 'primary' })), bar, box);
  const { sources } = await api.get('diagnostics/sources');
  if (!can('operator')) { fill(box, empty('Keine Berechtigung', 'Protokolle dürfen Operatoren und Administratoren lesen.')); return; }
  if (!sources.length) { fill(box, empty('Keine Protokolle konfiguriert', 'Trage Protokolldateien in serverdeck.json unter „logs“ ein.')); return; }
  f.src = sources[0].id;
  const select = (label, opts, key) => h('select', { 'aria-label': label, onchange: (e) => { f[key] = e.target.value; show(); } }, opts.map(([v, t]) => h('option', { value: v }, t)));
  const levels = h('div', {});
  const drawLevels = () => fill(levels, segmented([['', 'Alle'], ['warn', 'Ab Warnung'], ['error', 'Fehler']], f.level, (v) => { f.level = v; drawLevels(); show(); }, 'Stufe'));
  drawLevels();
  fill(bar, select('Protokoll', sources.map((s) => [s.id, s.name]), 'src'), select('Zeitraum', [['', 'Gesamter Ausschnitt'], ['1', 'Letzte Stunde'], ['24', 'Letzte 24 Stunden'], ['168', 'Letzte 7 Tage']], 'hours'),
    h('form', { class: 'grow', onsubmit: (e) => { e.preventDefault(); e.target.elements.q.blur(); f.q = e.target.elements.q.value.trim(); show(); } }, h('input', { type: 'search', name: 'q', placeholder: 'Protokoll durchsuchen', 'aria-label': 'Protokoll durchsuchen', enterkeyhint: 'search', autocapitalize: 'none', autocorrect: 'off' })), levels, button('Exportieren', exp));
  el.append(h('p', { class: 'muted' }, icon('unknown'), ' Gelesen werden die letzten 256 KB je Protokoll. Die Stufe leitet ServerDeck aus dem Wortlaut ab, weil Systemprotokolle sie nicht enthalten.'));
  await show();
}
