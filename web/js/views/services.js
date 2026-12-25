import { h, icon, fill } from '../dom.js';
import * as api from '../api.js';
import { button, confirm, dialog, load, segmented, status, toast } from '../ui.js';
import { bytes, duration, number } from '../format.js';
import { can } from '../app.js';

const verbs = { start: ['Starten', 'gestartet'], stop: ['Stoppen', 'gestoppt'], restart: ['Neu starten', 'neu gestartet'] };

async function act(s, a, reload) {
  const [verb, past] = verbs[a];
  if (!(await confirm(`${s.label || s.name}: ${verb}?`, a === 'start' ? `Der Dienst „${s.name}“ wird gestartet.` : `Der Dienst „${s.name}“ wird unterbrochen. Verbundene Benutzer verlieren ihre Verbindung.`, verb, { danger: a !== 'start', word: a === 'stop' ? s.name : null }))) return;
  const r = await api.post(`services/${encodeURIComponent(s.name)}/${a}`, {}, { timeout: 110000 });
  if (r.ok) toast(`${s.name} wurde ${past}.`);
  else await dialog('Aktion fehlgeschlagen', () => [h('p', {}, `„${s.name}“ meldet einen Fehler. Aktueller Status:`, ' ', status(r.state)), h('pre', { class: 'code' }, r.output || 'Keine Ausgabe.')]);
  reload();
}

function serviceList(box, reload) {
  return load(box, () => api.get('services/list', null, { timeout: 80000 }), (d) => {
    const item = (s) => h('li', { class: 'item' }, h('div', { class: 'grow' }, h('strong', {}, s.label || s.name), h('small', {}, [s.label && s.name, s.protected && 'geschützter Systemdienst', !s.enabled && 'startet nicht automatisch'].filter(Boolean).join(' · ')),
      s.state === 'unknown' && s.configured && s.detail && h('small', {}, s.detail)), status(s.state),
    can('operator') && s.actions.length > 0 && h('div', { class: 'btns' }, s.actions.filter((a) => (s.state === 'running' ? a !== 'start' : a !== 'stop' && a !== 'restart') || s.state === 'unknown').map((a) => button(verbs[a][0], () => act(s, a, reload)))));
    const mine = d.services.filter((s) => s.configured), rest = d.services.filter((s) => !s.configured);
    return [d.problem && h('p', { class: 'note warn' }, icon('warn'), d.problem),
      !d.helper && mine.some((s) => !s.protected) && h('p', { class: 'note warn' }, icon('warn'), 'Der Helper läuft nicht, deshalb sind hier keine Aktionen möglich. Prüfen: service serverdeck_helper status'),
      h('h2', {}, 'Verwaltete Dienste'), mine.length ? h('ul', { class: 'list' }, mine.map(item)) : h('p', { class: 'muted' }, 'Noch keine Dienste freigegeben. Das geschieht auf dem Server in serverdeck.json unter „services“.'),
      rest.length > 0 && [h('h2', {}, 'Weitere aktivierte Dienste'), h('p', { class: 'muted' }, 'Nur Anzeige. Manche Startskripte kennen keinen Status.'), h('ul', { class: 'list' }, rest.map(item))]];
  });
}

function processes(box) {
  let all = [], sort = 'cpu', q = '';
  const table = h('div', { class: 'scroll' });
  const draw = () => {
    const l = all.filter((p) => !q || `${p.name} ${p.user} ${p.pid}`.toLowerCase().includes(q)).sort((a, b) => (sort === 'name' ? a.name.localeCompare(b.name) : b[sort] - a[sort]));
    fill(table, h('table', {}, h('thead', {}, h('tr', {}, ['Prozess', 'CPU', 'RAM', 'Benutzer', 'PID', 'Laufzeit'].map((x, i) => h('th', { scope: 'col', class: i === 1 || i === 2 || i === 4 ? 'num' : '' }, x)))),
      h('tbody', {}, l.slice(0, 200).map((p) => h('tr', {}, h('th', { scope: 'row' }, p.name), h('td', { class: 'num' }, `${number(p.cpu, 1)} %`), h('td', { class: 'num' }, bytes(p.rss)), h('td', {}, p.user), h('td', { class: 'num' }, String(p.pid)), h('td', {}, duration(p.elapsed_s)))))),
    h('p', { class: 'muted' }, `${l.length} Prozesse${l.length > 200 ? ', angezeigt werden 200' : ''}`));
  };
  const bar = h('div', { class: 'bar' });
  const tools = () => fill(bar, h('input', { type: 'search', placeholder: 'Name, Benutzer oder PID', 'aria-label': 'Prozesse filtern', value: q, autocapitalize: 'none', oninput: (e) => { q = e.target.value.trim().toLowerCase(); draw(); } }),
    segmented([['cpu', 'CPU'], ['rss', 'RAM'], ['name', 'Name']], sort, (v) => { sort = v; tools(); draw(); }, 'Sortierung'));
  return load(box, () => api.get('services/processes'), (d) => { all = d.processes; tools(); draw(); return [bar, table]; });
}

export default async function services(el, [tab = 'dienste']) {
  const box = h('div', {});
  const show = () => (tab === 'prozesse' ? processes(box) : serviceList(box, show));
  fill(el, h('header', { class: 'head' }, h('h1', {}, 'Dienste'), button('', show, { ico: 'refresh', kind: 'plain', title: 'Aktualisieren' })),
    segmented([['dienste', 'Dienste'], ['prozesse', 'Prozesse']], tab, (v) => { location.hash = `#/services/${v}`; }, 'Ansicht'), box);
  show();
}
