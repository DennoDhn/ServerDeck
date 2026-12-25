import { h, fill } from '../dom.js';
import * as api from '../api.js';
import { button, confirm, copy, dialog, field, load, panel, row, rows, toast } from '../ui.js';
import { date } from '../format.js';
import { logout, state } from '../app.js';

const roles = { admin: 'Administrator', operator: 'Operator', viewer: 'Betrachter' };

function password() {
  return dialog('Passwort ändern', (done) => {
    const user = h('input', { autocomplete: 'username', value: state.session.user, class: 'visually-hidden', tabindex: -1, 'aria-hidden': 'true', readonly: true });
    const cur = h('input', { type: 'password', autocomplete: 'current-password', required: true });
    const a = h('input', { type: 'password', autocomplete: 'new-password', required: true, minlength: 12 });
    const b = h('input', { type: 'password', autocomplete: 'new-password', required: true });
    const msg = h('p', { class: 'form-error', role: 'alert' });
    return h('form', { onsubmit: async (e) => {
      e.preventDefault();
      if (a.value !== b.value) { msg.textContent = 'Die neuen Passwörter stimmen nicht überein.'; return; }
      try { await api.post('account/password', { current: cur.value, new: a.value }); done(); toast('Passwort geändert. Andere Sitzungen wurden beendet.'); } catch (x) { msg.textContent = x.message; }
    } }, user, field('Aktuelles Passwort', cur), field('Neues Passwort', a, 'Mindestens 12 Zeichen'), field('Neues Passwort wiederholen', b), msg, h('div', { class: 'actions' }, button('Abbrechen', () => done()), h('button', { class: 'btn primary' }, 'Ändern')));
  });
}

async function totpOn(redraw) {
  const k = await api.post('account/totp/new');
  await dialog('Einmalcode einrichten', (done) => {
    const c = h('input', { inputmode: 'numeric', autocomplete: 'one-time-code', required: true, maxlength: 7 });
    const msg = h('p', { class: 'form-error', role: 'alert' });
    return h('form', { onsubmit: async (e) => {
      e.preventDefault();
      try { await api.post('account/totp', { secret: k.secret, code: c.value }); state.session.totp = true; done(); toast('Einmalcode aktiviert.'); redraw(); } catch (x) { msg.textContent = x.message; }
    } }, h('p', {}, 'Öffne den Link auf dem iPhone, um den Schlüssel in der Passwörter-App zu speichern, oder trage ihn von Hand in deine Authenticator-App ein.'), h('div', { class: 'bar' }, h('a', { class: 'btn', href: k.url }, 'In Passwörter-App öffnen'), button('Schlüssel kopieren', () => copy(k.secret, 'Schlüssel'))), h('p', {}, h('code', { class: 'secret' }, k.secret.match(/.{1,4}/g).join(' '))), field('Angezeigter Code', c), msg, h('div', { class: 'actions' }, button('Abbrechen', () => done()), h('button', { class: 'btn primary' }, 'Aktivieren')));
  });
}

export default async function account(el) {
  const draw = () => {
    const s = state.session;
    const list = h('div', {});
    fill(el, h('h1', {}, 'Konto'),
      panel('Anmeldung', rows(row('Benutzer', s.user), row('Rolle', roles[s.role]), row('Einmalcode', s.totp ? 'aktiv' : 'nicht eingerichtet')), h('div', { class: 'bar' }, button('Passwort ändern', password),
        s.totp ? button('Einmalcode abschalten', async () => { if (await confirm('Einmalcode abschalten?', 'Danach genügt das Passwort zur Anmeldung.', 'Abschalten', { danger: true })) { await api.post('account/totp', { secret: '', code: '' }); s.totp = false; draw(); } }) : button('Einmalcode einrichten', () => totpOn(draw)), button('Abmelden', logout, { kind: 'primary' }))),
      panel('Sitzungen', h('p', { class: 'muted' }, `Eine Sitzung endet nach ${s.idle_minutes} Minuten ohne Nutzung und bei jedem Neustart des Dienstes.`), list),
      panel('Über ServerDeck', rows(row('Version', s.version), row('Server', s.host), s.cert_expires && row('Zertifikat gültig bis', date(s.cert_expires)))));
    const show = () => load(list, () => api.get('account/sessions'), (d) => h('ul', { class: 'list' }, d.sessions.map((x) => h('li', { class: 'item' }, h('div', { class: 'grow' }, h('strong', {}, x.current ? 'Diese Sitzung' : x.remote), h('small', {}, `${x.remote}, zuletzt ${date(x.last_seen)}`), h('small', {}, x.agent)), !x.current && button('Beenden', async () => { await api.del(`account/sessions/${encodeURIComponent(x.id)}`); show(); })))));
    show();
  };
  draw();
}
