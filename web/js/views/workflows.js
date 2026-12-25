import { h, icon, fill } from '../dom.js';
import * as api from '../api.js';
import { button, confirm, copy, dialog, empty, field, load, segmented, toast } from '../ui.js';
import { date } from '../format.js';
import { can, go, setGuard, state } from '../app.js';
import { code } from '../highlight.js';

const labels = { open: 'offen', done: 'erledigt', failed: 'fehlgeschlagen', skipped: 'übersprungen' };

const textInput = (file, onText) => {
  const i = h('input', { type: 'file', accept: '.txt,.md,.log,.sh,.conf,text/*', class: 'visually-hidden', tabindex: -1, 'aria-label': 'Textdatei auswählen', onchange: async () => {
    const f = i.files[0];
    i.value = '';
    if (!f) return;
    if (f.size > file) { toast('Die Datei ist zu groß.', 'error'); return; }
    onText(await f.text(), f.name);
  } });
  return i;
};
const paste = async (area) => {
  try { const t = await navigator.clipboard.readText(); area.setRangeText(t, area.selectionStart, area.selectionEnd, 'end'); area.dispatchEvent(new Event('input')); }
  catch { area.focus(); toast('Safari gibt die Zwischenablage nicht frei. Halte das Textfeld gedrückt und wähle „Einsetzen“.', 'error'); }
};

const marks = (s) => [s.admin?.length > 0 && h('p', { class: 'note' }, icon('lock'), `Braucht administrative Rechte: ${s.admin.join(', ')}.`), (s.risks || []).map((r) => h('p', { class: 'note warn' }, icon('warn'), r))];

function create(el) {
  const title = h('input', { maxlength: 200, placeholder: 'z. B. MariaDB einrichten' });
  const area = h('textarea', { rows: 12, class: 'code', spellcheck: 'false', autocapitalize: 'none', autocorrect: 'off', placeholder: 'Antwort aus ChatGPT oder Claude hier einsetzen' });
  const out = h('div', { 'aria-live': 'polite' });
  setGuard(async () => !area.value.trim() || confirm('Entwurf verwerfen?', 'Der Text ist noch nicht gespeichert.', 'Verwerfen', { danger: true }));
  const pick = textInput(500000, (t, n) => { area.value = t; if (!title.value) title.value = n.replace(/\.\w+$/, ''); });
  fill(el, h('a', { class: 'back', href: '#/workflows' }, icon('back'), 'Abläufe'), h('h1', {}, 'Neuer Ablauf'), field('Titel', title), field('Anleitung', area, 'Nummerierte Punkte, Codeblöcke und Checklisten werden erkannt. ServerDeck führt nichts davon aus.'), pick,
    h('div', { class: 'bar' }, button('Einsetzen', () => paste(area)), button('Textdatei öffnen', () => pick.click()), button('Schritte prüfen', async () => {
      const { steps } = await api.post('workflows/parse', { source: area.value });
      fill(out, h('h2', {}, `${steps.length} ${steps.length === 1 ? 'Schritt' : 'Schritte'} erkannt`), h('ol', { class: 'steps' }, steps.map((s) => h('li', { class: 'step' }, h('h3', {}, s.title), marks(s), s.code && code(s.code, s.kind === 'command' ? 'shell' : 'conf')))));
      out.scrollIntoView({ block: 'start' });
    }), button('Speichern', async () => {
      if (!area.value.trim()) { toast('Bitte setze zuerst eine Anleitung ein.', 'error'); area.focus(); return; }
      const w = await api.post('workflows/items', { title: title.value.trim() || `Ablauf vom ${new Date().toLocaleDateString('de-DE')}`, source: area.value });
      setGuard(null);
      go(`workflows/${w.id}`);
    }, { kind: 'primary' })), out);
}

function detail(el, w) {
  const edit = can('operator');
  // Changes are saved one after another; the revision detects other windows.
  let queue = Promise.resolve();
  const save = () => {
    queue = queue.catch(() => {}).then(async () => {
      const r = await api.put(`workflows/items/${w.id}`, { title: w.title, rev: w.rev, steps: w.steps });
      w.rev = r.rev;
    });
    return queue;
  };
  const progress = h('p', { class: 'muted' });
  const count = () => { const n = w.steps.filter((s) => s.status === 'done' || s.status === 'skipped').length; progress.textContent = `${n} von ${w.steps.length} Schritten abgeschlossen, angelegt von ${w.by} am ${date(w.created)}`; };
  const change = async (s, li, i, fn) => {
    const before = structuredClone(s);
    fn();
    try { await save(); } catch (e) { for (const k of Object.keys(s)) delete s[k]; Object.assign(s, before); throw e; } finally { li.replaceWith(step(s, i)); count(); }
  };
  const addOutput = (s, li, i) => dialog('Ausgabe zuordnen', (done) => {
    let kind = 'output';
    const area = h('textarea', { rows: 10, class: 'code', spellcheck: 'false', autocapitalize: 'none', autocorrect: 'off' });
    const pick = textInput(200000, (t) => { area.value = t; });
    const seg = h('div', {});
    const draw = () => fill(seg, segmented([['output', 'Ausgabe'], ['error', 'Fehlermeldung']], kind, (v) => { kind = v; draw(); }, 'Art'));
    draw();
    return [seg, field('Text', area, 'Entferne Passwörter und Schlüssel, bevor du speicherst. Exporte werden zusätzlich maskiert.'), pick, h('div', { class: 'actions' }, button('Einsetzen', () => paste(area)), button('Datei', () => pick.click()), button('Speichern', async () => {
      if (!area.value.trim()) return;
      await change(s, li, i, () => { (s.outputs ||= []).push({ time: new Date().toISOString(), kind, text: area.value }); if (kind === 'error') s.status = 'failed'; });
      done();
    }, { kind: 'primary' }))];
  });
  const step = (s, i) => {
    const li = h('li', { class: `step ${s.status}` });
    const note = h('textarea', { rows: 2, 'aria-label': 'Notiz', placeholder: 'Notiz' });
    note.value = s.note || '';
    note.addEventListener('change', () => change(s, li, i, () => { s.note = note.value; }).catch((e) => toast(e.message, 'error')));
    fill(li, h('h3', {}, s.title), marks(s), s.text && h('p', { class: 'prose' }, s.text),
      s.code && [code(s.code, s.kind === 'command' ? 'shell' : 'conf'), h('div', { class: 'bar' }, button(s.kind === 'command' ? 'Befehl kopieren' : 'Inhalt kopieren', () => copy(s.code, s.kind === 'command' ? 'Befehl' : 'Inhalt'), { ico: 'copy' }))],
      s.expected && h('details', {}, h('summary', {}, 'Erwartete Ausgabe'), h('pre', { class: 'code' }, s.expected)),
      (s.outputs || []).map((o, k) => h('details', { class: o.kind }, h('summary', {}, `${o.kind === 'error' ? 'Fehlermeldung' : 'Ausgabe'} vom ${date(o.time)}`), h('pre', { class: 'code', tabindex: 0 }, o.text), edit && button('Entfernen', () => change(s, li, i, () => { s.outputs.splice(k, 1); })))),
      edit ? [segmented(Object.entries(labels), s.status, (v) => change(s, li, i, () => { s.status = v; }).catch((e) => toast(e.message, 'error')), 'Bearbeitungsstand'), h('div', { class: 'bar' }, button('Ausgabe zuordnen', () => addOutput(s, li, i))), note] : h('p', {}, `Stand: ${labels[s.status]}`, s.note && `. ${s.note}`));
    return li;
  };
  const ssh = state.session.ssh;
  const exp = (format) => () => api.download(`workflows/items/${w.id}/export`, { format });
  fill(el, h('a', { class: 'back', href: '#/workflows' }, icon('back'), 'Abläufe'), h('h1', {}, w.title), progress,
    h('div', { class: 'bar' }, ssh.host && h('a', { class: 'btn', href: `ssh://${ssh.user ? `${ssh.user}@` : ''}${ssh.host}${ssh.port ? `:${ssh.port}` : ''}` }, 'SSH-App öffnen'), button('Protokoll exportieren', () => dialog('Protokoll exportieren', () => [h('p', {}, 'Enthält alle Schritte, Ausgaben und Notizen. Erkannte Zugangsdaten werden maskiert. Lies das Ergebnis vor dem Weitergeben trotzdem durch.'), h('div', { class: 'actions' }, button('Markdown', exp('md')), button('TXT', exp('txt')), button('JSON', exp('json')))])),
      edit && button('Löschen', async () => { if (await confirm('Ablauf löschen?', `„${w.title}“ wird mit allen Ausgaben endgültig gelöscht.`, 'Löschen', { danger: true })) { await api.del(`workflows/items/${w.id}`); go('workflows'); } }, { kind: 'danger' })),
    w.steps.length ? h('ol', { class: 'steps' }, w.steps.map(step)) : empty('Keine Schritte erkannt'), h('details', {}, h('summary', {}, 'Ursprünglicher Text'), h('pre', { class: 'code', tabindex: 0 }, w.source)));
  count();
}

export default async function workflows(el, [id]) {
  if (id === 'neu' && can('operator')) { create(el); return; }
  if (id) { detail(el, await api.get(`workflows/items/${encodeURIComponent(id)}`)); return; }
  const box = h('div', {});
  fill(el, h('header', { class: 'head' }, h('h1', {}, 'Abläufe'), can('operator') && button('Neu', () => go('workflows/neu'), { kind: 'primary' })), h('p', { class: 'muted' }, 'Anleitungen prüfen, Schritt für Schritt per SSH ausführen und das Ergebnis festhalten.'), box);
  await load(box, () => api.get('workflows/items'), (d) => (d.items.length ? h('nav', { class: 'list', 'aria-label': 'Abläufe' }, d.items.map((w) => h('a', { class: 'item', href: `#/workflows/${w.id}` }, h('span', { class: 'grow' }, h('strong', {}, w.title), h('small', {}, `${w.closed} von ${w.steps} abgeschlossen${w.failed ? `, ${w.failed} fehlgeschlagen` : ''}, ${date(w.updated)}`)), icon('next')))) : empty('Noch keine Abläufe', 'Übernimm eine Anleitung aus ChatGPT oder Claude und arbeite sie als Checkliste ab.')));
}
