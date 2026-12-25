import { h, icon, fill } from '../dom.js';
import * as api from '../api.js';
import { button, confirm, copy, dialog, empty, fail, load, loading, prompt, row, rows, toast } from '../ui.js';
import { bytes, date, percent } from '../format.js';
import { can, go, setGuard } from '../app.js';
import { code, language } from '../highlight.js';

const join = (d, n) => (d === '.' || !d ? n : `${d}/${n}`);
const parent = (p) => (p.includes('/') ? p.slice(0, p.lastIndexOf('/')) : '.');
const base = (p) => p.slice(p.lastIndexOf('/') + 1);
const link = (root, p) => `files/${encodeURIComponent(root)}${p === '.' ? '' : `/${p.split('/').map(encodeURIComponent).join('/')}`}`;
const reasons = { edit: 'bearbeitet', upload: 'durch Upload ersetzt', delete: 'gelöscht', restore: 'durch Wiederherstellung ersetzt' };

async function roots(el) {
  const box = h('div', {});
  fill(el, h('h1', {}, 'Dateien'), box);
  await load(box, () => api.get('files/roots'), (d) => (d.roots.length ? h('nav', { class: 'list', 'aria-label': 'Freigegebene Verzeichnisse' }, d.roots.map((r) => h('a', { class: 'item', href: `#/${link(r.id, '.')}` }, icon('dir'),
    h('span', { class: 'grow' }, h('strong', {}, r.name), h('small', {}, r.ok ? (r.writable ? 'Lesen und Schreiben' : 'Nur Lesen') : r.problem)), icon('next')))) : empty('Keine Verzeichnisse freigegeben', 'Trage auf dem Server Projektverzeichnisse in serverdeck.json unter „roots“ ein.')));
}

function uploadPanel(root, dir, files, reload) {
  return dialog('Hochladen', (done) => {
    const list = h('ul', { class: 'list' });
    const summary = h('p', {}, 'Die Übertragung läuft. Lass die App geöffnet, iOS hält Uploads im Hintergrund an.');
    (async () => {
      let ok = 0;
      for (const f of files) {
        const info = h('small', {}, `${bytes(f.size)}, wartet`);
        const li = h('li', { class: 'item' }, h('div', { class: 'grow' }, h('strong', {}, f.name), info));
        list.append(li);
        const send = async (overwrite) => {
          try {
            await api.upload({ root, path: join(dir, f.name), overwrite: overwrite ? 1 : '' }, f, (p) => { info.textContent = p < 1 ? `${percent(p * 100)} von ${bytes(f.size)}` : 'wird gespeichert'; });
            info.textContent = 'fertig';
            li.querySelector('.btn')?.remove();
            ok++;
          } catch (e) {
            info.textContent = e.message;
            if (e.code === 'exists') li.append(button('Ersetzen', async (ev) => { ev.currentTarget?.remove(); await send(true); }));
          }
        };
        await send(false);
      }
      summary.textContent = `${ok} von ${files.length} Dateien übertragen. Ersetzte Dateien bleiben im Änderungsverlauf.`;
    })();
    return [summary, list, h('div', { class: 'actions' }, button('Schließen', () => done(), { kind: 'primary' }))];
  }).then(reload);
}

async function listing(el, root, dir) {
  const box = h('div', {});
  const selected = new Set();
  const reload = () => listing(el, root, dir);
  const parts = dir === '.' ? [] : dir.split('/');
  const crumbs = h('nav', { class: 'crumbs', 'aria-label': 'Pfad' }, h('a', { href: '#/files' }, 'Dateien'), h('a', { href: `#/${link(root, '.')}` }, root), parts.map((p, i) => h('a', { href: `#/${link(root, parts.slice(0, i + 1).join('/'))}` }, p)));
  const search = h('input', { type: 'search', placeholder: 'In diesem Verzeichnis suchen', 'aria-label': 'Dateien suchen', enterkeyhint: 'search', autocapitalize: 'none', autocorrect: 'off' });
  const tools = h('div', { class: 'bar' });
  const sel = h('div', { class: 'selection', hidden: true });
  const picker = h('input', { type: 'file', multiple: true, class: 'visually-hidden', tabindex: -1, 'aria-label': 'Dateien auswählen', onchange: () => { const f = [...picker.files]; if (f.length) uploadPanel(root, dir, f, reload); } });
  fill(el, h('header', { class: 'head' }, h('h1', {}, dir === '.' ? root : base(dir))), crumbs, tools, picker, box, sel);

  const drawSel = (writable) => {
    sel.hidden = !selected.size;
    fill(sel, h('span', { class: 'grow' }, `${selected.size} ausgewählt`), button('Als ZIP laden', () => api.download('files/zip', { root, path: [...selected] })),
      writable && button('Löschen', async () => {
        if (!(await confirm('Auswahl löschen?', [`${selected.size} Einträge werden gelöscht. Dateien lassen sich über den Änderungsverlauf zurückholen, solange dort Platz ist.`, 'Verzeichnisse müssen leer sein.'], 'Löschen', { danger: true }))) return;
        const r = await api.post('files/delete', { root, paths: [...selected] }, { timeout: 120000 });
        const bad = r.results.filter((x) => x.error);
        if (bad.length) await dialog('Nicht alles gelöscht', () => h('ul', { class: 'plain' }, bad.map((x) => h('li', {}, `${x.path}: ${x.error}`))));
        else toast('Auswahl gelöscht.');
        reload();
      }, { kind: 'danger' }));
  };
  const items = (entries, writable, full) => h('ul', { class: 'list' }, entries.map((e) => {
    const box = (e.kind === 'file' || e.kind === 'dir') && h('input', { type: 'checkbox', 'aria-label': `${e.name} auswählen`, onchange: (ev) => { if (ev.target.checked) selected.add(e.path); else selected.delete(e.path); drawSel(writable); } });
    const text = [icon(e.kind === 'dir' ? 'dir' : e.kind === 'link' ? 'link' : 'file'), h('span', { class: 'grow' }, h('strong', {}, full ? e.path : e.name), h('small', {}, e.kind === 'dir' ? date(e.mtime) : e.kind === 'file' ? `${bytes(e.size)}, ${date(e.mtime)}` : e.kind === 'link' ? 'symbolischer Link, wird nicht geöffnet' : 'Gerätedatei oder Ähnliches'))];
    return h('li', { class: 'item' }, h('label', { class: 'check' }, box), e.kind === 'file' || e.kind === 'dir' ? h('a', { class: 'open', href: `#/${link(root, e.path)}${e.kind === 'file' ? '?' : ''}` }, text) : h('span', { class: 'open' }, text));
  }));

  await load(box, () => api.get('files/list', { root, path: dir }), (d) => {
    const w = d.writable && can('operator');
    fill(tools, h('form', { class: 'grow', onsubmit: (e) => { e.preventDefault(); search.blur(); const q = search.value.trim(); if (!q) { reload(); return; } selected.clear(); drawSel(w); load(box, () => api.get('files/search', { root, path: dir, q }), (r) => [h('p', { class: 'muted' }, `Treffer für „${q}“: ${r.entries.length}${r.truncated ? ' (Suche begrenzt)' : ''}`), r.entries.length ? items(r.entries, w, true) : empty('Nichts gefunden')]); } }, search),
      w && button('Hochladen', () => picker.click(), { kind: 'primary', ico: 'up' }),
      w && button('Neue Datei', async () => { const n = await prompt('Neue Datei', 'Dateiname', '', 'Anlegen'); if (n) { await api.post('files/save', { root, path: join(dir, n), content: '', sha256: '' }); go(`${link(root, join(dir, n))}?`); } }),
      w && button('Neuer Ordner', async () => { const n = await prompt('Neuer Ordner', 'Name', '', 'Anlegen'); if (n) { await api.post('files/mkdir', { root, path: join(dir, n) }); reload(); } }),
      button('Verlauf', () => recent(root, w, reload)));
    drawSel(w);
    return [d.entries.length ? items(d.entries, w) : empty('Dieses Verzeichnis ist leer', w && 'Lade Dateien aus der iOS-Dateien-App hoch oder lege eine neue Datei an.'),
      h('p', { class: 'muted' }, `${d.entries.length} Einträge${d.truncated ? ' (Liste gekürzt)' : ''}, ${bytes(d.space.free)} frei von ${bytes(d.space.total)}`)];
  });
}

const versionItem = (root, v, writable, after, showPath) => h('li', { class: 'item' }, h('div', { class: 'grow' }, h('strong', {}, showPath ? v.path : date(v.time)), h('small', {}, `${showPath ? `${date(v.time)}, ` : ''}${reasons[v.reason] || v.reason} von ${v.user}, ${bytes(v.size)}`)),
  h('div', { class: 'btns' }, button('Laden', () => api.download('files/version', { root, path: v.path, version: v.id })),
    writable && button('Wiederherstellen', async () => { if (await confirm('Version wiederherstellen?', `„${v.path}“ erhält den Stand vor der Änderung vom ${date(v.time)}. Der jetzige Inhalt bleibt im Verlauf.`, 'Wiederherstellen')) { await api.post('files/restore', { root, path: v.path, version: v.id }); toast('Version wiederhergestellt.'); after(); } })));

function recent(root, writable, reload) {
  return dialog('Änderungsverlauf', (done) => {
    const box = h('div', {});
    load(box, () => api.get('files/recent', { root }), (d) => (d.versions.length ? h('ul', { class: 'list' }, d.versions.map((v) => versionItem(root, v, writable, () => { done(); reload(); }, true))) : empty('Noch keine Änderungen', 'Hier erscheinen Dateien, die über ServerDeck ersetzt oder gelöscht wurden.')));
    return box;
  });
}

async function file(el, root, path) {
  const box = h('div', {}, loading());
  const reload = () => file(el, root, path);
  const back = h('a', { class: 'back', href: `#/${link(root, parent(path))}` }, icon('back'), 'Zurück');
  fill(el, back, h('h1', {}, base(path)), box);
  const dirList = await api.get('files/list', { root, path: parent(path) });
  const info = dirList.entries.find((e) => e.path === path);
  if (!info) { fill(box, empty('Datei nicht gefunden', 'Sie wurde möglicherweise verschoben oder gelöscht.')); return; }
  if (info.kind === 'dir') { go(link(root, path)); return; }
  const w = dirList.writable && can('operator');
  const sum = h('dd', {}, button('Berechnen', async () => { const r = await api.get('files/checksum', { root, path }, { timeout: 600000 }); fill(sum, h('code', {}, r.sha256), ' ', button('Kopieren', () => copy(r.sha256, 'Prüfsumme'))); }));
  const text = h('div', {});
  const hist = h('div', {});
  fill(box, h('div', { class: 'bar' }, button('Herunterladen', () => api.download('files/download', { root, path }), { kind: 'primary' }),
    w && button('Umbenennen', async () => { const n = await prompt('Umbenennen', 'Neuer Name', base(path)); if (n && n !== base(path)) { await api.post('files/rename', { root, from: path, to: join(parent(path), n) }); go(`${link(root, join(parent(path), n))}?`); } }),
    w && button('Löschen', async () => { if (await confirm('Datei löschen?', `„${base(path)}“ wird gelöscht. Der Inhalt bleibt vorerst im Änderungsverlauf.`, 'Löschen', { danger: true })) { const r = await api.post('files/delete', { root, paths: [path] }); if (r.results[0].error) throw new Error(r.results[0].error); toast('Datei gelöscht.'); go(link(root, parent(path))); } }, { kind: 'danger' })),
  text, h('section', { class: 'panel' }, h('h2', {}, 'Informationen'), h('dl', { class: 'rows' }, row('Größe', bytes(info.size)), row('Geändert', date(info.mtime)), row('Rechte', info.mode), h('div', { class: 'row' }, h('dt', {}, 'SHA-256'), sum))),
  h('section', { class: 'panel' }, h('h2', {}, 'Frühere Versionen'), hist));
  load(hist, () => api.get('files/history', { root, path }), (d) => (d.versions.length ? h('ul', { class: 'list' }, d.versions.map((v) => versionItem(root, v, w, reload))) : h('p', { class: 'muted' }, 'Noch keine. Vor jeder Änderung über ServerDeck wird der alte Inhalt hier gesichert.')));
  fill(text, loading());
  try {
    const t = await api.get('files/text', { root, path });
    const wrap = h('div', { class: 'preview' }, code(t.content || ' ', language(path)));
    fill(text, h('section', { class: 'panel' }, h('h2', {}, 'Inhalt'), h('div', { class: 'bar' }, t.writable && can('operator') && button('Bearbeiten', () => editor(el, root, path, t, reload), { kind: 'primary' }), button('Kopieren', () => copy(t.content, 'Inhalt')), button('Umbruch', () => wrap.classList.toggle('wrap'))), wrap));
  } catch (e) {
    if (e.code === 'login_required') throw e;
    fill(text, h('p', { class: 'note' }, icon('file'), e.message));
  }
}

function editor(el, root, path, t, reload) {
  const area = h('textarea', { class: 'code editor', spellcheck: 'false', autocapitalize: 'none', autocorrect: 'off', autocomplete: 'off', wrap: 'off', 'aria-label': `Inhalt von ${base(path)}` });
  area.value = t.content;
  const start = area.value; // browsers normalise line ends to LF
  const dirty = () => area.value !== start;
  setGuard(async () => !dirty() || confirm('Änderungen verwerfen?', 'Deine Bearbeitung ist noch nicht gespeichert.', 'Verwerfen', { danger: true }));
  const close = () => { setGuard(null); reload(); };
  const save = async () => {
    if (!dirty()) { close(); return; }
    if (!(await confirm('Änderungen speichern?', `„${path}“ wird ersetzt. Die bisherige Fassung bleibt im Änderungsverlauf.`, 'Speichern'))) return;
    const content = t.crlf ? area.value.replace(/\n/g, '\r\n') : area.value;
    await api.post('files/save', { root, path, content, sha256: t.sha256 });
    toast('Datei gespeichert.');
    close();
  };
  fill(el, h('header', { class: 'head' }, h('h1', {}, base(path))), h('div', { class: 'bar sticky' }, button('Speichern', save, { kind: 'primary' }), button('Abbrechen', async () => { if (!dirty() || await confirm('Änderungen verwerfen?', 'Deine Bearbeitung ist noch nicht gespeichert.', 'Verwerfen', { danger: true })) close(); })), area);
  area.focus({ preventScroll: true });
}

export default async function files(el, args) {
  if (!args.length || !args[0]) { await roots(el); return; }
  const isFile = location.hash.endsWith('?');
  const [root, ...rest] = args;
  let p = rest.join('/') || '.';
  if (isFile) p = p.replace(/\?$/, '');
  try { await (isFile ? file(el, root, p) : listing(el, root, p)); } catch (e) { fail(e); throw e; }
}
