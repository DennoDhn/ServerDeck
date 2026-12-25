import { h, icon, fill } from '../dom.js';
import * as api from '../api.js';
import { button, confirm, dialog, empty, load, loading, problem, toast } from '../ui.js';
import { bytes, date } from '../format.js';
import { can } from '../app.js';

const LONG = { timeout: 1800000 };
const why = { manual: 'manuell', schedule: 'nach Zeitplan', update: 'vor Aktualisierung' };

function restore(b, reload) {
  return dialog('Wiederherstellen', (done) => {
    const box = h('div', {}, loading('Sicherung wird geprüft und verglichen'));
    api.get(`backup/${b.id}/preview`, null, LONG).then(({ files }) => {
      const diff = files.filter((f) => f.state !== 'same');
      if (!diff.length) { fill(box, empty('Alles unverändert', 'Die Dateien auf dem Server entsprechen dieser Sicherung.')); return; }
      const picks = diff.map((f) => [f, h('input', { type: 'checkbox', checked: true })]);
      fill(box, h('p', {}, `${diff.length} von ${files.length} Dateien weichen ab. Ersetzte Dateien landen im Änderungsverlauf. Dateien, die seither neu entstanden sind, bleiben unberührt.`),
        h('ul', { class: 'list' }, picks.map(([f, i]) => h('li', {}, h('label', { class: 'item' }, i, h('span', { class: 'grow' }, h('strong', {}, f.path), h('small', {}, f.state === 'missing' ? 'fehlt auf dem Server' : 'Inhalt weicht ab')))))),
        h('div', { class: 'actions' }, button('Abbrechen', () => done()), button('Wiederherstellen', async () => {
          const paths = picks.filter(([, i]) => i.checked).map(([f]) => f.path);
          if (!paths.length) return;
          const r = await api.post(`backup/${b.id}/restore`, { paths }, LONG);
          const bad = r.files.filter((f) => f.state === 'failed');
          if (bad.length) fill(box, h('p', { class: 'note error' }, icon('error'), `${bad.length} Dateien konnten nicht wiederhergestellt werden:`), h('ul', { class: 'plain' }, bad.map((f) => h('li', {}, `${f.path}: ${f.error}`))));
          else { toast(`${r.files.length} Dateien wiederhergestellt.`); done(); reload(); }
        }, { kind: 'danger' })));
    }).catch((e) => fill(box, problem(e)));
    return box;
  });
}

export default async function backup(el) {
  const box = h('div', {});
  fill(el, h('h1', {}, 'Sicherungen'), box);
  const show = () => load(box, () => api.get('backup/list'), (d) => {
    const names = Object.fromEntries(d.sets.map((s) => [s.id, s.name]));
    return [h('ul', { class: 'list' }, d.sets.map((s) => h('li', { class: 'item' }, h('div', { class: 'grow' }, h('strong', {}, s.name), h('small', {}, s.paths ? s.paths.join(', ') : 'Konten, Abläufe und Konfiguration')), can('operator') && button('Jetzt sichern', async () => { const i = await api.post('backup/create', { set: s.id }, LONG); toast(`${i.files} Dateien gesichert und geprüft.`); show(); })))),
      h('p', { class: 'muted' }, `Aufbewahrt werden ${d.keep} Sicherungen je Satz, zusammen höchstens ${bytes(d.max_total)}. Belegt: ${bytes(d.used)}, frei: ${bytes(d.space.free)}. `, d.schedule.enabled ? `Nächste geplante Sicherung: ${date(d.next)}.` : 'Kein Zeitplan aktiv.'),
      h('p', { class: 'note' }, icon('warn'), 'Diese Sicherungen liegen auf demselben Datenträger wie der Server. Lade wichtige Stände zusätzlich herunter.'), h('h2', {}, 'Vorhandene Sicherungen'),
      d.backups.length ? h('ul', { class: 'list' }, d.backups.map((b) => h('li', { class: 'item' }, h('div', { class: 'grow' }, h('strong', {}, names[b.set] || b.set), h('small', {}, `${date(b.created)}, ${why[b.reason] || b.reason}, ${b.files} Dateien, ${bytes(b.archive)}`), b.skipped?.length > 0 && h('small', {}, `Ausgelassen: ${b.skipped.slice(0, 5).join(', ')}${b.skipped.length > 5 ? ' …' : ''}`)),
        h('div', { class: 'btns' }, can('operator') && button('Prüfen', async () => { await api.post(`backup/${b.id}/verify`, {}, LONG); toast('Die Sicherung ist unversehrt.'); }), b.set !== 'serverdeck' && can('operator') && button('Laden', () => api.download(`backup/${b.id}/download`)), b.set !== 'serverdeck' && can('admin') && button('Wiederherstellen', () => restore(b, show)),
          can('admin') && button('Löschen', async () => { if (await confirm('Sicherung löschen?', `Die Sicherung vom ${date(b.created)} wird endgültig gelöscht.`, 'Löschen', { danger: true })) { await api.del(`backup/${b.id}`); show(); } }, { kind: 'danger' }))))) : empty('Noch keine Sicherung')];
  });
  await show();
}
